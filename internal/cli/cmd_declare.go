package cli

import (
	"fmt"
	"os"

	"vmgen/internal/declare"
	"vmgen/internal/ui"
)

func init() {
	register(cmdPlan, "plan")
	register(cmdApply, "apply")
	register(cmdExport, "export")
}

func dispatchCLI(args []string) error {
	if len(args) == 0 {
		return nil
	}
	cmd := args[0]
	rest := args[1:]
	if fn, ok := native[cmd]; ok {
		return fn(rest)
	}
	return ui.Die("unknown command '%s'", cmd)
}

func cmdPlan(args []string) error {
	file := ""
	prune := false

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-f", "--file":
			if i+1 >= len(args) {
				return ui.Die("--file requires an argument")
			}
			file = args[i+1]
			i++
		case "--prune":
			prune = true
		case "-h", "--help":
			fmt.Println("usage: vmgen plan [-f FILE] [--prune]")
			return nil
		default:
			return ui.Die("unknown option: %s", args[i])
		}
	}

	specPath, err := declare.ResolveFile(file)
	if err != nil {
		return ui.Die("%v", err)
	}

	plan, errs := declare.Plan(specPath, prune, "")
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintf(os.Stderr, "  %s\n", e)
		}
		return ui.Die("the file has errors (nothing was changed)")
	}

	fmt.Println(plan.Text)

	changes := 0
	for _, v := range plan.VMs {
		if v.Action != "none" {
			changes++
		}
	}
	for _, e := range plan.Envs {
		if e.Action != "none" {
			changes++
		}
	}
	for _, s := range plan.Spaces {
		if s.Action != "none" {
			changes++
		}
	}
	changes += len(plan.Prune)

	if changes > 0 {
		ui.Info("run 'vmgen apply' to make these changes")
	} else {
		ui.OK("everything matches the file")
	}
	return nil
}

func cmdApply(args []string) error {
	file := ""
	prune := false
	replace := false
	forceYes := false

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-f", "--file":
			if i+1 >= len(args) {
				return ui.Die("--file requires an argument")
			}
			file = args[i+1]
			i++
		case "--prune":
			prune = true
		case "--replace":
			replace = true
		case "-y", "--yes":
			forceYes = true
		case "-h", "--help":
			fmt.Println("usage: vmgen apply [-f FILE] [--prune] [--replace] [-y]")
			return nil
		default:
			return ui.Die("unknown option: %s", args[i])
		}
	}

	specPath, err := declare.ResolveFile(file)
	if err != nil {
		return ui.Die("%v", err)
	}

	plan, errs := declare.Plan(specPath, prune, "")
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintf(os.Stderr, "  %s\n", e)
		}
		return ui.Die("the file has errors (nothing was changed)")
	}

	fmt.Println(plan.Text)

	return declare.Apply(specPath, plan, replace, forceYes, dispatchCLI)
}

func cmdExport(args []string) error {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Println("usage: vmgen export > vmgen.toml")
			return nil
		}
	}

	out, err := declare.Export()
	if err != nil {
		return ui.Die("%v", err)
	}
	fmt.Print(out)
	return nil
}
