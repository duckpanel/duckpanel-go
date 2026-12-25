package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/duckpanel/duckpanel-go"
	"github.com/duckpanel/duckpanel-go/internal"
)

func main() {
	out := json.NewEncoder(os.Stdout)
	hello := map[string]any{
		"sdk": duckpanel.SDKName, "version": duckpanel.Version, "contract": "1.3",
		"capabilities": []string{"server", "context", "exceptions", "gzip", "instances", "await_flush", "release_on_events", "groups"},
		"skips":        map[string]string{},
	}
	if err := out.Encode(map[string]any{"hello": hello}); err != nil {
		return
	}
	a := adapter{
		handles: make(map[string]*duckpanel.ServerContext),
		timers:  make(map[string]*duckpanel.Timer),
	}
	internal.Clock = func() time.Duration { return a.now }
	in := json.NewDecoder(os.Stdin)
	var mu sync.Mutex
	send := func(line map[string]any) error {
		mu.Lock()
		defer mu.Unlock()
		return out.Encode(line)
	}
	internal.DefaultLogger = func(s string) { _ = send(map[string]any{"warning": s}) }
	for {
		var c command
		if in.Decode(&c) != nil {
			return
		}
		value, err := a.execute(c)
		reply := map[string]any{"id": c.ID, "ok": err == nil}
		if err != nil {
			reply["error"] = err.Error()
		} else {
			reply["value"] = value
		}
		if send(reply) != nil || c.Cmd == "close" {
			return
		}
	}
}

type command struct {
	Endpoint                 any
	ID                       int
	Cmd, Key, Event, Message string
	Type                     string
	GroupID                  string `json:"group_id"`
	Name, Timer              string
	AdvanceMS                float64         `json:"advance_ms"`
	DistinctID               json.RawMessage `json:"distinct_id"`
	Props                    map[string]any
	Context                  any
	Options                  struct {
		Endpoint             string
		FlushAt              *int `json:"flush_at"`
		Interval             *int `json:"flush_interval_ms"`
		Limit                *int `json:"max_queued_events"`
		Shutdown             *int `json:"shutdown_timeout_ms"`
		Groups               json.RawMessage
		DefaultProps         map[string]any `json:"default_props"`
		Time                 *int64
		UpdateID             string `json:"update_id"`
		Environment, Release string
		TTL                  any
	}
	TTL    any
	TimeMS int64 `json:"time_ms"`
}

type adapter struct {
	now     time.Duration
	timers  map[string]*duckpanel.Timer
	client  *duckpanel.ServerClient
	handles map[string]*duckpanel.ServerContext
}

