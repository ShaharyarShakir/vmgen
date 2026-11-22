package cli

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"vmgen/internal/box"
	"vmgen/internal/ui"
)

const (
	flociName         = "floci"
	flociImageDefault = "floci/floci"
)

func init() {
	register(cmdFloci, "floci")
}

func flociPort() string {
	eng, err := box.Engine()
	if err != nil {
		return ""
	}
	out, err := exec.Command(eng, "port", flociName, "4566/tcp").Output()
	if err != nil {
		return ""
	}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if idx := strings.LastIndex(line, ":"); idx >= 0 {
			return line[idx+1:]
		}
	}
	return ""
}

func flociEnv(port string) string {
	if port == "" {
		port = flociPort()
	}
	if port == "" {
		port = "4566"
	}
	return fmt.Sprintf("export AWS_ENDPOINT_URL=http://localhost:%s\nexport AWS_ACCESS_KEY_ID=test\nexport AWS_SECRET_ACCESS_KEY=test\nexport AWS_DEFAULT_REGION=us-east-1\n", port)
}

func flociTerraform(port string) string {
	if port == "" {
		port = flociPort()
	}
	if port == "" {
		port = "4566"
	}
	return fmt.Sprintf(`# Terraform / OpenTofu against Floci (http://localhost:%s). Nothing here touches real AWS.
provider "aws" {
  region                      = "us-east-1"
  access_key                  = "test"
  secret_key                  = "test"
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true
  s3_use_path_style           = true
  endpoints {
    s3             = "http://localhost:%s"
    sqs            = "http://localhost:%s"
    sns            = "http://localhost:%s"
    dynamodb       = "http://localhost:%s"
    lambda         = "http://localhost:%s"
    iam            = "http://localhost:%s"
    sts            = "http://localhost:%s"
    ssm            = "http://localhost:%s"
    kms            = "http://localhost:%s"
    secretsmanager = "http://localhost:%s"
    cloudwatchlogs = "http://localhost:%s"
    ec2            = "http://localhost:%s"
    rds            = "http://localhost:%s"
  }
}
`, port, port, port, port, port, port, port, port, port, port, port, port, port, port)
}

func cmdFloci(args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}

	if sub == "aws" {
		return cmdFlociAWS(args)
	}

	port := "4566"
	image := flociImageDefault
	lambda := false
	forceYes := false
	follow := false

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--port":
			if i+1 >= len(args) {
				return ui.Die("--port requires an argument")
			}
			port = args[i+1]
			i++
		case "--image":
			if i+1 >= len(args) {
				return ui.Die("--image requires an argument")
			}
			image = args[i+1]
			i++
		case "--lambda":
			lambda = true
		case "-y", "--yes":
			forceYes = true
		case "-f", "--follow":
			follow = true
		default:
			return ui.Die("unknown option: %s", args[i])
		}
	}

	portRe := regexp.MustCompile(`^[0-9]{1,5}$`)
	if !portRe.MatchString(port) {
		return ui.Die("bad port '%s'", port)
	}

	switch sub {
	case "env":
		fmt.Print(flociEnv(port))
		return nil
	case "terraform", "tf":
		fmt.Print(flociTerraform(port))
		return nil
	case "start", "up":
		return cmdFlociStart(port, image, lambda)
	case "stop":
		if !box.Exists("vmgen", flociName) {
			return ui.Die("floci is not created (vmgen floci start)")
		}
		return cmdContainerAct("stop", []string{flociName})
	case "rm", "remove":
		if !box.Exists("vmgen", flociName) {
			ui.Info("floci is not created")
			return nil
		}
		rmArgs := []string{flociName}
		if forceYes {
			rmArgs = append(rmArgs, "-y")
		}
		return cmdContainerAct("rm", rmArgs)
	case "logs":
		if !box.Exists("vmgen", flociName) {
			return ui.Die("floci is not created (vmgen floci start)")
		}
		logArgs := []string{}
		if follow {
			logArgs = append(logArgs, "-f")
		}
		logArgs = append(logArgs, flociName)
		return cmdContainerAct("logs", logArgs)
	case "status", "ls":
		return cmdFlociStatus()
	case "-h", "--help":
		fmt.Println("usage: vmgen floci start [--lambda] [--port N] [--image IMG]")
		fmt.Println("       vmgen floci stop | rm [-y] | logs [-f] | status")
		fmt.Println("       vmgen floci env")
		fmt.Println("       vmgen floci aws ...")
		fmt.Println("       vmgen floci terraform")
		return nil
	default:
		return ui.Die("usage: vmgen floci start|stop|rm|logs|status|env|aws|terraform")
	}
}

