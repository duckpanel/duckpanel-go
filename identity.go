package duckpanel

import (
	"context"
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/duckpanel/duckpanel-go/internal"
)

type crumb struct {
	Time    int64           `json:"t"`
	Kind    string          `json:"kind"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (w *worker) remember(e internal.Event, props map[string]any) {
	c := crumb{Time: e.Time, Kind: "event", Message: e.Event}
	if len(props) > 0 {
		var merged map[string]json.RawMessage
		if json.Unmarshal(e.Props, &merged) == nil {
			for key := range merged {
				if _, ok := props[key]; !ok {
					delete(merged, key)
				}
			}
			c.Data, _ = json.Marshal(merged)
		}
	}
	c.fit()
	w.appendCrumb(c)
}

func (w *worker) appendCrumb(c crumb) {
	if len(w.trail) == 100 {
		copy(w.trail, w.trail[1:])
		w.trail = w.trail[:99]
	}
	w.trail = append(w.trail, c)
}

func (w *worker) distinctID() string {
	if w.User != "" {
		return w.User
	}
	return w.Anonymous
}

func (w *worker) sessionAt(now time.Time) string {
	if now.Sub(w.lastTrack) > 30*time.Minute {
		return internal.UUID()
	}
	return w.session
}

func filterProps[T any](props map[string]T, warn internal.Logger) map[string]any {
	if props == nil {
		return nil
	}
	out := make(map[string]any, len(props))
	for k, v := range props {
		switch k {
		case "$session_start", "$groups", "$referrer_host", "$utm_source", "$utm_medium", "$utm_campaign", "$utm_term", "$utm_content":
			if warn != nil {
				warn("duckpanel: " + k + " is reserved by the SDK; property dropped")
			}
		default:
			out[k] = v
		}
	}
	return out
}

func (w *worker) sessionProps(session string) map[string]any {
	p := map[string]any{"$session_id": session}
	if session != w.marked {
		p["$session_start"] = true
	}
	return p
}

func (w *worker) track(name string, props map[string]any, ttl any) {
	if w.out() {
		return
	}
	w.queueTrack(name, props, ttl, nil)
}

// A non-nil replacement is the proposed account map for an SDK group update.
func (w *worker) queueTrack(name string, props map[string]any, ttl any, replacement map[string]string) {
	now := w.now()
	session := w.sessionAt(now)
	props = filterProps(props, w.warn)
	super := filterProps(w.Super, nil)
	var screen map[string]any
	if w.screen != "" {
		screen = map[string]any{"$screen_name": w.screen}
	}
	sdk := w.sessionProps(session)
	groups := w.Groups
	if replacement != nil {
		groups = replacement
	}
	if len(groups) > 0 {
		sdk["$groups"] = groups
	}
	layers := []map[string]any{super, w.auto, w.releaseFields, screen, sdk, props}
	var raw json.RawMessage
	if replacement != nil {
		raw = internal.ValidateProps(w.warn, layers...)
		if raw == nil {
			return
		}
		w.Groups = replacement
		w.save()
	} else {
		raw = internal.ValidateTrack(name, w.warn, layers...)
		if raw == nil {
			w.Dropped++
			w.save()
			return
		}
	}
	w.session, w.lastTrack = session, now
	e := internal.Event{Event: name, Time: now.UnixMilli(), DistinctID: w.distinctID(), Props: raw, TTLDays: w.defaultTTL.ForEvent(name, now, ttl, w.warn)}
	w.remember(e, props)
	w.enqueue(e)
	w.marked = session
}

func (c *Client) Identify(id string) {
	_ = c.call(context.Background(), func(w *worker) {
		if w.out() {
			return
		}
		if id == "" || !utf8.ValidString(id) {
			w.warn("duckpanel: identify needs a valid user ID, ignored")
			return
		}
		if id == w.distinctID() {
			return
		}
		w.User = id
		w.track("$identify", map[string]any{"$anon_distinct_id": w.Anonymous}, nil)
	})
}

func (c *Client) Register(props map[string]any) {
	_ = c.call(context.Background(), func(w *worker) {
		if w.out() {
			return
		}
		raw := internal.ValidateTrack("register", w.warn, filterProps(props, w.warn))
		if raw == nil {
			return
		}
		if err := json.Unmarshal(raw, &w.Super); err == nil {
			w.save()
		}
	})
}

func (c *Client) SetUserProperties(props map[string]any) {
	c.Track("$set", map[string]any{"$set": props})
}
func (c *Client) SetOnce(props map[string]any) {
	c.Track("$set_once", map[string]any{"$set_once": props})
}
func (c *Client) Increment(name string, by ...float64) {
	amount := 1.0
	if len(by) > 0 {
		amount = by[0]
	}
	c.Track("$add", map[string]any{"$add": map[string]any{name: amount}})
}

func (c *Client) Reset() {
	_ = c.call(context.Background(), func(w *worker) {
		w.User = ""
		w.Anonymous = internal.UUID()
		w.Super = nil
		w.Groups = nil
		w.session = internal.UUID()
		w.lastTrack = w.now()
		w.generation++
		w.trail = nil
		w.save()
	})
}

func (w *worker) out() bool {
	if w.OptedOut != nil {
		return *w.OptedOut
	}
	return w.outByDefault
}

func (c *Client) consent(out bool) {
	_ = c.call(context.Background(), func(w *worker) {
		w.OptedOut = &out
		if out {
			w.Queue = internal.Queue{}
			clear(w.timers)
		}
		w.generation++
		w.trail = nil
		w.save()
	})
}
func (c *Client) OptIn()  { c.consent(false) }
func (c *Client) OptOut() { c.consent(true) }
func (c *Client) HasOptedOut() bool {
	var out bool
	_ = c.call(context.Background(), func(w *worker) { out = w.out() })
	return out
}

func Identify(id string)                     { singleton.Load().Identify(id) }
func Register(props map[string]any)          { singleton.Load().Register(props) }
func SetUserProperties(props map[string]any) { singleton.Load().SetUserProperties(props) }
func SetOnce(props map[string]any)           { singleton.Load().SetOnce(props) }
func Increment(name string, by ...float64)   { singleton.Load().Increment(name, by...) }
func Reset()                                 { singleton.Load().Reset() }
func OptIn()                                 { singleton.Load().OptIn() }
func OptOut()                                { singleton.Load().OptOut() }
func HasOptedOut() bool                      { return singleton.Load().HasOptedOut() }
