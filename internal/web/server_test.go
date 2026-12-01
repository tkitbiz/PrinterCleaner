package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
	"github.com/tkitbiz/PrinterCleaner/internal/printer"
	"github.com/tkitbiz/PrinterCleaner/internal/version"
)

func testDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "프린터 설정", "하위 폴더")
}

func fakePrinters() ([]printer.Installed, error) {
	return []printer.Installed{
		{Name: "거실 프린터", Default: true, Port: "WSD-1234"},
		{Name: "Office Laser", Port: "IP_192.168.0.20", WebPage: "http://192.168.0.20/"},
	}, nil
}

func newTestServer(t *testing.T, dir string, opt Options) *Server {
	t.Helper()
	if opt.Printers == nil {
		opt.Printers = fakePrinters
	}
	if opt.DefaultPaper == nil {
		opt.DefaultPaper = func() config.PaperSize { return config.PaperA4 }
	}
	if opt.Platform == "" {
		opt.Platform = "windows"
	}
	if opt.Now == nil {
		opt.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local) }
	}
	// 시험은 진짜 프린터로 보내거나 진짜 창을 띄우지 않는다. 가짜를 넣지 않은 시험이 부르면 실패한다.
	if opt.Print == nil {
		opt.Print = func(ctx context.Context, req printer.Request) printer.Result {
			t.Error("시험이 진짜 프린터로 보내려 함")
			return printer.Result{Status: printer.StatusFailed}
		}
	}
	if opt.OpenPreferences == nil {
		opt.OpenPreferences = func(name string) error {
			t.Error("시험이 진짜 창을 열려 함")
			return nil
		}
	}
	s, err := New(config.NewStore(dir), opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.ln.Close() })
	return s
}

// client는 서버의 Handler를 직접 부르는 시험용 브라우저다. 쿠키를 기억한다.
type client struct {
	t      *testing.T
	s      *Server
	cookie *http.Cookie
}

func (c *client) do(method, target string, body []byte, hdr map[string]string) *httptest.ResponseRecorder {
	c.t.Helper()
	r := httptest.NewRequest(method, target, bytes.NewReader(body))
	r.Host = c.s.addr
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	if method != http.MethodGet {
		r.Header.Set("Origin", "http://"+c.s.addr)
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		if k == "Host" {
			r.Host = v
			continue
		}
		if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	c.s.Handler().ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.Name == c.s.cookie {
			c.cookie = ck
		}
	}
	return w
}

// login은 주소의 토큰으로 처음 연다.
func login(t *testing.T, s *Server) *client {
	t.Helper()
	c := &client{t: t, s: s}
	u, _ := url.Parse(s.URL())
	w := c.do(http.MethodGet, u.RequestURI(), nil, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" || c.cookie == nil {
		t.Fatalf("토큰으로 열기: %d %v", w.Code, w.Header())
	}
	if !c.cookie.HttpOnly || c.cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("쿠키 속성: %+v", c.cookie)
	}
	return c
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("응답 %d %q: %v", w.Code, w.Body.String(), err)
	}
	return v
}

// 시나리오 1: 토큰은 한 번만 쓸 수 있고, 쿠키 없는 요청·다른 Host·다른 Origin은 거부한다.
func TestAccessControl(t *testing.T) {
	s := newTestServer(t, testDir(t), Options{})
	if !strings.HasPrefix(s.URL(), "http://127.0.0.1:") {
		t.Fatalf("127.0.0.1이 아님: %s", s.URL())
	}
	c := login(t, s)
	if w := c.do("GET", "/api/state", nil, nil); w.Code != 200 {
		t.Fatalf("로그인 뒤 상태: %d", w.Code)
	}
	if h := c.do("GET", "/", nil, nil).Header().Get("Content-Security-Policy"); !strings.Contains(h, "default-src 'none'") {
		t.Errorf("CSP: %q", h)
	}

	stranger := &client{t: t, s: s}
	u, _ := url.Parse(s.URL())
	if w := stranger.do("GET", u.RequestURI(), nil, nil); w.Code != http.StatusForbidden || stranger.cookie != nil {
		t.Errorf("쓴 토큰을 다시 받음: %d", w.Code)
	}
	if w := stranger.do("GET", "/?token=00", nil, nil); w.Code != http.StatusForbidden {
		t.Errorf("틀린 토큰: %d", w.Code)
	}
	for _, p := range []string{"/", "/api/state", "/static/app.js", "/api/chart.png?preset=color&ink=normal&paper=a4"} {
		if w := stranger.do("GET", p, nil, nil); w.Code != http.StatusForbidden {
			t.Errorf("쿠키 없이 %s: %d", p, w.Code)
		}
	}
	if w := c.do("GET", "/api/state", nil, map[string]string{"Host": "evil.example:80"}); w.Code != http.StatusForbidden {
		t.Errorf("다른 Host: %d", w.Code)
	}
	body, _ := json.Marshal(config.Default())
	for name, origin := range map[string]string{"다른 사이트": "http://evil.example", "Origin 없음": ""} {
		if w := c.do("PUT", "/api/config", body, map[string]string{"Origin": origin}); w.Code != http.StatusForbidden {
			t.Errorf("%s에서 저장: %d", name, w.Code)
		}
	}
	if w := c.do("PUT", "/api/config", body, map[string]string{"Content-Type": "text/plain"}); w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("JSON이 아닌 저장: %d", w.Code)
	}
}

