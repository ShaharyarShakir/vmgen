package envs

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// Change is what `vmgen set` changes. Nil fields stay as they are.
type Change struct {
	With    []string // sets or mise specs to add
	Without []string // sets or tool names to take out
	Apt     []string // Debian packages to add
	Service []string // services to add
	Ports   *[]int   // the new list of forwarded ports
	Git     *bool    // your git settings and ssh agent
	Repo    bool     // share the repository its folder is a worktree of
	Memory  *int
	CPUs    *int
	Idle    *int
}

func toolName(spec string) string { n, _ := splitSpec(spec); return n }

// apply changes e in memory and checks the result.
func (c Change) apply(e *Env) error {
	for _, w := range c.Without {
		if w == "git" && e.Git {
			e.Git = false
			continue
		}
		if w == "repo" && e.Repo != "" {
			e.Repo, e.Worktree = "", ""
			continue
		}
		if slices.Contains(e.Services, w) {
			e.Services = slices.DeleteFunc(e.Services, func(x string) bool { return x == w })
			continue
		}
		if s, ok := Sets[w]; ok && slices.Contains(e.Sets, w) {
			e.Sets = slices.DeleteFunc(e.Sets, func(x string) bool { return x == w })
			e.Tools = slices.DeleteFunc(e.Tools, func(t string) bool { return slices.Contains(s.Tools, t) })
			continue
		}
		before := len(e.Tools)
		e.Tools = slices.DeleteFunc(e.Tools, func(t string) bool { return t == w || toolName(t) == w })
		e.Sets = slices.DeleteFunc(e.Sets, func(x string) bool { return x == w || toolName(x) == w })
		if len(e.Tools) == before {
			return fmt.Errorf("%s has no %q (it has: %s)", e.Name, w, strings.Join(e.Tools, " "))
		}
	}
	if len(c.With) > 0 {
		with, err := expand(c.With)
		if err != nil {
			return err
		}
		e.Services = union(e.Services, with.Services)
		for _, t := range with.Tools {
			// a new version of a tool replaces the old one
			e.Tools = slices.DeleteFunc(e.Tools, func(x string) bool { return toolName(x) == toolName(t) })
			e.Tools = append(e.Tools, t)
		}
		e.Packages = union(e.Packages, with.Packages)
		for _, w := range c.With {
			for _, x := range strings.FieldsFunc(w, func(r rune) bool { return r == ',' || r == ' ' }) {
				if !slices.Contains(e.Sets, x) {
					e.Sets = append(e.Sets, x)
				}
			}
		}
	}
	for _, p := range c.Apt {
		if !slices.Contains(e.Packages, p) {
			e.Packages = append(e.Packages, p)
		}
	}
	e.Services = union(e.Services, c.Service)
	e.needs()
	if c.Git != nil {
		e.Git = *c.Git
	}
	if c.Repo {
		if e.Try {
			return fmt.Errorf("a try machine does not get a repository of yours")
		}
		var err error
		if e.Repo, e.Worktree, err = FindRepo(e.Folder); err != nil {
			return err
		}
	}
	if c.Ports != nil {
		e.Ports = union(nil, *c.Ports)
	}
	if c.Memory != nil {
		e.Memory = *c.Memory
	}
	if c.CPUs != nil {
		e.CPUs = *c.CPUs
	}
	if c.Idle != nil {
		e.Idle = *c.Idle
	}
	if err := e.checkTry(); err != nil {
		return err
	}
	return e.check()
}

// Update applies a change. Tools, packages and the idle time take effect at once in a running machine;
// ports, memory and CPUs at its next start, which the caller is told by restart.
func Update(base string, e *Env, c Change, out io.Writer) (restart bool, err error) {
	unlock, err := e.lockEnv(base, out)
	if err != nil {
		return false, err
	}
	defer unlock()
	return change(base, e, out, c.apply)
}

// change makes a change to an environment the caller has locked, installs what it needs and applies it inside.
func change(base string, e *Env, out io.Writer, edit func(*Env) error) (restart bool, err error) {
	old := *e
	old.Pins, old.Images = maps.Clone(e.Pins), maps.Clone(e.Images)
	old.Tools, old.Packages, old.Ports = slices.Clone(e.Tools), slices.Clone(e.Packages), slices.Clone(e.Ports)
	old.Services = slices.Clone(e.Services)
	old.Sets = slices.Clone(e.Sets)
	hadGPU := old.GPU()
	if err := edit(e); err != nil {
		return false, err
	}
	e.dropPins()
	if e.Pins == nil {
		e.Pins = map[string]string{}
	}
	vars, err := installTools(base, e.Name, e.Tools, e.Pins, out)
	if err != nil {
		// put the old tool list back so the store keeps what the machine uses
		_, _ = installTools(base, old.Name, old.Tools, old.Pins, io.Discard)
		return false, err
	}
	if err := e.writeGuest(base, vars); err != nil {
		return false, err
	}
	if err := e.save(base); err != nil {
		return false, err
	}
	running := e.PID(base) != 0
	pkgs := !slices.Equal(old.Packages, e.Packages)
	services := servicesScript(old.Services, old.Images) != servicesScript(e.Services, e.Images)
	if !running && (pkgs || services) {
		// packages are installed inside, so the machine has to run for that
		if err := start(base, e, out); err != nil {
			return false, err
		}
	}
	if e.PID(base) != 0 {
		cmd := "sudo /usr/local/sbin/vmgen-boot"
		if e.Try {
			// vmgen-boot also tries to mount the project folder, which a try machine does not have
			cmd = `{ o=$(` + cmd + ` 2>&1) || { echo "$o"; false; }; }`
		}
		if pkgs && len(e.Packages) > 0 {
			fmt.Fprintf(out, "installing %s\n", strings.Join(e.Packages, " "))
			cmd += " && sudo /usr/local/sbin/vmgen-packages"
		}
		s := e.SSH(base, false, cmd)
		s.Stdin, s.Stdout, s.Stderr = nil, out, out
		if err := s.Run(); err != nil {
			return false, fmt.Errorf("applying it inside failed: %w", err)
		}
		if services {
			if err := e.startServices(base, out); err != nil {
				return false, err
			}
		}
		if pkgs || !slices.Equal(old.Ports, e.Ports) {
			e.stopHelper()
			e.ensureHelper(base, out)
		}
		if e.GPU() {
			if err := e.copyKernel(base); err != nil {
				return false, err
			}
		}
		if !running && e.GPU() != hadGPU {
			// it was started only for the install, without the change
			if err := stop(base, e); err != nil {
				return false, err
			}
		}
		restart = running && (hadGPU != e.GPU() || old.Repo != e.Repo || old.Worktree != e.Worktree || !slices.Equal(old.Ports, e.Ports) || old.Memory != e.Memory || old.CPUs != e.CPUs)
	}
	return restart, nil
}
