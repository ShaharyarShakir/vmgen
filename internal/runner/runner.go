// Package runner is the one place vmgen starts other programs (ssh, quickemu, systemctl, podman ...).
package runner

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// Runner starts programs. Everything that talks to the outside world goes through it, so it can be faked.
type Runner interface {
	// Output runs a program and returns its standard output (stderr is returned in the error text).
	Output(name string, args ...string) (string, error)
	// Run runs a program with this process's standard streams.
	Run(name string, args ...string) error
	// Exec replaces this process (for interactive programs such as ssh).
	Exec(name string, args ...string) error
}

// Real runs programs for real.
type Real struct {
	Env []string // nil = inherit
}

func (r Real) cmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	if r.Env != nil {
		c.Env = r.Env
	}
	return c
}

func (r Real) Output(name string, args ...string) (string, error) {
	var out, errb bytes.Buffer
	c := r.cmd(name, args...)
	c.Stdout, c.Stderr = &out, &errb
	err := c.Run()
	if err != nil && errb.Len() > 0 {
		err = &Error{Err: err, Stderr: strings.TrimSpace(errb.String())}
	}
	return out.String(), err
}

func (r Real) Run(name string, args ...string) error {
	c := r.cmd(name, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

func (r Real) Exec(name string, args ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return err
	}
	env := r.Env
	if env == nil {
		env = os.Environ()
	}
	return syscall.Exec(path, append([]string{name}, args...), env)
}

// Error carries the standard error of a failed program.
type Error struct {
	Err    error
	Stderr string
}

func (e *Error) Error() string { return e.Err.Error() + ": " + e.Stderr }
func (e *Error) Unwrap() error { return e.Err }
