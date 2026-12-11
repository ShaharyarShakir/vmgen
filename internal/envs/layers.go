// Package envs makes environments out of layers and runs each one in its own QEMU microVM. A container
// build (podman) is only the way an environment is put together: the result is exported to a disk image
// and booted with its own kernel, so no container runs while you work.
package envs

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// baseImage is what every environment is built on. mise is installed in it, so any tool mise knows is a layer.
const baseImage = `FROM docker.io/library/ubuntu:24.04
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends ca-certificates curl git sudo xz-utils unzip bzip2 iproute2
ENV MISE_DATA_DIR=/opt/mise MISE_CONFIG_DIR=/etc/mise MISE_CACHE_DIR=/var/cache/mise MISE_YES=1 RUSTUP_DIST_SERVER=https://mirrors.ustc.edu.cn/rust-static RUSTUP_UPDATE_ROOT=https://mirrors.ustc.edu.cn/rust-static/rustup PATH=/opt/mise/shims:/root/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
RUN curl -fsSL https://mise.run | MISE_INSTALL_PATH=/usr/local/bin/mise sh
RUN printf '%s\n' 'export MISE_DATA_DIR=/opt/mise MISE_CONFIG_DIR=/etc/mise MISE_CACHE_DIR=/var/cache/mise MISE_YES=1 RUSTUP_DIST_SERVER=https://mirrors.ustc.edu.cn/rust-static RUSTUP_UPDATE_ROOT=https://mirrors.ustc.edu.cn/rust-static/rustup' 'export PATH=/opt/mise/shims:/root/.local/bin:/root/.cargo/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin' > /etc/profile.d/vmgen.sh
`

// builtin names ready-made layers as lists of specs.
var builtin = map[string]struct {
	desc  string
	specs []string
}{
	"build":    {"C/C++ compiler, make, pkg-config, OpenSSL headers", []string{"apt:build-essential", "apt:pkg-config", "apt:libssl-dev", "apt:libudev-dev"}},
	"node":     {"Node.js 22 and pnpm", []string{"mise:node@22", "mise:pnpm"}},
	"ethereum": {"Foundry (forge, cast, anvil) with Node for Hardhat", []string{"node", "mise:foundry"}},
	"solana":   {"Rust, Solana CLI, Anchor, Node", []string{"build", "node", "mise:rust", "mise:github:anza-xyz/agave", "mise:github:solana-foundation/anchor"}},
}

var (
	aptRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]*(=[A-Za-z0-9.+:~-]+)?$`)
	miseRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*(:[A-Za-z0-9@][A-Za-z0-9._/@-]*)?(@[A-Za-z0-9._-]+)?$`)
	imageRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:-]*$`)
	pathRE  = regexp.MustCompile(`^/[A-Za-z0-9._+/-]*$`)
	nameRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)
)

// LayersDir holds the user's own layers: NAME.layer files with Containerfile lines.
func LayersDir(base string) string { return filepath.Join(base, "layers") }

// Known lists built-in and user layers as name and description.
func Known(base string) [][2]string {
	var out [][2]string
	for n, l := range builtin {
		out = append(out, [2]string{n, l.desc})
	}
	files, _ := filepath.Glob(filepath.Join(LayersDir(base), "*.layer"))
	for _, f := range files {
		out = append(out, [2]string{strings.TrimSuffix(filepath.Base(f), ".layer"), "your layer: " + f})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

// Containerfile turns layer specs into the build file. A spec is one of:
//
//	NAME                  a built-in layer, or your NAME.layer file
//	apt:PACKAGE           an Ubuntu package
//	mise:TOOL[@VERSION]   anything mise can install (see "vmgen env tools")
//	image:REF=/PATH       a folder or file copied from any container image to the same path
func Containerfile(base string, specs []string) (string, error) {
	var out strings.Builder
	out.WriteString(baseImage)
	seen := map[string]bool{}
	var add func(spec string) error
	add = func(spec string) error {
		if seen[spec] {
			return nil
		}
		seen[spec] = true
		kind, rest, found := strings.Cut(spec, ":")
		switch {
		case found && kind == "apt":
			if !aptRE.MatchString(rest) {
				return fmt.Errorf("not a package name: %q", rest)
			}
			fmt.Fprintf(&out, "RUN DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends %s\n", rest)
		case found && kind == "mise":
			if !miseRE.MatchString(rest) {
				return fmt.Errorf("not a tool name: %q", rest)
			}
			fmt.Fprintf(&out, "RUN mise use -g %s\n", rest)
		case found && kind == "image":
			ref, path, ok := strings.Cut(rest, "=")
			if !ok || !imageRE.MatchString(ref) || !pathRE.MatchString(path) {
				return fmt.Errorf("want image:REF=/PATH, got %q", spec)
			}
			fmt.Fprintf(&out, "COPY --from=%s %s %s\n", ref, path, path)
		case !found && nameRE.MatchString(spec):
			if l, ok := builtin[spec]; ok {
				for _, s := range l.specs {
					if err := add(s); err != nil {
						return err
					}
				}
				return nil
			}
			b, err := os.ReadFile(filepath.Join(LayersDir(base), spec+".layer"))
			if err != nil {
				return fmt.Errorf("no layer %q (see: vmgen env layers)", spec)
			}
			fmt.Fprintf(&out, "# layer %s\n%s\n", spec, strings.TrimSpace(string(b)))
		default:
			return fmt.Errorf("unknown layer spec %q", spec)
		}
		return nil
	}
	for _, s := range specs {
		if err := add(strings.TrimSpace(s)); err != nil {
			return "", err
		}
	}
	return out.String(), nil
}

// key names a built disk: the same layers (and guest init) share one.
func key(containerfile string) string {
	sum := sha256.Sum256([]byte(containerfile + guestInit))
	return hex.EncodeToString(sum[:6])
}
