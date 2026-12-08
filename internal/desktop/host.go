package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
)

// Host answers page scripts without a Claude Desktop window.
type Host interface {
	Health(ctx context.Context) (Health, error)
	Script(ctx context.Context, name string, args ...any) (json.RawMessage, error)
}

// NewHostReader creates a reader that delegates to host.
func NewHostReader(host Host, logger *log.Logger) *Reader {
	reader := NewReader(0, logger)
	reader.host = host
	return reader
}

func (r *Reader) hostScript(ctx context.Context, capability, name string, out any, args ...any) error {
	// These host reads use local state even without an active backend connection.
	switch name {
	case "read_pending", "read_extras", "read_start_defaults", "read_commands":
		capability = ""
	}
	if capability != "" {
		health, err := r.host.Health(ctx)
		if err != nil {
			return err
		}
		if !health.Capabilities[capability] {
			return &InterfaceUnavailable{Name: capability}
		}
	}
	raw, err := r.host.Script(ctx, name, args...)
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode host script %q: %w", name, err)
	}
	return nil
}
