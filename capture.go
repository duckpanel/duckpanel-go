package duckpanel

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"reflect"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/duckpanel/duckpanel-go/internal"
)

// WithBeforeSend edits report properties before rate limiting. Returning nil
// discards the report. Concurrent captures may invoke the hook concurrently.
func WithBeforeSend(fn func(map[string]any) map[string]any) Option {
	return option(func(c *config) { c.beforeSend = fn })
}

func CaptureError(err error, fields map[string]any) { singleton.Load().capture(err, fields) }

// CaptureError saves a handled error with the stack at the capture site.
func (c *Client) CaptureError(err error, fields map[string]any) { c.capture(err, fields) }

// Recover reports a panic through the default client and re-panics.
// Call it directly with defer Recover().
func Recover() { singleton.Load().repanic(recover()) }

// Recover reports a panic and re-panics with the original value.
// Call it directly with defer c.Recover().
func (c *Client) Recover() { c.repanic(recover()) }

func (c *Client) repanic(r any) {
	if r == nil {
		return
	}
	defer panic(r)
	if r != http.ErrAbortHandler {
		c.capture(panicReport{r}, nil)
	}
}

type panicReport struct{ value any }

func (p panicReport) Error() string { return fmt.Sprint(p.value) }

type frame struct {
	Function string `json:"function"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	App      bool   `json:"in_app"`
}

func stack(fatal bool) []frame {
	const maxFrames = 100
	// Leave room for SDK wrappers without spending the report's frame budget.
	var pcs [maxFrames + 8]uintptr
	n := runtime.Callers(2, pcs[:])
	iter := runtime.CallersFrames(pcs[:n])
	prefix := reflect.TypeFor[Client]().PkgPath() + "."
	out := make([]frame, 0, min(n, maxFrames))
	for more := n > 0; more && len(out) < maxFrames; {
		var f runtime.Frame
		f, more = iter.Next()
		if fatal && f.Function == "runtime.gopanic" {
			out = out[:0]
			continue
		}
		if fatal && len(out) == 0 && (strings.HasPrefix(f.Function, "runtime.") || strings.HasPrefix(f.Function, "internal/runtime/")) {
			continue
		}
		if !fatal && len(out) == 0 && strings.HasPrefix(f.Function, prefix) {
			continue
		}
		app := !strings.HasPrefix(f.File, runtime.GOROOT()+"/")
		out = append(out, frame{cut(f.Function, 1024), cut(f.File, 1024), f.Line, app})
	}
	return out
}

func cut(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= n {
		return s
	}
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.Clone(s[:n])
}

func size(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return 65537
	}
	return len(b)
}

func (c *crumb) fit() {
	c.Message = cut(c.Message, 2048)
	if size(c) <= 2048 {
		return
	}
	c.Data = nil
	for size(c) > 2048 {
		c.Message = cut(c.Message, len(c.Message)*9/10)
	}
}

func (c *Client) capture(err error, fields map[string]any) {
	var cfg config
	var generation uint64
	var trail []crumb
	var screen string
	if c.call(context.Background(), func(w *worker) {
		if w.out() {
			return
		}
		cfg = w.config
		screen = w.screen
		generation = w.generation
		trail = append([]crumb{}, w.trail...)
	}) != nil || cfg.warn == nil {
		return
	}
	c.report(err, fields, cfg, generation, trail, screen, "", nil)
}

func (c *Client) report(err error, fields map[string]any, cfg config, generation uint64, trail []crumb, screen, id string, props map[string]any) {
	defer func() {
		if recover() != nil {
			cfg.warn("duckpanel: error capture failed, report ignored")
		}
	}()
	if err == nil {
		cfg.warn("duckpanel: nil error ignored")
		return
	}
	pr, fatal := err.(panicReport)
	original, isError := pr.value.(error)
	if isError {
		err = original
	}
	kind := strings.TrimPrefix(fmt.Sprintf("%T", err), "*")
	if fatal && !isError {
		kind = fmt.Sprintf("%T", pr.value)
	}
	frames := stack(fatal)
	p := map[string]any{
		"$mechanism":     "exception",
		"$error_type":    cut(kind, 1024),
		"$error_message": cut(err.Error(), 8192), "$handled": !fatal, "$fatal": fatal && !cfg.server,
		"$environment": cut(reportEnvironment(cfg.environment), 1024), "$repeats": 0,
	}
	if screen != "" {
		p["$screen_name"] = screen
	}
	if cfg.updateID != "" {
		p["$update_id"] = cut(cfg.updateID, 1024)
	}
	if cfg.release != "" {
		p["$release"] = cut(cfg.release, 1024)
	}
	if fields != nil {
		raw, e := json.Marshal(fields)
		if e != nil {
			cfg.warn("duckpanel: invalid error context ignored")
		} else {
			p["$context"] = json.RawMessage(raw)
		}
	}
	if cfg.beforeSend != nil {
		budget(p, trail, frames, 63<<10)
		// Give the hook a detached JSON object, including nested crumb data.
		raw, _ := json.Marshal(p)
		var input map[string]any
		if json.Unmarshal(raw, &input) != nil {
			return
		}
		edited := cfg.beforeSend(input)
		if edited == nil {
			return
		}
		raw, e := json.Marshal(edited)
		p = nil
		if e != nil || json.Unmarshal(raw, &p) != nil || !normalize(p, &trail, &frames) {
			cfg.warn("duckpanel: invalid before_send report ignored")
			return
		}
	}
	key := errorKey{kind: p["$error_type"].(string), message: p["$error_message"].(string)}
	for _, f := range frames {
		if f.App {
			key.function, key.file, key.line = f.Function, f.File, f.Line
			break
		}
	}
	_ = c.call(context.Background(), func(w *worker) {
		if w.out() || generation != w.generation {
			return
		}
		if w.server {
			w.serverReport(p, frames, key, id, props)
			return
		}
		w.sendError(p, trail, frames, key)
	})
}

func reportEnvironment(s string) string {
	if s == "" {
		return "production"
	}
	return s
}

func normalize(p map[string]any, trail *[]crumb, frames *[]frame) bool {
	for _, k := range []string{"$error_type", "$error_message", "$environment", "$release", "$debug_id", "$update_id"} {
		v, ok := p[k]
		if !ok && k != "$error_type" && k != "$error_message" && k != "$environment" {
			continue
		}
		s, ok := v.(string)
		if !ok {
			return false
		}
		n := 1024
		if k == "$error_message" {
			n = 8192
		}
		p[k] = cut(s, n)
	}
	for _, k := range []string{"$handled", "$fatal"} {
		if _, ok := p[k].(bool); !ok {
			return false
		}
	}
	if v, ok := p["$context"]; ok {
		if _, ok := v.(map[string]any); !ok {
			return false
		}
	}
	*trail = []crumb{}
	*frames = []frame{}
	t, _ := json.Marshal(p["$trail"])
	f, _ := json.Marshal(p["$frames"])
	if json.Unmarshal(t, trail) != nil || json.Unmarshal(f, frames) != nil {
		return false
	}
	if *trail == nil {
		*trail = []crumb{}
	}
	if *frames == nil {
		*frames = []frame{}
	}
	if p["$error_type"] == "" || p["$environment"] == "" {
		return false
	}
	if len(*trail) > 100 {
		*trail = (*trail)[len(*trail)-100:]
	}
	for i := range *trail {
		c := &(*trail)[i]
		if c.Kind == "network" {
			c.Data = nil
			c.Message, _, _ = strings.Cut(c.Message, "?")
		}
		switch c.Kind {
		case "event", "screen", "log", "network", "custom":
		default:
			return false
		}
		c.fit()
	}
	if len(*frames) > 100 {
		*frames = (*frames)[:100]
	}
	for i := range *frames {
		f := &(*frames)[i]
		if f.File == "" && f.Function == "" {
			return false
		}
		f.File = cut(f.File, 1024)
		f.Function = cut(f.Function, 1024)
	}
	p["$repeats"] = 0
	extra := maps.Clone(p)
	for _, k := range []string{"$context", "$frames", "$trail", "$error_message"} {
		delete(extra, k)
	}
	return internal.ValidateTrack("report", func(string) {}, extra) != nil
}

// Count the encoded JSON once, then subtract removed items and separators.
func budget(p map[string]any, t []crumb, f []frame, limit int) {
	p["$trail"], p["$frames"] = t, f
	n := size(p)
	for len(t) > 0 && n > limit {
		n -= size(t[0])
		t = t[1:]
		if len(t) > 0 {
			n--
		}
	}
	for len(f) > 0 && n > limit {
		n -= size(f[len(f)-1])
		f = f[:len(f)-1]
		if len(f) > 0 {
			n--
		}
	}
	p["$trail"], p["$frames"] = t, f
	if n > limit {
		delete(p, "$context")
	}
}

func (w *worker) sendError(p map[string]any, t []crumb, f []frame, key errorKey) {
	now := w.now()
	session := w.sessionAt(now)
	maps.Copy(p, w.auto)
	maps.Copy(p, w.sessionProps(session))
	delete(p, "$groups")
	if len(w.Groups) > 0 {
		p["$groups"] = w.Groups
	}
	if w.enqueueReport(p, t, f, key, now, w.distinctID(), nil) {
		w.session, w.lastTrack, w.marked = session, now, session
	}
}

func (w *worker) enqueueReport(p map[string]any, t []crumb, f []frame, key errorKey, now time.Time, id string, super map[string]any) bool {
	// Reserve the widest repeat count before spending an admission.
	p["$repeats"] = int64(math.MaxInt64)
	budget(p, t, f, 65536)
	if len(p) > 255 || size(p) > 65536 {
		w.warn("duckpanel: oversized error report ignored")
		return false
	}
	repeats, ok := w.limiter.admit(key, now.UnixMilli())
	if !ok {
		return false
	}
	p["$repeats"] = repeats
	merged := maps.Clone(p)
	if !w.server {
		super = filterProps(w.Super, nil)
	}
	for k, v := range super {
		if k == "$context" || k == "$release" || k == "$debug_id" || k == "$update_id" {
			continue
		}
		if _, exists := merged[k]; !exists {
			merged[k] = v
		}
	}
	if len(merged) <= 255 && size(merged) <= 65536 {
		p = merged
	}
	raw, _ := json.Marshal(p)

	e := internal.Event{
		Event:      "$error",
		Time:       now.UnixMilli(),
		DistinctID: id,
		Props:      raw,
		TTLDays:    w.defaultTTL.ForEvent("$error", now, nil, w.warn),
	}
	if !w.server {
		w.remember(e, nil)
	}
	w.enqueue(e)
	return true
}