func (a *adapter) execute(c command) (any, error) {
	o := c.Options
	switch c.Cmd {
	case "ttl_days":
		if ttl, ok := internal.ParseTTL(c.TTL); ok {
			return ttl.DaysAt(time.UnixMilli(c.TimeMS)), nil
		}
		return nil, nil
	case "endpoint":
		base := internal.ResolveEndpoint(c.Endpoint, internal.DefaultLogger)
		if base == "" {
			return nil, nil
		}
		return base, nil
	case "init":
		if a.client != nil {
			internal.DefaultLogger("duckpanel: duplicate init ignored")
			return nil, nil
		}
		opts := []duckpanel.Option{
			duckpanel.WithDefaultProps(o.DefaultProps),
			duckpanel.WithEndpoint(o.Endpoint),
			duckpanel.WithTTL(o.TTL),
			duckpanel.WithUpdateID(o.UpdateID),
			duckpanel.WithRelease(o.Release),
		}
		if o.Environment != "" {
			opts = append(opts, duckpanel.WithEnvironment(o.Environment))
		}
		if o.FlushAt != nil {
			opts = append(opts, duckpanel.WithFlushAt(*o.FlushAt))
		}
		if o.Interval != nil {
			opts = append(opts, duckpanel.WithFlushInterval(time.Duration(*o.Interval)*time.Millisecond))
		}
		if o.Limit != nil {
			opts = append(opts, duckpanel.WithMaxQueuedEvents(*o.Limit))
		}
		if o.Shutdown != nil {
			opts = append(opts, duckpanel.WithShutdownTimeout(time.Duration(*o.Shutdown)*time.Millisecond))
		}
		a.client = duckpanel.NewServerClient(c.Key, opts...)
		return nil, nil
	case "close":
		if a.client == nil {
			return nil, nil
		}
	case "track", "group", "set", "set_once", "add", "context", "capture_error", "flush", "shutdown", "clock", "time", "time_end":
	default:
		return nil, errors.New("unsupported command: " + c.Cmd)
	}
	if a.client == nil {
		internal.DefaultLogger("duckpanel: call before init ignored")
		return nil, nil
	}
	switch c.Cmd {
	case "clock":
		a.now += time.Duration(c.AdvanceMS * float64(time.Millisecond))
		return nil, nil
	case "time_end":
		timer, ok := a.timers[c.Timer]
		if !ok {
			return nil, errors.New("unknown timer")
		}
		timer.End(c.Props)
		return nil, nil
	case "shutdown", "close":
		// The protocol acknowledges completion even when the SDK warns about undelivered events.
		_ = a.client.Shutdown(context.Background())
		return nil, nil
	case "flush":
		return nil, a.client.Flush(context.Background())
	}

	// Only an absent ID means no override. JSON null, like any other
	// non-string, must reach SDK validation even for capture_error.
	var id any
	if c.DistinctID != nil {
		if err := json.Unmarshal(c.DistinctID, &id); err != nil {
			return nil, err
		}
		if id == nil {
			id = c.DistinctID
		}
	}
	if c.Cmd == "context" {
		key := internal.UUID()
		a.handles[key] = a.client.Context(id, c.Props)
		return key, nil
	}
	var h *duckpanel.ServerContext
	if key, ok := c.Context.(string); ok {
		h = a.handles[key]
		if h == nil {
			return nil, errors.New("unknown context")
		}
	}
	if c.Cmd == "capture_error" {
		data, _ := c.Context.(map[string]any)
		opts := duckpanel.ServerErrorOptions{DistinctID: id, Context: data}
		err := errors.New(c.Message)
		if h != nil {
			h.CaptureError(err, opts)
		} else {
			a.client.CaptureError(err, opts)
		}
		return nil, nil
	}
	if h != nil && c.DistinctID != nil {
		h = h.WithDistinctID(id)
	}
	switch c.Cmd {
	case "time":
		key := internal.UUID()
		if h != nil {
			a.timers[key] = h.Time(c.Name)
		} else {
			a.timers[key] = a.client.Time(id, c.Name)
		}
		return key, nil
	case "track":
		opts := []duckpanel.TrackOption{duckpanel.WithTTL(o.TTL)}
		if o.Groups != nil && string(o.Groups) != "null" {
			var groups map[string]string
			if json.Unmarshal(o.Groups, &groups) != nil {
				// Use a deliberately invalid map so the SDK warns when map[string]string cannot represent the value.
				groups = map[string]string{"": ""}
			}
			opts = append(opts, duckpanel.WithGroups(groups))
		}
		if o.Time != nil {
			opts = append(opts, duckpanel.WithTime(*o.Time))
		}
		if h != nil {
			h.Track(c.Event, c.Props, opts...)
		} else {
			a.client.Track(id, c.Event, c.Props, opts...)
		}
	case "group":
		if h != nil {
			h.Group(c.Type, c.GroupID, c.Props)
		} else {
			a.client.Group(id, c.Type, c.GroupID, c.Props)
		}
	case "set":
		if h != nil {
			h.SetUserProperties(c.Props)
		} else {
			a.client.SetUserProperties(id, c.Props)
		}
	case "set_once":
		if h != nil {
			h.SetOnce(c.Props)
		} else {
			a.client.SetOnce(id, c.Props)
		}
	case "add":
		keys := make([]string, 0, len(c.Props))
		for k, v := range c.Props {
			if _, ok := v.(float64); !ok {
				return nil, errors.New("expected numeric increment")
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if h != nil {
				h.Increment(k, c.Props[k].(float64))
			} else {
				a.client.Increment(id, k, c.Props[k].(float64))
			}
		}
	}
	return nil, nil
}
