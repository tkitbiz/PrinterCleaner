package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
	"github.com/tkitbiz/PrinterCleaner/internal/printer"
	"github.com/tkitbiz/PrinterCleaner/internal/schedule"
)

var kst = time.FixedZone("KST", 9*3600)

func at(hh, mm int) time.Time { return time.Date(2026, 12, 1, hh, mm, 0, 0, kst) }

// harness는 가짜 시계·가짜 인쇄·가짜 자동 시작으로 상주 프로그램을 띄운다. 진짜 프린터·레지스트리를 건드리지 않는다.
type harness struct {
	t   *testing.T
	dir string
	app *App

	mu        sync.Mutex
	now       time.Time
	reqs      []printer.Request
	result    printer.Status
	block     chan struct{} // 닫힐 때까지 인쇄가 끝나지 않는다(nil이면 바로 끝남)
	autostart []bool
	cleaned   []string
	opened    []string
	notices   []string
}

func newHarness(t *testing.T, mutate func(*config.Config)) *harness {
	t.Helper()
	h := &harness{t: t, dir: filepath.Join(t.TempDir(), "프린터 설정"), now: at(9, 0), result: printer.StatusSent}
	store := config.NewStore(h.dir)
	cfg, _, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	p := config.NewPrinter()
	p.ID, p.Name, p.Route, p.Target = "p1", "거실", config.RouteSpooler, "거실 프린터"
	cfg.Printers = []config.Printer{p}
	if mutate != nil {
		mutate(&cfg)
	}
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	a, err := New(Options{
		ConfigDir:    h.dir,
		Now:          h.clock,
		Tick:         20 * time.Millisecond,
		Print:        h.print,
		Printers:     func() ([]printer.Installed, error) { return []printer.Installed{{Name: "거실 프린터"}}, nil },
		DefaultPaper: func() config.PaperSize { return config.PaperA4 },
		OpenBrowser: func(u string) error {
			h.mu.Lock()
			h.opened = append(h.opened, u)
			h.mu.Unlock()
			return nil
		},
		OpenPreferences: func(string) error { t.Error("시험이 진짜 창을 열려 함"); return nil },
		Autostart:       fakeAutostart{h},
		CleanupJobs: func(names []string) int {
			h.mu.Lock()
			h.cleaned = append(h.cleaned, names...)
			h.mu.Unlock()
			return 0
		},
		SettingsIdle: 300 * time.Millisecond,
		Notify: func(title, message string) error { // 진짜 풍선을 띄우지 않는다
			h.mu.Lock()
			h.notices = append(h.notices, title+" | "+message)
			h.mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app = a
	return h
}

type fakeAutostart struct{ h *harness }

func (f fakeAutostart) Sync(enable bool) error {
	f.h.mu.Lock()
	f.h.autostart = append(f.h.autostart, enable)
	f.h.mu.Unlock()
	return nil
}

func (h *harness) clock() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *harness) set(t time.Time) {
	h.mu.Lock()
	h.now = t
	h.mu.Unlock()
}

func (h *harness) print(ctx context.Context, req printer.Request) printer.Result {
	h.mu.Lock()
	h.reqs = append(h.reqs, req)
	block, result := h.block, h.result
	h.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return printer.Result{Status: printer.StatusCancelled}
		}
	}
	return printer.Result{Status: result}
}

func (h *harness) prints() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.reqs)
}

// check는 한 번 판단하고 시작한 인쇄가 끝날 때까지 기다린다.
func (h *harness) check() {
	h.app.Check(context.Background())
	h.app.printing.Wait()
}

func (h *harness) state() schedule.PrinterState {
	return h.app.states.Load().Printers["p1"]
}

