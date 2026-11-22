package dotfiles

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"vmgen/internal/sh"
)

// DefaultDir returns the default dotfiles folder shipped with vmgen.
func DefaultDir() string {
	if d := os.Getenv("VMGEN_DOTFILES"); d != "" {
		return d
	}
	if exe, err := os.Executable(); err == nil {
		exe, _ = filepath.EvalSymlinks(exe)
		for _, d := range []string{
			filepath.Join(filepath.Dir(exe), "dotfiles-vmgen"),
			filepath.Join(filepath.Dir(exe), "..", "dotfiles-vmgen"),
		} {
			if st, e := os.Stat(d); e == nil && st.IsDir() {
				return filepath.Clean(d)
			}
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		// the working directory or one of its parents (tests run inside the package folder)
		for dir, n := cwd, 0; n < 5; dir, n = filepath.Dir(dir), n+1 {
			p := filepath.Join(dir, "dotfiles-vmgen")
			if st, e := os.Stat(p); e == nil && st.IsDir() {
				return p
			}
		}
	}
	home, _ := os.UserHomeDir()
	for _, d := range []string{
		filepath.Join(home, ".local", "share", "vmgen", "dotfiles-vmgen"),
		"/usr/share/vmgen/dotfiles-vmgen",
		"/usr/local/share/vmgen/dotfiles-vmgen",
	} {
		if st, e := os.Stat(d); e == nil && st.IsDir() {
			return d
		}
	}
	return ""
}

// Stage creates a temporary staging directory laid out as a home directory.
func Stage(d string) (string, error) {
	if st, err := os.Stat(d); err != nil || !st.IsDir() {
		return "", fmt.Errorf("directory not found: %s", d)
	}
	tmp, err := os.MkdirTemp("", "vmgen-dots-*")
	if err != nil {
		return "", err
	}

	configDir := filepath.Join(tmp, ".config")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}

	// copy nvim -> .config/nvim (excluding .git)
	nvimSrc := filepath.Join(d, "nvim")
	if st, err := os.Stat(nvimSrc); err == nil && st.IsDir() {
		copyTree(nvimSrc, filepath.Join(configDir, "nvim"), true)
	}

	// copy zsh/* -> .
	zshSrc := filepath.Join(d, "zsh")
	if st, err := os.Stat(zshSrc); err == nil && st.IsDir() {
		copyDirContents(zshSrc, tmp)
	}

	// copy git/* -> .
	gitSrc := filepath.Join(d, "git")
	if st, err := os.Stat(gitSrc); err == nil && st.IsDir() {
		copyDirContents(gitSrc, tmp)
	}

	// copy starship.toml -> .config/starship.toml
	starshipToml := filepath.Join(d, "starship.toml")
	if st, err := os.Stat(starshipToml); err == nil && !st.IsDir() {
		copyDotFile(starshipToml, filepath.Join(configDir, "starship.toml"))
	}

	// copy starship/* -> .config/
	starshipDir := filepath.Join(d, "starship")
	if st, err := os.Stat(starshipDir); err == nil && st.IsDir() {
		copyDirContents(starshipDir, configDir)
	}

	return tmp, nil
}

