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
	changed := cli.ImportSDKSessions != r.cli.ImportSDKSessions
	r.cli = cli
	r.mu.Unlock()
	if changed {
		select {
		case r.importChanges <- struct{}{}:
		default:
		}
	}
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
