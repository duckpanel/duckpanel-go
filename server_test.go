package duckpanel

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestServerRequests(t *testing.T) {
	ep, ch := server(t, nil)
	var warnings []string
	c := NewServerClient("k&?", ep, WithLogger(func(s string) { warnings = append(warnings, s) }), WithDefaultProps(map[string]any{"base": true, "$platform": "default"}))
	for _, id := range []any{nil, "", 1} {
		c.Track(id, "invalid", nil)
	}
	many := map[string]any{}
	for i := range 251 {
		many[strconv.Itoa(i)] = i
	}
	c.Context("u", map[string]any{"extra": true}).Track("overflow", many)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := strconv.Itoa(i)
			h := c.Context(id, map[string]any{"id": id, "$platform": "ctx"})
			h.Track("event", map[string]any{"$platform": "caller"}, WithTime(0), WithTTL(map[string]any{"days": 2}))
			h.WithDistinctID("other").Increment("n")
		}()
	}
	wg.Wait()
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.Track("a", "late", nil)
	b := next(t, ch, time.Second)
	if len(warnings) != 5 || len(b.Events) != 40 {
		t.Fatal(warnings, len(b.Events))
	}
	for _, e := range b.Events {
		var p map[string]any
		if json.Unmarshal(e.Props, &p) != nil || p["base"] != true || p["$runtime"] != "go" || p["$runtime_version"] != runtime.Version() || p["$session_id"] != nil {
			t.Fatal(p)
		}
		if e.Event == "event" {
			if p["id"] != e.DistinctID || e.Time != 0 || e.TTLDays != 2 || p["$platform"] != "caller" {
				t.Fatal(e, p)
			}
		} else if e.DistinctID != "other" || p["$platform"] != "ctx" || p["$add"].(map[string]any)["n"] != 1.0 {
			t.Fatal(p)
		}
	}
}
func TestServerDeadline(t *testing.T) {
	ep, _ := server(t, func(int) int { return 503 })
	var warning string
	c := NewServerClient("k&?", ep, WithLogger(func(s string) { warning = s }))
	c.Track("id", "one", nil)
	c.SetOnce("id", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := c.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(warning, "2") {
		t.Fatal(err, warning)
	}
}

func TestServerErrorIdentity(t *testing.T) {
	for _, tc := range []struct {
		name               string
		handle             bool
		handleID, explicit any
		want               string
	}{
		{"client fallback", false, nil, nil, "$server"},
		{"client explicit", false, nil, "caller", "caller"},
		{"client empty", false, nil, "", ""},
		{"client number", false, nil, 7, ""},
		{"override", true, "request", "caller", "caller"},
		{"handle", true, "request", nil, "request"},
		{"empty override", true, "request", "", ""},
		{"numeric override", true, "request", 7, ""},
		{"empty handle", true, "", nil, ""},
		{"numeric handle", true, 7, nil, ""},
		{"absent handle ID", true, nil, nil, "$server"},
		{"override invalid handle", true, 7, "caller", "caller"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ep, ch := server(t, nil)
			var warnings int
			c := NewServerClient("k&?", ep, WithLogger(func(string) { warnings++ }))
			capture := c.CaptureError
			if tc.handle {
				capture = c.Context(tc.handleID, nil).CaptureError
			}
			err := errors.New("bad")
			if tc.explicit == nil {
				capture(err)
			} else {
				capture(err, ServerErrorOptions{DistinctID: tc.explicit})
			}
			if err := c.Shutdown(context.Background()); err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if warnings != 1 || len(ch) != 0 {
					t.Fatalf("got %d warnings and %d requests, want one warning and no requests", warnings, len(ch))
				}
				return
			}
			events := next(t, ch, time.Second).Events
			if warnings != 0 || len(events) != 1 || events[0].DistinctID != tc.want {
				t.Fatalf("want ID %q without warnings, got %d warnings and events %v", tc.want, warnings, events)
			}
			if got := properties(t, events[0])["$mechanism"]; got != "exception" {
				t.Errorf("$mechanism = %v, want exception", got)
			}
		})
	}
}

func TestServerTimeoutAndEviction(t *testing.T) {
	ep, ch := server(t, func(int) int { return 503 })
	var warnings []string
	c := NewServerClient("k&?", ep, WithLogger(func(s string) { warnings = append(warnings, s) }), WithShutdownTimeout(100*time.Millisecond), WithMaxQueuedEvents(100), WithFlushAt(200))
	for i := range 102 {
		c.Track("id", strconv.Itoa(i), nil)
	}
	if err := c.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := next(t, ch, time.Second)
	if len(b.Events) != 100 || b.Events[0].Event != "2" || b.SDK.Dropped != 2 {
		t.Fatal(len(b.Events), b.SDK)
	}
	if err := c.Shutdown(context.Background()); !errors.Is(err, context.DeadlineExceeded) || len(warnings) != 1 || !strings.Contains(warnings[0], "100") {
		t.Fatal(err, warnings)
	}
}

func TestServerTrackReservedNames(t *testing.T) {
	ep, ch := server(t, nil)
	warnings := 0
	c := NewServerClient("k&?", ep, WithLogger(func(string) { warnings++ }))
	for i, name := range reservedNames {
		c.Track("u", name, nil)
		if warnings != i+1 {
			t.Errorf("after %s got %d warnings, want %d", name, warnings, i+1)
		}
	}
	c.Track("u", "valid", nil)
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	events := next(t, ch, time.Second).Events
	if len(events) != 1 || events[0].Event != "valid" {
		t.Fatalf("expected only valid, got %v", events)
	}
}
