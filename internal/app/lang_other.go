//go:build !windows

package app

import (
	"os"
	"strings"
)

// osLanguage는 LANGUAGE·LC_ALL·LC_MESSAGES·LANG에서 화면 언어를 읽는다.
func osLanguage() string {
	for _, k := range []string{"LANGUAGE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			if strings.HasPrefix(strings.ToLower(v), "ko") {
				return "ko"
			}
			return "en"
		}
	}
	return "en"
}
