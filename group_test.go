package duckpanel

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDeviceGroups(t *testing.T) {
	ep, ch := server(t, nil)
	opts := []Option{ep, WithStorageDirectory(t.TempDir()), WithLogger(func(s string) { t.Error(s) })}
	c := New("k&?", opts...)
	c.Screen("home")
	plan := map[string]any{"plan": "pro"}
	company := map[string]any{"company": "acme"}
	c.Group("company", "acme", plan)
	c.Group("team", "one", nil)
	c.Track("both", nil)
	c.ForgetGroup("team")
	finish(t, c)
	events := next(t, ch, time.Second).Events
	if len(events) != 2 || events[0].Event != "$group_set" {
		t.Fatal(events)
	}
	p := properties(t, events[0])
	if p["$group_type"] != "company" || p["$group_id"] != "acme" || !reflect.DeepEqual(p["$set"], plan) || !reflect.DeepEqual(p["$groups"], company) || p["$session_start"] != true || p["$screen_name"] != "home" {
		t.Fatal(p)
	}
	if !reflect.DeepEqual(properties(t, events[1])["$groups"], map[string]any{"company": "acme", "team": "one"}) {
		t.Fatal(events)
	}
	c = New("k&?", opts...)
	c.OptOut()
	c.ForgetGroup("company")
	c.Group("team", "two", plan)
	c.Group("Bad", "", nil)
	c.OptIn()
	c.Time("work")
	c.TimeEnd("work", nil)
	c.CaptureError(errors.New("oops"), nil)
	if err := c.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.Reset()
	c.Track("reset", nil)
	finish(t, c)
	events = next(t, ch, time.Second).Events
	if len(events) != 2 || events[0].Event != "$timing" || events[1].Event != "$error" || !reflect.DeepEqual(properties(t, events[1])["$groups"], company) {
		t.Fatal(events)
	}
	if _, ok := properties(t, events[0])["$groups"]; ok {
		t.Fatal(events)
	}
	if _, ok := properties(t, next(t, ch, time.Second).Events[0])["$groups"]; ok {
		t.Fatal("groups after reset")
	}
}

func TestDeviceGroupLimits(t *testing.T) {
	ep, ch := server(t, nil)
	var warnings []string
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), WithLogger(func(s string) { warnings = append(warnings, s) }))
	want := map[string]any{}
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		c.Group(k, k, nil)
		want[k] = k
	}
	c.Group("a", "replacement", nil)
	want["a"] = "replacement"
	c.ForgetGroup("unknown")
	for i, call := range []func(){
		func() { c.Group("Company", "new", map[string]any{}) },
		func() { c.ForgetGroup("Company") },
		func() { c.Group("a", "", map[string]any{}) },
		func() { c.Group("a", strings.Repeat("界", 256), map[string]any{}) },
		func() { c.Group("a", "\xff", nil) },
		func() { c.Group("sixth", "new", map[string]any{}) },
		func() { c.Group("a", "new", map[string]any{"bad": make(chan int)}) },
		func() { c.Group("a", "new", map[string]any{"big": strings.Repeat("x", 8192)}) },
	} {
		call()
		if len(warnings) != i+1 || !strings.HasPrefix(warnings[i], "duckpanel: ") {
			t.Fatal(i, warnings)
		}
	}
	c.Track("unchanged", nil)
	finish(t, c)
	events := next(t, ch, time.Second).Events
	if len(events) != 1 || !reflect.DeepEqual(properties(t, events[0])["$groups"], want) || properties(t, events[0])["$session_start"] != true {
		t.Fatal(events)
	}
}
