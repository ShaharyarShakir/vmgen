// Package prompt is how vmgen asks the person things (pick one, yes/no, a line of text) and shows progress. It only defines the
// interface and a plain implementation that works in pipes and dumb terminals; internal/tui supplies the fancy one, and
// cmd/vmgen decides which to use. Command code imports this package and never knows which is behind it.
package prompt

// Prompter is the set of interactions a command can need.
type Prompter interface {
	// Choose returns the picked option, or "" when cancelled.
	Choose(header string, options []string) string
	// FuzzyChoose prompts the user with live fuzzy filtering over options.
	FuzzyChoose(header string, options []string) string
	// MultiChoose prompts the user to select one or more options with checkboxes/radios.
	MultiChoose(header string, options []string, initialSelected []string) []string
	// Confirm asks a yes/no question (default no).
	Confirm(question string) bool
	// Input asks for a line of text; a blank answer gives def. Cancelling ends the program (exit 130).
	Input(header, def string) string
	// Spin runs fn while showing that something is happening.
	Spin(title string, fn func() error) error
	// Box prints text in a frame (the plan summary).
	Box(text string)
}

// Default is what the package-level functions use. cmd/vmgen swaps in the terminal UI when stdin and stdout are a terminal.
var Default Prompter = Plain{}

func Choose(header string, options []string) string      { return Default.Choose(header, options) }
func FuzzyChoose(header string, options []string) string { return Default.FuzzyChoose(header, options) }
func MultiChoose(header string, options []string, initialSelected []string) []string {
	return Default.MultiChoose(header, options, initialSelected)
}
func Confirm(question string) bool             { return Default.Confirm(question) }
func Input(header, def string) string          { return Default.Input(header, def) }
func Spin(title string, fn func() error) error { return Default.Spin(title, fn) }
func Box(text string)                          { Default.Box(text) }
