package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"sync"
	"time"

	"github.com/duckpanel/duckpanel-go"
	"github.com/duckpanel/duckpanel-go/internal"
)

func main() {
	out := json.NewEncoder(os.Stdout)
	hello := map[string]any{
		"sdk": duckpanel.SDKName, "version": duckpanel.Version, "contract": "1.3",
		"capabilities": []string{"storage", "sync_storage", "gzip", "exceptions", "instances", "await_flush", "release_on_events", "session_start", "screen_on_events", "groups"},
		"skips": map[string]string{
			"C-PLAT-1":  "Headless Go has no device metadata APIs.",
			"C-PLAT-5":  "Go applications have no guaranteed package version.",
			"C-PLAT-8":  "Headless Go has no background notifications.",
			"C-PLAT-9":  "Go has no browser page lifecycle.",
			"C-PLAT-11": "Go has no global uncaught-error hook; the deferred Recover helper is covered by the SDK's own tests.",
			"C-PLAT-12": "Go has no console hook.",
			"C-PLAT-13": "Go has no browser location or engine editor.",
		},
	}
	if err := out.Encode(map[string]any{"hello": hello}); err != nil {
		return
	}
	var now time.Duration
	internal.Clock = func() time.Duration { return now }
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
		value, err := c.execute(&now)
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
	Name, Path, Route        string
	Unhandled                bool
	AdvanceMS                float64 `json:"advance_ms"`
	Endpoint                 any
	ID                       int
	Cmd, Key, Event, Message string
	UserID                   string `json:"user_id"`
	Type                     string
	GroupID                  *string `json:"group_id"`
	Props                    json.RawMessage
	Context                  map[string]any
	Options                  struct {
		Performance           map[string]bool
		PerformanceSampleRate json.RawMessage `json:"performance_sample_rate"`
		Endpoint              string
		FlushAt               *int   `json:"flush_at"`
		Interval              *int   `json:"flush_interval_ms"`
		Limit                 *int   `json:"max_queued_events"`
		OptOut                bool   `json:"opt_out_by_default"`
		AppVersion            string `json:"app_version"`
		UpdateID              string `json:"update_id"`
		Environment, Release  string
		TTL                   any
	}
	TTL    any
	TimeMS int64 `json:"time_ms"`
}

func (c command) execute(now *time.Duration) (any, error) {
	o := c.Options
	var props map[string]any
	if len(c.Props) > 0 {
		if err := json.Unmarshal(c.Props, &props); err != nil {
			if c.Cmd != "group" {
				return nil, err
			}
			// The adapter stands in for the Go compiler, which rejects non-map properties.
			internal.DefaultLogger("duckpanel: group properties must be an object")
			return nil, nil
		}
	}
	switch c.Cmd {
	case "group":
		if c.GroupID == nil {
			duckpanel.ForgetGroup(c.Type)
		} else {
			duckpanel.Group(c.Type, *c.GroupID, props)
		}
	case "endpoint":
		base := internal.ResolveEndpoint(c.Endpoint, internal.DefaultLogger)
		if base == "" {
			return nil, nil
		}
		return base, nil
	case "init":
		opts := []duckpanel.Option{
			duckpanel.WithStorageDirectory(os.Getenv("DUCKPANEL_CONFORMANCE_STATE_DIR")),
			duckpanel.WithEndpoint(o.Endpoint),
			duckpanel.WithOptOutByDefault(o.OptOut), duckpanel.WithTTL(o.TTL),
			duckpanel.WithUpdateID(o.UpdateID),
			duckpanel.WithRelease(o.Release), duckpanel.WithAppVersion(o.AppVersion),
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
		if o.Performance != nil {
			opts = append(opts, duckpanel.WithPerformance(o.Performance))
		}
		if o.PerformanceSampleRate != nil {
			rate := math.NaN()
			// JSON null leaves a float unchanged. Other invalid values also use NaN.
			if err := json.Unmarshal(o.PerformanceSampleRate, &rate); err != nil {
				rate = math.NaN()
			}
			opts = append(opts, duckpanel.WithPerformanceSampleRate(rate))
		}
		duckpanel.Init(c.Key, opts...)
	case "clock":
		*now += time.Duration(c.AdvanceMS * float64(time.Millisecond))
	case "time":
		duckpanel.Time(c.Name)
	case "time_end":
		duckpanel.TimeEnd(c.Name, props)
	case "screen":
		duckpanel.Screen(c.Name)
	case "route":
		duckpanel.Screen(duckpanel.RouteName(c.Path))
	case "route_name":
		return duckpanel.RouteName(c.Route), nil
	case "track":
		duckpanel.Track(c.Event, props, duckpanel.WithTTL(o.TTL))
	case "identify":
		duckpanel.Identify(c.UserID)
	case "set":
		duckpanel.SetUserProperties(props)
	case "set_once":
		duckpanel.SetOnce(props)
	case "add":
		for k, v := range props {
			n, ok := v.(float64)
			if !ok {
				return nil, errors.New("expected numeric increment")
			}
			duckpanel.Increment(k, n)
		}
	case "register":
		duckpanel.Register(props)
	case "reset":
		duckpanel.Reset()
	case "opt_out":
		duckpanel.OptOut()
	case "opt_in":
		duckpanel.OptIn()
	case "has_opted_out":
		return duckpanel.HasOptedOut(), nil
	case "capture_error":
		if c.Unhandled {
			func() {
				defer func() { _ = recover() }()
				func() {
					defer duckpanel.Recover()
					panic(errors.New(c.Message))
				}()
			}()
		} else {
			duckpanel.CaptureError(errors.New(c.Message), c.Context)
		}
	case "flush", "background":
		return nil, duckpanel.Flush(context.Background())
	case "close":
		return nil, duckpanel.Close(context.Background())
	case "ttl_days":
		// The protocol requests the raw conversion, before init or event limits.
		if ttl, ok := internal.ParseTTL(c.TTL); ok {
			return ttl.DaysAt(time.UnixMilli(c.TimeMS)), nil
		}
	default:
		return nil, errors.New("unknown command: " + c.Cmd)
	}
	return nil, nil
}
