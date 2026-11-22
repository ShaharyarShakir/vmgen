// Package declare implements vmgen's declarative infrastructure-as-code engine (vmgen.toml, vmgen.json, vmgen.nix).
package declare

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"vmgen/internal/sh"

	"github.com/pelletier/go-toml/v2"
	"vmgen/internal/catalog"
)

var (
	NameRegex    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`)
	BoxNameRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	SizeRegex    = regexp.MustCompile(`^[0-9]+[MGT]$`)
	RAMRegex     = regexp.MustCompile(`^[0-9]+[MG]$`)
	FwdRegex     = regexp.MustCompile(`^([0-9]{1,5}):([0-9]{1,5})$`)
	UserRegex    = regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`)
	PkgRegex     = regexp.MustCompile(`^[A-Za-z0-9+._-]+$`)
	EnvKRegex    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	GPathRegex   = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,200}$`)
	ToolRegex    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+#._/@-]{0,40}$`)
	ServiceRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,20}$`)
	ImageRegex   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,200}$`)
	RefRegex     = regexp.MustCompile(`^[A-Za-z0-9._:/@-]{1,200}$`)
)

const ScriptMax = 100 * 1024

var (
	BuiltinDistros = []string{"ubuntu", "debian", "fedora", "arch"}
	KnownVMKeys    = map[string]bool{
		"distro": true, "image": true, "image_url": true, "cpus": true, "ram": true, "disk": true,
		"user": true, "key": true, "packages": true, "cockpit": true, "forwards": true,
		"scripts": true, "script": true, "env": true, "shares": true, "running": true,
		"data_disk": true, "idle": true, "auto_forward": true,
	}
)

type ShareSpec struct {
	Host  string `json:"host"`
	Guest string `json:"guest,omitempty"`
	RO    bool   `json:"ro,omitempty"`
}

type VMSpec struct {
	Name         string            `json:"name"`
	Kind         string            `json:"kind"`
	Image        string            `json:"image"`
	Distro       string            `json:"distro"`
	Release      string            `json:"release,omitempty"`
	ImageURL     string            `json:"image_url,omitempty"`
	CPUs         int               `json:"cpus"`
	RAM          string            `json:"ram"`
	Disk         string            `json:"disk"`
	User         string            `json:"user"`
	Key          string            `json:"key"`
	Packages     []string          `json:"packages"`
	Cockpit      bool              `json:"cockpit"`
	DataDisk     string            `json:"data_disk,omitempty"`
	Idle         int               `json:"idle"`
	AutoForward  bool              `json:"auto_forward"`
	Forwards     []string          `json:"forwards"`
	WantForwards []string          `json:"want_forwards"`
	Scripts      []string          `json:"scripts"`
	Env          map[string]string `json:"env"`
	Shares       []ShareSpec       `json:"shares"`
	Running      bool              `json:"running"`
	Fingerprint  string            `json:"fingerprint"`
}

type SpaceSpec struct {
	Name       string   `json:"name"`
	Folder     string   `json:"folder"`
	Distro     string   `json:"distro,omitempty"`
	Tools      []string `json:"tools,omitempty"`
	Packages   []string `json:"packages,omitempty"`
	Extensions []string `json:"extensions,omitempty"`
	Services   []string `json:"services,omitempty"`
	Ports      []string `json:"ports,omitempty"`
	Display    string   `json:"display,omitempty"`
	Dotfiles   string   `json:"dotfiles,omitempty"`
	Autostart  bool     `json:"autostart,omitempty"`
}

type BoxSpec struct {
	Name     string   `json:"name"`
	Image    string   `json:"image,omitempty"`
	Init     bool     `json:"init,omitempty"`
	Isolated bool     `json:"isolated,omitempty"`
	Packages []string `json:"packages,omitempty"`
	Running  *bool    `json:"running,omitempty"`
}

