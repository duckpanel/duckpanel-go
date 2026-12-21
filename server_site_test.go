package duckpanel_test

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/duckpanel/duckpanel-go"
)

func TestServerCaptureSites(t *testing.T) {
	var lines []int
	c := duckpanel.NewServerClient("", duckpanel.WithBeforeSend(func(p map[string]any) map[string]any {
		if len(p["$trail"].([]any)) != 0 || p["$environment"] != "production" {
			t.Fatal(p)
		}
		lines = append(lines, int(p["$frames"].([]any)[0].(map[string]any)["line"].(float64)))
		return nil
	}))
	h := c.Context("id", nil)
	_, _, line, _ := runtime.Caller(0)
	c.CaptureError(errors.New("a"), duckpanel.ServerErrorOptions{DistinctID: "id"})
	h.CaptureError(errors.New("b"))
	if len(lines) != 2 || lines[0] != line+1 || lines[1] != line+2 {
		t.Fatal(lines, line)
	}
	c.Shutdown(context.Background())
}
