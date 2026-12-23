package duckpanel

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Screen sets the current screen for device error reports.
func (c *Client) Screen(name string) {
	_ = c.call(context.Background(), func(w *worker) {
		if name == "" {
			w.warn("duckpanel: screen name required")
			return
		}
		if utf8.RuneCountInString(name) > 200 {
			name = string([]rune(name)[:200])
			w.warn("duckpanel: screen name cut to 200 characters")
		}
		w.screen = name
		if !w.out() {
			w.appendCrumb(crumb{Time: w.now().UnixMilli(), Kind: "screen", Message: name})
		}
	})
}

// Screen sets the current screen on the default client.
func Screen(name string) { singleton.Load().Screen(name) }

var (
	routeUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	routeID   = regexp.MustCompile(`^([0-9]+|[0-9A-Fa-f]{12,}|[A-Za-z0-9_-]{16,})$`)
)

// RouteName removes the query and fragment and replaces ID segments with *.
func RouteName(route string) string {
	if i := strings.IndexAny(route, "?#"); i >= 0 {
		route = route[:i]
	}
	if route == "" {
		return "/"
	}
	parts := strings.Split(route, "/")
	for i, part := range parts {
		if routeUUID.MatchString(part) || (strings.ContainsAny(part, "0123456789") && routeID.MatchString(part)) {
			parts[i] = "*"
		}
	}
	return strings.Join(parts, "/")
}
