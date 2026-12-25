// Command ccdr is the server that lets a phone use Claude Desktop on this computer.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/clihost"
	"ccdr/internal/config"
	"ccdr/internal/planmcp"
	"ccdr/internal/platform"
)

// version is set at build time: -ldflags "-X main.version=<git describe>".
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "mcp-plan" {
		if err := planmcp.Serve(os.Stdin, os.Stdout, version); err != nil {
			fmt.Fprintln(os.Stderr, "ccdr mcp-plan:", err)
			os.Exit(1)
		}
		return
	}
	showVersion := flag.Bool("version", false, "print the version and exit")
	showProbe := flag.Bool("probe", false, "check the Claude backend and exit")
	backend := backendFlag(flag.CommandLine)
	cdpPort := flag.Int("cdp-port", 0, "override the local Claude debugger port for --probe")
	clientPort := flag.Int("client-port", 0, "port for the client (default from settings, 8790)")
	adminPort := flag.Int("admin-port", 0, "port for the control page, always on 127.0.0.1 (default from settings, 8791)")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	cfg, err := config.LoadWithBackend(backend())
	if err == nil && cfg.Backend == config.BackendDesktop && !config.DesktopSupported(runtime.GOOS) {
		err = fmt.Errorf("the desktop backend needs Claude Desktop on macOS or Windows; use --backend cli")
	}
	if err == nil {
		if *showProbe {
			port := cfg.CDPPort
			flag.Visit(func(f *flag.Flag) {
				if f.Name == "cdp-port" {
					port = *cdpPort
				}
			})
			err = probeBackend(cfg, port)
		} else {
			err = run(cfg, *clientPort, *adminPort, platform.Restart)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ccdr:", err)
		os.Exit(1)
	}
}

func backendFlag(flags *flag.FlagSet) func() *string {
	var backend *string
	flags.Func("backend", "Claude backend (desktop or cli)", func(value string) error {
		backend = &value
		return nil
	})
	return func() *string { return backend }
}

func probeBackend(cfg *config.Config, port int) error {
	if cfg.Backend == config.BackendCLI {
		manager, err := clihost.New(cfg, nil)
		if err != nil {
			return err
		}
		version, err := manager.Probe(context.Background())
		if err == nil {
			fmt.Println(version)
		}
		return err
	}
	return probe(port)
}

func probe(port int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := cdp.Dial(ctx, port)
	if err != nil {
		return err
	}
	defer conn.Close()
	id, rows, err := conn.Probe(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("ChatID=%d rows=%d\n", id, rows)
	return nil
}
