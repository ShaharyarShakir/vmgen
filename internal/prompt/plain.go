package prompt

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Plain asks with numbered lists and typed answers on stderr/stdin: no cursor control, so it is safe anywhere.
type Plain struct{}

var stdin = bufio.NewReader(os.Stdin)

func (Plain) Choose(header string, options []string) string {
	if len(options) == 0 {
		return ""
	}
	for i, o := range options {
		fmt.Fprintf(os.Stderr, "%d) %s\n", i+1, o)
	}
	for {
		fmt.Fprintf(os.Stderr, "%s: ", header)
		line, err := stdin.ReadString('\n')
		if n, e := strconv.Atoi(strings.TrimSpace(line)); e == nil && n >= 1 && n <= len(options) {
			return options[n-1]
		}
		if err != nil {
			return ""
		}
	}
}

func (p Plain) FuzzyChoose(header string, options []string) string {
	return p.Choose(header, options)
}

func (Plain) MultiChoose(header string, options []string, initialSelected []string) []string {
	if len(options) == 0 {
		return nil
	}
	selMap := make(map[string]bool)
	for _, s := range initialSelected {
		selMap[s] = true
	}
	for i, o := range options {
		key := o
		desc := ""
		if parts := strings.SplitN(o, "\t", 2); len(parts) == 2 {
			key = parts[0]
			desc = parts[1]
		}
		mark := " "
		if selMap[key] {
			mark = "x"
		}
		if desc != "" {
			fmt.Fprintf(os.Stderr, " [%s] %d) %-10s  (%s)\n", mark, i+1, key, desc)
		} else {
			fmt.Fprintf(os.Stderr, " [%s] %d) %s\n", mark, i+1, key)
		}
	}
	fmt.Fprintf(os.Stderr, "%s (numbers separated by space, or press enter to accept): ", header)
	line, err := stdin.ReadString('\n')
	if err != nil {
		return initialSelected
	}
	line = strings.TrimSpace(line)
	if line == "" {
		var res []string
		for _, o := range options {
			k := o
			if parts := strings.SplitN(o, "\t", 2); len(parts) == 2 {
				k = parts[0]
			}
			if selMap[k] {
				res = append(res, k)
			}
		}
		return res
	}
	var res []string
	fields := strings.Fields(strings.ReplaceAll(line, ",", " "))
	for _, f := range fields {
		if n, err := strconv.Atoi(f); err == nil && n >= 1 && n <= len(options) {
			k := options[n-1]
			if parts := strings.SplitN(k, "\t", 2); len(parts) == 2 {
				k = parts[0]
			}
			res = append(res, k)
		}
	}
	return res
}

func (Plain) Confirm(question string) bool {
	fmt.Fprintf(os.Stderr, "%s [y/N] ", question)
	line, _ := stdin.ReadString('\n')
	line = strings.TrimSpace(line)
	return line != "" && (line[0] == 'y' || line[0] == 'Y')
}

func (Plain) Input(header, def string) string {
	if def != "" {
		fmt.Fprintf(os.Stderr, "%s [%s]: ", header, def)
	} else {
		fmt.Fprintf(os.Stderr, "%s: ", header)
	}
	line, _ := stdin.ReadString('\n')
	if line = strings.TrimSpace(line); line != "" {
		return line
	}
	return def
}

func (Plain) Spin(title string, fn func() error) error {
	fmt.Fprintf(os.Stderr, "· %s ...\n", title)
	return fn()
}

func (Plain) Box(text string) { fmt.Println(text) }
