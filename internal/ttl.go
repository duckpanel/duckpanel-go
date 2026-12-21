package internal

import (
	"math"
	"strings"
	"time"
)

const maxDays = 3650

type TTL struct{ months, weeks, days int }

// ParseTTL checks the parts separately from the date-dependent total.
func ParseTTL(value any) (TTL, bool) {
	obj, ok := value.(map[string]any)
	if !ok || len(obj) == 0 {
		return TTL{}, false
	}
	var result TTL
	for key, part := range obj {
		var n float64
		switch v := part.(type) {
		case float64:
			n = v
		case int:
			n = float64(v)
		case int64:
			n = float64(v)
		default:
			return TTL{}, false
		}
		if n < 0 || n > maxDays || math.Trunc(n) != n {
			return TTL{}, false
		}
		switch key {
		case "months":
			result.months = int(n)
		case "weeks":
			result.weeks = int(n)
		case "days":
			result.days = int(n)
		default:
			return TTL{}, false
		}
	}
	return result, true
}

func (ttl TTL) DaysAt(now time.Time) int {
	y, m, d := now.UTC().Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	target := m + time.Month(ttl.months)
	last := time.Date(y, target+1, 0, 0, 0, 0, 0, time.UTC)
	end := time.Date(y, target, min(d, last.Day()), 0, 0, 0, 0, time.UTC)
	return int((end.Unix()-start.Unix())/86400) + 7*ttl.weeks + ttl.days
}

// ValidTTL treats the zero TTL as absent.
func ValidTTL(value any, now time.Time, warn Logger) TTL {
	if value == nil {
		return TTL{}
	}
	ttl, ok := ParseTTL(value)
	if days := ttl.DaysAt(now); !ok || days < 1 || days > maxDays {
		warn.warn("ttl must be { months, weeks, days } in whole numbers, adding up to 1 to 3650 days; ignored")
		return TTL{}
	}
	return ttl
}

func (ttl TTL) ForEvent(name string, now time.Time, override any, warn Logger) int {
	days := min(maxDays, ttl.DaysAt(now))
	if strings.HasPrefix(name, "$") {
		return days
	}
	own := ValidTTL(override, now, warn).DaysAt(now)
	if days == 0 || own > 0 && own < days {
		return own
	}
	return days
}
