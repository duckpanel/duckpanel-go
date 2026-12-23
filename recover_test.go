package duckpanel

import (
	"errors"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/duckpanel/duckpanel-go/internal"
)

func runRecover(handler, f func()) (v any) {
	defer func() { v = recover() }()
	defer handler()
	f()
	return
}

func TestRecoverSaved(t *testing.T) {
	wait := make(chan struct{})
	ep, ch := server(t, func(int) int { <-wait; return 204 })
	dir := t.TempDir()
	c := New("k&?", ep, WithFlushAt(2), newFakeClock().option(), WithStorageDirectory(dir))
	defer finish(t, c)
	defer close(wait)
	c.Screen("home")
	c.Track("open", nil)
	c.Identify("u")
	next(t, ch, time.Second)
	original := errors.New("failed")
	if got := runRecover(c.Recover, func() { panic(original) }); got != original {
		t.Fatal(got)
	}
	s, err := internal.Load(internal.StatePath(dir, "k&?"))
	if err != nil || len(s.Events) != 1 || s.Events[0].Event != "$error" {
		t.Fatal(err, s.Events)
	}
	p := properties(t, s.Events[0])
	if p["$error_message"] != "failed" || p["$handled"] != false || p["$fatal"] != true || p["$mechanism"] != "exception" || p["$screen_name"] != "home" {
		t.Fatal(p)
	}
}

func panicString(line *int) {
	_, _, *line, _ = runtime.Caller(0)
	panic("boom")
}

func TestRecoverString(t *testing.T) {
	var p map[string]any
	c := Init("k&?", offlineEndpoint(t), newFakeClock().option(), WithStorageDirectory(t.TempDir()), WithBeforeSend(func(m map[string]any) map[string]any { p = m; return nil }))
	defer singleton.Store(nil)
	defer finish(t, c)
	var line int
	if got := runRecover(Recover, func() { panicString(&line) }); got != "boom" {
		t.Fatal(got)
	}
	if p["$error_type"] != "string" || p["$error_message"] != "boom" || p["$handled"] != false || p["$fatal"] != true || p["$mechanism"] != "exception" {
		t.Fatal(p)
	}
	top := p["$frames"].([]any)[0].(map[string]any)
	if _, ok := top["column"]; ok || !strings.HasSuffix(top["function"].(string), ".panicString") || top["line"] != float64(line+1) {
		t.Fatal(top)
	}
	p = nil
	c.CaptureError(errors.New("handled"), nil)
	if p["$handled"] != true || p["$fatal"] != false {
		t.Fatal(p)
	}
}

func TestRecoverBeforeInit(t *testing.T) {
	old := internal.DefaultLogger
	defer func() { internal.DefaultLogger = old }()
	var warning string
	internal.DefaultLogger = func(s string) { warning = s }
	if got := runRecover(Recover, func() { panic("boom") }); got != "boom" || warning != "duckpanel: call before init" {
		t.Fatal(got, warning)
	}
}

func TestRecoverSkipped(t *testing.T) {
	calls := 0
	c := New("k&?", offlineEndpoint(t), newFakeClock().option(), WithStorageDirectory(t.TempDir()), WithBeforeSend(func(map[string]any) map[string]any { calls++; panic("hook") }))
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		defer c.Recover()
		runtime.Goexit()
	}()
	if got := <-done; got != nil {
		t.Fatal(got)
	}
	if got := runRecover(c.Recover, func() {}); got != nil {
		t.Fatal(got)
	}
	if got := runRecover(c.Recover, func() { panic(http.ErrAbortHandler) }); got != http.ErrAbortHandler || calls != 0 {
		t.Fatal(got, calls)
	}
	check := func(client *Client) {
		t.Helper()
		if got := runRecover(client.Recover, func() { panic("original") }); got != "original" || calls != 1 {
			t.Fatal(got, calls)
		}
	}
	check(c)
	c.OptOut()
	check(c)
	c.OptIn()
	finish(t, c)
	check(c)
	check(nil)
}

func panicSliceIndex() {
	var values []int
	_ = values[0]
}

func panicNilMap(values map[string]int) {
	values["key"] = 1
}

func TestRecoverRuntime(t *testing.T) {
	for name, f := range map[string]func(){"panicSliceIndex": panicSliceIndex, "panicNilMap": func() { panicNilMap(nil) }} {
		t.Run(name, func(t *testing.T) {
			var p map[string]any
			c := New("k&?", offlineEndpoint(t), newFakeClock().option(), WithStorageDirectory(t.TempDir()), WithBeforeSend(func(m map[string]any) map[string]any { p = m; return nil }))
			defer finish(t, c)
			got := runRecover(c.Recover, f)
			if _, ok := got.(runtime.Error); !ok {
				t.Fatalf("re-panic = %T, want runtime.Error", got)
			}
			top := p["$frames"].([]any)[0].(map[string]any)
			if !strings.HasSuffix(top["function"].(string), "."+name) {
				t.Fatalf("top frame = %v, want %s", top["function"], name)
			}
		})
	}
}