// 시나리오 3·4: 처음 본 뒤 첫 인쇄 시각에 한 장, 기록하고, 다음은 주기 뒤. 같은 날 두 번 찍지 않는다.
func TestScheduledPrintFlow(t *testing.T) {
	h := newHarness(t, nil)
	h.check()
	if h.prints() != 0 || !h.state().FirstSeen.Equal(at(9, 0)) {
		t.Fatalf("처음 볼 때 인쇄 %d, 처음 본 때 %v", h.prints(), h.state().FirstSeen)
	}
	if st := h.app.Status(); st.Why != schedule.WhyWaiting || !st.Next.Equal(at(10, 0)) {
		t.Errorf("상태: %+v", st)
	}
	h.set(at(10, 0))
	h.check()
	if h.prints() != 1 {
		t.Fatalf("인쇄 시각에 %d번", h.prints())
	}
	st := h.state()
	if !st.LastSuccess.Equal(at(10, 0)) || st.Rounds != 1 {
		t.Errorf("기록: %+v", st)
	}
	found := false
	for _, tx := range h.reqs[0].Page.Texts {
		found = found || strings.Contains(tx.S, "#1")
	}
	if !found {
		t.Error("첫 장에 회차 #1이 없음")
	}
	h.set(at(10, 1))
	h.check()
	h.set(at(20, 0))
	h.check()
	if h.prints() != 1 {
		t.Errorf("같은 날 %d번 인쇄", h.prints())
	}
	if st := h.app.Status(); !st.Next.Equal(time.Date(2026, 12, 8, 10, 0, 0, 0, kst)) {
		t.Errorf("다음 예정 %v", st.Next)
	}
}

// 시나리오 5: 실패하면 1시간 뒤 다시 한다.
func TestFailureRetry(t *testing.T) {
	h := newHarness(t, nil)
	h.check()
	h.result = printer.StatusFailed
	h.set(at(10, 0))
	h.check()
	h.set(at(10, 30))
	h.check()
	if h.prints() != 1 {
		t.Fatalf("실패 뒤 30분에 %d번", h.prints())
	}
	if st := h.app.Status(); st.Why != schedule.WhyRetry || !st.Next.Equal(at(11, 0)) {
		t.Errorf("상태: %+v", st)
	}
	h.result = printer.StatusSent
	h.set(at(11, 0))
	h.check()
	if h.prints() != 2 || h.state().Rounds != 1 || h.state().Failures != 0 {
		t.Errorf("다시 시도: 인쇄 %d번, 기록 %+v", h.prints(), h.state())
	}
}

// 인쇄 중인 프린터로는 예약·지금 인쇄가 겹치지 않는다.
func TestNoOverlapWhileBusy(t *testing.T) {
	h := newHarness(t, nil)
	h.check()
	h.block = make(chan struct{})
	h.set(at(10, 0))
	h.app.Check(context.Background())
	h.app.Check(context.Background())
	if n := h.app.PrintNow(context.Background()); n != 0 {
		t.Errorf("인쇄 중인데 지금 인쇄가 %d대 시작", n)
	}
	if st := h.app.Status(); st.Printing != 1 {
		t.Errorf("인쇄 중 표시: %+v", st)
	}
	close(h.block)
	h.app.printing.Wait()
	if h.prints() != 1 {
		t.Errorf("겹쳐서 %d번 인쇄", h.prints())
	}
}

// 시나리오 7: 끝낼 때 진행 중인 인쇄를 취소하고, 그 취소는 실패로 적지 않는다. 시작할 때 남은 작업을 정리한다.
func TestQuitCancelsPrint(t *testing.T) {
	h := newHarness(t, nil)
	h.check()
	h.block = make(chan struct{})
	h.set(at(10, 0))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.app.Run(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for h.prints() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("끝내기가 돌아오지 않음")
	}
	if st := h.state(); st.Failures != 0 || !st.LastSuccess.IsZero() {
		t.Errorf("끝내며 취소한 인쇄가 기록됨: %+v", st)
	}
	if len(h.cleaned) != 1 || h.cleaned[0] != "거실 프린터" {
		t.Errorf("시작할 때 정리한 프린터: %v", h.cleaned)
	}
}

// 시나리오 6: 로그인 때 시작은 설정을 따라 맞추고, 바뀔 때만 다시 맞춘다.
func TestAutostartFollowsSettings(t *testing.T) {
	h := newHarness(t, nil)
	h.check()
	h.check()
	store := config.NewStore(h.dir)
	cfg, _, _ := store.Load()
	cfg.General.StartAtLogin = false
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	h.check()
	if got := h.autostart; len(got) != 2 || !got[0] || got[1] {
		t.Errorf("자동 시작 맞춤: %v", got)
	}
}

