package cli

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/autofwd"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/vmrun"
)

func init() { register(cmdAutoforward, "autoforward") }

func autofwdState(base, name string) string { return filepath.Join(base, name, "autofwd.json") }

// guestSkip lists the guest ports of the static forwards (autoforward leaves them alone).
func guestSkip(m *registry.Meta) []int {
	var out []int
	for _, f := range m.Forwards() {
		if n, err := strconv.Atoi(f[strings.LastIndex(f, ":")+1:]); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// vmgen autoforward [NAME on|off | run NAME]
func cmdAutoforward(args []string) error {
	base := registry.Base()
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "ls":
		var b strings.Builder
		b.WriteString("NAME\tAUTO\tFORWARDED NOW\n")
		for _, n := range registry.Names(base) {
			m, err := registry.Load(base, n)
			if err != nil {
				continue
			}
			on := "off"
			if m.AutoFwd == "1" {
				on = "on"
			}
			now := "-"
			var parts []string
			for _, kv := range autofwd.State(autofwdState(base, n)) {
				parts = append(parts, "localhost:"+kv[1]+" <- VM:"+kv[0])
			}
			if len(parts) > 0 {
				now = strings.Join(parts, ", ")
			}
			b.WriteString(n + "\t" + on + "\t" + now + "\n")
		}
		tsvOut(b.String())
		return nil
	case "run":
		arg := ""
		if len(args) > 1 {
			arg = args[1]
		}
		name, err := pickVM(base, arg, "ssh", "change")
		if err != nil {
			return err
		}
		m, err := registry.Load(base, name)
		if err != nil {
			return err
		}
		if m.VMUser == "" {
			return ui.Die("%s has no ssh user configured (it was made from an installer or a prebuilt image). Set one up inside the VM, or use the web console.", name)
		}
		if !vmrun.Listening(m) {
			return ui.Die("%s is not running (start it: vmgen start %s)", name, name)
		}
		ui.Info("forwarding ports %s starts listening on (Ctrl-C to stop)", name)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		autofwd.Run(ctx, autofwd.Opts{Name: name, SSHPort: m.PortInt(), User: m.VMUser, Key: m.KeyPath(), State: autofwdState(base, name), Skip: guestSkip(m), Interval: 2 * time.Second})
		return nil
	}
	n := sub
	if err := needVM(base, n); err != nil {
		return err
	}
	if len(args) < 2 || (args[1] != "on" && args[1] != "off") {
		return ui.Die("usage: vmgen autoforward [NAME on|off | run NAME]")
	}
	m, err := registry.Load(base, n)
	if err != nil {
		return err
	}
	if args[1] == "on" {
		if m.VMUser == "" {
			return ui.Die("%s has no ssh user configured (it was made from an installer or a prebuilt image). Set one up inside the VM, or use the web console.", n)
		}
		m.AutoFwd = "1"
	} else {
		m.AutoFwd = ""
		os.Remove(autofwdState(base, n))
	}
	if err := m.Write(base); err != nil {
		return err
	}
	if args[1] == "on" {
		ui.OK("auto-forwarding is on for %s (active while 'vmgen serve' runs; or: vmgen autoforward run %s)", n, n)
	} else {
		ui.OK("auto-forwarding is off for %s", n)
	}
	return nil
}