type ContainerSpec struct {
	Name    string            `json:"name"`
	Image   string            `json:"image"`
	Ports   []string          `json:"ports,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Volumes []string          `json:"volumes,omitempty"`
	Restart bool              `json:"restart,omitempty"`
	Running *bool             `json:"running,omitempty"`
}

type MachineSpec struct {
	Name     string   `json:"name"`
	Distro   string   `json:"distro,omitempty"`
	Hub      string   `json:"hub,omitempty"`
	User     string   `json:"user,omitempty"`
	Packages []string `json:"packages,omitempty"`
	Running  *bool    `json:"running,omitempty"`
}

type MVMSpec struct {
	Name    string `json:"name"`
	Image   string `json:"image,omitempty"`
	CPUs    int    `json:"cpus,omitempty"`
	RAM     string `json:"ram,omitempty"`
	Disk    string `json:"disk,omitempty"`
	Running *bool  `json:"running,omitempty"`
}

type Doc struct {
	Defaults  map[string]any           `json:"defaults,omitempty"`
	VM        map[string]VMSpec        `json:"vm,omitempty"`
	Space     map[string]SpaceSpec     `json:"space,omitempty"`
	Box       map[string]BoxSpec       `json:"box,omitempty"`
	Container map[string]ContainerSpec `json:"container,omitempty"`
	Machine   map[string]MachineSpec   `json:"machine,omitempty"`
	MVM       map[string]MVMSpec       `json:"mvm,omitempty"`
}

// Short computes a short 6-character sha256 checksum of json-serialized value.
func Short(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])[:6]
}

// ToMB parses size strings like 512M, 4G, 1T into MiB.
func ToMB(s string) int {
	s = strings.TrimSpace(strings.ToUpper(s))
	if len(s) == 0 {
		return 0
	}
	unit := s[len(s)-1]
	num, _ := strconv.Atoi(s[:len(s)-1])
	switch unit {
	case 'M':
		return num
	case 'G':
		return num * 1024
	case 'T':
		return num * 1024 * 1024
	default:
		n, _ := strconv.Atoi(s)
		return n
	}
}

// ResolveFile finds the declarative spec file in current directory or resolves explicit path.
func ResolveFile(f string) (string, error) {
	if f == "" {
		for _, name := range []string{"vmgen.toml", "vmgen.json", "vmgen.nix"} {
			if st, err := os.Stat(name); err == nil && !st.IsDir() {
				f = name
				break
			}
		}
		if f == "" {
			return "", fmt.Errorf("no vmgen.toml here (or pass -f FILE). Start one with: vmgen export > vmgen.toml")
		}
	}
	p, err := filepath.Abs(f)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("no such file: %s", f)
	}
	return filepath.EvalSymlinks(p)
}

// LoadDoc loads and validates a spec file (.toml, .json, or .nix).
func LoadDoc(path string) (*Doc, []string) {
	ext := strings.ToLower(filepath.Ext(path))
	var raw map[string]any
	var errs []string

	switch ext {
	case ".toml":
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, []string{fmt.Sprintf("%s: %v", path, err)}
		}
		if err := toml.Unmarshal(data, &raw); err != nil {
			return nil, []string{fmt.Sprintf("%s: %v", path, err)}
		}
	case ".json":
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, []string{fmt.Sprintf("%s: %v", path, err)}
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, []string{fmt.Sprintf("%s: %v", path, err)}
		}
	case ".nix":
		out, err := exec.Command("nix", "eval", "--json", "--file", path).CombinedOutput()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if lines := strings.Split(msg, "\n"); len(lines) > 0 {
				msg = lines[len(lines)-1]
			}
			return nil, []string{fmt.Sprintf("nix eval failed: %s", msg)}
		}
		if err := json.Unmarshal(out, &raw); err != nil {
			return nil, []string{fmt.Sprintf("failed to parse nix eval output: %v", err)}
		}
	default:
		return nil, []string{fmt.Sprintf("unsupported file type '%s' (use .toml, .json or .nix)", ext)}
	}

	doc := &Doc{
		VM:        make(map[string]VMSpec),
		Space:     make(map[string]SpaceSpec),
		Box:       make(map[string]BoxSpec),
		Container: make(map[string]ContainerSpec),
		Machine:   make(map[string]MachineSpec),
		MVM:       make(map[string]MVMSpec),
	}

	baseDir := filepath.Dir(path)

	// Validate top-level keys
	validTop := map[string]bool{
		"defaults": true, "vm": true, "space": true, "box": true,
		"container": true, "machine": true, "mvm": true,
	}
	for k := range raw {
		if !validTop[k] {
			errs = append(errs, fmt.Sprintf("unknown top-level key '%s' (use [defaults], [vm.NAME], [box.NAME], [container.NAME], [machine.NAME], [mvm.NAME], [space.NAME])", k))
		}
	}

	defaults, _ := raw["defaults"].(map[string]any)
	if defaults == nil {
		defaults = make(map[string]any)
	} else {
		for k := range defaults {
			if !KnownVMKeys[k] {
				errs = append(errs, fmt.Sprintf("defaults: unknown key '%s'", k))
			}
		}
	}
	doc.Defaults = defaults

	// Normalize VMs
	if vmsRaw, ok := raw["vm"].(map[string]any); ok {
		seenHostPorts := make(map[string]string)
		for name, val := range vmsRaw {
			vmMap, ok := val.(map[string]any)
			if !ok {
				errs = append(errs, fmt.Sprintf("vm.%s: must be a table", name))
				continue
			}
			spec, vErrs := normalizeVM(name, vmMap, defaults, baseDir)
			errs = append(errs, vErrs...)
			if spec != nil {
				doc.VM[name] = *spec
				for _, f := range spec.WantForwards {
					parts := strings.Split(f, ":")
					hp := parts[0]
					if prev, exists := seenHostPorts[hp]; exists && prev != name {
						errs = append(errs, fmt.Sprintf("host port %s is used by both %s and %s", hp, prev, name))
					}
					seenHostPorts[hp] = name
				}
			}
		}
	}

	// Spaces
	if spacesRaw, ok := raw["space"].(map[string]any); ok {
		for name, val := range spacesRaw {
			spMap, ok := val.(map[string]any)
			if !ok {
				errs = append(errs, fmt.Sprintf("space.%s: must be a table", name))
				continue
			}
			spec, spErrs := normalizeSpace(name, spMap, baseDir)
			errs = append(errs, spErrs...)
			if spec != nil {
				doc.Space[name] = *spec
			}
		}
	}

	// Envs: box, container, machine, mvm, firecrab
	envErrs := normalizeEnvs(raw, doc, baseDir)
	errs = append(errs, envErrs...)

	if len(doc.VM) == 0 && len(doc.Space) == 0 && len(doc.Box) == 0 && len(doc.Container) == 0 &&
		len(doc.Machine) == 0 && len(doc.MVM) == 0 {
		errs = append(errs, "nothing declared: add a [vm.NAME], [box.NAME], [container.NAME], [machine.NAME] or [mvm.NAME] section")
	}

	return doc, errs
}

func asList(v any) []string {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case []any:
		var res []string
		for _, x := range val {
			res = append(res, fmt.Sprint(x))
		}
		return res
	case []string:
		return val
	default:
		s := fmt.Sprint(v)
		if s == "" {
			return nil
		}
		return strings.Fields(s)
	}
}

func normalizeVM(name string, raw map[string]any, defaults map[string]any, base string) (*VMSpec, []string) {
	var errs []string
	where := fmt.Sprintf("vm.%s", name)

	if !NameRegex.MatchString(name) {
		errs = append(errs, fmt.Sprintf("%s: name must be letters, digits and hyphens", where))
	}
	for k := range raw {
		if !KnownVMKeys[k] {
			var known []string
			for kk := range KnownVMKeys {
				known = append(known, kk)
			}
			sort.Strings(known)
			errs = append(errs, fmt.Sprintf("%s: unknown key '%s' (known: %s)", where, k, strings.Join(known, ", ")))
		}
	}

	m := make(map[string]any)
	for k, v := range defaults {
		if k != "env" {
			m[k] = v
		}
	}
	for k, v := range raw {
		if k != "env" {
			m[k] = v
		}
	}

	env := make(map[string]string)
	if defEnv, ok := defaults["env"].(map[string]any); ok {
		for k, v := range defEnv {
			env[fmt.Sprint(k)] = fmt.Sprint(v)
		}
	}
	if rawEnv, ok := raw["env"].(map[string]any); ok {
		for k, v := range rawEnv {
			env[fmt.Sprint(k)] = fmt.Sprint(v)
		}
	}

	if m["image"] != nil && m["distro"] != nil {
		errs = append(errs, fmt.Sprintf("%s: give image or distro, not both (they mean the same)", where))
	}

	distroStr := ""
	if m["image"] != nil {
		distroStr = fmt.Sprint(m["image"])
	} else if m["distro"] != nil {
		distroStr = fmt.Sprint(m["distro"])
	}

	urlStr := ""
	if m["image_url"] != nil {
		urlStr = fmt.Sprint(m["image_url"])
	}

	kind := "cloud"
	if (distroStr == "" && urlStr == "") || (distroStr != "" && urlStr != "") {
		errs = append(errs, fmt.Sprintf("%s: give exactly one of image (e.g. \"ubuntu:24.04\", \"parrot-security\") or image_url", where))
	}

	release := ""
	distro := distroStr
	if distroStr != "" {
		if idx := strings.Index(distroStr, ":"); idx >= 0 {
			distro = distroStr[:idx]
			release = distroStr[idx+1:]
		}

		catEntries, _ := catalog.Load()
		if catE, exists := catEntries[distro]; exists {
			kind = catE.Kind
			if release != "" {
				errs = append(errs, fmt.Sprintf("%s: '%s' has no releases to pick", where, distro))
			}
		} else {
			isBuiltin := false
			for _, b := range BuiltinDistros {
				if distro == b {
					isBuiltin = true
					break
				}
			}
			if !isBuiltin {
				var valid []string
				valid = append(valid, BuiltinDistros...)
				for k := range catEntries {
					valid = append(valid, k)
				}
				sort.Strings(valid)
				errs = append(errs, fmt.Sprintf("%s: image must be one of %s", where, strings.Join(valid, ", ")))
			}
		}
	}

	cpus := 2
	if cVal, exists := m["cpus"]; exists {
		if c, err := strconv.Atoi(fmt.Sprint(cVal)); err == nil && c >= 1 && c <= 64 {
			cpus = c
		} else {
			errs = append(errs, fmt.Sprintf("%s: cpus must be a number from 1 to 64", where))
		}
	}

	ram := "4G"
	if rVal, exists := m["ram"]; exists {
		r := strings.ToUpper(fmt.Sprint(rVal))
		if RAMRegex.MatchString(r) {
			ram = r
		} else {
			errs = append(errs, fmt.Sprintf("%s: ram '%s': use e.g. 512M or 4G", where, rVal))
		}
	}

	disk := "20G"
	if dVal, exists := m["disk"]; exists {
		d := strings.ToUpper(fmt.Sprint(dVal))
		if SizeRegex.MatchString(d) {
			disk = d
		} else {
			errs = append(errs, fmt.Sprintf("%s: disk '%s': use e.g. 20G or 100G", where, dVal))
		}
	}

	user := "dev"
	if uVal, exists := m["user"]; exists {
		u := fmt.Sprint(uVal)
		if UserRegex.MatchString(u) {
			user = u
		} else {
			errs = append(errs, fmt.Sprintf("%s: bad username '%s'", where, u))
		}
	}

	key := ""
	if kVal, exists := m["key"]; exists {
		key = fmt.Sprint(kVal)
	}

	cockpit := false
	if cpVal, exists := m["cockpit"]; exists {
		if cp, ok := cpVal.(bool); ok {
			cockpit = cp
		} else {
			errs = append(errs, fmt.Sprintf("%s: cockpit must be true or false", where))
		}
	}

	dataDisk := ""
	if ddVal, exists := m["data_disk"]; exists && ddVal != nil {
		dd := strings.ToUpper(fmt.Sprint(ddVal))
		if SizeRegex.MatchString(dd) {
			dataDisk = dd
		} else {
			errs = append(errs, fmt.Sprintf("%s: data_disk '%s': use e.g. 50G or 1T", where, ddVal))
		}
	}

	idle := 0
	if idVal, exists := m["idle"]; exists && idVal != nil {
		if id, err := strconv.Atoi(fmt.Sprint(idVal)); err == nil && id >= 0 {
			idle = id
		} else {
			errs = append(errs, fmt.Sprintf("%s: idle must be minutes or 0 (off)", where))
		}
	}

	autoFwd := false
	if afVal, exists := m["auto_forward"]; exists {
		if af, ok := afVal.(bool); ok {
			autoFwd = af
		} else {
			errs = append(errs, fmt.Sprintf("%s: auto_forward must be true or false", where))
		}
	}

	running := true
	if runVal, exists := m["running"]; exists {
		if r, ok := runVal.(bool); ok {
			running = r
		} else {
			errs = append(errs, fmt.Sprintf("%s: running must be true or false", where))
		}
	}

	var fwds []string
	var wantFwds []string
	for _, f := range asList(m["forwards"]) {
		if !FwdRegex.MatchString(f) {
			errs = append(errs, fmt.Sprintf("%s: bad forward '%s' (use HOST:GUEST, e.g. 8080:80)", where, f))
			continue
		}
		fwds = append(fwds, f)
		wantFwds = append(wantFwds, f)
	}
	if cockpit {
		wantFwds = append(wantFwds, "9090:9090")
	}

	var packages []string
	for _, p := range asList(m["packages"]) {
		if !sh.PkgWord(p) {
			errs = append(errs, fmt.Sprintf("%s: bad package name '%s'", where, p))
			continue
		}
		packages = append(packages, p)
	}

	var scripts []string
	var hashes []string
	var rawScripts []string
	if m["scripts"] != nil {
		rawScripts = asList(m["scripts"])
	} else if m["script"] != nil {
		rawScripts = asList(m["script"])
	}
	for _, s := range rawScripts {
		p := s
		if strings.HasPrefix(p, "~/") {
			h, _ := os.UserHomeDir()
			p = filepath.Join(h, p[2:])
		} else if !filepath.IsAbs(p) {
			p = filepath.Join(base, p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: script not found: %s", where, s))
			continue
		}
		if len(data) == 0 || len(data) > ScriptMax || strings.Contains(string(data), "\x00") {
			errs = append(errs, fmt.Sprintf("%s: script must be non-empty text up to 100 KB: %s", where, s))
			continue
		}
		scripts = append(scripts, p)
		h := sha256.Sum256(data)
		hashes = append(hashes, hex.EncodeToString(h[:])[:12])
	}

	for k, v := range env {
		if !EnvKRegex.MatchString(k) || strings.Contains(v, "\n") {
			errs = append(errs, fmt.Sprintf("%s: bad env entry '%s'", where, k))
		}
	}

	var shares []ShareSpec
	if rawShares, ok := m["shares"].([]any); ok {
		for _, sAny := range rawShares {
			shMap, ok := sAny.(map[string]any)
			if !ok || shMap["host"] == nil {
				errs = append(errs, fmt.Sprintf("%s: each share is { host = \"...\", guest = \"/mnt/x\", ro = false }", where))
				continue
			}
			hostPath := fmt.Sprint(shMap["host"])
			if strings.HasPrefix(hostPath, "~/") {
				h, _ := os.UserHomeDir()
				hostPath = filepath.Join(h, hostPath[2:])
			} else if !filepath.IsAbs(hostPath) {
				hostPath = filepath.Join(base, hostPath)
			}
			hostPath, _ = filepath.EvalSymlinks(hostPath)
			if st, err := os.Stat(hostPath); err != nil || !st.IsDir() {
				errs = append(errs, fmt.Sprintf("%s: shared folder does not exist: %s", where, shMap["host"]))
				continue
			}
			guestPath := ""
			if shMap["guest"] != nil {
				guestPath = fmt.Sprint(shMap["guest"])
				if !GPathRegex.MatchString(guestPath) {
					errs = append(errs, fmt.Sprintf("%s: bad guest path '%s'", where, guestPath))
				}
			}
			ro := false
			if roVal, ok := shMap["ro"].(bool); ok {
				ro = roVal
			}
			shares = append(shares, ShareSpec{Host: hostPath, Guest: guestPath, RO: ro})
		}
	}

	fullImg := distro
	if release != "" {
		fullImg = fmt.Sprintf("%s:%s", distro, release)
	} else if distro == "" {
		fullImg = urlStr
	}

	fp := map[string]string{
		"image":    Short(fullImg),
		"user":     Short(user),
		"key":      Short(key),
		"packages": Short(packages),
		"cockpit":  Short(cockpit),
		"scripts":  Short(hashes),
		"env":      Short(env),
		"data":     Short(dataDisk != ""),
	}
	var fpPairs []string
	for k, v := range fp {
		fpPairs = append(fpPairs, fmt.Sprintf("%s:%s", k, v))
	}
	sort.Strings(fpPairs)

	spec := &VMSpec{
		Name:         name,
		Kind:         kind,
		Image:        fullImg,
		Distro:       distro,
		Release:      release,
		ImageURL:     urlStr,
		CPUs:         cpus,
		RAM:          ram,
		Disk:         disk,
		User:         user,
		Key:          key,
		Packages:     packages,
		Cockpit:      cockpit,
		DataDisk:     dataDisk,
		Idle:         idle,
		AutoForward:  autoFwd,
		Forwards:     fwds,
		WantForwards: wantFwds,
		Scripts:      scripts,
		Env:          env,
		Shares:       shares,
		Running:      running,
		Fingerprint:  strings.Join(fpPairs, ","),
	}
	return spec, errs
}

func normalizeSpace(name string, raw map[string]any, base string) (*SpaceSpec, []string) {
	var errs []string
	where := fmt.Sprintf("space.%s", name)

	if !regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,24}$`).MatchString(name) {
		errs = append(errs, fmt.Sprintf("%s: name must be lowercase letters, digits and hyphens", where))
	}

	folder, _ := raw["folder"].(string)
	if folder == "" {
		errs = append(errs, fmt.Sprintf("%s: folder is required", where))
	} else {
		if strings.HasPrefix(folder, "~/") {
			h, _ := os.UserHomeDir()
			folder = filepath.Join(h, folder[2:])
		} else if !filepath.IsAbs(folder) {
			folder = filepath.Join(base, folder)
		}
	}

	distro := "fedora"
	if d, ok := raw["distro"].(string); ok && d != "" {
		distro = d
	}

	disp := ""
	if d, ok := raw["display"].(string); ok && d != "" {
		if d != "vnc" {
			errs = append(errs, fmt.Sprintf("%s: display must be \"vnc\"", where))
		} else {
			disp = d
		}
	}

	dotfiles := ""
	if df, ok := raw["dotfiles"].(string); ok && df != "" {
		if strings.HasPrefix(df, "~/") {
			h, _ := os.UserHomeDir()
			dotfiles = filepath.Join(h, df[2:])
		} else if !filepath.IsAbs(df) {
			dotfiles = filepath.Join(base, df)
		}
	}

	autostart, _ := raw["autostart"].(bool)

	for _, t := range asList(raw["tools"]) {
		if !ToolRegex.MatchString(t) {
			errs = append(errs, fmt.Sprintf("%s: bad tool name %q", where, t))
		}
	}
	for _, p := range asList(raw["packages"]) {
		if !sh.PkgWord(p) {
			errs = append(errs, fmt.Sprintf("%s: bad package name %q", where, p))
		}
	}
	for _, x := range asList(raw["extensions"]) {
		if !sh.ExtID(x) {
			errs = append(errs, fmt.Sprintf("%s: bad extension id %q (publisher.name)", where, x))
		}
	}
	for _, sv := range asList(raw["services"]) {
		if !ServiceRegex.MatchString(sv) {
			errs = append(errs, fmt.Sprintf("%s: bad service name %q", where, sv))
		}
	}
	for _, p := range asList(raw["ports"]) {
		if n, e := strconv.Atoi(p); e != nil || n < 1 || n > 65535 {
			errs = append(errs, fmt.Sprintf("%s: bad port %q", where, p))
		}
	}

	spec := &SpaceSpec{
		Name:       name,
		Folder:     folder,
		Distro:     distro,
		Tools:      asList(raw["tools"]),
		Packages:   asList(raw["packages"]),
		Extensions: asList(raw["extensions"]),
		Services:   asList(raw["services"]),
		Ports:      asList(raw["ports"]),
		Display:    disp,
		Dotfiles:   dotfiles,
		Autostart:  autostart,
	}
	return spec, errs
}

