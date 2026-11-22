package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"vmgen/internal/nixenv"
	"vmgen/internal/registry"
	"vmgen/internal/runner"
	"vmgen/internal/snap"
	"vmgen/internal/ui"
	"vmgen/internal/vminfo"
)

func printJSON(v any) error {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(v); err != nil {
		return err
	}
	_, err := os.Stdout.Write(buf.Bytes())
	return err
}

func jsonAll(args []string) error {
	nixenv.Ensure()
	base := registry.Base()
	r := runner.Real{}
	out := []vminfo.Info{}
	for _, n := range registry.Names(base) {
		if m, err := registry.Load(base, n); err == nil {
			out = append(out, vminfo.Build(r, base, m))
		}
	}
	return printJSON(out)
}

// vmgen info [NAME] [--json]
func cmdInfo(args []string) error {
	wantJSON, name := false, ""
	for _, a := range args {
		if a == "--json" {
			wantJSON = true
		} else {
			name = a
		}
	}
	base := registry.Base()
	if wantJSON {
		if name == "" {
			return ui.Die("VM name required")
		}
		m, err := registry.Load(base, name)
		if err != nil {
			return err
		}
		nixenv.Ensure()
		return printJSON(vminfo.Build(runner.Real{}, base, m))
	}
	name, err := pickVM(base, name, "any", "inspect")
	if err != nil {
		return err
	}
	m, err := registry.Load(base, name)
	if err != nil {
		return err
	}
	nixenv.Ensure()
	dataNote, idleNote := "none", "never"
	if m.DataDisk != "" {
		dataNote = m.DataDisk + " at /data"
	}
	if m.Idle != "" {
		idleNote = "after " + m.Idle + " min"
	}
	kind := m.Kind
	if m.Kind != "cloud" && m.Kind != "disk" && m.Installed != "1" {
		kind += " (installer attached; run eject when done)"
	}
	sshNote, pass := "no cloud-init user: use the web console", "-"
	if m.VMUser != "" {
		sshNote = fmt.Sprintf("ssh -p %s %s@localhost", m.Port, m.VMUser)
		pass = "see " + filepath.Join(base, name, "user-data")
	}
	var shares, snaps []string
	for _, s := range registry.Shares(base, name) {
		shares = append(shares, s.Tag)
	}
	for _, s := range snap.List(runner.Real{}, base, name) {
		snaps = append(snaps, s.Tag)
	}
	or := func(s []string) string {
		if len(s) == 0 {
			return "none"
		}
		return strings.Join(s, " ")
	}
	dash := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	rows := [][2]string{
		{"Name", name}, {"State", registry.State(m)}, {"Image", m.Tag},
		{"Resources", fmt.Sprintf("%s CPU / %s RAM / %s disk", m.CPUs, m.RAM, m.Size)},
		{"Kind", kind}, {"User", dash(m.VMUser)}, {"SSH", sshNote}, {"Forwards", dash(m.FwdStr)}, {"Created", m.Created},
		{"Data disk", dataNote}, {"Idle stop", idleNote},
		{"Config", filepath.Join(base, name+".conf")}, {"Password", pass},
		{"Shares", or(shares)}, {"Snapshots", or(snaps)},
	}
	if m.ClonedFrom != "" {
		rows = append(rows, [2]string{"Origin", "clone of " + m.ClonedFrom})
	}
	for _, r := range rows {
		fmt.Printf("%-10s %s\n", r[0], r[1])
	}
	return nil
}
