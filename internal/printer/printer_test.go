package printer

import (
	"testing"
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/chart"
	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

func TestQueueDetail(t *testing.T) {
	cases := map[uint32]string{
		0:                                 QueueWaiting,
		jobSpooling:                       QueueWaiting,
		jobPrinting:                       QueuePrinting,
		jobPaused:                         QueuePaused,
		jobPrinting | jobOffline:          QueueOffline,
		jobPaperOut | jobPrinting:         QueuePaperOut,
		jobError | jobPaused:              QueueError,
		jobBlockedDevQ:                    QueueError,
		jobUserIntervention | jobPrinting: QueueAttention,
	}
	for st, want := range cases {
		if got := queueDetail(st); got != want {
			t.Errorf("%#x: %s, 기대 %s", st, got, want)
		}
	}
	if !jobDone(jobPrinted) || !jobDone(jobComplete) || jobDone(jobPrinting) {
		t.Error("끝남 판단이 틀림")
	}
	if !jobGoingAway(jobDeleting) || jobGoingAway(jobPaused) {
		t.Error("지우는 중 판단이 틀림")
	}
}

// mm 영역을 장치 화소로: 600dpi, 인쇄 가능 영역이 용지 가장자리에서 (100, 50)화소 안쪽에서 시작한다.
func TestDeviceBox(t *testing.T) {
	x, y, w, h := deviceBox(chart.Box{X: 25.4, Y: 50.8, W: 1, H: 0.01}, 600, 600, 100, 50, 0, 0)
	if x != 500 || y != 1150 || w != 24 || h != 1 {
		t.Errorf("%d %d %d %d", x, y, w, h)
	}
	x, _, _, _ = deviceBox(chart.Box{X: 0}, 300, 300, 0, 0, 2.54, 0) // 실제 용지가 더 넓으면 가운데로 민다
	if x != 30 {
		t.Errorf("가운데 맞춤 %d", x)
	}
}

func TestNewRequest(t *testing.T) {
	cfg := config.Default()
	cfg.Chart.Preset = config.PresetMono
	p := config.NewPrinter()
	p.ID, p.Route, p.Target, p.QueueTimeoutMinutes = "a", config.RouteSpooler, "x", 45
	req, err := NewRequest(cfg, p, config.PaperLetter, "2026-12-01", 7)
	if err != nil {
		t.Fatal(err)
	}
	if req.Page.Paper.Name != "letter" || !req.Mono || req.Timeout != 45*time.Minute {
		t.Errorf("요청: 용지 %s 흑백 %v 제한 %v", req.Page.Paper.Name, req.Mono, req.Timeout)
	}
	p.PaperSize = config.PaperA4
	if req, _ := NewRequest(config.Default(), p, config.PaperLetter, "", 0); req.Page.Paper.Name != "a4" || req.Mono {
		t.Errorf("A4 컬러: %s %v", req.Page.Paper.Name, req.Mono)
	}
}

func TestPaperForLocale(t *testing.T) {
	cases := map[string]config.PaperSize{
		"en_US.UTF-8": config.PaperLetter,
		"en-US":       config.PaperLetter,
		"fr_CA":       config.PaperLetter,
		"es_MX@euro":  config.PaperLetter,
		"ko_KR.UTF-8": config.PaperA4,
		"ko-KR":       config.PaperA4,
		"en_GB":       config.PaperA4,
		"de_DE":       config.PaperA4,
		"C":           config.PaperA4,
		"":            config.PaperA4,
	}
	for in, want := range cases {
		if got := paperForLocale(in); got != want {
			t.Errorf("%q: %s, 기대 %s", in, got, want)
		}
	}
}

// 실제 PC의 목록을 읽어 본다(목록이 비어도 오류만 없으면 된다).
func TestListDoesNotFail(t *testing.T) {
	list, err := List()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("설치된 프린터 %d대", len(list))
	if p := DefaultPaper(); p != config.PaperA4 && p != config.PaperLetter {
		t.Errorf("기본 용지 %q", p)
	}
}

// 포트 이름이 IPv4 주소일 때만 웹 페이지를 안다. WSD·USB·파일 포트나 사람이 붙인 이름은 모른다.
func TestWebPageForPort(t *testing.T) {
	cases := map[string]string{
		"192.168.0.20":    "http://192.168.0.20/",
		"IP_192.168.0.20": "http://192.168.0.20/",
		"192.168.0.20_1":  "http://192.168.0.20/",
		"WSD-0b1a3474-c7b3-43d3-a236-5a6b92b70250": "",
		"USB001":        "",
		"PORTPROMPT:":   "",
		"nul:":          "",
		"MyPrinterPort": "",
		"127.0.0.1":     "",
		"0.0.0.0":       "",
		"":              "",
	}
	for port, want := range cases {
		if got := webPageForPort(port); got != want {
			t.Errorf("%q: %q, 기대 %q", port, got, want)
		}
	}
}

// 프린터가 알린 웹 주소는 그 프린터의 IPv4 주소를 가리킬 때만 쓰고, 아니면 IPv4 주소로 만든다.
func TestWebPageForDevice(t *testing.T) {
	ip := []string{"192.168.45.131"}
	cases := []struct {
		name, presentation string
		addrs              []string
		want               string
	}{
		{"알린 주소", "http://192.168.45.131", ip, "http://192.168.45.131/"},
		{"경로·https·포트 유지", "HTTPS://192.168.45.131:8443/sws/index.html", ip, "https://192.168.45.131:8443/sws/index.html"},
		{"다른 IP", "http://192.168.45.99/", ip, "http://192.168.45.131/"},
		{"외부 사이트", "https://example.com/", ip, "http://192.168.45.131/"},
		{"호스트 이름", "http://NPI3C5D.local/", ip, "http://192.168.45.131/"},
		{"http·https 아님", "ftp://192.168.45.131/", ip, "http://192.168.45.131/"},
		{"스크립트", "javascript:alert(1)", ip, "http://192.168.45.131/"},
		{"계정 붙은 주소", "http://admin@192.168.45.131/", ip, "http://192.168.45.131/"},
		{"알린 주소 없음", "", ip, "http://192.168.45.131/"},
		{"두 번째 주소와 같음", "http://10.0.0.5/", []string{"192.168.45.131", "10.0.0.5"}, "http://10.0.0.5/"},
		{"IPv6 먼저", "", []string{"fe80::b222:7aff:febb:3c5d", "192.168.45.131"}, "http://192.168.45.131/"},
		{"IPv6만", "http://[fe80::1]/", []string{"fe80::b222:7aff:febb:3c5d"}, ""},
		{"주소 모름", "http://192.168.45.131/", nil, ""},
		{"쓸 수 없는 주소", "", []string{"127.0.0.1", "0.0.0.0", "224.0.0.251", "255.255.255.255", "printer.local"}, ""},
	}
	for _, c := range cases {
		if got := webPageForDevice(c.presentation, c.addrs); got != c.want {
			t.Errorf("%s: %q, 기대 %q", c.name, got, c.want)
		}
	}
}

// 실제 PC의 목록에 포트가 담긴다.
func TestListHasPorts(t *testing.T) {
	list, err := List()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if p.Port == "" {
			t.Errorf("%s: 포트가 비었음", p.Name)
		}
	}
}
