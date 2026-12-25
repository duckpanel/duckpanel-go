package duckpanel

import (
	"errors"
	"fmt"
	"github.com/duckpanel/duckpanel-go/internal"
	"strings"
	"testing"
	"time"
)

func TestCaptureSavedBeforeReturn(t *testing.T) {
	wait := make(chan struct{})
	ep, ch := server(t, func(int) int { <-wait; return 204 })
	dir := t.TempDir()
	clk := newFakeClock()
	c := New("k&?", clk.option(), ep, WithStorageDirectory(dir), WithFlushAt(2), WithTTL(map[string]any{"days": 9}), WithEnvironment("development"), WithRelease("1+2"))
	defer finish(t, c)
	defer close(wait)
	c.Track("open", map[string]any{"n": 1})
	c.Identify("u")
	next(t, ch, time.Second)
	done := make(chan struct{})

	go func() { c.CaptureError(errors.New("bad"), map[string]any{"x": strings.Repeat("a", 9000)}); close(done) }()
	<-done
	s, err := internal.Load(internal.StatePath(dir, "k&?"))
	if err != nil || len(s.Events) != 1 {
		t.Fatal(err, len(s.Events))
	}
	e := s.Events[0]
	if e.TTLDays != 9 {
		t.Fatalf("$error ttl_days = %d, want 9", e.TTLDays)
	}
	p := properties(t, e)
	if e.Event != "$error" || e.Time != clk.Now().UnixMilli() || e.DistinctID != "u" || p["$error_type"].(string) == "" || p["$error_message"] != "bad" || p["$handled"] != true || p["$fatal"] != false || p["$environment"] != "development" || p["$release"] != "1+2" || p["$platform"] == nil || len(p["$session_id"].(string)) != 36 || p["$repeats"] != float64(0) || p["$context"] == nil {
		t.Fatal("report shape")
	}
	if got := p["$mechanism"]; got != "exception" {
		t.Errorf("$mechanism = %v, want exception", got)
	}
	trail := p["$trail"].([]any)
	if len(trail) != 2 || trail[0].(map[string]any)["data"] == nil || trail[1].(map[string]any)["message"] != "$identify" {
		t.Fatal(trail)
	}
	f := p["$frames"].([]any)[0].(map[string]any)
	// This goroutine contains only SDK code before runtime.goexit.
	if _, hasColumn := f["column"]; hasColumn || f["in_app"] != false || f["function"] == nil || f["file"] == nil || f["line"] == nil {
		t.Fatal(f)
	}
}
func TestCaptureHookWindow(t *testing.T) {
	ep, ch := server(t, nil)
	now := time.Now()
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), option(func(cfg *config) { cfg.now = func() time.Time { return now } }), WithBeforeSend(func(p map[string]any) map[string]any {
		switch p["$error_message"] {
		case "0":
			return nil
		case "1":
			panic("oops")
		}
		p["$error_message"] = "edited"
		return p
	}))
	for i := range 10 {
		if i == 3 {
			now = now.Add(time.Second)
		}
		if i == 9 {
			now = now.Add(59 * time.Second)
		}
		c.CaptureError(errors.New(fmt.Sprint(i)), nil)
	}
	finish(t, c)
	events := next(t, ch, time.Second).Events
	if len(events) != 6 || properties(t, events[5])["$repeats"] != float64(2) || properties(t, events[0])["$error_message"] != "edited" {
		t.Fatal(len(events))
	}
}
func TestCaptureLimits(t *testing.T) {
	ep, ch := server(t, nil)
	long := strings.Repeat("界", 3000)
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), WithFlushAt(500), WithBeforeSend(func(p map[string]any) map[string]any {
		p["$error_message"] = long
		p["$context"] = map[string]any{"big": strings.Repeat(long, 9)}
		return p
	}))
	c.Track("old", nil)
	c.OptIn()
	checkTrail(t, c, 0, "")
	c.Track("private", nil)
	c.OptOut()
	checkTrail(t, c, 0, "")
	c.CaptureError(errors.New("private"), nil)
	c.OptIn()
	for i := range 101 {
		c.Track(fmt.Sprint(i), nil)
	}
	checkTrail(t, c, 100, "100")
	super := map[string]any{}
	for i := range 10 {
		super[fmt.Sprint(i)] = strings.Repeat("a", 7500)
	}
	c.Register(super)
	c.CaptureError(errors.New("x"), nil)
	finish(t, c)
	events := next(t, ch, time.Second).Events
	e := events[101]
	p := properties(t, e)
	if len(e.Props) > 65536 || p["$error_message"] != long[:8190] || p["0"] != nil || p["$context"] != nil {
		t.Fatal(len(e.Props))
	}
	w := worker{}
	w.remember(internal.Event{Event: long, Props: []byte("{}")}, nil)
	if size(w.trail[0]) > 2048 || strings.Contains(w.trail[0].Message, "�") {
		t.Fatal("crumb cut")
	}
}
func TestCaptureEviction(t *testing.T) {
	var l errorLimiter
	for i := range 1001 {
		if _, ok := l.admit(errorKey{message: fmt.Sprint(i)}, 0); !ok {
			t.Fatal(i)
		}
	}
	if len(l.keys) != 1000 || l.keys[errorKey{message: "0"}] != nil {
		t.Fatal("LRU")
	}
	l.admit(errorKey{message: "new"}, 60000)
	if len(l.keys) != 1 {
		t.Fatal("expired keys")
	}
}

