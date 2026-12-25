package duckpanel

import (
	"context"
	"maps"
	"regexp"
	"unicode/utf8"

	"github.com/duckpanel/duckpanel-go/internal"
)

var groupTypePattern = regexp.MustCompile("^[a-z0-9_]{1,40}$")

func (w *worker) validGroup(groupType, groupID string) bool {
	if !groupTypePattern.MatchString(groupType) {
		w.warn("duckpanel: invalid group type")
		return false
	}
	if groupID == "" || !utf8.ValidString(groupID) || utf8.RuneCountInString(groupID) > 255 {
		w.warn("duckpanel: invalid group ID")
		return false
	}
	return true
}

func (w *worker) validGroups(groups map[string]string) bool {
	if len(groups) > 5 {
		w.warn("duckpanel: at most five group types allowed")
		return false
	}
	for typ, id := range groups {
		if !w.validGroup(typ, id) {
			return false
		}
	}
	return true
}

// Group remembers an account and sends its properties when props is non-nil.
func (c *Client) Group(groupType, groupID string, props map[string]any) {
	_ = c.call(context.Background(), func(w *worker) {
		if w.out() {
			return
		}
		if !w.validGroup(groupType, groupID) {
			return
		}
		groups := map[string]string{}
		maps.Copy(groups, w.Groups)
		groups[groupType] = groupID
		if len(groups) > 5 {
			w.warn("duckpanel: at most five group types allowed")
			return
		}
		if props != nil {
			raw := internal.ValidateProps(w.warn, props)
			if raw == nil {
				return
			}
			w.queueTrack("$group_set", map[string]any{"$group_type": groupType, "$group_id": groupID, "$set": raw}, nil, groups)
			return
		}
		w.Groups = groups
		w.save()
	})
}

// ForgetGroup removes the remembered account of this type.
func (c *Client) ForgetGroup(groupType string) {
	_ = c.call(context.Background(), func(w *worker) {
		if w.out() {
			return
		}
		if !groupTypePattern.MatchString(groupType) {
			w.warn("duckpanel: invalid group type")
			return
		}
		if _, ok := w.Groups[groupType]; ok {
			delete(w.Groups, groupType)
			w.save()
		}
	})
}

// Group remembers an account on the default client.
func Group(groupType, groupID string, props map[string]any) {
	singleton.Load().Group(groupType, groupID, props)
}

// ForgetGroup removes an account from the default client.
func ForgetGroup(groupType string) { singleton.Load().ForgetGroup(groupType) }
