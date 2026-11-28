package cli

import (
	"fmt"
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

const agentUsage = `usage: vmgen agent new "TASK" [FOLDER] [--agent claude|shell] [--model M] [--budget 30m]
       vmgen agent ls | logs ID | attach ID | stop ID | rm ID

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

func agentLs(m *agent.Manager) error {
	runs := m.List()
	if len(runs) == 0 {
		ui.Info(`no agent runs (start one: vmgen agent new "TASK" FOLDER)`)
		return nil
	}
	rows := [][]string{{"ID", "STATE", "AGENT", "FOLDER", "TASK"}}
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
		rows = append(rows, []string{r.ID, r.State, r.Agent, r.Folder, string(task)})
	}
	ui.Table(rows)
	return nil
}