// 시나리오 2: 트레이의 "자동 인쇄 멈추기"는 설정 파일에 남고, 멈춘 동안은 인쇄하지 않는다.
func TestPauseFromTray(t *testing.T) {
	h := newHarness(t, nil)
	h.check()
	if err := h.app.SetAutoPrint(false); err != nil {
		t.Fatal(err)
	}
	cfg, _, _ := config.NewStore(h.dir).Load()
	if cfg.General.AutoPrint {
		t.Error("설정 파일에 남지 않음")
	}
	h.set(at(10, 0))
	h.check()
	if h.prints() != 0 || h.app.Status().Why != schedule.WhyOff {
		t.Errorf("멈췄는데 인쇄 %d번, 상태 %+v", h.prints(), h.app.Status())
	}
	h.app.SetAutoPrint(true)
	h.check()
	if h.prints() != 1 {
		t.Errorf("다시 켰는데 인쇄 %d번", h.prints())
	}
}

// 시나리오 1: 설정 화면은 떠 있는 서버를 새 일회용 주소로 다시 열고, 화면에서 저장하면 상주 쪽이 바로 다시 읽는다.
// 화면의 "지금 한 장 인쇄"도 예약 인쇄와 같은 기록에 남는다. 화면을 닫으면 서버만 내려가고 프로그램은 남는다.
func TestSettingsFromResident(t *testing.T) {
	h := newHarness(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u1, err := h.app.OpenSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u2, _ := h.app.OpenSettings(ctx)
	if u3, err := h.app.SettingsURL(ctx); err != nil || u3 == u2 || len(h.opened) != 2 {
		t.Errorf("브라우저 없이 주소만: %q %v, 연 주소 %d개", u3, err, len(h.opened))
	}
	p1, _ := url.Parse(u1)
	p2, _ := url.Parse(u2)
	if u1 == u2 || p1.Host != p2.Host || len(h.opened) != 2 {
		t.Fatalf("다시 열기: %s / %s / 연 주소 %d개", u1, u2, len(h.opened))
	}

	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	if resp, err := c.Get(u2); err != nil || resp.StatusCode != 200 {
		t.Fatalf("새 주소로 열기: %v %v", resp, err)
	}
	var st struct{ Config config.Config }
	getJSON(t, c, "http://"+p2.Host+"/api/state", &st)
	st.Config.Schedule.IntervalDays = 3
	body, _ := json.Marshal(st.Config)
	send(t, c, "PUT", "http://"+p2.Host+"/api/config", string(body))
	if h.app.cfg.Schedule.IntervalDays != 3 {
		t.Errorf("저장한 뒤 상주 쪽 주기 %d", h.app.cfg.Schedule.IntervalDays)
	}

	send(t, c, "POST", "http://"+p2.Host+"/api/print", `{"printerId":"p1"}`)
	deadline := time.Now().Add(3 * time.Second)
	for h.state().Rounds == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if h.state().Rounds != 1 {
		t.Errorf("화면에서 찍은 인쇄가 기록되지 않음: %+v", h.state())
	}

	h.set(at(11, 0)) // 가짜 시계라 화면이 닫힌 뒤의 시간이 흐르도록 앞으로 돌린다
	deadline = time.Now().Add(5 * time.Second)
	for h.app.SettingsOpen() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if h.app.SettingsOpen() {
		t.Error("화면을 닫았는데 설정 서버가 내려가지 않음")
	}
}

func getJSON(t *testing.T, c *http.Client, u string, v any) {
	t.Helper()
	resp, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	json.NewDecoder(resp.Body).Decode(v)
}

func send(t *testing.T, c *http.Client, method, u, body string) {
	t.Helper()
	req, _ := http.NewRequest(method, u, strings.NewReader(body))
	pu, _ := url.Parse(u)
	req.Header.Set("Origin", "http://"+pu.Host)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("%s %s: %s", method, u, resp.Status)
	}
}

