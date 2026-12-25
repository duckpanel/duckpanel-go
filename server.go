package duckpanel

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"runtime"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/duckpanel/duckpanel-go/internal"
)

// ServerClient shares a memory-only delivery queue across requests.
type ServerClient struct {
	client *Client
	cfg    config
	closed atomic.Bool
}

// ServerContext binds an identity and a snapshot of request properties.
type ServerContext struct {
	client *ServerClient
	id     any
	props  map[string]any
}

type ServerErrorOptions struct {
	DistinctID any
	Context    map[string]any
}

func WithShutdownTimeout(d time.Duration) Option { return option(func(c *config) { c.shutdown = d }) }
func WithDefaultProps(p map[string]any) Option   { return option(func(c *config) { c.defaults = p }) }

type eventGroups map[string]string

func (g eventGroups) applyTrack(c *config) { c.groups = g }

// WithGroups attaches accounts to one server Track call. Device clients ignore it.
func WithGroups(groups map[string]string) TrackOption { return eventGroups(groups) }

type eventTime int64

func (t eventTime) applyTrack(c *config) { v := int64(t); c.eventTime = &v }

// WithTime specifies the server event time in Unix milliseconds.
func WithTime(ms int64) TrackOption { return eventTime(ms) }

func snapshotProps(p map[string]any, warn internal.Logger) map[string]any {
	if p == nil {
		return nil
	}
	raw, err := json.Marshal(filterProps(p, warn))
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &fields) != nil {
		warn("duckpanel: invalid properties ignored")
		return nil
	}
	out := make(map[string]any, len(fields))
	for k, v := range fields {
		out[k] = v
	}
	return out
}

// NewServerClient returns nil for an invalid endpoint. Calls on it are ignored.
func NewServerClient(key string, opts ...Option) *ServerClient {
	w := newWorker(key, opts)
	if w == nil {
		return nil
	}
	w.server = true
	w.outByDefault = false
	w.shutdown = clamp(w.shutdown, 0, 60*time.Second, "shutdown_timeout_ms", w.warn)
	w.defaults = snapshotProps(w.defaults, w.warn)
	w.ttl = nil
	w.auto = map[string]any{"$platform": "server", "$runtime": "go", "$runtime_version": runtime.Version()}
	return &ServerClient{cfg: w.config, client: startWorker(w)}
}

func (c *ServerClient) stopped() bool {
	if c == nil {
		return true
	}
	if c.closed.Load() {
		c.cfg.warn("duckpanel: call after shutdown ignored")
		return true
	}
	return false
}

func (c *ServerClient) Context(id any, p map[string]any) *ServerContext {
	h := &ServerContext{client: c, id: id}
	if !c.stopped() {
		h.props = snapshotProps(p, c.cfg.warn)
	}
	return h
}

// WithDistinctID overrides the identity without changing the original handle.
func (h ServerContext) WithDistinctID(id any) *ServerContext { h.id = id; return &h }

func (h ServerContext) identity() string {
	if h.client.stopped() {
		return ""
	}
	id, _ := h.id.(string)
	if id == "" || !utf8.ValidString(id) {
		h.client.cfg.warn("duckpanel: distinct_id must be a nonempty string")
		return ""
	}
	return id
}

func (c *ServerClient) Track(id any, name string, p map[string]any, opts ...TrackOption) {
	ServerContext{client: c, id: id}.Track(name, p, opts...)
}

func (h ServerContext) Track(name string, p map[string]any, opts ...TrackOption) {
	id := h.identity()
	if id == "" {
		return
	}
	var cfg config
	for _, o := range opts {
		if o != nil {
			o.applyTrack(&cfg)
		}
	}
	_ = h.client.client.call(context.Background(), func(w *worker) {
		var sdk map[string]any
		if len(cfg.groups) > 0 && w.validGroups(cfg.groups) {
			sdk = map[string]any{"$groups": cfg.groups}
		}
		raw := internal.ValidateTrack(name, w.warn, w.defaults, w.auto, w.releaseFields, h.props, filterProps(p, w.warn), sdk)
		w.enqueueServer(id, name, raw, cfg)
	})
}

func (w *worker) enqueueServer(id, name string, raw json.RawMessage, cfg config) {
	if raw == nil {
		w.Dropped++
		return
	}
	now := w.now()
	if cfg.eventTime != nil {
		now = time.UnixMilli(*cfg.eventTime)
	}
	w.enqueue(internal.Event{Event: name, Time: now.UnixMilli(), DistinctID: id, Props: raw, TTLDays: w.defaultTTL.ForEvent(name, now, cfg.ttl, w.warn)})
}

