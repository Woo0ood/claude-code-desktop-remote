package clihost

import (
	"cmp"
	"context"
	"slices"
	"time"
)

type contextCategory struct {
	Name   string  `json:"name"`
	Tokens float64 `json:"tokens"`
}

type contextUsage struct {
	Used        float64           `json:"used"`
	Limit       float64           `json:"limit"`
	Breakdown   []contextCategory `json:"breakdown"`
	AutoCompact bool              `json:"autoCompact"`
}

func (m *Manager) contextUsage(ctx context.Context, id string) *contextUsage {
	s := m.session(id)
	if s == nil {
		return nil
	}
	m.mu.Lock()
	p, cached := s.proc, s.record.ContextUsage
	m.mu.Unlock()
	if p == nil || p.stopping() {
		return cached
	}
	var reply struct {
		TotalTokens          *float64
		RawMaxTokens         float64
		IsAutoCompactEnabled bool
		Categories           []struct {
			contextCategory
			Kind string
		}
	}
	err := p.control(ctx, controlTimeout, map[string]any{"subtype": "get_context_usage"}, &reply)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil || s.proc != p || reply.TotalTokens == nil || *reply.TotalTokens < 0 || reply.RawMaxTokens <= 0 {
		return s.record.ContextUsage
	}
	usage := &contextUsage{
		Used: *reply.TotalTokens, Limit: reply.RawMaxTokens, AutoCompact: reply.IsAutoCompactEnabled,
		Breakdown: []contextCategory{},
	}
	for _, c := range reply.Categories {
		if c.Kind == "used" && c.Name != "" && c.Tokens > 0 {
			usage.Breakdown = append(usage.Breakdown, c.contextCategory)
		}
	}
	slices.SortStableFunc(usage.Breakdown, func(a, b contextCategory) int { return cmp.Compare(b.Tokens, a.Tokens) })
	usage.Breakdown = slices.Clip(usage.Breakdown[:min(len(usage.Breakdown), 6)])
	r := s.record
	r.ContextUsage = usage
	m.logRecord(s, r)
	return usage
}

type planWindow struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Percent  float64 `json:"percent"`
	ResetsAt *string `json:"resetsAt"`
}

var planWindows = [...]planWindow{
	{ID: "five_hour", Label: "5-hour"},
	{ID: "seven_day", Label: "Weekly (all models)"},
}

type planRate struct {
	Utilization        *float64 `json:"utilization"`
	UtilizationPrecise *float64 `json:"utilization_precise"`
	ResetsAt           string   `json:"resets_at"`
}

type planRates struct {
	FiveHour *planRate `json:"five_hour"`
	SevenDay *planRate `json:"seven_day"`
}

type rateLimitInfo struct {
	Type        string   `json:"rateLimitType"`
	Utilization *float64 `json:"utilization"`
	ResetsAt    int64    `json:"resetsAt"`
}

func (m *Manager) cachePlanRate(window planWindow, rate *planRate) {
	if rate == nil {
		return
	}
	percent := cmp.Or(rate.UtilizationPrecise, rate.Utilization)
	if percent == nil || *percent < 0 || *percent > 100 {
		return
	}
	window.Percent = *percent
	if _, err := time.Parse(time.RFC3339Nano, rate.ResetsAt); err == nil {
		window.ResetsAt = &rate.ResetsAt
	}
	m.planLimits[window.ID] = window
}

func (m *Manager) cachePlanRates(rates planRates) {
	m.cachePlanRate(planWindows[0], rates.FiveHour)
	m.cachePlanRate(planWindows[1], rates.SevenDay)
}

// A stream event may update quota data once get_usage has confirmed a plan.
func (m *Manager) refreshPlanLimits(e event) {
	if m.planLimits == nil {
		return
	}
	m.cachePlanRates(e.RateLimits)
	if e.RateLimit.Utilization == nil {
		return
	}
	for _, window := range planWindows {
		if e.RateLimit.Type == window.ID {
			percent := *e.RateLimit.Utilization * 100
			rate := planRate{Utilization: &percent}
			if e.RateLimit.ResetsAt > 0 {
				rate.ResetsAt = time.Unix(e.RateLimit.ResetsAt, 0).UTC().Format(time.RFC3339)
			}
			m.cachePlanRate(window, &rate)
			break
		}
	}
}

func (m *Manager) readPlanUsage(ctx context.Context) any {
	m.mu.Lock()
	var live *liveSession
	for _, s := range m.records {
		if s.proc != nil && !s.proc.stopping() && (live == nil || s.lastActivity.After(live.lastActivity)) {
			live = s
		}
	}
	var p *process
	if live != nil {
		p = live.proc
	}
	m.mu.Unlock()
	if p != nil {
		var reply struct {
			Available *bool     `json:"rate_limits_available"`
			Rates     planRates `json:"rate_limits"`
		}
		if p.control(ctx, controlTimeout, map[string]any{"subtype": "get_usage"}, &reply) == nil && reply.Available != nil {
			m.mu.Lock()
			if live.proc == p {
				m.planLimits = nil
				if *reply.Available {
					m.planLimits = make(map[string]planWindow, len(planWindows))
					m.cachePlanRates(reply.Rates)
				}
			}
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	windows := make([]planWindow, 0, len(planWindows))
	for _, window := range planWindows {
		if cached, ok := m.planLimits[window.ID]; ok {
			windows = append(windows, cached)
		}
	}
	return struct {
		Windows []planWindow `json:"windows"`
	}{windows}
}
