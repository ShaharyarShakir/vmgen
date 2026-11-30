package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/agent"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() { register(cmdAgent, "agent") }

const agentUsage = `usage: vmgen agent new "TASK" [FOLDER] [--agent claude|shell] [--model M] [--budget 30m] [--sandbox] [--no-git]
       vmgen agent ls | logs ID | attach ID | stop ID | rm ID
       vmgen agent diff ID | approve ID [--all | PATH...] | discard ID        (sandbox runs)

--sandbox: the agent works on a copy-on-write view of FOLDER; your files change only when you approve.

An agent run is a space of its own: it sees FOLDER (default: the current one) at /workspace and works on your
real files. No ssh agent, no keys of yours, a temporary AI gateway key, 2 GB of memory. Its internet access is
not limited yet. The agent "shell" runs TASK as a command, to check the sandbox.`

func agentManager() (*agent.Manager, localTarget) {
	base := registry.Base()
	t := localTarget{base}
	return &agent.Manager{Base: base, Target: t, Keys: localKeys{base}}, t
}

func cmdAgent(args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	m, target := agentManager()
	one := func() (string, error) {
		if len(args) != 1 {
			return "", ui.Die("usage: vmgen agent %s ID", sub)
		}
		return args[0], nil
	}
	switch sub {
	case "-h", "--help":
		fmt.Println(agentUsage)
		return nil
	case "new":
		return agentNew(m, args)
	case "ls", "list":
		return agentLs(m)
	case "logs":
		id, err := one()
		if err != nil {
			return err
		}
		_, _ = m.Refresh(id)
		log, err := m.Logs(id)
		if err != nil {
			return ui.Die("%v", err)
		}
		fmt.Print(log)
		return nil
	case "attach":
		id, err := one()
		if err != nil {
			return err
		}
		r, err := m.Refresh(id)
		if err != nil {
			return ui.Die("%v", err)
		}
		if r.State != agent.Running {
			return ui.Die("run %s is %s: its machine is off (see: vmgen agent logs %s)", id, r.State, id)
		}
		return target.attach(r, os.Stdin, os.Stdout, os.Stderr)
	case "stop":
		id, err := one()
		if err != nil {
			return err
		}
		r, err := m.Stop(id)
		if err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("run %s is %s", r.ID, r.State)
		return nil
	case "rm":
		id, err := one()
		if err != nil {
			return err
		}
		if err := m.Remove(id); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("run %s removed (your folder is untouched)", id)
		return nil
	case "diff":
		id, err := one()
		if err != nil {
			return err
		}
		_, _ = m.Refresh(id)
		p, err := m.Diff(id)
		if err != nil {
			return ui.Die("%v", err)
		}
		agentDiff(os.Stdout, p)
		return nil
	case "approve":
		return agentApprove(m, args)
	case "discard":
		id, err := one()
		if err != nil {
			return err
		}
		r, err := m.Load(id)
		if err != nil {
			return ui.Die("%v", err)
		}
		if !r.Sandbox {
			return ui.Die("run %s was not sandboxed: there is nothing to discard (it changed your files directly)", id)
		}
		if err := m.Remove(id); err != nil {
			return ui.Die("%v", err)
		}
		ui.OK("run %s and its changes are gone (your folder is untouched)", id)
		return nil
	case "supervise": // started by "agent new": ends the run when the agent exits or its time is up
		id, err := one()
		if err != nil {
			return err
		}
		for {
			r, err := m.Refresh(id)
			if r == nil || r.State != agent.Running {
				return err
			}
			time.Sleep(10 * time.Second)
		}
	}
	return ui.Die("%s", agentUsage)
}

// parseAgentNew reads the arguments of "agent new". "--" ends the options, for a task that starts with "-".
func parseAgentNew(args []string) (agent.Spec, error) {
	s := agent.Spec{Agent: "claude", Budget: 30 * time.Minute}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		if a == "--sandbox" {
			s.Sandbox = true
			continue
		}
		if a == "--no-git" {
			s.NoGit = true
			continue
		}
		if a != "--agent" && a != "--model" && a != "--budget" {
			return s, ui.Die("unknown option: %s", a)
		}
		if i+1 >= len(args) {
			return s, ui.Die("%s requires a value", a)
		}
		i++
		switch a {
		case "--agent":
			s.Agent = args[i]
		case "--model":
			s.Model = args[i]
		case "--budget":
			d, err := time.ParseDuration(args[i])
			if err != nil {
				return s, ui.Die("--budget: a time such as 30m or 2h")
			}
			s.Budget = d
		}
	}
	if len(pos) < 1 || len(pos) > 2 {
		return s, ui.Die("%s", agentUsage)
	}
	s.Task = pos[0]
	folder := "."
	if len(pos) == 2 {
		folder = pos[1]
	}
	abs, err := filepath.Abs(folder)
	if err != nil {
		return s, err
	}
	s.Folder = abs
	return s, nil
}

