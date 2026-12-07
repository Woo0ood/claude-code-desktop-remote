// Command ccdr is the server that lets a phone use Claude Desktop on this computer.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/config"
)

// version is set at build time: -ldflags "-X main.version=<git describe>".
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	showProbe := flag.Bool("probe", false, "report the Claude chat window ID and sidebar row count")
	cdpPort := flag.Int("cdp-port", 0, "override the local Claude debugger port for --probe")
	clientPort := flag.Int("client-port", 0, "port for the client (default from settings, 8790)")
	adminPort := flag.Int("admin-port", 0, "port for the control page, always on 127.0.0.1 (default from settings, 8791)")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	if *showProbe {
		if err := probeWithSettings(*cdpPort); err != nil {
			fmt.Fprintln(os.Stderr, "ccdr:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(*clientPort, *adminPort); err != nil {
		fmt.Fprintln(os.Stderr, "ccdr:", err)
		os.Exit(1)
	}
}

func probeWithSettings(port int) error {
	overridden := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "cdp-port" {
			overridden = true
		}
	})
	if !overridden {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		port = cfg.CDPPort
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
