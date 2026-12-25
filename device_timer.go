package duckpanel

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/duckpanel/duckpanel-go/internal"
)

// Time starts or restarts a named device timer.
func (c *Client) Time(name string) {
	start := internal.Clock()
	_ = c.call(context.Background(), func(w *worker) {
		if w.out() {
			return
		}
		if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 255 {
			w.warn("duckpanel: timer name must contain 1 to 255 characters")
			return
		}
		if _, ok := w.timers[name]; ok {
			w.warn("duckpanel: timer " + name + " restarted")
		} else if len(w.timers) >= 100 {
			w.warn("duckpanel: too many timers")
			return
		}
		w.timers[name] = start
	})
}

// TimeEnd stops a named timer and records its duration in milliseconds.
func (c *Client) TimeEnd(name string, props map[string]any) {
	end := internal.Clock()
	_ = c.call(context.Background(), func(w *worker) {
		if w.out() {
			return
		}
		start, ok := w.timers[name]
		if !ok {
			w.warn("duckpanel: timer " + name + " not running")
			return
		}
		delete(w.timers, name)
		elapsed := (end - start).Round(time.Millisecond)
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
		now := w.now()
		session := w.sessionAt(now)
		base := w.sessionProps(session)
		for _, key := range []string{"$platform", "$os", "$os_version", "$app_version"} {
			if v, ok := w.auto[key]; ok {
				base[key] = v
			}
		}
		raw := internal.ValidateProps(w.warn, base, w.releaseFields, props, map[string]any{"$name": name, "$duration_ms": elapsed.Milliseconds()})
		if raw == nil {
			w.Dropped++
			return
		}
		w.session, w.lastTrack = session, now
		w.enqueue(internal.Event{Event: "$timing", Time: now.UnixMilli(), DistinctID: w.distinctID(), Props: raw, TTLDays: w.defaultTTL.ForEvent("$timing", now, nil, w.warn)})
		w.marked = session
	})
}

func Time(name string)                          { singleton.Load().Time(name) }
func TimeEnd(name string, props map[string]any) { singleton.Load().TimeEnd(name, props) }
