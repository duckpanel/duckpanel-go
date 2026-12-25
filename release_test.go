package duckpanel

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReleaseFields(t *testing.T) {
	for _, kind := range []string{"device", "server"} {
		for _, env := range []string{"staging", "production", ""} {
			t.Run(kind+"/"+env, func(t *testing.T) {
				ep, ch := server(t, nil)
				opts := []Option{ep, WithRelease("r1"), WithEnvironment(env), WithUpdateID("u1")}
				override := map[string]any{"$release": "caller"}
				if kind == "server" {
					c := NewServerClient("k&?", append(opts, WithDefaultProps(map[string]any{"$release": "default"}))...)
					c.Track("u", "open", nil)
					c.Track("u", "override", override)
					c.Time("u", "load").End(nil)
					c.CaptureError(errors.New("bad"))
					if err := c.Shutdown(context.Background()); err != nil {
						t.Fatal(err)
					}
				} else {
					c := New("k&?", append(opts, WithStorageDirectory(t.TempDir()))...)
					c.Track("open", nil)
					c.Track("override", override)
					c.Time("load")
					c.TimeEnd("load", nil)
					c.CaptureError(errors.New("bad"), nil)
					finish(t, c)
				}
				events := next(t, ch, time.Second).Events
				if len(events) != 4 {
					t.Fatal(len(events))
				}
				for _, e := range events {
					p := properties(t, e)
					release := "r1"
					if e.Event == "override" {
						release = "caller"
					}
					wantEnv := "staging"
					if env != "staging" {
						wantEnv = "production"
					}
					got, has := p["$environment"]
					if p["$update_id"] != "u1" || p["$release"] != release || has != (env == "staging" || e.Event == "$error") || (has && got != wantEnv) {
						t.Errorf("%s release=%v environment=%v update=%v", e.Event, p["$release"], got, p["$update_id"])
					}
				}
			})
		}
	}
}
