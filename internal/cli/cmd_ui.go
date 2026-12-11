package cli

import "vmgen/internal/dash"

func init() { register(func(args []string) error { return dash.Run() }, "ui") }