func saveCfg(t *testing.T, c *client, cfg config.Config, query string) (int, saveResult) {
	t.Helper()
	body, _ := json.Marshal(cfg)
	w := c.do("PUT", "/api/config"+query, body, nil)
	return w.Code, decode[saveResult](t, w)
}

// 시나리오 2: 저장하면 파일에 남고, 틀린 항목은 모두 알리되 나머지는 저장한다.
func TestSaveKeepsValidChanges(t *testing.T) {
	dir := testDir(t)
	s := newTestServer(t, dir, Options{})
	c := login(t, s)
	cfg := decode[state](t, c.do("GET", "/api/state", nil, nil)).Config

	cfg.Schedule.IntervalDays = 14
	if code, r := saveCfg(t, c, cfg, ""); code != 200 || r.Status != "saved" {
		t.Fatalf("저장: %d %+v", code, r)
	}
	if got := mustReadConfig(t, dir); got.Schedule.IntervalDays != 14 {
		t.Fatalf("파일의 주기 %d", got.Schedule.IntervalDays)
	}

	cfg.Schedule.IntervalDays = 0
	cfg.Notify.FailureThreshold = 0
	cfg.Chart.InkUsage = config.InkHeavy
	code, r := saveCfg(t, c, cfg, "")
	if code != 200 || r.Status != "partial" || len(r.Errors) != 2 {
		t.Fatalf("일부 저장: %d %+v", code, r)
	}
	for _, e := range r.Errors {
		if e.Format == "" || e.Args == nil {
			t.Errorf("번역할 형식이 없음: %+v", e)
		}
	}
	got := mustReadConfig(t, dir)
	if got.Schedule.IntervalDays != 14 || got.Notify.FailureThreshold != 2 || got.Chart.InkUsage != config.InkHeavy {
		t.Errorf("파일: 주기 %d 알림 %d 잉크 %s", got.Schedule.IntervalDays, got.Notify.FailureThreshold, got.Chart.InkUsage)
	}
	if _, r := saveCfg(t, c, cfg, ""); r.Status != "invalid" {
		t.Errorf("틀린 항목뿐이면 invalid여야 함: %s", r.Status)
	}
}

func mustReadConfig(t *testing.T, dir string) config.Config {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// 시나리오 3: 깨진 파일을 되살린 일은 한 번만 알린다.
func TestLoadNoticeShownOnce(t *testing.T) {
	dir := testDir(t)
	os.MkdirAll(dir, 0o700)
	good, _ := json.Marshal(config.Default())
	os.WriteFile(filepath.Join(dir, "config.json.bak"), good, 0o600)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte("{broken"), 0o600)
	s := newTestServer(t, dir, Options{})
	c := login(t, s)
	first := decode[state](t, c.do("GET", "/api/state", nil, nil))
	if first.Notice == nil || first.Notice.Kind != "restored" || len(first.Notice.Preserved) != 1 {
		t.Fatalf("알림: %+v", first.Notice)
	}
	if again := decode[state](t, c.do("GET", "/api/state", nil, nil)); again.Notice != nil {
		t.Errorf("두 번 알림: %+v", again.Notice)
	}
}