// 다시 실행한 쪽이 떠 있는 쪽에 설정 화면을 부탁한다. 토큰이 틀리면 거절하고, 끝나면 instance.json을 지운다.
func TestIPC(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "프린터 설정")
	opened := make(chan struct{}, 1)
	stop, err := ServeIPC(dir, func() { opened <- struct{}{} }, func() (string, error) { return "http://127.0.0.1:1/?token=x", nil },
		func() { t.Error("끝내기를 부탁하지 않았는데 끝냄") })
	if err != nil {
		t.Fatal(err)
	}
	if u, err := AskRunning(dir, true); err != nil || u != "http://127.0.0.1:1/?token=x" {
		t.Fatalf("주소만 받기: %q %v", u, err)
	}
	select {
	case <-opened:
		t.Fatal("주소만 달라고 했는데 화면을 엶")
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := AskRunning(dir, false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-opened:
	case <-time.After(2 * time.Second):
		t.Fatal("부탁을 받지 못함")
	}
	info, _ := readInstance(dir)
	if !pingInstance(info) {
		t.Error("살아 있는 통로를 못 알아봄")
	}
	stop()
	if _, err := AskRunning(dir, false); err == nil {
		t.Error("끝난 뒤에도 부탁이 됨")
	}
}

// 업데이트·제거가 떠 있는 프로그램을 끝낸다: 끝내기를 부탁하고 끝날 때까지 기다린다. 토큰이 틀리면 거절한다.
func TestQuitRunning(t *testing.T) {
	if !runtimeHasMutex {
		t.Skip("이 OS의 Lock은 두 번째 실행을 막지 않음")
	}
	dir := filepath.Join(t.TempDir(), "프린터 설정")
	if err := QuitRunning(dir, time.Second); err != nil {
		t.Fatalf("떠 있지 않을 때: %v", err)
	}

	release, _, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	quits := make(chan struct{}, 2)
	var stop func()
	stop, err = ServeIPC(dir, func() {}, func() (string, error) { return "", nil }, func() {
		quits <- struct{}{}
		stop()
		release() // 프로그램이 끝나면 Windows가 뮤텍스를 푸는 것과 같다
	})
	if err != nil {
		t.Fatal(err)
	}
	info, _ := readInstance(dir)
	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/quit", info.Port), nil)
	req.Header.Set("X-PrinterCleaner-Token", "틀린 토큰")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("틀린 토큰: %v %v", resp, err)
	}
	if err := QuitRunning(dir, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if len(quits) != 1 {
		t.Errorf("끝내기 부탁 %d번", len(quits))
	}

	// 끝내기를 받고도 끝나지 않으면 정해진 시간 뒤 ErrStillRunning이다.
	release2, _, _ := Lock(dir)
	defer release2()
	stop2, err := ServeIPC(dir, func() {}, func() (string, error) { return "", nil }, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer stop2()
	if err := QuitRunning(dir, 500*time.Millisecond); !errors.Is(err, ErrStillRunning) {
		t.Errorf("끝나지 않을 때: %v", err)
	}
}

// 시나리오 1: 같은 설정 폴더로는 하나만 뜬다.
func TestLockSingleInstance(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "프린터 설정")
	release, already, err := Lock(dir)
	if err != nil || already {
		t.Fatalf("첫 실행: %v %v", already, err)
	}
	if runtimeHasMutex {
		if _, again, _ := Lock(dir); !again {
			t.Error("두 번째 실행을 막지 못함")
		}
	}
	release()
	r2, again, _ := Lock(dir)
	if again {
		t.Error("첫 실행이 끝났는데 막힘")
	}
	if r2 != nil {
		r2()
	}
}

