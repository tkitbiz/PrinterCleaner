package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
	"github.com/tkitbiz/PrinterCleaner/internal/history"
	"github.com/tkitbiz/PrinterCleaner/internal/printer"
)

// fakePrinter는 진짜 프린터 대신 요청을 기록하고, release로 결과를 줄 때까지 "대기열에서 기다린다".
type fakePrinter struct {
	mu      sync.Mutex
	reqs    []printer.Request
	release chan printer.Result
}

func newFakePrinter() *fakePrinter { return &fakePrinter{release: make(chan printer.Result)} }

func (f *fakePrinter) print(ctx context.Context, req printer.Request) printer.Result {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	req.Progress(printer.QueueOffline)
	select {
	case r := <-f.release:
		return r
	case <-ctx.Done():
		return printer.Result{Status: printer.StatusCancelled}
	}
}

func (f *fakePrinter) requests() []printer.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]printer.Request{}, f.reqs...)
}

func savePrinter(t *testing.T, c *client, mono bool) {
	t.Helper()
	cfg := decode[state](t, c.do("GET", "/api/state", nil, nil)).Config
	p := config.NewPrinter()
	p.ID, p.Name, p.Route, p.Target, p.PaperSize = "p1", "거실", config.RouteSpooler, "거실 프린터", config.PaperLetter
	cfg.Printers = []config.Printer{p}
	if mono {
		cfg.Chart.Preset = config.PresetMono
	}
	if code, r := saveCfg(t, c, cfg, ""); code != 200 || r.Status != "saved" {
		t.Fatalf("프린터 저장: %d %+v", code, r)
	}
}

func prints(t *testing.T, c *client) map[string]printState {
	t.Helper()
	var b struct{ Prints []printState }
	if err := json.Unmarshal(c.do("GET", "/api/prints", nil, nil).Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	m := map[string]printState{}
	for _, p := range b.Prints {
		m[p.PrinterID] = p
	}
	return m
}

func waitPrint(t *testing.T, c *client, ok func(printState) bool) printState {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if p, found := prints(t, c)["p1"]; found && ok(p) {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatalf("인쇄 상태가 기대대로 되지 않음: %+v", prints(t, c))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// 시나리오 1·3·5: "지금 인쇄"는 저장된 설정으로 바로 보내고, 대기열 상태와 결과를 알려 준다.
func TestPrintNow(t *testing.T) {
	fp := newFakePrinter()
	s := newTestServer(t, testDir(t), Options{Print: fp.print})
	c := login(t, s)
	savePrinter(t, c, true)

	if w := c.do("POST", "/api/print", []byte(`{"printerId":"nope"}`), nil); w.Code != http.StatusNotFound {
		t.Errorf("저장 안 된 프린터: %d", w.Code)
	}
	w := c.do("POST", "/api/print", []byte(`{"printerId":"p1"}`), nil)
	if w.Code != http.StatusAccepted || decode[printState](t, w).State != printing {
		t.Fatalf("인쇄 시작: %d %s", w.Code, w.Body.String())
	}
	waitPrint(t, c, func(p printState) bool { return p.Detail == printer.QueueOffline })
	if w := c.do("POST", "/api/print", []byte(`{"printerId":"p1"}`), nil); w.Code != http.StatusConflict {
		t.Errorf("인쇄 중에 또 누름: %d", w.Code)
	}

	// 인쇄 중에는 화면이 닫혀도(요청이 끊겨도) 서버가 내려가지 않는다.
	s.mu.Lock()
	s.lastSeen = s.opt.Now().Add(-time.Hour)
	s.mu.Unlock()
	if s.idle() {
		t.Error("인쇄 중인데 서버가 내려가려 함")
	}

	fp.release <- printer.Result{Status: printer.StatusSent, JobID: 7}
	done := waitPrint(t, c, func(p printState) bool { return p.State == string(printer.StatusSent) })
	if done.Ended == nil || done.TimeoutMinutes != 30 {
		t.Errorf("끝난 상태: %+v", done)
	}
	s.mu.Lock()
	s.lastSeen = s.opt.Now().Add(-time.Hour) // 상태를 읽은 요청이 시각을 새로 했으므로 다시 돌린다
	s.mu.Unlock()
	if !s.idle() {
		t.Error("인쇄가 끝났는데 서버가 계속 떠 있으려 함")
	}

	reqs := fp.requests()
	if len(reqs) != 1 {
		t.Fatalf("보낸 횟수 %d", len(reqs))
	}
	r := reqs[0]
	if r.Printer.Target != "거실 프린터" || r.Page.Paper.Name != "letter" || !r.Mono || r.Timeout != 30*time.Minute {
		t.Errorf("요청: 대상 %q 용지 %s 흑백 %v 제한 %v", r.Printer.Target, r.Page.Paper.Name, r.Mono, r.Timeout)
	}
}

// 서버가 내려가면(프로그램 종료) 진행 중인 인쇄를 취소하고, 취소가 끝난 뒤에 돌아온다.
func TestShutdownCancelsPrint(t *testing.T) {
	fp := newFakePrinter()
	s := newTestServer(t, testDir(t), Options{Print: fp.print})
	c := login(t, s)
	savePrinter(t, c, false)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	c.do("POST", "/api/print", []byte(`{"printerId":"p1"}`), nil)
	waitPrint(t, c, func(p printState) bool { return p.Detail == printer.QueueOffline })
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("서버가 내려가지 않음")
	}
	s.mu.Lock()
	st := s.prints["p1"].State
	s.mu.Unlock()
	if st != string(printer.StatusCancelled) {
		t.Errorf("내려간 뒤 인쇄 상태 %s", st)
	}
}

// fakeTools는 진짜 창 대신 열려고 한 프린터 이름을 기록한다.
type fakeTools struct {
	mu     sync.Mutex
	opened []string
}

func (f *fakeTools) open(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, name)
	if name == "지워진 프린터" {
		return printer.ErrNotFound
	}
	return nil
}

func (f *fakeTools) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.opened...)
}

