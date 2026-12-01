package printer

import (
	"net/url"
	"strings"
	"testing"
)

// 이 PC에 WSD 포트 프린터가 있으면 Windows가 저장한 장치 정보에서 웹 페이지를 찾는다(없는 PC에서는 건너뛴다).
func TestListWSDWebPage(t *testing.T) {
	list, err := List()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range list {
		if !strings.HasPrefix(strings.ToUpper(p.Port), "WSD-") {
			continue
		}
		found = true
		u, err := url.Parse(p.WebPage)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || usableIPv4(u.Hostname()) == nil {
			t.Errorf("%s: 웹 페이지 %q", p.Name, p.WebPage)
		}
		// 세 속성을 모두 읽는다(하나만 읽혀도 링크는 나오므로 따로 본다).
		info := wsdDevice(p.Port)
		if info.presentation == "" || len(info.ips) == 0 || len(info.locations) == 0 {
			t.Errorf("%s: 장치 정보 %+v", p.Name, info)
		}
	}
	if !found {
		t.Skip("이 PC에 WSD 포트 프린터가 없음")
	}
}

// 없는 장치나 WSD가 아닌 포트는 오류 없이 빈 값이다.
func TestWSDWebPageMissing(t *testing.T) {
	for _, port := range []string{"WSD-00000000-0000-0000-0000-000000000000", "WSD-", `wsd-x\..\..`, "USB001", "nul:", "PORTPROMPT:", ""} {
		if got := wsdWebPage(port); got != "" {
			t.Errorf("%q: %q", port, got)
		}
	}
}
