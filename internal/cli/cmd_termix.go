package cli

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"vmgen/internal/box"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

const (
	termixName  = "termix"
	termixImage = "ghcr.io/termix-ssh/termix:latest"
)

func init() {
	register(cmdTermix, "termix")
}

func termixDir() string {
	xdg := os.Getenv("XDG_DATA_HOME")
	if xdg == "" {
		home, _ := os.UserHomeDir()
		xdg = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(xdg, "vmgen", "termix")
}

func termixPort() string {
	eng, err := box.Engine()
	if err != nil {
		return "8080"
	}
	out, err := exec.Command(eng, "inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", termixName).Output()
	if err != nil {
		return "8080"
	}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "PORT=") {
			return strings.TrimPrefix(line, "PORT=")
		}
	}
	return "8080"
}

func cmdTermix(args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}

	port := "8080"
	forceYes := false
	purge := false
	follow := false

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--port":
			if i+1 >= len(args) {
				return ui.Die("--port requires an argument")
			}
			port = args[i+1]
			i++
		case "-y", "--yes":
			forceYes = true
		case "--purge":
			purge = true
		case "-f", "--follow":
			follow = true
		default:
			return ui.Die("unknown option: %s", args[i])
		}
	}

	portRe := regexp.MustCompile(`^[0-9]{2,5}$`)
	if !portRe.MatchString(port) {
		return ui.Die("bad port '%s'", port)
	}

	switch sub {
	case "hosts":
		return cmdTermixHosts()
	case "url":
		p := termixPort()
		fmt.Printf("http://localhost:%s\n", p)
		return nil
	case "start", "up":
		return cmdTermixStart(port)
	case "stop":
		if !box.Exists("vmgen", termixName) {
			return ui.Die("termix is not created (vmgen termix start)")
		}
		return cmdContainerAct("stop", []string{termixName})
	case "rm", "remove":
		return cmdTermixRm(forceYes, purge)
	case "logs":
		if !box.Exists("vmgen", termixName) {
			return ui.Die("termix is not created (vmgen termix start)")
		}
		logArgs := []string{}
		if follow {
			logArgs = append(logArgs, "-f")
		}
		logArgs = append(logArgs, termixName)
		return cmdContainerAct("logs", logArgs)
	case "status", "ls":
		return cmdTermixStatus()
	case "-h", "--help":
		fmt.Println("usage: vmgen termix start [--port 8080]")
		fmt.Println("       vmgen termix stop | rm [-y] [--purge] | logs [-f] | status | url")
		fmt.Println("       vmgen termix hosts")
		return nil
	default:
		return ui.Die("usage: vmgen termix start|stop|rm|logs|status|url|hosts")
	}
}

func cmdTermixHosts() error {
	base := registry.Base()
	names := registry.Names(base)

	var b strings.Builder
	b.WriteString("NAME\tHOST\tPORT\tUSER\tKEY\n")
	for _, n := range names {
		m, err := registry.Load(base, n)
		if err == nil && m.VMUser != "" {
			b.WriteString(fmt.Sprintf("%s\t127.0.0.1\t%s\t%s\t%s\n", n, m.Port, m.VMUser, m.KeyPath()))
		}
	}
	tsvOut(b.String())
	ui.Info("in Termix: Hosts > Add host > IP 127.0.0.1, that port, that user, key authentication (paste the private key file's contents)")
	return nil
}

func cmdTermixStart(port string) error {
	eng, err := box.Engine()
	if err != nil {
		return ui.Die("%v", err)
	}

	if box.Exists("vmgen", termixName) {
		if err := exec.Command(eng, "start", termixName).Run(); err != nil {
			return ui.Die("could not start termix: %v", err)
		}
	} else {
		portNum, _ := strconv.Atoi(port)
		if registry.Listening(portNum) {
			return ui.Die("port %s is in use: vmgen termix start --port 8081", port)
		}

		d := termixDir()
		if err := os.MkdirAll(d, 0755); err != nil {
			return ui.Die("failed to create directory %s: %v", d, err)
		}

		runCmdArgs := []string{
			termixName,
			termixImage,
			"--host-network",
			"--restart",
			"-e", fmt.Sprintf("PORT=%s", port),
			"-e", fmt.Sprintf("PUID=%d", os.Getuid()),
			"-e", fmt.Sprintf("PGID=%d", os.Getgid()),
			"-v", fmt.Sprintf("%s:/app/data", d),
		}
		if err := cmdContainerRun(runCmdArgs); err != nil {
			return err
		}
	}

	p := termixPort()
	if p == "" {
		p = port
	}
	ui.OK("Termix is on http://localhost:%s   (hosts to add: vmgen termix hosts)", p)
	return nil
}

func cmdTermixRm(forceYes, purge bool) error {
	if !box.Exists("vmgen", termixName) {
		ui.Info("termix is not created")
		return nil
	}

	rmArgs := []string{termixName}
	if forceYes {
		rmArgs = append(rmArgs, "-y")
	}
	if err := cmdContainerAct("rm", rmArgs); err != nil {
		return err
	}

	d := termixDir()
	if purge {
		if _, err := exec.LookPath("podman"); err == nil {
			_ = exec.Command("podman", "unshare", "rm", "-rf", d).Run()
		} else {
			_ = os.RemoveAll(d)
		}
		ui.Info("its data was deleted too")
	} else {
		ui.Info("its data stays in %s (--purge deletes it)", d)
	}
	return nil
}

func cmdTermixStatus() error {
	eng, err := box.Engine()
	if err != nil {
		return ui.Die("%v", err)
	}

	if !box.Exists("vmgen", termixName) {
		ui.Info("termix is not created. Start it: vmgen termix start")
		return nil
	}

	out, _ := exec.Command(eng, "inspect", "-f", "{{.State.Status}}", termixName).Output()
	st := strings.TrimSpace(string(out))
	if st == "" {
		st = "unknown"
	}
	fmt.Printf("termix  %s  http://localhost:%s\n", st, termixPort())
	return nil
}
