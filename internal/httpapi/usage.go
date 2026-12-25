package httpapi

import (
	"context"
	"net/http"
	"sync"
	"time"
)

const (
	planTTL              = 60 * time.Second
	discoveryReadTimeout = 25 * time.Second // Covers the debugger's connection and evaluation budgets.
)

type contextUsageResult struct {
	Used        float64 `json:"used"`
	Limit       float64 `json:"limit"`
	AutoCompact bool    `json:"autoCompact"`
	Threshold   float64 `json:"threshold,omitempty"`
	Breakdown   []struct {
		Name   string  `json:"name"`
		Tokens float64 `json:"tokens"`
	} `json:"breakdown"`
}

func (d *DiscoveryAPI) contextUsage(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" || utf16Length(id) > 128 {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	var usage *contextUsageResult
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), discoveryReadTimeout)
	defer cancel()
	if err := d.desktop.Read(ctx, "contextUsage", "read_context_usage", &usage, id); err != nil {
		discoveryDesktopError(w, err)
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK      bool                `json:"ok"`
		Context *contextUsageResult `json:"context"`
	}{true, usage})
}

type planWindow struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Percent  float64 `json:"percent"`
	ResetsAt *string `json:"resetsAt"`
}

type planUsageResult struct {
	Windows     []planWindow `json:"windows"`
	ReadAt      int64        `json:"readAt,omitempty"`
	Unavailable string       `json:"unavailable,omitempty"`
}

type planCache struct {
	mu      sync.Mutex
	value   planUsageResult
	until   time.Time
	pending *planRead
}

type planRead struct {
	done  chan struct{}
	value planUsageResult
}

func (d *DiscoveryAPI) planUsage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	plan, ok := d.readPlan(ctx)
	if !ok {
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
		planUsageResult
	}{true, plan})
}

func (d *DiscoveryAPI) readPlan(ctx context.Context) (planUsageResult, bool) {
	cache := &d.plans
	cache.mu.Lock()
	if time.Now().Before(cache.until) {
		value := cache.value
		cache.mu.Unlock()
		return value, true
	}
	pending := cache.pending
	if pending == nil {
		pending = &planRead{done: make(chan struct{})}
		cache.pending = pending
		go d.fetchPlan(context.WithoutCancel(ctx), pending)
	}
	cache.mu.Unlock()

	select {
	case <-pending.done:
		return pending.value, true
	case <-ctx.Done():
		return planUsageResult{}, false
	}
}

func (d *DiscoveryAPI) fetchPlan(ctx context.Context, pending *planRead) {
	ctx, cancel := context.WithTimeout(ctx, discoveryReadTimeout)
	defer cancel()
	var plan planUsageResult
	if err := d.desktop.Read(ctx, "planUsage", "read_plan_usage", &plan); err != nil {
		plan = planUsageResult{Unavailable: "DESKTOP_UNAVAILABLE"}
	}
	if plan.Windows == nil {
		plan.Windows = []planWindow{}
	}
	now := time.Now()
	if plan.Unavailable == "" {
		plan.ReadAt = now.UnixMilli()
	}
	cache := &d.plans
	cache.mu.Lock()
	cache.value, cache.until = plan, now.Add(planTTL)
	cache.pending = nil
	pending.value = plan
	close(pending.done)
	cache.mu.Unlock()
}
