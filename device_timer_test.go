package duckpanel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/duckpanel/duckpanel-go/internal"
)

func TestDeviceTimerBeforeInit(t *testing.T) {
	old := internal.DefaultLogger
	t.Cleanup(func() { internal.DefaultLogger = old })
	var warnings []string
	internal.DefaultLogger = func(s string) { warnings = append(warnings, s) }
	Time("a")
	TimeEnd("a", nil)
	if len(warnings) != 2 || warnings[0] != "duckpanel: call before init" || warnings[1] != warnings[0] {
		t.Fatal(warnings)
	}
}

func TestDeviceTimer(t *testing.T) {
	old := internal.Clock
	t.Cleanup(func() { internal.Clock = old })
	var now time.Duration
	internal.Clock = func() time.Duration { return now }
	ep, ch := server(t, nil)
	var warnings []string
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), WithAppVersion("1"), WithTTL(map[string]any{"days": 7}), newFakeClock().option(), WithLogger(func(s string) { warnings = append(warnings, s) }))
	check := func(want string) {
		t.Helper()
		if len(warnings) != 1 || warnings[0] != "duckpanel: "+want {
			t.Fatalf("want %q, got %v", want, warnings)
		}
		warnings = nil
	}
	run := func(name string, d time.Duration, p map[string]any) { c.Time(name); now += d; c.TimeEnd(name, p) }
	run("checkout", 1234*time.Millisecond, map[string]any{"cart": 3})
	c.TimeEnd("missing", nil)
	check("timer missing not running")
	c.Time("a")
	now += 100 * time.Millisecond
	run("a", 50*time.Millisecond, nil)
	check("timer a restarted")
	c.TimeEnd("a", nil)
	check("timer a not running")
	for _, name := range []string{"", "\xff", strings.Repeat("a", 256)} {
		c.Time(name)
		check("timer name must contain 1 to 255 characters")
	}
	for i := range 100 {
		c.Time(fmt.Sprint("t", i))
	}
	c.Time("t100")
	check("too many timers")
	c.TimeEnd("t100", nil)
	check("timer t100 not running")
	c.TimeEnd("t0", nil)
	run("long", 24*time.Hour+time.Millisecond, nil)
	check("timer exceeds 24 hours; event dropped")
	run("day", 24*time.Hour, nil)
	run("down", 1400*time.Microsecond, nil)
	run("up", 2500*time.Microsecond, nil)
	c.Register(map[string]any{"plan": "pro", "$platform": "super"})
	run("props", 0, map[string]any{"x": 1})
	run("bad", 0, map[string]any{"$x": 1})
	check("timer property starts with $; event dropped")
	run("bad", 0, map[string]any{"x": strings.Repeat("a", 9000)})
	check("property value exceeds 8192 bytes; event dropped")
	want := map[string]any{"$name": "props", "$duration_ms": float64(0), "x": float64(1)}
	_ = c.call(context.Background(), func(w *worker) {
		if w.Dropped != 3 || w.session == "" {
			t.Error(w.Dropped, w.session)
		}
		want["$session_id"] = w.session
		for _, k := range []string{"$platform", "$os", "$os_version", "$app_version"} {
			if v, ok := w.auto[k]; ok {
				want[k] = v
			}
		}
	})
	c.CaptureError(errors.New("oops"), nil)
	finish(t, c)
	events := next(t, ch, time.Second).Events
	if len(events) != 8 || events[7].Event != "$error" || strings.Contains(string(events[7].Props), "$timing") {
		t.Fatal(events)
	}
	for i, name := range []string{"checkout", "a", "t0", "day", "down", "up", "props"} {
		e := events[i]
		var p map[string]any
		if err := json.Unmarshal(e.Props, &p); err != nil {
			t.Fatal(err)
		}
		if e.Event != "$timing" || e.TTLDays != 7 || p["$name"] != name || p["$duration_ms"] != []float64{1234, 50, 0, 86400000, 1, 3, 0}[i] || i == 0 && p["cart"] != float64(3) || name == "props" && !maps.Equal(p, want) {
			t.Fatal(i, e.Event, e.TTLDays, p)
		}
	}
}

func TestDeviceTimerConsent(t *testing.T) {
	ep, ch := server(t, nil)
	var warnings []string
	c := New("k&?", ep, newFakeClock().option(), WithStorageDirectory(t.TempDir()), WithLogger(func(s string) { warnings = append(warnings, s) }))
	c.Time("a")
	c.OptOut()
	c.Time("b")
	c.TimeEnd("missing", nil)
	c.OptIn()
	c.TimeEnd("a", nil)
	c.Time("a")
	c.Reset()
	c.OptIn()
	c.TimeEnd("a", nil)
	finish(t, c)
	c.TimeEnd("a", nil)
	if len(warnings) != 1 || warnings[0] != "duckpanel: timer a not running" {
		t.Fatal(warnings)
	}
	if events := next(t, ch, time.Second).Events; len(events) != 1 || events[0].Event != "$timing" {
		t.Fatal(events)
	}
}

func TestTimerReservedProperties(t *testing.T) {
	for _, kind := range []string{"device", "server"} {
		t.Run(kind, func(t *testing.T) {
			ep, ch := server(t, nil)
			var warnings []string
			logger := WithLogger(func(s string) { warnings = append(warnings, s) })
			props := map[string]any{"$session_start": true, "ok": 1}
			bad := map[string]any{"$other": 1}
			if kind == "device" {
				c := New("k&?", ep, logger, WithStorageDirectory(t.TempDir()))
				c.Track("open", nil)
				c.Time("load")
				c.TimeEnd("load", props)
				c.Time("bad")
				c.TimeEnd("bad", bad)
				finish(t, c)
			} else {
				c := NewServerClient("k&?", ep, logger)
				c.Track("u", "open", nil)
				c.Time("u", "load").End(props)
				c.Time("u", "bad").End(bad)
				if err := c.Shutdown(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			events := next(t, ch, time.Second).Events
			if len(events) != 2 || events[1].Event != "$timing" {
				t.Fatalf("got %d events, want open and timing, warnings %v", len(events), warnings)
			}
			p := properties(t, events[1])
			if _, has := p["$session_start"]; has || p["ok"] != float64(1) || len(warnings) != 2 || !strings.Contains(warnings[0], "$session_start") {
				t.Fatal(p, warnings)
			}
		})
	}
}
