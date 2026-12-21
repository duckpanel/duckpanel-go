package internal

import (
	"net/url"
	"strings"
	"unicode"
)

const DefaultEndpoint = "https://ingest.duckpanel.io"

// ResolveEndpoint returns an empty string only when initialization must stop.
func ResolveEndpoint(value any, warn Logger) string {
	raw, ok := value.(string)
	if value == nil || (ok && strings.TrimSpace(raw) == "") {
		return DefaultEndpoint
	}
	if ok && !strings.ContainsAny(raw, "?#") && strings.IndexFunc(raw, unicode.IsSpace) < 0 {
		u, err := url.Parse(raw)
		if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" {
			return strings.TrimRight(raw, "/")
		}
	}
	warn("duckpanel: invalid endpoint; expected an http(s) base URL without query or fragment")
	return ""
}
