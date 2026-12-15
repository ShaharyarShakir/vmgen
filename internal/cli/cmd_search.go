package cli

import (
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"vmgen/internal/catalog"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

func init() { register(cmdSearch, "search") }

// cmdSearch looks through everything that can be added to a machine.
func cmdSearch(args []string) error {
	q := strings.Join(args, " ")
	if strings.TrimSpace(q) == "" || strings.HasPrefix(q, "-") {
		return ui.Die("usage: vmgen search WORD...   (presets, services, tools and Debian packages)")
	}
	base := registry.Base()
	items := catalog.Ready()
	for _, load := range []func(string) ([]catalog.Item, error){catalog.Tools, catalog.Packages} {
		more, err := load(base)
		if err != nil {
			ui.Warn("%v", err)
		}
		items = append(items, more...)
	}
	found := catalog.Find(items, q, 30)
	if len(found) == 0 {
		ui.Info("nothing matches %q", q)
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tKIND\tADD WITH\tABOUT")
	for _, i := range found {
		fmt.Fprintf(w, "%s\t%s\t%s %s\t%.70s\n", i.Name, i.Kind, i.Flag(), i.Name, i.About)
	}
	return w.Flush()
}