// 시나리오 3: 다른 프로그램이 바꾼 파일은 덮어쓰지 않고 알린다. 사용자가 고르면 다시 읽거나 덮어쓴다.
func TestExternalChange(t *testing.T) {
	dir := testDir(t)
	s := newTestServer(t, dir, Options{})
	c := login(t, s)
	cfg := decode[state](t, c.do("GET", "/api/state", nil, nil)).Config

	other := config.Default()
	other.Schedule.IntervalDays = 9
	data, _ := json.Marshal(other)
	os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600)

	if p := decode[map[string]bool](t, c.do("GET", "/api/ping", nil, nil)); !p["changed"] {
		t.Error("ping이 밖의 변경을 못 알아챔")
	}
	cfg.Schedule.IntervalDays = 3
	if code, r := saveCfg(t, c, cfg, ""); code != http.StatusConflict || r.Status != "conflict" {
		t.Fatalf("충돌이어야 함: %d %+v", code, r)
	}
	if got := mustReadConfig(t, dir); got.Schedule.IntervalDays != 9 {
		t.Fatal("밖의 변경을 덮어씀")
	}

	reloaded := decode[state](t, c.do("POST", "/api/reload", nil, nil))
	if reloaded.Config.Schedule.IntervalDays != 9 {
		t.Errorf("다시 읽은 주기 %d", reloaded.Config.Schedule.IntervalDays)
	}

	os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600) // 다시 밖에서 씀(내용은 같아도 읽은 뒤의 쓰기)
	other.Schedule.IntervalDays = 11
	data, _ = json.Marshal(other)
	os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600)
	if code, r := saveCfg(t, c, cfg, "?force=1"); code != 200 || r.Status != "saved" {
		t.Fatalf("덮어쓰기: %d %+v", code, r)
	}
	if got := mustReadConfig(t, dir); got.Schedule.IntervalDays != 3 {
		t.Errorf("덮어쓴 주기 %d", got.Schedule.IntervalDays)
	}
}

// 시나리오 3: 더 새 버전이 만든 파일은 읽기만 한다.
func TestNewerFileIsReadOnly(t *testing.T) {
	dir := testDir(t)
	os.MkdirAll(dir, 0o700)
	newer := config.Default()
	newer.Version = config.CurrentVersion + 1
	data, _ := json.Marshal(newer)
	os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600)
	s := newTestServer(t, dir, Options{})
	c := login(t, s)
	st := decode[state](t, c.do("GET", "/api/state", nil, nil))
	if !st.ReadOnly || st.Notice == nil || st.Notice.Kind != "newer" {
		t.Fatalf("읽기 전용 알림: %+v %+v", st.ReadOnly, st.Notice)
	}
	if code, r := saveCfg(t, c, st.Config, ""); code != http.StatusConflict || r.Status != "readonly" {
		t.Errorf("읽기 전용인데 저장: %d %+v", code, r)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if !bytes.Equal(after, data) {
		t.Error("새 버전 파일이 바뀜")
	}
}

