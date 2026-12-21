package duckpanel

import (
	"os"
	"regexp"
	"runtime"
	"strings"
)

// Accept the language, script and region forms exposed by POSIX locales.
var localePattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z]{4})?(-([A-Za-z]{2}|[0-9]{3}))?$`)

func locale(value string) string {
	value, _, _ = strings.Cut(value, ".")
	value, _, _ = strings.Cut(value, "@")
	value = strings.ReplaceAll(value, "_", "-")
	if localePattern.MatchString(value) {
		return value
	}
	return ""
}

func automatic(version string) map[string]any {
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	props := map[string]any{"$platform": platform, "$os": platform}
	if version != "" {
		props["$app_version"] = version
	}
	if v := osVersion(); v != "" {
		props["$os_version"] = v
	}
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := os.Getenv(key); value != "" {
			if tag := locale(value); tag != "" {
				props["$locale"] = tag
			}
			break
		}
	}
	return props
}
