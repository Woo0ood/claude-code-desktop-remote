package main

import (
	"flag"
	"testing"

	"ccdr/internal/config"
)

func TestBackendFlagPrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CCDR_HOME", home)
	if err := config.SaveSettings(home, map[string]any{"backend": "desktop"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CCDR_BACKEND", "cli")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "cli"},
		{[]string{"--backend", "desktop"}, "desktop"},
		{[]string{"--backend=cli"}, "cli"},
		{[]string{"--backend="}, ""},
		{[]string{"--backend=unknown"}, ""},
	} {
		flags := flag.NewFlagSet("ccdr", flag.ContinueOnError)
		selected := backendFlag(flags)
		if err := flags.Parse(tc.args); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.LoadWithBackend(selected())
		if tc.want == "" {
			if err == nil {
				t.Fatalf("accepted invalid arguments %v", tc.args)
			}
		} else if err != nil || cfg.Backend != tc.want {
			t.Fatalf("arguments %v: backend config = %+v, %v", tc.args, cfg, err)
		}
	}
}
