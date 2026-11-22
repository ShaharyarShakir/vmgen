package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"vmgen/internal/autofwd"
	"vmgen/internal/idle"
	"vmgen/internal/registry"
	"vmgen/internal/space"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

func init() {
	register(cmdIdle, "idle")
	register(cmdWake, "_wake")
}

// tsvOut prints tab-separated text through `column -t` when the host has it, else with '|' (as bash did).
func tsvOut(tsv string) {
	if _, err := exec.LookPath("column"); err == nil {
		c := exec.Command("column", "-t", "-s", "\t")
		c.Stdin, c.Stdout, c.Stderr = strings.NewReader(tsv), os.Stdout, os.Stderr
		_ = c.Run()
		return
	}
	fmt.Print(strings.ReplaceAll(tsv, "\t", "|"))
}

// needVM is need_vm: the VM must be registered.
func needVM(base, name string) error {
	if name == "" || !registry.Exists(base, name) {
		return ui.Die("no such VM: %s (see: vmgen ls)", name)
	}
	return nil
}

// wakeVM starts a stopped VM that has an idle timeout and returns its refreshed record (wake_vm).
func wakeVM(base string, m *registry.Meta) (*registry.Meta, error) {
	if vmrun.Listening(m) || !m.IdleOn() {
		return m, nil
	}
	ui.Info("starting %s (it was stopped while idle)", m.Name)
	if err := cmdStart([]string{m.Name}); err != nil {
		return m, err
	}
	return registry.Load(base, m.Name)
}

// vmgen idle [NAME MINUTES|off | check | watch]
func cmdIdle(args []string) error {
	base := registry.Base()
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "check":
		idle.CheckAll(base)
		return nil
	case "watch":
		ui.Info("checking for idle VMs every 30 s (Ctrl-C to stop)")
		for {
			idle.CheckAll(base)
			time.Sleep(30 * time.Second)
		}
	case "ls":
		var b strings.Builder
		b.WriteString("NAME\tSTATE\tIDLE STOP\n")
		for _, n := range registry.Names(base) {
			m, err := registry.Load(base, n)
			if err != nil {
				continue
			}
			st := "stopped"
			if vmrun.Listening(m) {
				st = "running"
			}
			when := "never"
			if m.IdleOn() {
				when = "after " + m.Idle + " min"
			}
			b.WriteString(n + "\t" + st + "\t" + when + "\n")
		}
		tsvOut(b.String())
		return nil
	}
	vm, mins := args[0], ""
	if len(args) > 1 {
		mins = args[1]
	}
	if err := needVM(base, vm); err != nil {
		return err
	}
	if !(mins == "off" || regexp.MustCompile(`^[0-9]+$`).MatchString(mins)) {
		return ui.Die("usage: vmgen idle NAME MINUTES|off   (vmgen idle shows the current settings)")
	}
	m, err := registry.Load(base, vm)
	if err != nil {
		return err
	}
	if mins == "off" || mins == "0" {
		m.Idle = ""
	} else {
		m.Idle = mins
	}
	if err := m.Write(base); err != nil {
		return err
	}
	if m.Idle == "" {
		ui.OK("%s will not be stopped automatically", vm)
	} else {
		ui.OK("%s stops after %s idle minutes (checked by 'vmgen serve' or 'vmgen idle watch'; wakes on ssh / push / the web UI)", vm, m.Idle)
	}
	return nil
}

// vmgen _wake NAME: the ssh-config ProxyCommand. Wakes the VM if needed, then relays stdin/stdout to its ssh port.
func cmdWake(args []string) error {
	base := registry.Base()
	n := ""
	if len(args) > 0 {
		n = args[0]
	}
	if err := needVM(base, n); err != nil {
		return err
	}
	m, err := registry.Load(base, n)
	if err != nil {
		return err
	}
	stdout := os.Stdout
	os.Stdout = os.Stderr // the wake messages must not reach the ssh stream
	m, err = wakeVM(base, m)
	os.Stdout = stdout
	if err != nil {
		return err
	}
	conn, err := net.Dial("tcp", "127.0.0.1:"+m.Port)
	if err != nil {
		return ui.Die("cannot reach %s on port %s", n, m.Port)
	}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(os.Stdout, conn); close(done) }()
	go func() { _, _ = io.Copy(conn, os.Stdin); _ = conn.(*net.TCPConn).CloseWrite() }()
	<-done
	return nil
}

// envCheck validates a --env KEY=VALUE argument (create).
func envCheck(s string) error {
	if !envVarRegex.MatchString(s) {
		k, _, _ := strings.Cut(s, "=")
		return ui.Die("bad --env '%s' (use KEY=VALUE, KEY letters/digits/_, one line)", k)
	}
	return nil
}

// usage prints the main help.
func usage() { _ = cmdHelp(nil) }

// serveLoops are the background jobs the web server keeps going: idle stop once a minute (VMGEN_IDLE_EVERY seconds)
// and auto port forwarding for running VMs that have it on.
func serveLoops(ctx context.Context, base string) {
	every := time.Minute
	if v := os.Getenv("VMGEN_IDLE_EVERY"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			every = time.Duration(n) * time.Second
		}
	}
	go func() { // workspaces marked with 'space autostart NAME on' come up when the web UI starts
		for _, n := range space.Names(base) {
			if sp, err := space.Load(base, n); err == nil && sp.Autostart == "1" {
				_ = spaceResume(base, nil)
				return
			}
		}
	}()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
			}
			idle.CheckAll(base)
		}
	}()
	autofwd.Manage(ctx, base, func() []autofwd.VM {
		var out []autofwd.VM
		for _, n := range registry.Names(base) {
			m, err := registry.Load(base, n)
			if err != nil || m.AutoFwd != "1" || m.VMUser == "" || m.Key == "" || !vmrun.Listening(m) {
				continue
			}
			out = append(out, autofwd.VM{Name: n, User: m.VMUser, Key: m.KeyPath(), Port: m.PortInt(), Skip: guestSkip(m)})
		}
		return out
	})
}