// T-013: 저장된 설치 프린터의 인쇄 기본 설정 창만 연다. 없는 프린터·IPP·저장 안 된 프린터는 열지 않는다.
func TestOpenPreferences(t *testing.T) {
	ft := &fakeTools{}
	s := newTestServer(t, testDir(t), Options{OpenPreferences: ft.open})
	c := login(t, s)
	cfg := decode[state](t, c.do("GET", "/api/state", nil, nil)).Config
	mk := func(id string, route config.Route, target string) config.Printer {
		p := config.NewPrinter()
		p.ID, p.Route, p.Target = id, route, target
		return p
	}
	cfg.Printers = []config.Printer{
		mk("p1", config.RouteSpooler, "거실 프린터"),
		mk("p2", config.RouteSpooler, "지워진 프린터"),
		mk("p3", config.RouteIPP, "ipp://192.168.0.10/ipp/print"),
	}
	if code, r := saveCfg(t, c, cfg, ""); code != 200 || r.Status != "saved" {
		t.Fatalf("저장: %d %+v", code, r)
	}
	cases := []struct {
		id     string
		code   int
		status string
	}{
		{"p1", http.StatusOK, "opened"},
		{"p2", http.StatusNotFound, "notFound"},
		{"p3", http.StatusBadRequest, "unsupported"},
		{"nope", http.StatusNotFound, "notSaved"},
	}
	for _, k := range cases {
		w := c.do("POST", "/api/printers/"+k.id+"/preferences", nil, nil)
		if got := decode[map[string]string](t, w)["status"]; w.Code != k.code || got != k.status {
			t.Errorf("%s: %d %s, 기대 %d %s", k.id, w.Code, got, k.code, k.status)
		}
	}
	if got := ft.names(); len(got) != 2 || got[0] != "거실 프린터" || got[1] != "지워진 프린터" {
		t.Errorf("열려고 한 프린터: %v", got)
	}
	// 다른 사이트에서 부르면 열지 않는다(Origin 검사).
	before := len(ft.names())
	c.do("POST", "/api/printers/p1/preferences", nil, map[string]string{"Origin": "http://evil.example"})
	if len(ft.names()) != before {
		t.Error("다른 사이트의 요청으로 창을 엶")
	}
}

// "지금 인쇄"도 회차(#번호)를 붙인다.
func TestPrintNowUsesRound(t *testing.T) {
	fp := newFakePrinter()
	s := newTestServer(t, testDir(t), Options{Print: fp.print, NextRound: func(id string) int { return 7 }})
	c := login(t, s)
	savePrinter(t, c, false)
	c.do("POST", "/api/print", []byte(`{"printerId":"p1"}`), nil)
	waitPrint(t, c, func(p printState) bool { return p.Detail == printer.QueueOffline })
	fp.release <- printer.Result{Status: printer.StatusSent}
	reqs := fp.requests()
	found := false
	for _, tx := range reqs[0].Page.Texts {
		found = found || strings.Contains(tx.S, "#7")
	}
	if !found {
		t.Error("색상표에 회차 #7이 없음")
	}
}

// ⑥ 시나리오 2: 기록 API는 최근 기록과 프린터별 마지막으로 보낸 때를 준다. 상주 프로그램이 없으면 빈 목록이다.
func TestHistoryEndpoint(t *testing.T) {
	when := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := newTestServer(t, testDir(t), Options{
		History: func(limit int) ([]history.Entry, error) {
			return []history.Entry{{Time: when, PrinterID: "p1", Printer: "거실", Trigger: "scheduled", Result: "sent", Round: 3}}, nil
		},
		LastSent: func() map[string]time.Time { return map[string]time.Time{"p1": when} },
		Failing: func() map[string]Failing {
			return map[string]Failing{"p2": {Streak: 2, At: when, Result: "timedOut", Detail: "error"}}
		},
	})
	c := login(t, s)
	var got struct {
		Entries  []history.Entry
		LastSent map[string]time.Time
		Failing  map[string]Failing
	}
	if err := json.Unmarshal(c.do("GET", "/api/history", nil, nil).Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) != 1 || got.Entries[0].Round != 3 || !got.LastSent["p1"].Equal(when) {
		t.Errorf("기록: %+v", got)
	}
	if f := got.Failing["p2"]; len(got.Failing) != 1 || f.Streak != 2 || f.Result != "timedOut" || f.Detail != "error" || !f.At.Equal(when) {
		t.Errorf("연속 실패 경고: %+v", got.Failing)
	}

	bare := newTestServer(t, testDir(t), Options{})
	bc := login(t, bare)
	if body := bc.do("GET", "/api/history", nil, nil).Body.String(); !strings.Contains(body, `"entries":[]`) || !strings.Contains(body, `"lastSent":{}`) || !strings.Contains(body, `"failing":{}`) {
		t.Errorf("상주 프로그램이 없을 때: %s", body)
	}
}
