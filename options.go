package duckpanel

import (
	"time"

	"github.com/duckpanel/duckpanel-go/internal"
)

type config struct {
	server                           bool
	shutdown                         time.Duration
	defaults                         map[string]any
	eventTime                        *int64
	beforeSend                       func(map[string]any) map[string]any
	now                              func() time.Time
	after                            func(time.Duration) (<-chan time.Time, func() bool)
	outByDefault                     bool
	environment, release, appVersion string
	endpoint, dir                    string
	at, limit                        int
	interval, timeout                time.Duration
	warn                             internal.Logger
	ttl                              any
}

type Option interface{ apply(*config) }
type option func(*config)

func (f option) apply(c *config) { f(c) }

// DefaultEndpoint is the hosted ingest base URL.
const DefaultEndpoint = internal.DefaultEndpoint

// WithEndpoint overrides the hosted default with an HTTP or HTTPS base URL.
func WithEndpoint(url string) Option { return option(func(c *config) { c.endpoint = url }) }

func WithStorageDirectory(dir string) Option { return option(func(c *config) { c.dir = dir }) }

func WithLogger(log func(string)) Option {
	return option(func(c *config) {
		if log != nil {
			c.warn = log
		}
	})
}

func WithFlushAt(n int) Option { return option(func(c *config) { c.at = n }) }

func WithMaxQueuedEvents(n int) Option { return option(func(c *config) { c.limit = n }) }

func WithFlushInterval(d time.Duration) Option { return option(func(c *config) { c.interval = d }) }

func WithRequestTimeout(d time.Duration) Option { return option(func(c *config) { c.timeout = d }) }

type TrackOption interface{ applyTrack(*config) }
type lifetime struct{ value any }

func (t lifetime) apply(c *config) { c.ttl = t.value }

func (t lifetime) applyTrack(c *config) { t.apply(c) }

func WithTTL(value any) interface {
	Option
	TrackOption
} {
	return lifetime{value}
}

func clamp[T ~int | ~int64](n, low, high T, name string, warn internal.Logger) T {
	if n < low || n > high {
		warn("duckpanel: " + name + " out of range, clamped")
	}
	return max(low, min(high, n))
}

func WithEnvironment(value string) Option { return option(func(c *config) { c.environment = value }) }

func WithRelease(value string) Option { return option(func(c *config) { c.release = value }) }

func WithAppVersion(value string) Option { return option(func(c *config) { c.appVersion = value }) }

func WithOptOutByDefault(value bool) Option {
	return option(func(c *config) { c.outByDefault = value })
}
