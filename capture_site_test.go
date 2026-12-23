package duckpanel_test

import (
	"errors"
	"runtime"
	"testing"

	"github.com/duckpanel/duckpanel-go"
)

func TestCaptureSites(t *testing.T) {
	var file, function string
	var lines []int
	reports := duckpanel.CaptureBatchForTest(t, func(c *duckpanel.Client) {
		err := errors.New("same message")
		// Six attempts per site across all entry points. Only the first five
		// at each line should be admitted.
		for range 2 {
			for _, capture := range []func(error, map[string]any){duckpanel.CaptureError, c.CaptureError, duckpanel.WrappedCaptureForTest} {
				pc, path, line, _ := runtime.Caller(0)
				capture(err, nil)
				capture(err, nil)
				file, function = path, runtime.FuncForPC(pc).Name()
				lines = append(lines, line+1, line+2)
			}
		}
	})
	if len(reports) != 10 {
		t.Errorf("got %d reports, want five per site", len(reports))
	}
	for i, p := range reports {
		top := p["$frames"].([]any)[0].(map[string]any)
		if _, hasColumn := top["column"]; hasColumn || top["function"] != function || top["file"] != file || top["line"] != float64(lines[i]) || top["in_app"] != true {
			t.Errorf("report %d: got %v, want %s at %s:%d in app", i, top, function, file, lines[i])
		}
	}
}
