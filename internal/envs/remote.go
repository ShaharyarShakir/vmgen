package envs

// Machines on your own server, reached over ssh (over your tailnet). Nothing listens for this: the laptop runs
// ssh to the server, and vmgen there does the rest. "vmgen connect HOST NAME" gives one machine the laptop's
// public key and writes a "Host NAME.HOST.vmgen" block here. No private key is copied either way, and what the
// server says is checked before it reaches a file here.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"vmgen/internal/sh"
)

// an ssh destination: a name or ssh alias, with an optional user. It cannot start with "-" (ssh would take it
// for an option) and has no %, space or quote: it goes into a ProxyCommand line.
var destRE = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9._-]{0,31}@)?[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)

// CheckDest refuses a HOST that is not a plain ssh destination.
func CheckDest(host string) error {
	if !destRE.MatchString(host) {
		return fmt.Errorf("not an ssh destination: %q (a tailnet name, user@name or an alias from ~/.ssh/config)", host)
	}
	return nil
}

// PublicKey checks an ed25519 public key line and returns it without its comment.
func PublicKey(line string) (string, error) {
	f := strings.Fields(line)
	if len(f) >= 2 && f[0] == "ssh-ed25519" && !strings.ContainsAny(strings.TrimRight(line, "\n"), "\r\n") {
		// the type's name, then 32 bytes, each with its length
		b, err := base64.StdEncoding.Strict().DecodeString(f[1])
		if err == nil && len(b) == 51 && strings.HasPrefix(string(b), "\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20") {
			return f[0] + " " + f[1], nil
		}
	}
	return "", fmt.Errorf("not an ssh-ed25519 public key")
}

// OwnPublicKey is this computer's vmgen key for machines, made the first time.
func OwnPublicKey(base string) (string, error) {
	k, err := sshKey(base)
	if err != nil {
		return "", err
	}
	return PublicKey(k)
}

// Grant is what a server tells the computer that was given access to a machine.
type Grant struct {
	User    string `json:"user"`
	HostKey string `json:"host_key"`
	Folder  string `json:"folder"`
	Try     bool   `json:"try,omitempty"`
}

// writeKeys writes who may ssh into the machine: vmgen here, and the computers connected to it.
func (e *Env) writeKeys(base string) (string, error) {
	pub, err := sshKey(base)
	if err != nil {
		return "", err
	}
	text := strings.TrimRight(pub, "\n") + "\n"
	for _, k := range e.Keys {
		if k, err := PublicKey(k); err == nil {
			text += k + "\n"
		}
	}
	return text, os.WriteFile(filepath.Join(e.guestDir(base), "authorized_keys"), []byte(text), 0o644)
}

// installKeys puts the list into a running machine; a stopped one reads it from the share when it boots.
func (e *Env) installKeys(base, keys string) error {
	c := e.SSH(base, false, "umask 077 && cat > ~/.ssh/authorized_keys.new && mv ~/.ssh/authorized_keys.new ~/.ssh/authorized_keys")
	c.Stdin = strings.NewReader(keys)
	if b, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("setting the keys inside: %v: %s", err, b)
	}
	return nil
}

// AllowKey gives another computer's key access to this machine, starts it, and says how to check it.
func AllowKey(base string, e *Env, key string, out io.Writer) (*Grant, error) {
	key, err := PublicKey(key)
	if err != nil {
		return nil, err
	}
	u, err := currentUser()
	if err != nil {
		return nil, err
	}
	unlock, err := e.lockEnv(base, out)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !slices.Contains(e.Keys, key) {
		e.Keys = append(e.Keys, key)
		if err := e.save(base); err != nil {
			return nil, err
		}
	}
	keys, err := e.writeKeys(base)
	if err != nil {
		return nil, err
	}
	if err := start(base, e, out); err != nil {
		return nil, err
	}
	if err := e.installKeys(base, keys); err != nil {
		return nil, err
	}
	// over the connection whose host key vmgen already checks
	c := e.SSH(base, false, "cat /etc/ssh/ssh_host_ed25519_key.pub")
	c.Stdin = nil
	b, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("reading the machine's host key: %w", err)
	}
	host, err := PublicKey(string(b))
	if err != nil {
		return nil, fmt.Errorf("the machine's host key: %w", err)
	}
	return &Grant{User: u.Name, HostKey: host, Folder: e.Folder, Try: e.Try}, nil
}

// RemoveKey takes another computer's access away. Connections that are open stay until they close.
func RemoveKey(base string, e *Env, key string, out io.Writer) error {
	key, err := PublicKey(key)
	if err != nil {
		return err
	}
	unlock, err := e.lockEnv(base, out)
	if err != nil {
		return err
	}
	defer unlock()
	e.Keys = slices.DeleteFunc(e.Keys, func(k string) bool { return k == key })
	if err := e.save(base); err != nil {
		return err
	}
	keys, err := e.writeKeys(base)
	if err != nil {
		return err
	}
	e.adopt(base)
	if e.PID(base) == 0 {
		return nil
	}
	return e.installKeys(base, keys)
}

