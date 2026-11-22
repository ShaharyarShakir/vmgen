package declare

import (
	"fmt"
	"strings"

	"vmgen/internal/prompt"
	"vmgen/internal/ui"
)

type CLIRunner func(args []string) error

// Apply carries out the plan using the CLI dispatcher.
func Apply(specPath string, plan *PlanResult, replace, forceYes bool, run CLIRunner) error {
	var hardBlockers []string
	var replaceBlockers []string

	for _, v := range plan.VMs {
		for _, b := range v.Blockers {
			if b == "replace" {
				replaceBlockers = append(replaceBlockers, v.Name)
			} else {
				hardBlockers = append(hardBlockers, v.Name)
			}
		}
	}

	if len(hardBlockers) > 0 {
		return ui.Die("blocked: %s (see the ! lines above). Nothing was changed.", strings.Join(hardBlockers, " "))
	}

	if len(replaceBlockers) > 0 && !replace {
		return ui.Die("replacing recreates the VM and deletes its data: %s. Nothing was changed. Re-run with --replace if that is what you want.", strings.Join(replaceBlockers, " "))
	}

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

	if changes == 0 {
		ui.OK("nothing to do: everything matches the file")
		return nil
	}

	if !forceYes {
		if !ui.IsTerminal() {
			return ui.Die("refusing to apply without -y when not on a terminal")
		}
		if !prompt.Confirm("Apply these changes?") {
			ui.Info("cancelled")
			return nil
		}
	}

	var failed []string

	// Execute VM changes
	for _, e := range plan.VMs {
		if e.Action == "none" {
			continue
		}
		ui.Info("%s: %s", e.Name, e.Action)
		if err := applyVM(specPath, e, run); err != nil {
			failed = append(failed, e.Name)
			ui.Warn("%s failed: %v (continuing with the others)", e.Name, err)
		}
	}

	// Execute Env changes
	for _, e := range plan.Envs {
		if e.Action == "none" {
			continue
		}
		tag := fmt.Sprintf("%s.%s", e.Kind, e.Name)
		ui.Info("%s: %s", tag, e.Action)
		hasErr := false
		for _, cmd := range e.Cmds {
			if err := run(cmd); err != nil {
				hasErr = true
				break
			}
		}
		if hasErr {
			failed = append(failed, tag)
			ui.Warn("%s failed (continuing with the others)", tag)
		}
	}

	// Execute Space changes
	for _, s := range plan.Spaces {
		if s.Action == "none" {
			continue
		}
		tag := fmt.Sprintf("space.%s", s.Name)
		ui.Info("%s: %s", tag, s.Action)
		hasErr := false
		for _, cmd := range s.Cmds {
			if err := run(cmd); err != nil {
				hasErr = true
				break
			}
		}
		if hasErr {
			failed = append(failed, tag)
			ui.Warn("%s failed (continuing with the others)", tag)
		}
	}

	// Execute Prune
	for _, p := range plan.Prune {
		ui.Info("%s: delete", p)
		if err := run([]string{"rm", "-y", p}); err != nil {
			failed = append(failed, p)
		}
	}

	if len(failed) > 0 {
		return ui.Die("failed: %s", strings.Join(failed, " "))
	}

	ui.OK("applied; (vmgen plan should now show no changes)")
	return nil
}

func applyVM(specPath string, e VMPlan, run CLIRunner) error {
	switch e.Action {
	case "create":
		createArgs := append([]string{"create"}, e.CreateArgs...)
		if err := run(createArgs); err != nil {
			return err
		}
		if !e.Ops.Running {
			_ = run([]string{"stop", e.Name})
		}
	case "replace":
		rmArgs := []string{"rm", "-y"}
		if e.KeepData {
			rmArgs = append(rmArgs, "--keep-data")
		}
		rmArgs = append(rmArgs, e.Name)
		if err := run(rmArgs); err != nil {
			return err
		}
		createArgs := append([]string{"create"}, e.CreateArgs...)
		if err := run(createArgs); err != nil {
			return err
		}
		if !e.Ops.Running {
			_ = run([]string{"stop", e.Name})
		}
	case "update":
		ops := e.Ops
		if ops.NeedsStop {
			_ = run([]string{"stop", e.Name})
		}
		if len(ops.Resize) > 0 {
			var args []string
			args = append(args, "resize", e.Name)
			for k, v := range ops.Resize {
				args = append(args, fmt.Sprintf("--%s", k), fmt.Sprint(v))
			}
			args = append(args, "-y")
			if err := run(args); err != nil {
				return err
			}
		}
		for _, p := range ops.ForwardRm {
			_ = run([]string{"forward", "rm", e.Name, p})
		}
		for _, p := range ops.ForwardAdd {
			_ = run([]string{"forward", "add", e.Name, p})
		}
		for _, tag := range ops.ShareRm {
			_ = run([]string{"share", "rm", e.Name, tag})
		}
		for _, sh := range ops.ShareAdd {
			shArgs := []string{"share", "add", e.Name, sh.Host}
			if sh.Guest != "" {
				shArgs = append(shArgs, sh.Guest)
			}
			if sh.RO {
				shArgs = append(shArgs, "--ro")
			}
			_ = run(shArgs)
		}
		if ops.Idle != nil {
			val := "off"
			if *ops.Idle > 0 {
				val = fmt.Sprint(*ops.Idle)
			}
			_ = run([]string{"idle", e.Name, val})
		}
		if ops.AutoFwd != nil {
			_ = run([]string{"autoforward", e.Name, *ops.AutoFwd})
		}
		if ops.Adopt {
			_ = run([]string{"_meta", e.Name, fmt.Sprintf("managed=%s", specPath)})
		}
		if ops.Start {
			_ = run([]string{"start", e.Name})
		}
		if ops.Stop {
			_ = run([]string{"stop", e.Name})
		}
	}
	return nil
}
