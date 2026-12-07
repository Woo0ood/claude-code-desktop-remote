package main

import (
	"fmt"
	"net"
	"strconv"

	"ccdr/internal/config"
)

// applyPorts replaces only the port of the client and control page addresses; 0 keeps the configured one.
// Flags win over the environment and settings.json because they are applied after config.Load.
func applyPorts(cfg *config.Config, client, admin int) error {
	if client != 0 && admin != 0 && client == admin {
		return fmt.Errorf("--client-port and --admin-port must differ (both %d)", client)
	}
	for _, p := range []struct {
		flag string
		port int
		addr *string
	}{{"--client-port", client, &cfg.AppAddr}, {"--admin-port", admin, &cfg.AdminAddr}} {
		if p.port == 0 {
			continue
		}
		if p.port < 1 || p.port > 65535 {
			return fmt.Errorf("%s %d must be from 1 to 65535", p.flag, p.port)
		}
		host, _, err := net.SplitHostPort(*p.addr)
		if err != nil {
			return fmt.Errorf("%s: configured address %q has no port to replace", p.flag, *p.addr)
		}
		*p.addr = net.JoinHostPort(host, strconv.Itoa(p.port))
	}
	return nil
}