func TestStatusLine(t *testing.T) {
	now := at(15, 0)
	cases := []struct {
		lang string
		st   Status
		want string
	}{
		{"ko", Status{Printers: 0}, "설정에서 프린터를 추가하세요"},
		{"ko", Status{Printers: 1, Printing: 1, AutoPrint: true}, "인쇄 중…"},
		{"ko", Status{Printers: 1, AutoPrint: false, Why: schedule.WhyOff}, "자동 인쇄 꺼짐"},
		{"ko", Status{Printers: 1, AutoPrint: true, Why: schedule.WhyPaused, PausedTo: "2026-12-03"}, "12월 3일 (목)까지 일시 중지"},
		{"ko", Status{Printers: 1, AutoPrint: true, Why: schedule.WhyWaiting, Next: at(18, 0)}, "다음 인쇄: 오늘 18:00"},
		{"ko", Status{Printers: 1, AutoPrint: true, Why: schedule.WhyWaiting, Next: time.Date(2026, 12, 2, 10, 0, 0, 0, kst)}, "다음 인쇄: 내일 10:00"},
		{"ko", Status{Printers: 1, AutoPrint: true, Why: schedule.WhyWaiting, Next: time.Date(2026, 12, 8, 10, 0, 0, 0, kst)}, "다음 인쇄: 12월 8일 (화) 10:00"},
		{"ko", Status{Printers: 1, AutoPrint: true, Why: schedule.WhyRetry, Next: at(16, 0)}, "지난 인쇄 실패. 다시 시도: 오늘 16:00"},
		{"ko", Status{Printers: 1, AutoPrint: true, Why: schedule.WhyWaiting}, "이 컴퓨터에 설치된 프린터를 추가하세요"},
		{"en", Status{Printers: 1, AutoPrint: true, Why: schedule.WhyWaiting, Next: time.Date(2026, 12, 8, 10, 0, 0, 0, kst)}, "Next print: Tue, Dec 8 10:00"},
		{"en", Status{Printers: 1, AutoPrint: true, Why: schedule.WhyWaiting, Next: time.Date(2027, 1, 1, 10, 0, 0, 0, kst)}, "Next print: Fri, Jan 1 10:00"},
	}
	for _, c := range cases {
		if got := statusLine(c.lang, c.st, now); got != c.want {
			t.Errorf("%s %+v: %q, 기대 %q", c.lang, c.st, got, c.want)
		}
	}
	// 해가 바뀌는 날의 "내일"
	if got := formatWhen("ko", time.Date(2027, 1, 1, 10, 0, 0, 0, kst), time.Date(2026, 12, 31, 20, 0, 0, 0, kst)); got != "내일 10:00" {
		t.Errorf("해 넘김: %q", got)
	}
}

// ⑥ 시나리오 1·3: 결과마다 실행 기록에 한 줄. 연속 2번 실패하면 알림 한 번, 같은 연속 실패 동안은 다시 알리지 않고,
// 성공하면 다시 센다.
func TestHistoryAndFailureAlert(t *testing.T) {
	h := newHarness(t, func(c *config.Config) { c.General.Language = "ko" })
	h.check()
	h.result = printer.StatusFailed
	for _, hh := range []int{10, 11, 12} {
		h.set(at(hh, 0))
		h.check()
	}
	if len(h.notices) != 1 || !strings.Contains(h.notices[0], "거실: 2번 연속 인쇄하지 못했습니다") {
		t.Fatalf("알림: %q", h.notices)
	}
	h.result = printer.StatusSent
	h.set(at(13, 0)) // 그날 3번 실패했으니 오늘은 더 시도하지 않는다
	h.check()
	if h.prints() != 3 {
		t.Fatalf("하루 3번 실패한 뒤에도 시도함: %d번", h.prints())
	}
	h.set(time.Date(2026, 12, 2, 10, 0, 0, 0, kst)) // 다음 날 인쇄 시각
	h.check()
	h.result = printer.StatusTimedOut
	h.set(time.Date(2026, 12, 9, 10, 0, 0, 0, kst))
	h.check()
	h.set(time.Date(2026, 12, 9, 11, 0, 0, 0, kst))
	h.check()
	if len(h.notices) != 2 {
		t.Errorf("성공 뒤 다시 센 연속 실패에 알리지 않음: %q", h.notices)
	}

	got, err := h.app.History(0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"timedOut", "timedOut", "sent", "failed", "failed", "failed"}
	if len(got) != len(want) {
		t.Fatalf("기록 %d줄, 기대 %d줄", len(got), len(want))
	}
	for i, e := range got {
		if e.Result != want[i] || e.Printer != "거실" || e.Trigger != "scheduled" {
			t.Errorf("기록 %d: %+v", i, e)
		}
	}
	if got[2].Round != 1 || got[0].Round != 2 {
		t.Errorf("회차: 성공 #%d, 그 뒤 시도 #%d", got[2].Round, got[0].Round)
	}
	if last := h.app.LastSent()["p1"]; !last.Equal(time.Date(2026, 12, 2, 10, 0, 0, 0, kst)) {
		t.Errorf("마지막으로 보낸 때 %v", last)
	}
}

