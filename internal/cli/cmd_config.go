package cli

import (
	"fmt"

	"vmgen/internal/settings"
	"vmgen/internal/ui"
)

// vmgen config [KEY [VALUE]]
func cmdConfig(args []string) error {
	if len(args) == 0 {
		for _, d := range settings.Defs {
			v, _ := settings.Get(d.Key)
			fmt.Printf("%-14s %-26s %s\n", d.Key, v, d.Help)
		}
		return nil
	}
	key := args[0]
	if _, ok := settings.Lookup(key); !ok {
		return ui.Die("unknown setting '%s' (see: vmgen config)", key)
	}
	if len(args) == 1 {
		v, _ := settings.Get(key)
		fmt.Println(v)
		return nil
	}
	if err := settings.Set(key, args[1]); err != nil {
		return ui.Die("%s", err)
	}
	v, _ := settings.Get(key)
	ui.OK("%s = %s", key, v)
	return nil
}