func TestCaptureEditedParts(t *testing.T) {
	ep, ch := server(t, nil)
	long := strings.Repeat("界", 1000)
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), WithBeforeSend(func(p map[string]any) map[string]any {
		frames := []any{map[string]any{"function": long, "file": long}}
		for i := range 101 {
			frames = append(frames, map[string]any{"function": fmt.Sprint(i)})
		}
		p["$frames"] = frames
		p["$trail"] = []any{map[string]any{"kind": "network", "message": "path?private", "data": map[string]any{"body": "private"}}, map[string]any{"kind": "custom", "message": long, "data": map[string]any{"x": long}}}
		return p
	}))
	c.CaptureError(errors.New("x"), nil)
	finish(t, c)
	p := properties(t, next(t, ch, time.Second).Events[0])
	frames := p["$frames"].([]any)
	first := frames[0].(map[string]any)
	if len(frames) != 100 || first["function"] != long[:1023] || first["file"] != long[:1023] {
		t.Fatal("frame cap")
	}
	trail := p["$trail"].([]any)
	if trail[0].(map[string]any)["message"] != "path" || trail[0].(map[string]any)["data"] != nil || size(trail[1]) > 2048 || trail[1].(map[string]any)["data"] != nil {
		t.Fatal("crumb cap or network privacy")
	}
}

func TestCaptureBudgetOrder(t *testing.T) {
	trail := make([]crumb, 100)
	for i := range trail {
		trail[i] = crumb{Kind: "event", Time: int64(i), Message: strings.Repeat("界", 600)}
	}
	p := map[string]any{"$context": map[string]any{"note": "keep"}}
	budget(p, trail, []frame{{Function: "keep"}}, 65536)
	got := p["$trail"].([]crumb)
	if size(p) > 65536 || size(p) < 63700 || got[len(got)-1].Time != 99 || len(p["$frames"].([]frame)) != 1 || p["$context"] == nil {
		t.Fatal(size(p))
	}
}

func TestCaptureHookMissingLists(t *testing.T) {
	ep, ch := server(t, nil)
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), WithBeforeSend(func(p map[string]any) map[string]any {
		delete(p, "$trail")
		p["$frames"] = nil
		return p
	}))
	c.Track("step", nil)
	c.CaptureError(errors.New("failure"), nil)
	finish(t, c)
	events := next(t, ch, time.Second).Events
	if len(events) != 2 {
		t.Fatalf("got %d events, want step and $error", len(events))
	}
	p := properties(t, events[1])
	for _, key := range []string{"$trail", "$frames"} {
		if list, ok := p[key].([]any); !ok || len(list) != 0 {
			t.Errorf("%s = %#v, want []", key, p[key])
		}
	}
}

// CaptureBatchForTest exercises both public APIs against the same local client.
func CaptureBatchForTest(t *testing.T, run func(*Client)) []map[string]any {
	ep, ch := server(t, nil)
	c := Init("k&?", ep, WithStorageDirectory(t.TempDir()))
	defer singleton.Store(nil)
	run(c)
	finish(t, c)
	var reports []map[string]any
	for _, e := range next(t, ch, time.Second).Events {
		reports = append(reports, properties(t, e))
	}
	return reports
}

// Simulate an additional SDK entry point.
func WrappedCaptureForTest(err error, fields map[string]any) { CaptureError(err, fields) }

func TestSessionStart(t *testing.T) {
	for _, first := range []string{"track", "$timing", "$error", "dropped error"} {
		t.Run(first, func(t *testing.T) {
			ep, ch := server(t, nil)
			dir := WithStorageDirectory(t.TempDir())
			c := New("k&?", ep, dir, WithBeforeSend(func(p map[string]any) map[string]any {
				if first == "dropped error" {
					return nil
				}
				return p
			}))
			want := first
			switch first {
			case "track":
				c.Track("", nil)
				c.Track("track", nil)
			case "$timing":
				c.Time("load")
				c.TimeEnd("load", nil)
			case "$error", "dropped error":
				c.CaptureError(errors.New("oops"), nil)
				if first == "dropped error" {
					want = "after"
					c.Track(want, nil)
				}
			}
			c.Track("second", nil)
			c.Reset()
			c.Track("reset", nil)
			finish(t, c)
			es := next(t, ch, time.Second).Events
			if len(es) != 3 || es[0].Event != want {
				t.Fatal(es)
			}
			checkSessionMarks(t, es, true, false, true)
			c = New("k&?", ep, dir)
			c.Track("restart", nil)
			finish(t, c)
			checkSessionMarks(t, next(t, ch, time.Second).Events, true)
		})
	}
}

func checkSessionMarks(t *testing.T, events []internal.Event, want ...bool) {
	t.Helper()
	if len(events) != len(want) {
		t.Fatal(events)
	}
	for i, e := range events {
		mark, ok := properties(t, e)["$session_start"]
		if ok != want[i] || (ok && mark != true) {
			t.Errorf("%s: session mark %v, want present=%v", e.Event, mark, want[i])
		}
	}
}
