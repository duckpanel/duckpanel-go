package duckpanel

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duckpanel/duckpanel-go/internal"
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
	var warnings []string
	c := NewServerClient("k&?", ep, WithLogger(func(s string) { warnings = append(warnings, s) }))
	for i, name := range reservedNames {
		c.Track("u", name, nil)
		if len(warnings) != i+1 || !strings.HasPrefix(warnings[i], "duckpanel: "+name+" ") {
			t.Fatalf("expected one warning for %s, got %v", name, warnings)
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

func TestServerTimer(t *testing.T) {
	old := internal.Clock
	t.Cleanup(func() { internal.Clock = old })
	now := time.Second
	internal.Clock = func() time.Duration { return now }
	ep, ch := server(t, nil)
	warnings := 0
	var last string
	c := NewServerClient("k&?", ep, WithDefaultProps(map[string]any{"base": true}), WithLogger(func(s string) { warnings++; last = s }))
	timer := c.Time("u-9", "job")
	now += 40 * time.Millisecond
	timer.End(map[string]any{"ok": true})
	timer.End(nil)
	if warnings != 1 || last != "duckpanel: timer already ended" {
		t.Fatal(warnings, last)
	}
	h := c.Context("bound", map[string]any{"ctx": 1})
	bound := h.Time("job")
	now += 24 * time.Hour
	bound.End(nil)
	other := h.WithDistinctID("other").Time(strings.Repeat("é", 255))
	now += 1400 * time.Microsecond
	other.End(nil)
	if warnings != 1 {
		t.Fatal(last)
	}
	late := c.Time("u", "late")
	now += 24*time.Hour + time.Millisecond
	late.End(nil)
	if warnings != 2 {
		t.Fatal(warnings)
	}
	for i, p := range []map[string]any{{"$x": 1}, {"big": strings.Repeat("x", 8193)}} {
		c.Time("u", "bad").End(p)
		if warnings != 3+i {
			t.Fatalf("invalid props case %d got %d warnings", i, warnings)
		}
	}
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	events := next(t, ch, time.Second).Events
	if len(events) != 3 {
		t.Fatal(events)
	}
	for i, id := range []string{"u-9", "bound", "other"} {
		e := events[i]
		p := properties(t, e)
		if e.Event != "$timing" || e.DistinctID != id || p["$duration_ms"] != []float64{40, 86400000, 1}[i] || (i != 0 && len(p) != 5) {
			t.Fatal(e, p)
		}
	}
	want := map[string]any{"$platform": "server", "$runtime": "go", "$runtime_version": runtime.Version(), "ok": true, "$name": "job", "$duration_ms": 40.0}
	if p := properties(t, events[0]); !maps.Equal(p, want) {
		t.Fatal(p)
	}
}

func TestServerTimerRefused(t *testing.T) {
	ep, ch := server(t, nil)
	warnings := 0
	log := func(string) { warnings++ }
	old := internal.DefaultLogger
	internal.DefaultLogger = log
	t.Cleanup(func() { internal.DefaultLogger = old })
	c := NewServerClient("k&?", ep, WithLogger(log))
	refused := func(client *ServerClient, id any, name string) {
		t.Helper()
		before := warnings
		timer := client.Time(id, name)
		if timer != nil || warnings != before+1 {
			t.Fatalf("Time(%v, %q) returned %v, warnings %d", id, name, timer, warnings-before)
		}
		timer.End(nil)
		if warnings != before+1 {
			t.Fatal("nil End warned")
		}
	}
	for _, id := range []any{"", 4, nil, "\xff"} {
		refused(c, id, "job")
	}
	for _, name := range []string{"", "\xff", strings.Repeat("é", 256)} {
		refused(c, "u", name)
	}
	refused(nil, "u", "job")
	timer := c.Time("u", "job")
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	refused(c, "u", "job")
	before := warnings
	timer.End(nil)
	if warnings != before+1 || len(ch) != 0 {
		t.Fatal(warnings, len(ch))
	}
}

func TestTimerClock(t *testing.T) {
	start := internal.Clock()
	if internal.Clock() < start {
		t.Fatal("clock went backwards")
	}
}

func TestServerRecover(t *testing.T) {
	ep, ch := server(t, nil)
	c := NewServerClient("k&?", ep, WithLogger(func(s string) { t.Error(s) }))
	var line int
	if got := runRecover(c.Recover, func() { panicString(&line) }); got != "boom" {
		t.Fatal(got)
	}
	original := errors.New("failed")
	if got := runRecover(c.Context("request", map[string]any{"route": "/a"}).Recover, func() { panic(original) }); got != original {
		t.Fatal(got)
	}
	if got := runRecover(c.Recover, func() { panic(http.ErrAbortHandler) }); got != http.ErrAbortHandler {
		t.Fatal(got)
	}
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	events := next(t, ch, time.Second).Events
	if len(events) != 2 || events[0].DistinctID != "$server" || events[1].DistinctID != "request" {
		t.Fatal(events)
	}
	for i, want := range []string{"boom", "failed"} {
		p := properties(t, events[i])
		if p["$error_message"] != want || p["$handled"] != false || p["$fatal"] != false || p["$mechanism"] != "exception" {
			t.Fatal(p)
		}
	}
	if p := properties(t, events[1]); p["route"] != "/a" {
		t.Fatal(p)
	}
	top := properties(t, events[0])["$frames"].([]any)[0].(map[string]any)
	if !strings.HasSuffix(top["function"].(string), ".panicString") || top["line"] != float64(line+1) {
		t.Fatal(top)
	}
}

func TestServerGroups(t *testing.T) {
	ep, ch := server(t, nil)
	var warnings []string
	c := NewServerClient("k&?", ep, WithLogger(func(s string) { warnings = append(warnings, s) }), WithDefaultProps(map[string]any{"base": true}), WithRelease("v1"))
	c.Track("u", "with", nil, WithGroups(map[string]string{"company": "a"}))
	c.Track("u", "without", nil)
	for _, g := range []map[string]string{{"Company": "a"}, {"company": ""}, {"a": "1", "b": "2", "c": "3", "d": "4", "e": "5", "f": "6"}} {
		c.Track("u", "invalid", nil, WithGroups(g))
	}
	p := map[string]any{"tier": "pro"}
	c.Group("other", "company", "a", p)
	c.Context("ctx", map[string]any{"request": true}).Group("company", "a", p)
	c.Group("u", "company", "a", nil)
	c.Group(nil, "company", "a", p)
	c.Group("u", "Company", "a", p)
	c.Group("u", "company", "", p)
	c.Group("u", "company", "a", map[string]any{"bad": make(chan int)})
	c.Track("u", "$group_set", p)
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	events := next(t, ch, time.Second).Events
	if len(events) != 7 || len(warnings) != 8 {
		t.Fatal(len(events), warnings)
	}
	for i, e := range events {
		var props map[string]any
		if err := json.Unmarshal(e.Props, &props); err != nil {
			t.Fatal(err)
		}
		groups, ok := props["$groups"]
		if ok != (i == 0) || ok && groups.(map[string]any)["company"] != "a" {
			t.Fatal(i, props)
		}
		if i >= 5 {
			if e.Event != "$group_set" || e.DistinctID != []string{"other", "ctx"}[i-5] || props["$group_type"] != "company" || props["$group_id"] != "a" || props["$set"].(map[string]any)["tier"] != "pro" || props["base"] != true || props["$release"] != "v1" || (props["request"] == true) != (i == 6) {
				t.Fatal(e, props)
			}
		} else if i >= 2 && e.Event != "invalid" {
			t.Fatal(e)
		}
	}
}

func TestServerEmptyGroupsAndRejectedGroupSet(t *testing.T) {
	ep, ch := server(t, nil)
	var warnings []string
	c := NewServerClient("k&?", ep, WithLogger(func(s string) { warnings = append(warnings, s) }))
	// Each value fits separately, but the combined $set exceeds 8192 bytes.
	value := strings.Repeat("x", 4096)
	c.Group("u", "company", "a", map[string]any{"one": value, "two": value})
	c.Track("u", "empty", nil, WithGroups(map[string]string{}))
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := next(t, ch, time.Second)
	if len(b.Events) != 1 || len(warnings) != 1 {
		t.Fatal(len(b.Events), warnings)
	}
	if b.SDK.Dropped != 0 {
		t.Errorf("rejected group set counted as dropped: %d", b.SDK.Dropped)
	}
	var props map[string]any
	if err := json.Unmarshal(b.Events[0].Props, &props); err != nil {
		t.Fatal(err)
	}
	if _, ok := props["$groups"]; ok {
		t.Error("empty groups sent")
	}
}