func agentNew(m *agent.Manager, args []string) error {
	spec, err := parseAgentNew(args)
	if err != nil {
		return err
	}
	// Ctrl-C while the run is being made: take it all away again
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	go func() {
		if _, ok := <-sig; !ok {
			return
		}
		for _, r := range m.List() {
			if r.Folder == spec.Folder && r.State == agent.Preparing {
				ui.Warn("interrupted: removing run %s", r.ID)
				if err := m.Remove(r.ID); err != nil {
					ui.Warn("%v (retry: vmgen agent rm %s)", err, r.ID)
				}
			}
		}
		os.Exit(130)
	}()
	r, err := m.New(spec)
	if err != nil {
		return ui.Die("%v", err)
	}
	self, err := os.Executable()
	if err == nil {
		c := exec.Command(self, "agent", "supervise", r.ID)
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err = c.Start(); err == nil {
			err = c.Process.Release()
		}
	}
	if err != nil {
		ui.Warn("no supervisor (%v): the run is tidied up the next time you run vmgen agent ls", err)
	}
	ui.OK("run %s started:  vmgen agent logs %s | attach %s | stop %s", r.ID, r.ID, r.ID, r.ID)
	return nil
}

// listChanges prints one line per change.
func listChanges(w io.Writer, changes []agent.Change) {
	for _, c := range changes {
		note := ""
		if c.Protected != "" {
			note += "  [protected: " + c.Protected + "]"
		}
		if c.Conflict {
			note += "  [CONFLICT: your file changed since the run started]"
		}
		if c.Link != "" {
			note += "  -> " + string(agent.Printable([]byte(c.Link)))
		}
		fmt.Fprintf(w, "  %-6s %s%s\n", c.Kind, agent.Printable([]byte(c.Path)), note)
	}
}

func agentDiff(w io.Writer, p *agent.Pending) {
	if len(p.Changes) == 0 {
		fmt.Fprintln(w, "no changes")
	}
	listChanges(w, p.Changes)
	for kind, n := range p.Layer.Skipped {
		fmt.Fprintf(w, "  left out: %d entries under %s\n", n, agent.Printable([]byte(kind)))
	}
	for _, c := range p.Changes {
		if c.Link != "" {
			continue
		}
		old, new := filepath.Join(p.Run.Folder, c.Path), filepath.Join(p.Layer.Dir, c.Path)
		if st, err := os.Lstat(old); err != nil || !st.Mode().IsRegular() || c.Conflict && c.Kind == "add" {
			old = os.DevNull
		}
		if c.Kind == "delete" {
			new = os.DevNull
		}
		out, err := exec.Command("diff", "-u", "--label", "a/"+c.Path, "--label", "b/"+c.Path, "--", old, new).Output() // exit 1 means "differs"
		if err != nil && len(out) == 0 {
			fmt.Fprintf(w, "  (no diff for %s: %v)\n", agent.Printable([]byte(c.Path)), err)
		}
		_, _ = w.Write(agent.Printable(out))
	}
}

func agentApprove(m *agent.Manager, args []string) error {
	var id string
	var paths []string
	all := false
	for _, a := range args {
		switch {
		case a == "--all":
			all = true
		case strings.HasPrefix(a, "-"):
			return ui.Die("unknown option: %s", a)
		case id == "":
			id = a
		default:
			paths = append(paths, a)
		}
	}
	if id == "" {
		return ui.Die("usage: vmgen agent approve ID [--all | PATH...]")
	}
	_, _ = m.Refresh(id)
	applied, left, err := m.Approve(id, all, paths)
	if err != nil {
		return ui.Die("%v", err)
	}
	ui.OK("applied %d change(s) to %s", len(applied), left.Run.Folder)
	listChanges(os.Stdout, applied)
	if len(left.Changes) > 0 {
		ui.Info("not applied (name a protected file to approve it):")
		listChanges(os.Stdout, left.Changes)
	} else {
		ui.Info("nothing left; remove the run with: vmgen agent rm %s", id)
	}
	return nil
}

func agentLs(m *agent.Manager) error {
	runs := m.List()
	if len(runs) == 0 {
		ui.Info(`no agent runs (start one: vmgen agent new "TASK" FOLDER)`)
		return nil
	}
	rows := [][]string{{"ID", "STATE", "AGENT", "MODE", "FOLDER", "TASK"}}
	for _, r := range runs {
		if r.State == agent.Running {
			if fresh, err := m.Refresh(r.ID); err == nil {
				r = fresh
			}
		}
		task := []rune(strings.Join(strings.Fields(r.Task), " "))
		if len(task) > 40 {
			task = append(task[:39], '…')
		}
		mode := "direct"
		if r.Sandbox {
			mode = "sandbox"
		}
		rows = append(rows, []string{r.ID, r.State, r.Agent, mode, r.Folder, string(task)})
	}
	ui.Table(rows)
	return nil
}
