// Package printer는 이 PC의 프린터와 인쇄 경로를 다룬다.
package printer

import (
	"errors"
	"net"
	"os"
	"strings"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

// Installed는 이 PC(스풀러)에 설치된 프린터 하나다.
type Installed struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
	Port    string `json:"port"`
	// WebPage는 프린터 웹 페이지다. 포트에서 주소를 알 수 있을 때만 있다.
	WebPage string `json:"webPage"`
}

// ErrNotFound는 이 PC에 그 이름의 프린터가 없다는 뜻이다.
var ErrNotFound = errors.New("the printer was not found on this computer")

// webPageForPort는 포트 이름이 IPv4 주소면(표준 TCP/IP 포트: "192.168.0.20", "IP_192.168.0.20", "192.168.0.20_1")
// 그 주소의 웹 페이지다. WSD·USB·파일 포트나 사람이 붙인 이름은 주소를 알 수 없어 빈 값이다.
func webPageForPort(port string) string {
	s := strings.TrimPrefix(port, "IP_")
	if i := strings.IndexByte(s, '_'); i >= 0 {
		s = s[:i]
	}
	ip := net.ParseIP(s)
	if ip == nil || ip.To4() == nil || ip.IsUnspecified() || ip.IsLoopback() {
		return ""
	}
	return "http://" + ip.String() + "/"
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