// Group sends account properties for a distinct ID without remembering the account.
func (c *ServerClient) Group(distinctID any, groupType, groupID string, props map[string]any) {
	ServerContext{client: c, id: distinctID}.Group(groupType, groupID, props)
}

// Group sends account properties with the context's identity and properties.
func (h ServerContext) Group(groupType, groupID string, props map[string]any) {
	id := h.identity()
	if id == "" {
		return
	}
	_ = h.client.client.call(context.Background(), func(w *worker) {
		if !w.validGroup(groupType, groupID) || props == nil {
			return
		}
		set := internal.ValidateProps(w.warn, props)
		if set == nil {
			return
		}
		fields := map[string]any{"$group_type": groupType, "$group_id": groupID, "$set": set}
		raw := internal.ValidateProps(w.warn, w.defaults, w.auto, w.releaseFields, h.props, fields)
		if raw == nil {
			return
		}
		w.enqueueServer(id, "$group_set", raw, config{})
	})
}

func (c *ServerClient) SetUserProperties(id any, p map[string]any) {
	ServerContext{client: c, id: id}.SetUserProperties(p)
}

func (h ServerContext) SetUserProperties(p map[string]any) {
	h.Track("$set", map[string]any{"$set": p})
}

func (c *ServerClient) SetOnce(id any, p map[string]any) { ServerContext{client: c, id: id}.SetOnce(p) }

func (h ServerContext) SetOnce(p map[string]any) {
	h.Track("$set_once", map[string]any{"$set_once": p})
}

func (c *ServerClient) Increment(id any, name string, by ...float64) {
	ServerContext{client: c, id: id}.Increment(name, by...)
}

func (h ServerContext) Increment(name string, by ...float64) {
	amount := 1.0
	if len(by) > 0 {
		amount = by[0]
	}
	h.Track("$add", map[string]any{"$add": map[string]any{name: amount}})
}

func (c *ServerClient) CaptureError(err error, opts ...ServerErrorOptions) {
	ServerContext{client: c}.CaptureError(err, opts...)
}

func (h ServerContext) CaptureError(err error, opts ...ServerErrorOptions) {
	var o ServerErrorOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.DistinctID != nil {
		h.id = o.DistinctID
	} else if h.id == nil {
		h.id = "$server"
	}
	if id := h.identity(); id != "" {
		h.client.client.report(err, o.Context, h.client.cfg, 0, []crumb{}, "", id, h.props)
	}
}

// Recover reports a panic as unhandled and re-panics with the original value.
// The report has $fatal false, since a caller such as net/http may still
// recover the panic. It skips http.ErrAbortHandler. Call it directly with
// defer c.Recover().
func (c *ServerClient) Recover() { ServerContext{client: c}.repanic(recover()) }

// Recover reports a panic under the handle's ID and properties, then re-panics.
// Call it directly with defer h.Recover().
func (h ServerContext) Recover() { h.repanic(recover()) }

func (h ServerContext) repanic(r any) {
	if r == nil {
		return
	}
	defer panic(r)
	if r != http.ErrAbortHandler {
		h.CaptureError(panicReport{r})
	}
}

func (w *worker) serverReport(p map[string]any, f []frame, key errorKey, id string, props map[string]any) {
	extra := make(map[string]any)
	maps.Copy(extra, w.defaults)
	maps.Copy(extra, props)
	maps.Copy(p, w.auto)
	for k := range w.auto {
		if v, ok := props[k]; ok {
			p[k] = v
		}
	}
	w.enqueueReport(p, []crumb{}, f, key, w.now(), id, extra)
}

func (c *ServerClient) Flush(ctx context.Context) error {
	if c.stopped() {
		return errClosed
	}
	return c.client.Flush(ctx)
}

// Shutdown drains pending retries until the earlier of the two deadlines.
func (c *ServerClient) Shutdown(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if c.closed.Swap(true) {
		c.cfg.warn("duckpanel: call after shutdown ignored")
		return errClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.shutdown)
	defer cancel()
	err := c.client.call(ctx, func(w *worker) { w.build(true); w.closing = true })
	if err == nil {
		select {
		case <-c.client.done:
			return nil
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	c.client.stop()
	<-c.client.done
	return err
}