func normalizeEnvs(raw map[string]any, doc *Doc, base string) []string {
	var errs []string

	// Box
	if boxesRaw, ok := raw["box"].(map[string]any); ok {
		for name, val := range boxesRaw {
			bMap, ok := val.(map[string]any)
			if !ok {
				errs = append(errs, fmt.Sprintf("box.%s: must be a table", name))
				continue
			}
			if !BoxNameRe.MatchString(name) {
				errs = append(errs, fmt.Sprintf("box.%s: name must be letters, digits, - _ . (max 63)", name))
			}
			img := "ubuntu:24.04"
			if s, ok := bMap["image"].(string); ok && s != "" {
				img = s
			}
			if !ImageRegex.MatchString(img) {
				errs = append(errs, fmt.Sprintf("box.%s: bad image %q", name, img))
			}
			for _, p := range asList(bMap["packages"]) {
				if !sh.PkgWord(p) {
					errs = append(errs, fmt.Sprintf("box.%s: bad package name %q", name, p))
				}
			}
			var runPtr *bool
			if r, ok := bMap["running"].(bool); ok {
				runPtr = &r
			}
			init, _ := bMap["init"].(bool)
			iso, _ := bMap["isolated"].(bool)
			doc.Box[name] = BoxSpec{
				Name:     name,
				Image:    img,
				Init:     init,
				Isolated: iso,
				Packages: asList(bMap["packages"]),
				Running:  runPtr,
			}
		}
	}

	// Container
	if ctrsRaw, ok := raw["container"].(map[string]any); ok {
		for name, val := range ctrsRaw {
			cMap, ok := val.(map[string]any)
			if !ok {
				errs = append(errs, fmt.Sprintf("container.%s: must be a table", name))
				continue
			}
			if !BoxNameRe.MatchString(name) {
				errs = append(errs, fmt.Sprintf("container.%s: name must be letters, digits, - _ . (max 63)", name))
			}
			img, _ := cMap["image"].(string)
			if img == "" {
				errs = append(errs, fmt.Sprintf("container.%s: image is required", name))
			} else if !ImageRegex.MatchString(img) {
				errs = append(errs, fmt.Sprintf("container.%s: bad image %q", name, img))
			}
			var runPtr *bool
			if r, ok := cMap["running"].(bool); ok {
				runPtr = &r
			}
			env := make(map[string]string)
			if eMap, ok := cMap["env"].(map[string]any); ok {
				for k, v := range eMap {
					env[fmt.Sprint(k)] = fmt.Sprint(v)
				}
			}
			restart, _ := cMap["restart"].(bool)
			doc.Container[name] = ContainerSpec{
				Name:    name,
				Image:   img,
				Ports:   asList(cMap["ports"]),
				Env:     env,
				Volumes: asList(cMap["volumes"]),
				Restart: restart,
				Running: runPtr,
			}
		}
	}

	// Machine
	if machRaw, ok := raw["machine"].(map[string]any); ok {
		for name, val := range machRaw {
			mMap, ok := val.(map[string]any)
			if !ok {
				errs = append(errs, fmt.Sprintf("machine.%s: must be a table", name))
				continue
			}
			distro := "debian:12"
			if d, ok := mMap["distro"].(string); ok && d != "" {
				distro = d
			}
			hub := "hub"
			if h, ok := mMap["hub"].(string); ok && h != "" {
				hub = h
			}
			user := "dev"
			if u, ok := mMap["user"].(string); ok && u != "" {
				user = u
			}
			var runPtr *bool
			if r, ok := mMap["running"].(bool); ok {
				runPtr = &r
			}
			if !regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`).MatchString(name) {
				errs = append(errs, fmt.Sprintf("machine.%s: name must be lowercase letters, digits and hyphens", name))
			}
			if !UserRegex.MatchString(user) {
				errs = append(errs, fmt.Sprintf("machine.%s: bad user %q", name, user))
			}
			if !regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,50}$`).MatchString(distro) {
				errs = append(errs, fmt.Sprintf("machine.%s: bad distro %q", name, distro))
			}
			if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`).MatchString(hub) {
				errs = append(errs, fmt.Sprintf("machine.%s: bad hub %q", name, hub))
			}
			for _, p := range asList(mMap["packages"]) {
				if !sh.PkgWord(p) {
					errs = append(errs, fmt.Sprintf("machine.%s: bad package name %q", name, p))
				}
			}
			doc.Machine[name] = MachineSpec{
				Name:     name,
				Distro:   distro,
				Hub:      hub,
				User:     user,
				Packages: asList(mMap["packages"]),
				Running:  runPtr,
			}
		}
	}

	// MVM
	if mvmRaw, ok := raw["mvm"].(map[string]any); ok {
		for name, val := range mvmRaw {
			vMap, ok := val.(map[string]any)
			if !ok {
				errs = append(errs, fmt.Sprintf("mvm.%s: must be a table", name))
				continue
			}
			img := "alpine"
			if i, ok := vMap["image"].(string); ok && i != "" {
				img = i
			}
			cpus := 1
			if c, ok := vMap["cpus"].(float64); ok && int(c) >= 1 && int(c) <= 64 {
				cpus = int(c)
			}
			ram := "512M"
			if r, ok := vMap["ram"].(string); ok && r != "" {
				ram = r
			}
			disk := "2G"
			if d, ok := vMap["disk"].(string); ok && d != "" {
				disk = d
			}
			var runPtr *bool
			if r, ok := vMap["running"].(bool); ok {
				runPtr = &r
			}
			if !ImageRegex.MatchString(img) {
				errs = append(errs, fmt.Sprintf("mvm.%s: bad image %q", name, img))
			}
			if !RAMRegex.MatchString(ram) {
				errs = append(errs, fmt.Sprintf("mvm.%s: ram must look like 512M or 2G", name))
			}
			if !SizeRegex.MatchString(disk) {
				errs = append(errs, fmt.Sprintf("mvm.%s: disk must look like 2G", name))
			}
			if !BoxNameRe.MatchString(name) {
				errs = append(errs, fmt.Sprintf("mvm.%s: bad name", name))
			}
			doc.MVM[name] = MVMSpec{
				Name:    name,
				Image:   img,
				CPUs:    cpus,
				RAM:     ram,
				Disk:    disk,
				Running: runPtr,
			}
		}
	}

	return errs
}