// Remote is a machine on a server that this computer is connected to.
type Remote struct {
	Dest  string `json:"dest"` // the ssh destination
	Name  string `json:"name"`
	User  string `json:"user"`
	Agent bool   `json:"agent,omitempty"` // forward your ssh agent: asked for here, never by the server
}

var guestUserRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9._-]{0,31}$`)

// Alias is the machine's ssh name here: NAME.HOST.vmgen, HOST without its user.
func (r Remote) Alias() string {
	return strings.ToLower(r.Name + "." + r.Dest[strings.LastIndexByte(r.Dest, '@')+1:] + ".vmgen")
}

func (r Remote) check() error {
	if err := CheckDest(r.Dest); err != nil {
		return err
	}
	if !ValidName(r.Name) {
		return fmt.Errorf("not an environment name: %q", r.Name)
	}
	if !guestUserRE.MatchString(r.User) {
		return fmt.Errorf("not a user name: %q", r.User)
	}
	return nil
}

// a folder of its own for each; names of environments start with a letter, so it is not one of them
func remoteDir(base string) string { return filepath.Join(Dir(base), ".remote") }

func (r Remote) dir(base string) string {
	return filepath.Join(remoteDir(base), strings.TrimSuffix(r.Alias(), ".vmgen"))
}

// SaveRemote records a connected machine and the host key it must have.
func SaveRemote(base string, r Remote, hostKey string) error {
	if err := r.check(); err != nil {
		return err
	}
	hostKey, err := PublicKey(hostKey)
	if err != nil {
		return fmt.Errorf("host key: %w", err)
	}
	d := r.dir(base)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(d, "known_hosts"), []byte(r.Alias()+" "+hostKey+"\n")); err != nil {
		return err
	}
	b, _ := json.Marshal(r)
	return writeAtomic(filepath.Join(d, "remote.json"), b)
}

// ForgetRemote removes the record of a connected machine.
func ForgetRemote(base string, r Remote) error {
	if CheckDest(r.Dest) != nil || !ValidName(r.Name) {
		return fmt.Errorf("not a connected machine")
	}
	return os.RemoveAll(r.dir(base))
}

// Remotes are the connected machines. A record that does not check out is left out.
func Remotes(base string) []Remote {
	files, _ := filepath.Glob(filepath.Join(remoteDir(base), "*", "remote.json"))
	var out []Remote
	for _, f := range files {
		var r Remote
		b, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(b, &r) != nil || r.check() != nil || r.dir(base) != filepath.Dir(f) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func remoteConfig(base, vmgen string) string {
	var b strings.Builder
	for _, r := range Remotes(base) {
		fmt.Fprintf(&b, "\nHost %s\n  User %s\n  IdentityFile %s\n  IdentitiesOnly yes\n  AddKeysToAgent no\n", r.Alias(), r.User, keyPath(base))
		fmt.Fprintf(&b, "  ProxyCommand %s --on %s _proxy %s\n", vmgen, r.Dest, r.Name)
		fmt.Fprintf(&b, "  UserKnownHostsFile %s\n  HostKeyAlias %s\n  StrictHostKeyChecking yes\n",
			filepath.Join(r.dir(base), "known_hosts"), r.Alias())
		agent := "no"
		if r.Agent {
			agent = "yes"
		}
		fmt.Fprintf(&b, "  ForwardAgent %s\n  ForwardX11 no\n", agent)
	}
	return b.String()
}

// RemoteCommand is the command line for the server's shell. ssh joins its arguments into one string there, so
// each is quoted. vmgen is often in ~/.local/bin, which a command over ssh does not always have on PATH.
func RemoteCommand(args []string) string {
	return "sh -c " + sh.Quote(`PATH="$PATH:$HOME/.local/bin" exec vmgen "$@"`) + " vmgen " + sh.QuoteAll(args)
}

// SSHArgs are ssh's arguments to run vmgen on a server.
func SSHArgs(host string, args []string, tty bool) ([]string, error) {
	if err := CheckDest(host); err != nil {
		return nil, err
	}
	var out []string
	switch {
	case len(args) > 0 && args[0] == "_proxy":
		// only the machine's connection: whatever your ssh config forwards to the server is not wanted
		out = []string{"-T", "-o", "ClearAllForwardings=yes", "-o", "ForwardAgent=no", "-o", "ForwardX11=no"}
	case tty:
		out = []string{"-t", "-o", "LogLevel=ERROR"} // without "Connection to HOST closed."
	default:
		out = []string{"-T"}
	}
	return append(out, "--", host, RemoteCommand(args)), nil
}
