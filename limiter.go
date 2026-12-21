package duckpanel

import "slices"

type errorKey struct {
	kind, message, function, file string
	line                          int
}
type window struct {
	times   []int64
	seen    uint64
	repeats int
}
type errorLimiter struct {
	keys     map[errorKey]*window
	sequence uint64
}

func (l *errorLimiter) admit(key errorKey, now int64) (int, bool) {
	if l.keys == nil {
		l.keys = make(map[errorKey]*window)
	}
	w := l.keys[key]
	if w == nil {
		if len(l.keys) >= 1000 {
			l.evict(now)
		}
		w = &window{}
		l.keys[key] = w
	}
	l.sequence++
	w.seen = l.sequence
	w.times = slices.DeleteFunc(w.times, func(t int64) bool { return now-t >= 60000 })
	if len(w.times) >= 5 {
		w.repeats++
		return 0, false
	}
	w.times = append(w.times, now)
	n := w.repeats
	w.repeats = 0
	return n, true
}

func (l *errorLimiter) evict(now int64) {
	var oldest errorKey
	var earliest uint64
	for k, w := range l.keys {
		if now-slices.Max(w.times) >= 60000 {
			delete(l.keys, k)
			continue
		}
		if earliest == 0 || w.seen < earliest {
			oldest, earliest = k, w.seen
		}
	}
	if len(l.keys) >= 1000 {
		delete(l.keys, oldest)
	}
}
