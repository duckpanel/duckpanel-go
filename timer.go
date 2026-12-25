package duckpanel

import (
	"context"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/duckpanel/duckpanel-go/internal"
)

// Timer measures a single server operation.
type Timer struct {
	client   *ServerClient
	id, name string
	start    time.Duration
	ended    atomic.Bool
}

// Time starts a timer for id, returning nil if the request is invalid.
func (c *ServerClient) Time(id any, name string) *Timer {
	return ServerContext{client: c, id: id}.Time(name)
}

// Time starts a timer for the context's distinct ID without inheriting its properties.
func (h ServerContext) Time(name string) *Timer {
	if h.client == nil {
		internal.DefaultLogger("duckpanel: call before init")
		return nil
	}
	id := h.identity()
	if id == "" {
		return nil
	}
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 255 {
		h.client.cfg.warn("duckpanel: timer name must contain 1 to 255 characters")
		return nil
	}
	return &Timer{client: h.client, id: id, name: name, start: internal.Clock()}
}

// End records the elapsed milliseconds once. A nil timer does nothing.
func (t *Timer) End(props map[string]any) {
	if t == nil || t.client == nil {
		return
	}
	if t.ended.Swap(true) {
		t.client.cfg.warn("duckpanel: timer already ended")
		return
	}
	if t.client.stopped() {
		return
	}
	elapsed := (internal.Clock() - t.start).Round(time.Millisecond)
	_ = t.client.client.call(context.Background(), func(w *worker) {
		now := w.now()
		if elapsed > 24*time.Hour {
			w.warn("duckpanel: timer exceeds 24 hours; event dropped")
			w.Dropped++
			return
		}
		props = filterProps(props, w.warn)
		for key := range props {
			if strings.HasPrefix(key, "$") {
				w.warn("duckpanel: timer property starts with $; event dropped")
				w.Dropped++
				return
			}
		}
		raw := internal.ValidateProps(w.warn, w.auto, w.releaseFields, props, map[string]any{"$name": t.name, "$duration_ms": elapsed.Milliseconds()})
		if raw == nil {
			w.Dropped++
			return
		}
		w.enqueue(internal.Event{Event: "$timing", Time: now.UnixMilli(), DistinctID: t.id, Props: raw, TTLDays: w.defaultTTL.ForEvent("$timing", now, nil, w.warn)})
	})
}
