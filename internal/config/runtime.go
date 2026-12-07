package config

import "sync"

// Runtime holds the settings that may change while ccdr runs. Readers on the
// phone and desktop paths read it on every use, so a save takes effect at once.
type Runtime struct {
	mu         sync.RWMutex
	idleGate   int
	newSession NewSessionDefaults
}

func NewRuntime(cfg *Config) *Runtime {
	return &Runtime{idleGate: cfg.IdleGateSeconds, newSession: cfg.NewSession}
}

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