// T-023 시나리오 1·2·3·4·8: 연속 실패가 기준(2번)에 이르면 성공할 때까지 경고가 남는다(다시 켜도). 1번 실패로는
// 경고하지 않고, 알림은 한 번뿐이다. 설정 화면에는 마지막 실패 이유가 간다.
func TestFailingWarning(t *testing.T) {
	h := newHarness(t, func(c *config.Config) { c.General.Language = "ko" })
	h.check() // 9:00 처음 봄
	h.result = printer.StatusTimedOut
	h.set(at(10, 0))
	h.check()
	if f := h.app.Status().Failing; len(f) != 0 {
		t.Fatalf("1번 실패에 경고: %+v", f)
	}
	for _, hh := range []int{11, 12} {
		h.set(at(hh, 0))
		h.check()
	}
	f := h.app.Status().Failing
	if len(f) != 1 || f[0].ID != "p1" || f[0].Name != "거실" || f[0].Streak != 3 || f[0].Result != "timedOut" || !f[0].At.Equal(at(12, 0)) {
		t.Fatalf("경고: %+v", f)
	}
	if len(h.notices) != 1 {
		t.Errorf("알림은 한 번: %q", h.notices)
	}
	if w := h.app.FailingByID()["p1"]; w.Streak != 3 || w.Result != "timedOut" || !w.At.Equal(at(12, 0)) {
		t.Errorf("설정 화면 경고: %+v", w)
	}
	again, err := New(h.app.opt) // 프로그램을 다시 켜도
	if err != nil {
		t.Fatal(err)
	}
	if f := again.Status().Failing; len(f) != 1 || f[0].Streak != 3 {
		t.Errorf("다시 켠 뒤 경고: %+v", f)
	}
	h.result = printer.StatusSent
	h.set(time.Date(2026, 12, 2, 10, 0, 0, 0, kst))
	h.check()
	if f := h.app.Status().Failing; len(f) != 0 || len(h.app.FailingByID()) != 0 {
		t.Errorf("성공했는데 경고가 남음: %+v", f)
	}
}

// T-023 시나리오 5·7: 여러 대는 설정 순서로 보이고, 설정에서 지운 프린터나 기준에 못 미친 프린터는 경고하지 않는다.
func TestFailingPrinters(t *testing.T) {
	cfg := config.Default()
	for _, id := range []string{"b", "a", "c"} {
		p := config.NewPrinter()
		p.ID, p.Name = id, "프린터 "+id
		cfg.Printers = append(cfg.Printers, p)
	}
	st := schedule.State{Printers: map[string]schedule.PrinterState{
		"a":    {Streak: 2, FailResult: "failed"},
		"b":    {Streak: 5},
		"c":    {Streak: 1},
		"gone": {Streak: 9},
	}}
	got := failingPrinters(cfg, st)
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" || got[1].Name != "프린터 a" || got[1].Result != "failed" {
		t.Errorf("기준 2: %+v", got)
	}
	cfg.Notify.FailureThreshold = 3 // 기준을 올리면 그에 맞게
	if got := failingPrinters(cfg, st); len(got) != 1 || got[0].ID != "b" {
		t.Errorf("기준 3: %+v", got)
	}
	cfg.Printers = cfg.Printers[1:] // b를 지우면
	if got := failingPrinters(cfg, st); len(got) != 0 {
		t.Errorf("지운 프린터 경고: %+v", got)
	}
}

// ⑥ 시나리오 1: 기록은 설정한 개수만 남는다. 지금 인쇄는 "manual"로 남는다.
func TestHistoryKeep(t *testing.T) {
	h := newHarness(t, func(c *config.Config) { c.History.Keep = 10 })
	for i := 0; i < 12; i++ {
		h.app.PrintNow(context.Background())
		h.app.printing.Wait()
	}
	got, _ := h.app.History(0)
	if len(got) != 10 || got[0].Trigger != "manual" || got[0].Round != 12 {
		t.Errorf("기록 %d줄, 첫 줄 %+v", len(got), got[0])
	}
}
