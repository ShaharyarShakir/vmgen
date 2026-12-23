package cli

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"vmgen/internal/envs"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() { register(cmdAllow, "allow") }

const allowUsage = `usage: vmgen allow NAME [PORT...]         let it reach these ports of this computer, as its own localhost:PORT
       vmgen allow NAME --remove PORT...  take them back
       vmgen allow NAME                   list them
       vmgen allow NAME --site HOST...    a try machine (vmgen try): let it reach this site too
       vmgen allow NAME --remove-site HOST...

  An environment cannot reach servers on this computer's localhost. A project that needs one, such as a
  database that runs here, gets that port only. It applies at once.`

func parseAllow(args []string) (add, remove []int, err error) {
	to := &add
	for _, a := range args {
		if a == "--remove" {
			to = &remove
			continue
		}
		for _, p := range splitList(a) {
			n, err := strconv.Atoi(p)
			if err != nil {
				return nil, nil, ui.Die("not a port: %q\n%s", p, allowUsage)
			}
			*to = append(*to, n)
		}
	}
	if to == &remove && len(remove) == 0 {
		return nil, nil, ui.Die("%s", allowUsage)
	}
	return add, remove, nil
}

func cmdAllow(args []string) error {
	if len(args) == 0 || slices.Contains(args, "-h") || slices.Contains(args, "--help") {
		return ui.Die("%s", allowUsage)
	}
	e, rest, err := load(args, "vmgen allow NAME [PORT...]")
	if err != nil {
		return err
	}
	if len(rest) > 0 && (rest[0] == "--site" || rest[0] == "--remove-site") {
		return allowSites(e, rest[0] == "--remove-site", rest[1:])
	}
	add, remove, err := parseAllow(rest)
	if err != nil {
		return err
	}
	base := registry.Base()
	if len(add)+len(remove) > 0 {
		if err := envs.Allow(base, e, add, remove, os.Stdout); err != nil {
			return ui.Die("%v", err)
		}
	}
	if len(e.Allow) == 0 {
		ui.OK("%s reaches no ports of this computer's localhost", e.Name)
		return nil
	}
	list := portText(e.Allow)
	if e.PID(base) == 0 {
		ui.OK("%s may reach %s here, as localhost:PORT inside, from its next start", e.Name, list)
		return nil
	}
	var waiting []int
	for end := time.Now().Add(6 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		now := e.AllowedNow()
		waiting = slices.DeleteFunc(slices.Clone(e.Allow), func(p int) bool { return slices.Contains(now, p) })
		if len(waiting) == 0 || time.Now().After(end) {
			break
		}
	}
	if len(waiting) > 0 {
		return ui.Die("%s is saved but does not work inside yet. Either a program inside uses that port already, or "+
			"the machine runs since before this version: vmgen stop %s && vmgen start %s", portText(waiting), e.Name, e.Name)
	}
	ui.OK("%s reaches %s here, as localhost:PORT inside", e.Name, list)
	return nil
}

func allowSites(e *envs.Env, remove bool, args []string) error {
	var sites []string
	for _, a := range args {
		sites = append(sites, splitList(a)...)
	}
	if len(sites) == 0 {
		return ui.Die("%s", allowUsage)
	}
	var add, drop []string
	if remove {
		drop = sites
	} else {
		add = sites
	}
	if err := envs.AllowSites(registry.Base(), e, add, drop, os.Stdout); err != nil {
		return ui.Die("%v", err)
	}
	more := "no other sites"
	if len(e.Sites) > 0 {
		more = strings.Join(e.Sites, " ")
	}
	ui.OK("%s reaches the usual registries and: %s", e.Name, more)
	return nil
}

func portText(ports []int) string {
	var out []string
	for _, p := range ports {
		out = append(out, strconv.Itoa(p))
	}
	return strings.Join(out, ",")
}
