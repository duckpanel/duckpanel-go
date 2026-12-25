package internal

import (
	"encoding/json"
	"log"
	"maps"
	"unicode/utf8"
)

type Logger func(string)

func (l Logger) warn(message string) {
	if l == nil {
		log.Print("duckpanel: " + message)
		return
	}
	l("duckpanel: " + message)
}

// ValidateTrack refuses the SDK's reserved event names and invalid names, then validates the properties.
func ValidateTrack(name string, warn Logger, layers ...map[string]any) json.RawMessage {
	switch name {
	case "$error", "$timing", "$app_start", "$screen_load", "$web_vitals", "$hang", "$frame_stats", "$network_stats", "$group_set":
		warn.warn(name + " is reserved by the SDK; event dropped")
		return nil
	}
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 255 {
		warn.warn("event name must contain 1 to 255 characters; event dropped")
		return nil
	}
	return ValidateProps(warn, layers...)
}

// ValidateProps merges layers in increasing priority order and freezes the
// validated JSON so later changes to caller properties cannot alter the queue.
func ValidateProps(warn Logger, layers ...map[string]any) json.RawMessage {
	props := map[string]any{}
	for _, layer := range layers {
		maps.Copy(props, layer)
	}
	if len(props) > 255 {
		warn.warn("more than 255 properties; event dropped")
		return nil
	}
	body := encodeProps(props)
	var values map[string]json.RawMessage
	if json.Unmarshal(body, &values) != nil {
		warn.warn("properties cannot be encoded as JSON; event dropped")
		return nil
	}
	for _, raw := range values {
		if len(raw) > 8192 {
			warn.warn("property value exceeds 8192 bytes; event dropped")
			return nil
		}
		var value any
		if json.Unmarshal(raw, &value) != nil || tooDeep(value, 3) {
			warn.warn("invalid property or depth exceeds 3; event dropped")
			return nil
		}
	}
	return body
}

func encodeProps(props map[string]any) (body []byte) {
	// A caller-defined MarshalJSON may panic.
	defer func() {
		if recover() != nil {
			body = nil
		}
	}()
	body, _ = json.Marshal(props)
	return body
}
func tooDeep(value any, left int) bool {
	switch v := value.(type) {
	case []any:
		if left == 0 {
			return true
		}
		for _, child := range v {
			if tooDeep(child, left-1) {
				return true
			}
		}
	case map[string]any:
		if left == 0 {
			return true
		}
		for _, child := range v {
			if tooDeep(child, left-1) {
				return true
			}
		}
	}
	return false
}
