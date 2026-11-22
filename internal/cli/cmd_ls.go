package cli

import (
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

// vmgen ls [--json]
func cmdLs(args []string) error {
	if len(args) > 0 {
		if args[0] == "--json" {
			return jsonAll(args)
		}
		return ui.Die("unknown option: %s", args[0])
	}
	base := registry.Base()
	names := registry.Names(base)
	if len(names) == 0 {
		ui.Info("no VMs yet. Create one with: vmgen")
		return nil
	}
	rows := [][]string{{"NAME", "STATE", "IMAGE", "SSH", "CPU", "RAM", "DISK", "FORWARDS"}}
	for _, n := range names {
		m, err := registry.Load(base, n)
		if err != nil {
			continue
		}
		fw := m.FwdStr
		if fw == "" {
			fw = "-"
		}
		rows = append(rows, []string{n, registry.State(m), m.Tag, m.Port, m.CPUs, m.RAM, m.Size, fw})
	}
	ui.Table(rows)
	return nil
}
