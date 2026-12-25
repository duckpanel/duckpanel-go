package duckpanel

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duckpanel/duckpanel-go/internal"
)

type Client struct {
	commands chan func(*worker)
	done     chan struct{}
	stop     context.CancelFunc
}

type worker struct {
	limiter    errorLimiter
	generation uint64
	internal.State
	session       string
	marked        string
	lastTrack     time.Time
	auto          map[string]any
	releaseFields map[string]any
	timers        map[string]time.Duration
	trail         []crumb
	screen        string
	config
	defaultTTL   internal.TTL
	path, url    string
	http         *http.Client
	closing      bool
	waiters      []chan error
	saveErr      error
	snapshot     <-chan time.Time
	stopSnapshot func() bool
	saveState    func(string) error
}

var singleton atomic.Pointer[Client]

var initMu sync.Mutex

func Init(key string, opts ...Option) *Client {
	initMu.Lock()
	defer initMu.Unlock()
	if c := singleton.Load(); c != nil {
		c.call(context.Background(), func(w *worker) { w.warn("duckpanel: already initialized") })
		return c
	}
	c := New(key, opts...)
	singleton.Store(c)
	return c
}

// New creates an independent client. An invalid endpoint returns nil and leaves calls inert.
func New(key string, opts ...Option) *Client {
	w := newWorker(key, opts)
	if w == nil {
		return nil
	}
	cfg := w.config
	if cfg.dir == "" {
		if dir, err := os.UserConfigDir(); err == nil {
			cfg.dir = filepath.Join(dir, "duckpanel")
		} else {
			cfg.warn("duckpanel: storage unavailable")
		}
	}
	if cfg.dir != "" {
		w.path = internal.StatePath(cfg.dir, key)
		var err error
		w.State, err = internal.Load(w.path)
		if err != nil {
			cfg.warn("duckpanel: cannot read saved state, starting empty")
		} else if err := w.Replay(w.path, w.limit, cfg.warn); err != nil {
			cfg.warn("duckpanel: cannot read journal")
		}
	}
	if w.Sample == nil || *w.Sample < 0 || *w.Sample >= 1 {
		sample := rand.Float64()
		w.Sample = &sample
	}
	w.saveState = w.State.Save
	w.session = internal.UUID()
	w.auto = automatic(cfg.appVersion)
	w.timers = make(map[string]time.Duration)
	if w.out() {
		w.Queue = internal.Queue{}
	}
	if w.Anonymous == "" {
		w.Anonymous = internal.UUID()
	}
	for _, p := range w.Outbox {
		p.Due = time.Time{}
	}
	w.Trim(w.limit)
	w.build(false)
	w.save()
	return startWorker(w)
}