// Payload bundles the dotfiles into a base64-encoded .tar.gz archive.
func Payload(d string) (string, error) {
	stage, err := Stage(d)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	err = filepath.Walk(stage, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(stage, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}

		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(path)
			if err != nil {
				return err
			}
		}

		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		// Same files must give the same bytes: the payload is part of the shared base key.
		hdr.ModTime, hdr.AccessTime, hdr.ChangeTime = time.Unix(0, 0), time.Time{}, time.Time{}
		hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
		hdr.Format = tar.FormatPAX
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}

		if info.Mode().IsRegular() {
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			if _, err := io.Copy(tw, f); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		_ = tw.Close()
		_ = gw.Close()
		return "", err
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gw.Close(); err != nil {
		return "", err
	}

	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// GuestScript generates the bash setup script that installs zsh,
// Starship and the dotfiles-vmgen config in a guest.
// Options says which optional extras the shell setup may install. The zero value installs none of them;
// GuestScript (used by "vmgen dotfiles") installs everything, as it always did.
type Options struct {
	// Extras: ripgrep and fzf, and a recent Neovim when the dotfiles carry a Neovim config.
	Extras bool
}

// GuestScript is the shell setup with every extra.
func GuestScript(user, dir string) (string, error) {
	return GuestScriptOpts(user, dir, Options{Extras: true})
}

// GuestScriptOpts builds the script that sets up zsh, Starship and the dotfiles in a machine.
func GuestScriptOpts(user, dir string, o Options) (string, error) {
	if dir == "" {
		dir = DefaultDir()
	}
	payload := ""
	if dir != "" {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			var err error
			payload, err = Payload(dir)
			if err != nil {
				return "", err
			}
		}
	}

	var sb strings.Builder
	sb.WriteString("#!/bin/bash\n")
	sb.WriteString(fmt.Sprintf("# vmgen shell setup (zsh + Starship + dotfiles-vmgen) for %s\n", user))
	sb.WriteString(fmt.Sprintf("VMGEN_USER=%s\n", sh.Quote(user)))
	sb.WriteString(fmt.Sprintf("VMGEN_PAYLOAD=%s\n", sh.Quote(payload)))
	extras := "0"
	if o.Extras {
		extras = "1"
	}
	sb.WriteString("VMGEN_EXTRAS=" + extras + "\n")
	sb.WriteString(`set -u
U=$VMGEN_USER
H=$(getent passwd "$U" 2>/dev/null | cut -d: -f6)
[ -n "$H" ] || H=/home/$U
export DEBIAN_FRONTEND=noninteractive

PM=
for c in apt-get dnf pacman zypper apk; do
  command -v "$c" >/dev/null 2>&1 && { PM=$c; break; }
done
pkg() {
  [ -n "$PM" ] || return 1
  case $PM in
    apt-get) apt-get install -y -qq "$@" ;;
    dnf) dnf install -y -q "$@" ;;
    pacman) pacman -S --noconfirm --needed "$@" ;;
    zypper) zypper --non-interactive install "$@" ;;
    apk) apk add --no-cache "$@" ;;
    *) return 1 ;;
  esac
}

case $PM in
  apt-get) apt-get update -qq >/dev/null 2>&1 || true ;;
  pacman) pacman -Sy --noconfirm >/dev/null 2>&1 || true ;;
esac

command -v zsh >/dev/null 2>&1 || pkg zsh || echo "vmgen: warning: zsh could not be installed"

if [ "$VMGEN_EXTRAS" = 1 ]; then
  command -v rg  >/dev/null 2>&1 || pkg ripgrep >/dev/null 2>&1 || true
  command -v fzf >/dev/null 2>&1 || pkg fzf >/dev/null 2>&1 || true
fi
pkg zsh-autosuggestions >/dev/null 2>&1 || true
pkg zsh-syntax-highlighting >/dev/null 2>&1 || true
for p in zoxide eza; do
  command -v "$p" >/dev/null 2>&1 || pkg "$p" >/dev/null 2>&1 || true
done

# Starship: official installer via curl -sS https://starship.rs/install.sh | sh (with fallback to wget and distro pkg)
if ! command -v starship >/dev/null 2>&1; then
  command -v curl >/dev/null 2>&1 || pkg curl >/dev/null 2>&1 || true
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL https://starship.rs/install.sh | sh -s -- -y >/dev/null 2>&1 || true
  elif command -v wget >/dev/null 2>&1; then
    wget -qO- https://starship.rs/install.sh | sh -s -- -y >/dev/null 2>&1 || true
  else
    pkg starship >/dev/null 2>&1 || true
  fi
  command -v starship >/dev/null 2>&1 || echo "vmgen: warning: starship could not be installed (the zsh prompt falls back to its built-in one)"
fi

# zsh/. and git/. over ~, nvim/ over ~/.config/nvim, starship.toml over ~/.config/starship.toml
if [ -n "$VMGEN_PAYLOAD" ]; then
  mkdir -p "$H"
  printf '%s' "$VMGEN_PAYLOAD" | base64 -d | tar xz -C "$H" || echo "vmgen: warning: the dotfiles could not be unpacked"
  chown -R "$U": "$H" 2>/dev/null || true
fi

# Login shell (also fixes users created before zsh was installed; the sed is
# the last resort for images without chsh/usermod).
Z=$(command -v zsh 2>/dev/null || true)
if [ -n "$Z" ]; then
  grep -qx "$Z" /etc/shells 2>/dev/null || printf '%s\n' "$Z" >> /etc/shells
  chsh -s "$Z" "$U" 2>/dev/null || usermod -s "$Z" "$U" 2>/dev/null || \
    sed -i "s|^$U:\([^:]*:[^:]*:[^:]*:[^:]*:[^:]*:\).*|\1$Z|" /etc/passwd 2>/dev/null || true
fi

# The Neovim config needs >= 0.10; install a recent release when the distro is older
if [ "$VMGEN_EXTRAS" = 1 ] && [ -d "$H/.config/nvim" ]; then
  v=$(nvim --version 2>/dev/null | sed -n '1s/.*v0\.\([0-9]*\).*/\1/p')
  if [ "${v:-0}" -lt 10 ]; then
    a=$(uname -m); case $a in x86_64) a=x86_64 ;; aarch64) a=arm64 ;; esac
    if command -v curl >/dev/null 2>&1; then
      curl -fsSL "https://github.com/neovim/neovim/releases/latest/download/nvim-linux-$a.tar.gz" | tar xz -C /opt >/dev/null 2>&1 && \
        ln -sf "/opt/nvim-linux-$a/bin/nvim" /usr/local/bin/nvim || \
        echo "vmgen: warning: a recent Neovim could not be installed"
    fi
  fi
fi

echo "vmgen: zsh, Starship and dotfiles-vmgen are ready for $U"
`)
	return sb.String(), nil
}

func copyTree(src, dst string, excludeGit bool) {
	_ = filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return nil
		}
		if excludeGit && (rel == ".git" || strings.HasPrefix(rel, ".git/")) {
			if fi.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		t := filepath.Join(dst, rel)
		if fi.IsDir() {
			_ = os.MkdirAll(t, fi.Mode()&os.ModePerm)
			return nil
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err == nil {
				_ = os.Symlink(target, t)
			}
			return nil
		}
		copyDotFile(p, t)
		return nil
	})
}

func copyDirContents(src, dst string) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return
	}
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if fi.IsDir() {
			copyTree(s, d, false)
		} else if fi.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(s)
			if err == nil {
				_ = os.Symlink(target, d)
			}
		} else {
			copyDotFile(s, d)
		}
	}
}

func copyDotFile(src, dst string) {
	_ = os.MkdirAll(filepath.Dir(dst), 0755)
	sf, err := os.Open(src)
	if err != nil {
		return
	}
	defer sf.Close()
	st, err := sf.Stat()
	if err != nil {
		return
	}
	df, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, st.Mode()&os.ModePerm)
	if err != nil {
		return
	}
	defer df.Close()
	_, _ = io.Copy(df, sf)
}