func cmdFlociStart(port, image string, lambda bool) error {
	eng, err := box.Engine()
	if err != nil {
		return ui.Die("%v", err)
	}

	if box.Exists("vmgen", flociName) {
		if err := exec.Command(eng, "start", flociName).Run(); err != nil {
			return ui.Die("could not start floci: %v", err)
		}
	} else {
		var extraArgs []string
		if lambda {
			sock := "/var/run/docker.sock"
			if eng == "podman" {
				runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
				if runtimeDir == "" {
					runtimeDir = fmt.Sprintf("/run/user/%d", os.Getuid())
				}
				sock = filepath.Join(runtimeDir, "podman", "podman.sock")
			}
			if st, err := os.Stat(sock); err != nil || st.Mode()&os.ModeSocket == 0 {
				return ui.Die("no container socket at %s (podman: systemctl --user enable --now podman.socket)", sock)
			}
			extraArgs = append(extraArgs, "-v", fmt.Sprintf("%s:/var/run/docker.sock", sock))
		}

		runCmdArgs := []string{
			flociName,
			image,
			"-p", fmt.Sprintf("%s:4566", port),
			"--restart",
		}
		runCmdArgs = append(runCmdArgs, extraArgs...)
		if err := cmdContainerRun(runCmdArgs); err != nil {
			return err
		}
	}

	hp := flociPort()
	if hp == "" {
		hp = port
	}
	ui.OK("floci (local AWS) is on http://localhost:%s", hp)
	ui.Info("use it:  eval \"$(vmgen floci env)\"      Terraform:  vmgen floci terraform")
	return nil
}

func cmdFlociStatus() error {
	eng, err := box.Engine()
	if err != nil {
		return ui.Die("%v", err)
	}

	if !box.Exists("vmgen", flociName) {
		ui.Info("floci is not created. Start it: vmgen floci start")
		return nil
	}

	out, _ := exec.Command(eng, "inspect", "-f", "{{.State.Status}}", flociName).Output()
	st := strings.TrimSpace(string(out))
	if st == "running" {
		fmt.Printf("floci  running  http://localhost:%s\n", flociPort())
	} else {
		if st == "" {
			st = "unknown"
		}
		fmt.Printf("floci  %s  (not running: vmgen floci start)\n", st)
	}
	return nil
}

func cmdFlociAWS(args []string) error {
	if _, err := exec.LookPath("aws"); err != nil {
		return ui.Die("the AWS CLI is not on PATH (run: vmgen setup --refresh)")
	}

	eng, err := box.Engine()
	if err != nil {
		return ui.Die("%v", err)
	}

	p := flociPort()
	versionCheck := false
	for _, a := range args {
		if a == "--version" {
			versionCheck = true
			break
		}
	}

	if box.Exists("vmgen", flociName) && !versionCheck {
		out, _ := exec.Command(eng, "inspect", "-f", "{{.State.Status}}", flociName).Output()
		st := strings.TrimSpace(string(out))
		if st != "running" {
			ui.Info("starting floci (it was %s)", st)
			if err := exec.Command(eng, "start", flociName).Run(); err != nil {
				return ui.Die("could not start floci: %v", err)
			}
			for i := 0; i < 20; i++ {
				p = flociPort()
				if p != "" {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
		}
	}

	if p == "" {
		p = "4566"
	}

	hasEndpoint := false
	for _, a := range args {
		if a == "--endpoint-url" || strings.HasPrefix(a, "--endpoint-url=") {
			hasEndpoint = true
			break
		}
	}

	var awsArgs []string
	if !hasEndpoint {
		awsArgs = append(awsArgs, "--endpoint-url", fmt.Sprintf("http://localhost:%s", p))
	}
	if len(args) == 0 {
		awsArgs = append(awsArgs, "help")
	} else {
		awsArgs = append(awsArgs, args...)
	}

	cmd := exec.Command("aws", awsArgs...)
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("AWS_ENDPOINT_URL=http://localhost:%s", p),
		"AWS_ACCESS_KEY_ID=test",
		"AWS_SECRET_ACCESS_KEY=test",
		"AWS_DEFAULT_REGION=us-east-1",
		"AWS_EC2_METADATA_DISABLED=true",
	)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