func newWorker(key string, opts []Option) *worker {
	cfg := config{performanceSampleRate: 1, shutdown: 5 * time.Second, now: time.Now, at: 50, limit: 10000, interval: 10 * time.Second, timeout: 30 * time.Second, warn: internal.DefaultLogger}
	cfg.after = func(d time.Duration) (<-chan time.Time, func() bool) {
		t := time.NewTimer(d)
		return t.C, t.Stop
	}
	for _, o := range opts {
		if o != nil {
			o.apply(&cfg)
		}
	}
	cfg.endpoint = internal.ResolveEndpoint(cfg.endpoint, cfg.warn)
	if cfg.endpoint == "" {
		return nil
	}
	cfg.at = clamp(cfg.at, 1, 500, "flush_at", cfg.warn)
	cfg.limit = clamp(cfg.limit, 100, 100000, "max_queued_events", cfg.warn)
	cfg.interval = clamp(cfg.interval, time.Second, 10*time.Minute, "flush_interval", cfg.warn)
	performance := map[string]bool{"app_start": true, "screen_load": true, "web_vitals": true, "hangs": true, "frames": true, "network": true}
	for kind := range cfg.performance {
		if !performance[kind] {
			cfg.warn("duckpanel: invalid performance, using defaults")
			cfg.performance = nil
			break
		}
	}
	maps.Copy(performance, cfg.performance)
	cfg.performance = performance
	if math.IsNaN(cfg.performanceSampleRate) {
		cfg.warn("duckpanel: invalid performance_sample_rate, using 1")
		cfg.performanceSampleRate = 1
	} else if cfg.performanceSampleRate < 0 || cfg.performanceSampleRate > 1 {
		cfg.warn("duckpanel: performance_sample_rate clamped to 0–1")
		cfg.performanceSampleRate = max(0, min(1, cfg.performanceSampleRate))
	}
	if cfg.timeout <= 0 {
		cfg.warn("duckpanel: invalid request timeout, using 30 seconds")
		cfg.timeout = 30 * time.Second
	}
	fields := make(map[string]any)
	if cfg.release != "" {
		fields["$release"] = cut(cfg.release, 1024)
	}
	if cfg.updateID != "" {
		fields["$update_id"] = cut(cfg.updateID, 1024)
	}
	if cfg.environment != "" && cfg.environment != "production" {
		fields["$environment"] = cfg.environment
	}
	w := &worker{config: cfg, releaseFields: fields, defaultTTL: internal.ValidTTL(cfg.ttl, cfg.now(), cfg.warn), http: &http.Client{Timeout: cfg.timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if key != "" {
		w.url = cfg.endpoint + internal.BatchPath(key)
	} else {
		cfg.warn("duckpanel: missing endpoint or project key, delivery disabled")
	}
	return w
}

func startWorker(w *worker) *Client {
	ctx, stop := context.WithCancel(context.Background())
	c := &Client{commands: make(chan func(*worker)), done: make(chan struct{}), stop: stop}
	go c.run(ctx, w)
	return c
}

func (w *worker) save() {
	if w.path == "" {
		return
	}
	if w.snapshot != nil {
		w.stopSnapshot()
		w.stopSnapshot = nil
		w.snapshot = nil
	}
	w.storageResult(w.saveState(w.path))
}

func (w *worker) storageResult(err error) {
	if err != nil && w.saveErr == nil {
		w.warn("duckpanel: failed to persist state")
	}
	w.saveErr = err
}

func (w *worker) build(all bool) {
	if err := w.Build(w.at, all, internal.SDK{Name: SDKName, Version: Version}); err != nil {
		w.warn("duckpanel: cannot encode batch")
	}
}

// The owner alone changes the queue. The HTTP goroutine receives immutable bytes.
func (c *Client) run(ctx context.Context, w *worker) {
	defer close(c.done)
	if w.server {
		defer func() {
			n := len(w.Events)
			for _, p := range w.Outbox {
				n += p.Count
			}
			if n > 0 {
				w.warn(fmt.Sprintf("duckpanel: shutdown with %d undelivered events", n))
			}
		}()
	}
	defer c.stop()
	tick, stopTick := w.after(w.interval)
	defer func() {
		stopTick()
		if w.stopSnapshot != nil {
			w.stopSnapshot()
		}
	}()
	results := make(chan bool, 1)
	var active *internal.Pending
	for {
		var stopWake func() bool
		var wake <-chan time.Time
		if active == nil {
			var earliest time.Time
			if !w.out() && w.url != "" {
				for _, p := range w.Outbox {
					if !p.Due.After(w.now()) {
						active = p
						go func(body []byte) { results <- internal.Retry(ctx, w.http, w.url, body) }(p.Body)
						break
					}
					if earliest.IsZero() || p.Due.Before(earliest) {
						earliest = p.Due
					}
				}
			}
			if active == nil {
				for _, ch := range w.waiters {
					ch <- w.saveErr
				}
				w.waiters = nil
				if w.closing && (!w.server || (len(w.Outbox) == 0 && len(w.Events) == 0)) {
					return
				}
				if !earliest.IsZero() {
					wake, stopWake = w.after(earliest.Sub(w.now()))
				}
			}
		}
		select {
		case <-w.snapshot:
			w.save()
		case <-ctx.Done():
			if stopWake != nil {
				stopWake()
			}
			return
		case f := <-c.commands:
			f(w)
		case retry := <-results:
			w.Complete(active, retry, w.now())
			active = nil
			w.save()
		case <-tick:
			tick, stopTick = w.after(w.interval)
			if len(w.Events) > 0 {
				w.build(true)
				w.save()
			}
		case <-wake:
		}
		if stopWake != nil {
			stopWake()
		}
	}
}

var errClosed = errors.New("duckpanel: client closed")

func (c *Client) call(ctx context.Context, f func(*worker)) error {
	if c == nil || c.commands == nil {
		internal.DefaultLogger("duckpanel: call before init")
		return errClosed
	}
	ack := make(chan error, 1)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return errClosed
	case c.commands <- func(w *worker) {
		if w.closing {
			ack <- errClosed
			return
		}
		f(w)
		ack <- nil
	}:
	}
	select {
	case err := <-ack:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) Track(event string, props map[string]any, opts ...TrackOption) {
	var cfg config
	for _, o := range opts {
		if o != nil {
			o.applyTrack(&cfg)
		}
	}
	_ = c.call(context.Background(), func(w *worker) {
		w.track(event, props, cfg.ttl)
	})
}

func (w *worker) enqueue(e internal.Event) {
	w.Events = append(w.Events, e)
	w.Trim(w.limit)
	if w.path != "" {
		w.storageResult(w.Append(w.path, e))
	}
	if len(w.Events) >= w.at || e.Event == "$identify" || e.Event == "$error" {
		w.build(false)
		w.save()
	} else if w.path != "" && w.snapshot == nil {
		w.snapshot, w.stopSnapshot = w.after(100 * time.Millisecond)
	}
}

// Flush waits for due requests. Failed attempts remain saved for later retries.
func (c *Client) Flush(ctx context.Context) error { return c.flush(ctx, false) }

func (c *Client) Close(ctx context.Context) error { return c.flush(ctx, true) }

func (c *Client) flush(ctx context.Context, closing bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if closing && c != nil && c.stop != nil {
		defer c.stop()
	}
	done := make(chan error, 1)
	err := c.call(ctx, func(w *worker) {
		w.build(true)
		w.save()
		w.closing = closing
		w.waiters = append(w.waiters, done)
	})
	if err != nil {
		return err
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		select {
		case err := <-done:
			return err
		default:
			return errClosed
		}
	}
}

func Track(event string, props map[string]any, opts ...TrackOption) {
	singleton.Load().Track(event, props, opts...)
}

func Flush(ctx context.Context) error { return singleton.Load().Flush(ctx) }

func Close(ctx context.Context) error { return singleton.Load().Close(ctx) }
