package cli

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vmgen/internal/nixenv"
	"vmgen/internal/registry"
	"vmgen/internal/ui"
	"vmgen/internal/web"
)

func tokenFile() string {
	if p := os.Getenv("VMGEN_TOKEN_FILE"); p != "" {
		return p
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		h, _ := os.UserHomeDir()
		cfg = filepath.Join(h, ".config")
	}
	return filepath.Join(cfg, "vmgen", "token")
}

func randomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return strings.NewReplacer("-", "", "_", "").Replace(base64.RawURLEncoding.EncodeToString(b))[:32]
}

// vmgen serve [--port N] [--open]
func cmdServe(args []string) error {
	port, open := 8765, false
	if v := os.Getenv("VMGEN_SERVE_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--port":
			if i+1 >= len(args) {
				return ui.Die("--port needs a number")
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < 1 || n > 65535 {
				return ui.Die("--port needs a number")
			}
			port, i = n, i+1
		case "--open":
			open = true
		case "-h", "--help":
			fmt.Println("usage: vmgen serve [--port N] [--open]")
			return nil
		default:
			return ui.Die("unknown option: %s (this server only listens on 127.0.0.1)", a)
		}
	}
	nixenv.Ensure()
	// token: $VMGEN_SERVE_TOKEN, else the saved one (created by 'service install'), else random
	token, saved := os.Getenv("VMGEN_SERVE_TOKEN"), false
	if token == "" {
		if b, err := os.ReadFile(tokenFile()); err == nil && strings.TrimSpace(string(b)) != "" {
			token, saved = strings.TrimSpace(string(b)), true
		}
	}
	if token == "" {
		token = randomToken()
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	srv := web.New(web.Config{Port: port, Token: token, Base: registry.Base(), Bin: self, Version: Version})
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	if saved {
		fmt.Printf("vmgen serve: %s   (token: run 'vmgen service url')\n", url)
	} else {
		fmt.Printf("vmgen serve: %s?token=%s\n", url, token)
	}
	if open {
		if p, err := exec.LookPath("xdg-open"); err == nil {
			go func() { time.Sleep(time.Second); _ = exec.Command(p, url+"?token="+token).Start() }()
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go serveLoops(ctx, registry.Base())
	if err := srv.Run(ctx); err != nil {
		return ui.Die("%v", err)
	}
	return nil
}
