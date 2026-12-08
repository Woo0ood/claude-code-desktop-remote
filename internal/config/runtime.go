package config

import "sync"

// Runtime holds the settings that may change while ccdr runs. Readers on the
// phone and desktop paths read it on every use, so a save takes effect at once.
type Runtime struct {
	mu            sync.RWMutex
	idleGate      int
	newSession    NewSessionDefaults
	publicURL     string
	cli           CLISettings
	importChanges chan struct{}
}

func NewRuntime(cfg *Config) *Runtime {
	return &Runtime{idleGate: cfg.IdleGateSeconds, newSession: cfg.NewSession, publicURL: cfg.PublicURL,
		cli: cfg.CLI, importChanges: make(chan struct{}, 1)}
}

func (r *Runtime) CLI() CLISettings {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cli
}

func (r *Runtime) SetCLI(cli CLISettings) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setCLI(cli)
}

func (r *Runtime) setCLI(cli CLISettings) {
	changed := cli.ImportSDKSessions != r.cli.ImportSDKSessions
	r.cli = cli
	if changed {
		select {
		case r.importChanges <- struct{}{}:
		default:
		}
	}
}

type CLIPatch struct {
	Command           *string `json:"command"`
	IdleMinutes       *int    `json:"idleMinutes"`
	ImportSDKSessions *bool   `json:"importSdkSessions"`
	AutoContinue      *bool   `json:"autoContinue"`
}

// SaveAdminSettings keeps the file merge and the corresponding live CLI
// setting changes in the same order across the control page and client.
func (r *Runtime) SaveAdminSettings(home string, patch map[string]any, publicURL *string, cli *CLIPatch) error {
	if cli == nil {
		return SaveAdminSettings(home, patch, publicURL, nil)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.cli
	fields := map[string]any{}
	if cli.Command != nil {
		next.Command = *cli.Command
		fields["command"] = next.Command
	}
	if cli.IdleMinutes != nil {
		next.IdleMinutes = *cli.IdleMinutes
		fields["idleMinutes"] = next.IdleMinutes
	}
	if cli.ImportSDKSessions != nil {
		next.ImportSDKSessions = *cli.ImportSDKSessions
		fields["importSdkSessions"] = next.ImportSDKSessions
	}
	if cli.AutoContinue != nil {
		next.AutoContinue = *cli.AutoContinue
		fields["autoContinue"] = next.AutoContinue
	}
	if err := SaveAdminSettings(home, patch, publicURL, fields); err != nil {
		return err
	}
	r.setCLI(next)
	return nil
}

// CLIImportChanges wakes the import worker when the saved filter changes.
func (r *Runtime) CLIImportChanges() <-chan struct{} { return r.importChanges }

func (r *Runtime) IdleGateSeconds() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.idleGate
}

func (r *Runtime) SetIdleGateSeconds(seconds int) {
	r.mu.Lock()
	r.idleGate = seconds
	r.mu.Unlock()
}

func (r *Runtime) NewSession() NewSessionDefaults {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.newSession
}

func (r *Runtime) SetNewSession(defaults NewSessionDefaults) {
	r.mu.Lock()
	r.newSession = defaults
	r.mu.Unlock()
}

func (r *Runtime) PublicURL() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.publicURL
}

func (r *Runtime) SetPublicURL(publicURL string) {
	r.mu.Lock()
	r.publicURL = publicURL
	r.mu.Unlock()
}
