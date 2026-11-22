// Package vminfo gathers everything known about one VM (its record, state, forwards, shares, snapshots) into one value.
// The CLI prints it (info, info --json, ls --json) and the web UI renders it, so both always agree.
package vminfo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"vmgen/internal/registry"
	"vmgen/internal/runner"
	"vmgen/internal/snap"
)

type SSH struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	User      string `json:"user"`
	Command   string `json:"command"`
	PublicKey string `json:"public_key"`
}
type Fwd struct {
	Host  int `json:"host"`
	Guest int `json:"guest"`
}
type AutoFwd struct {
	Guest int `json:"guest"`
	Host  int `json:"host"`
}
type Share struct {
	Tag       string `json:"tag"`
	HostPath  string `json:"host_path"`
	GuestPath string `json:"guest_path"`
	ReadOnly  bool   `json:"read_only"`
}
type Paths struct {
	Dir    string `json:"dir"`
	Config string `json:"config"`
}

// Info is the machine-readable VM record; field order is part of the format (it matches the bash version).
type Info struct {
	Name              string          `json:"name"`
	State             string          `json:"state"`
	Kind              string          `json:"kind"`
	InstallerAttached bool            `json:"installer_attached"`
	GuestSSH          bool            `json:"guest_ssh"`
	Hub               bool            `json:"hub"`
	AutoForward       bool            `json:"auto_forward"`
	AutoForwarded     []AutoFwd       `json:"auto_forwarded"`
	IdleMinutes       any             `json:"idle_minutes"`
	DataDisk          *string         `json:"data_disk"`
	Distro            string          `json:"distro"`
	Image             string          `json:"image"`
	ImageURL          string          `json:"image_url"`
	SSH               SSH             `json:"ssh"`
	CPUs              any             `json:"cpus"`
	RAM               string          `json:"ram"`
	Disk              string          `json:"disk"`
	Forwards          []Fwd           `json:"forwards"`
	Cockpit           bool            `json:"cockpit"`
	Shares            []Share         `json:"shares"`
	Snapshots         []snap.Snapshot `json:"snapshots"`
	Managed           *string         `json:"managed"`
	SpecHash          *string         `json:"spec_hash"`
	Created           string          `json:"created"`
	ClonedFrom        *string         `json:"cloned_from"`
	Paths             Paths           `json:"paths"`
}

func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func numOrStr(s string) any {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return s
}

// Build collects the facts about m (snapshots need qemu-img on PATH).
func Build(r runner.Runner, base string, m *registry.Meta) Info {
	v := Info{
		Name: m.Name, State: registry.State(m), Kind: m.Kind,
		InstallerAttached: (m.Kind == "iso" || m.Kind == "quickget") && m.Installed != "1",
		GuestSSH:          m.VMUser != "", Hub: m.Hub == "1", AutoForward: m.AutoFwd == "1",
		AutoForwarded: []AutoFwd{}, DataDisk: optStr(m.DataDisk),
		Distro: m.Distro, Image: m.Tag, ImageURL: m.URL,
		SSH: SSH{Host: "localhost", Port: m.PortInt(), User: m.VMUser,
			Command: "ssh -p " + m.Port + " " + m.VMUser + "@localhost", PublicKey: m.Key},
		CPUs: numOrStr(m.CPUs), RAM: m.RAM, Disk: m.Size, Forwards: []Fwd{},
		Cockpit: m.Cockpit != "" && m.Cockpit != "0", Shares: []Share{}, Snapshots: []snap.Snapshot{},
		Managed: optStr(m.Managed), SpecHash: optStr(m.SpecHash), Created: m.Created, ClonedFrom: optStr(m.ClonedFrom),
		Paths: Paths{Dir: filepath.Join(base, m.Name), Config: filepath.Join(base, m.Name+".conf")},
	}
	if n, err := strconv.Atoi(m.Idle); err == nil {
		v.IdleMinutes = n
	}
	if b, err := os.ReadFile(filepath.Join(base, m.Name, "autofwd.json")); err == nil {
		v.AutoForwarded = orderedAutoFwd(b)
	}
	for _, f := range m.Forwards() {
		h, g, ok := strings.Cut(f, ":")
		if !ok {
			continue
		}
		hi, _ := strconv.Atoi(h)
		gi, _ := strconv.Atoi(g[strings.LastIndex(g, ":")+1:])
		v.Forwards = append(v.Forwards, Fwd{Host: hi, Guest: gi})
	}
	for _, s := range registry.Shares(base, m.Name) {
		v.Shares = append(v.Shares, Share{Tag: s.Tag, HostPath: s.HostPath, GuestPath: s.GuestPath, ReadOnly: s.ReadOnly})
	}
	if sn := snap.List(r, base, m.Name); sn != nil {
		v.Snapshots = sn
	}
	return v
}

// orderedAutoFwd reads {"guest":host,...} keeping the file's key order, as jq's to_entries does.
func orderedAutoFwd(b []byte) []AutoFwd {
	dec := json.NewDecoder(bytes.NewReader(b))
	out := []AutoFwd{}
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return out
	}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			break
		}
		var h int
		if dec.Decode(&h) != nil {
			break
		}
		if g, e := strconv.Atoi(fmt.Sprint(k)); e == nil {
			out = append(out, AutoFwd{Guest: g, Host: h})
		}
	}
	return out
}