// 시나리오 4: 미리보기 그림·예상 잉크·PDF를 아직 저장하지 않은 값으로 만든다.
func TestChartEndpoints(t *testing.T) {
	s := newTestServer(t, testDir(t), Options{})
	c := login(t, s)
	q := "?preset=color&ink=heavy&diag=1&date=1&paper=letter&extra=%23FF8800"
	png := c.do("GET", "/api/chart.png"+q, nil, nil)
	if png.Code != 200 || png.Header().Get("Content-Type") != "image/png" || !bytes.HasPrefix(png.Body.Bytes(), []byte("\x89PNG")) {
		t.Fatalf("PNG: %d %s", png.Code, png.Header().Get("Content-Type"))
	}
	pdf := c.do("GET", "/api/chart.pdf"+q, nil, nil)
	if pdf.Code != 200 || !bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")) ||
		!strings.Contains(pdf.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("PDF: %d %v", pdf.Code, pdf.Header())
	}
	e := decode[map[string]float64](t, c.do("GET", "/api/estimate"+q, nil, nil))
	if e["total"] < 19.5 || e["total"] > 20.5 || e["c"] <= 0 || e["k"] <= 0 {
		t.Errorf("예상 잉크: %v", e)
	}
	light := decode[map[string]float64](t, c.do("GET", "/api/estimate?preset=mono&ink=light&paper=a4", nil, nil))
	if light["total"] < 4.5 || light["total"] > 5.5 || light["c"] != 0 {
		t.Errorf("흑백 가볍게: %v", light)
	}
	for _, bad := range []string{"?preset=x&ink=normal&paper=a4", "?preset=color&ink=normal&paper=auto",
		"?preset=color&ink=normal&paper=a4&extra=red"} {
		if w := c.do("GET", "/api/chart.png"+bad, nil, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
}

func TestPrintersEndpoint(t *testing.T) {
	s := newTestServer(t, testDir(t), Options{})
	c := login(t, s)
	got := decode[map[string][]printer.Installed](t, c.do("GET", "/api/printers", nil, nil))["printers"]
	if len(got) != 2 || got[0].Name != "거실 프린터" || !got[0].Default {
		t.Errorf("프린터 목록: %+v", got)
	}
}

// 시나리오 8: 화면이 신호를 보내는 동안은 살아 있고, 끊기면 IdleTimeout 뒤에 내려간다.
func TestIdleShutdown(t *testing.T) {
	s := newTestServer(t, testDir(t), Options{IdleTimeout: 400 * time.Millisecond, Now: time.Now})
	c := login(t, s)
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- s.Run(context.Background()) }()

	var pings atomic.Int32
	stop := make(chan struct{})
	go func() {
		tk := time.NewTicker(100 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				c.do("GET", "/api/ping", nil, nil)
				pings.Add(1)
			}
		}
	}()
	select {
	case <-done:
		t.Fatal("신호를 보내는데 내려감")
	case <-time.After(1200 * time.Millisecond):
	}
	close(stop)
	stopped := time.Now()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("신호 %d번 동안 유지, 끊긴 뒤 %v 만에 내려감(전체 %v)", pings.Load(),
			time.Since(stopped).Round(10*time.Millisecond), time.Since(start).Round(10*time.Millisecond))
	case <-time.After(3 * time.Second):
		t.Fatal("신호가 끊겼는데 내려가지 않음")
	}
	if _, err := http.Get("http://" + s.addr + "/"); err == nil {
		t.Error("내려간 뒤에도 연결됨")
	}
}

// 상주 프로그램이 설정을 다시 열 때: 새 주소마다 토큰이 따로 있고, 각각 한 번만 쓸 수 있다.
func TestNewURLTokens(t *testing.T) {
	s := newTestServer(t, testDir(t), Options{})
	login(t, s) // 첫 주소를 씀
	for i := 0; i < 2; i++ {
		c := &client{t: t, s: s}
		u, _ := url.Parse(s.NewURL())
		if w := c.do("GET", u.RequestURI(), nil, nil); w.Code != http.StatusSeeOther || c.cookie == nil {
			t.Fatalf("%d번째 새 주소: %d", i+1, w.Code)
		}
		again := &client{t: t, s: s}
		if w := again.do("GET", u.RequestURI(), nil, nil); w.Code != http.StatusForbidden {
			t.Errorf("%d번째 새 주소를 두 번 씀: %d", i+1, w.Code)
		}
	}
}

// 저장하면 OnSaved가 불리고, 상주 프로그램이 먼저 읽으며 생긴 일(되살림)은 화면에 알린다.
func TestOnSavedAndPendingLoad(t *testing.T) {
	saved := 0
	pending := &config.LoadResult{Status: config.RestoredBackup, Preserved: []string{"config.json.broken-1"}}
	s := newTestServer(t, testDir(t), Options{OnSaved: func() { saved++ }, PendingLoad: pending})
	c := login(t, s)
	st := decode[state](t, c.do("GET", "/api/state", nil, nil))
	if st.Notice == nil || st.Notice.Kind != "restored" {
		t.Errorf("미리 생긴 일을 알리지 않음: %+v", st.Notice)
	}
	st.Config.Schedule.IntervalDays = 5
	saveCfg(t, c, st.Config, "")
	if saved != 1 {
		t.Errorf("OnSaved %d번", saved)
	}
}

// 설정 화면은 버전을 보인다.
func TestStateHasVersion(t *testing.T) {
	s := newTestServer(t, testDir(t), Options{})
	c := login(t, s)
	if v := decode[state](t, c.do("GET", "/api/state", nil, nil)).Version; v == "" || v != version.Version {
		t.Errorf("버전 %q", v)
	}
}
