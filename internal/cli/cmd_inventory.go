package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

const sshCommon = "-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR"

// invRows is every VM that can be reached over ssh (it has a user and a port).
func invRows() []*registry.Meta {
	base := registry.Base()
	var out []*registry.Meta
	for _, n := range registry.Names(base) {
		m, err := registry.Load(base, n)
		if err != nil || m.VMUser == "" || m.Port == "" {
			continue
		}
		m.Name = n
		out = append(out, m)
	}
	return out
}

// vmgen inventory [--ini|--yaml|--json]: an Ansible inventory of the VMs.
func cmdInventory(args []string) error {
	format := "ini"
	for _, a := range args {
		switch a {
		case "--ini", "--yaml", "--json":
			format = a[2:]
		default:
			return ui.Die("unknown option: %s", a)
		}
	}
	rows := invRows()
	switch format {
	case "ini":
		var hubs strings.Builder
		fmt.Println("[vms]")
		for _, m := range rows {
			line := fmt.Sprintf("%s ansible_host=127.0.0.1 ansible_port=%s ansible_user=%s", m.Name, m.Port, m.VMUser)
			if m.Key != "" {
				line += " ansible_ssh_private_key_file=" + m.KeyPath()
			}
			fmt.Println(line + " ansible_ssh_common_args=" + registry.Quote(sshCommon))
			if m.Hub == "1" {
				hubs.WriteString(m.Name + "\n")
			}
		}
		fmt.Printf("\n[hubs]\n%s", hubs.String())
	case "yaml":
		fmt.Print("all:\n  children:\n    vms:\n      hosts:\n")
		for _, m := range rows {
			fmt.Printf("        %s:\n          ansible_host: 127.0.0.1\n          ansible_port: %s\n          ansible_user: %s\n", m.Name, m.Port, m.VMUser)
			if m.Key != "" {
				fmt.Printf("          ansible_ssh_private_key_file: %s\n", m.KeyPath())
			}
			fmt.Printf("          ansible_ssh_common_args: \"%s\"\n", sshCommon)
		}
	case "json":
		hosts := []string{}
		vars := map[string]map[string]any{}
		for _, m := range rows {
			hosts = append(hosts, m.Name)
			v := map[string]any{"ansible_host": "127.0.0.1", "ansible_port": m.PortInt(), "ansible_user": m.VMUser, "ansible_ssh_common_args": sshCommon}
			if m.Key != "" {
				v["ansible_ssh_private_key_file"] = m.KeyPath()
			}
			vars[m.Name] = v
		}
		b, _ := json.Marshal(map[string]any{"vms": map[string]any{"hosts": hosts}, "_meta": map[string]any{"hostvars": vars}})
		fmt.Println(string(b))
	}
	return nil
}
