// Package printer는 이 PC의 프린터와 인쇄 경로를 다룬다.
package printer

import (
	"os"
	"strings"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

// Installed는 이 PC(스풀러)에 설치된 프린터 하나다.
type Installed struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

// letterRegions는 Letter 용지를 쓰는 지역이다(나머지는 A4).
var letterRegions = map[string]bool{
	"US": true, "CA": true, "MX": true, "PR": true, "PH": true, "CL": true, "CO": true,
	"CR": true, "DO": true, "GT": true, "NI": true, "PA": true, "SV": true, "VE": true,
}

// paperForLocale은 "en_US.UTF-8"·"ko-KR" 같은 지역 이름에 맞는 용지다.
func paperForLocale(locale string) config.PaperSize {
	if i := strings.IndexAny(locale, ".@"); i >= 0 {
		locale = locale[:i]
	}
	if i := strings.LastIndexAny(locale, "_-"); i >= 0 && letterRegions[strings.ToUpper(locale[i+1:])] {
		return config.PaperLetter
	}
	return config.PaperA4
}

// localeFromEnv는 POSIX 환경 변수에서 용지에 쓰는 지역 이름을 읽는다.
func localeFromEnv() string {
	for _, k := range []string{"LC_ALL", "LC_PAPER", "LANG"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}
