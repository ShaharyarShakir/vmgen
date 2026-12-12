package envs

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"vmgen/internal/sh"
	"vmgen/internal/toolchain"
)

// Zed connects over ssh and then needs its remote server inside the machine, with the same version.
// It asks zed.dev for that server, which does not know some versions (the nixpkgs Zed 1.3.6 gets
// "not found"), so vmgen fetches it from Zed's GitHub release, checks it, keeps one copy in the shared
// cache and links it where Zed looks: ~/.zed_server/zed-remote-server-CHANNEL-VERSION.

var zedVersionRE = regexp.MustCompile(`^Zed(?: (Preview))? ([0-9]+\.[0-9]+\.[0-9]+)\b`)

// ZedVersion reads "Zed 1.3.6 – /path" or "Zed Preview 1.4.0 – /path" from `zed --version`.
func ZedVersion(versionOutput string) (channel, version string, ok bool) {
	m := zedVersionRE.FindStringSubmatch(strings.TrimSpace(versionOutput))
	if m == nil {
		return "", "", false
	}
	if m[1] == "Preview" {
		return "preview", m[2], true
	}
	return "stable", m[2], true
}

func zedArch() string {
	if runtime.GOARCH == "arm64" {
		return "aarch64"
	}
	return "x86_64"
}

// zedServerNames are the file names Zed tries: its version prints as "1.3.6+stable" in some builds.
func zedServerNames(channel, version string) []string {
	p := "zed-remote-server-" + channel + "-" + version
	return []string{p, p + "+" + channel}
}

// ZedServer returns the checked remote server for this Zed version, downloading it the first time.
func ZedServer(base, channel, version string, out io.Writer) (string, error) {
	dir := filepath.Join(toolchain.CacheDir(base), "zed", channel+"-"+version)
	path := filepath.Join(dir, "zed-remote-server")
	if isFile(path) {
		return path, nil
	}
	tag := "v" + version
	if channel == "preview" {
		tag += "-pre"
	}
	asset := "zed-remote-server-linux-" + zedArch() + ".gz"
	want, err := zedDigest(tag, asset)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(out, "downloading Zed's remote server %s (about 40 MB)\n", version)
	resp, err := httpClient.Get("https://github.com/zed-industries/zed/releases/download/" + tag + "/" + asset)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("Zed remote server %s: %s", tag, resp.Status)
	}
	gz, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return "", err
	}
	if sum := sha256.Sum256(gz); hex.EncodeToString(sum[:]) != want {
		return "", fmt.Errorf("Zed remote server %s: checksum mismatch, not using it", tag)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	zr, err := gzip.NewReader(strings.NewReader(string(gz)))
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path+".part", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, io.LimitReader(zr, 1<<30))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path + ".part")
		return "", err
	}
	return path, os.Rename(path+".part", path)
}

// zedDigest asks GitHub for the asset's sha256, so the download can be checked.
func zedDigest(tag, asset string) (string, error) {
	b, err := download("https://api.github.com/repos/zed-industries/zed/releases/tags/"+tag, 8<<20)
	if err != nil {
		return "", fmt.Errorf("Zed release %s: %w", tag, err)
	}
	var rel struct {
		Assets []struct{ Name, Digest string } `json:"assets"`
	}
	if err := json.Unmarshal(b, &rel); err != nil {
		return "", fmt.Errorf("Zed release %s: %w", tag, err)
	}
	for _, a := range rel.Assets {
		if a.Name == asset {
			if d, ok := strings.CutPrefix(a.Digest, "sha256:"); ok && len(d) == 64 {
				return d, nil
			}
			return "", fmt.Errorf("Zed release %s has no checksum for %s; not downloading it", tag, asset)
		}
	}
	return "", fmt.Errorf("Zed release %s has no %s", tag, asset)
}

// zedLinkScript links the cached server into ~/.zed_server under the names Zed tries.
func zedLinkScript(channel, version string) string {
	target := "/var/cache/vmgen/zed/" + channel + "-" + version + "/zed-remote-server"
	s := "mkdir -p ~/.zed_server"
	for _, n := range zedServerNames(channel, version) {
		s += " && ln -sfn " + sh.Quote(target) + " ~/.zed_server/" + sh.Quote(n)
	}
	return s
}

// PrepareZed makes sure the running machine has the remote server for the Zed at bin.
func (e *Env) PrepareZed(base, bin string, out io.Writer) error {
	v, err := exec.Command(bin, "--version").Output()
	if err != nil {
		return fmt.Errorf("%s --version: %w", bin, err)
	}
	channel, version, ok := ZedVersion(string(v))
	if !ok {
		return fmt.Errorf("cannot read Zed's version from %q", strings.TrimSpace(string(v)))
	}
	if _, err := ZedServer(base, channel, version, out); err != nil {
		return err
	}
	c := e.SSH(base, false, zedLinkScript(channel, version))
	c.Stdin = nil
	if b, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("linking Zed's server: %v: %s", err, b)
	}
	return nil
}
