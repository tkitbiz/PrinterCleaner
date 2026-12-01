package printer

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

// 시험은 Windows에 들어 있는 가상 프린터 "Microsoft Print to PDF"로만, 그것도 늘 파일로만 인쇄한다.
// 진짜 프린터로는 절대 보내지 않는다(잉크·종이·소음).
const pdfPrinter = "Microsoft Print to PDF"

const samplesEnv = "PRINTERCLEANER_PRINT_SAMPLES"

func pdfRequest(t *testing.T, paper config.PaperSize, preset config.Preset) (Request, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("-short에서는 건너뜀")
	}
	list, err := List()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range list {
		found = found || p.Name == pdfPrinter
	}
	if !found {
		t.Skip(pdfPrinter + "가 없어 건너뜀")
	}
	dir := filepath.Join(t.TempDir(), "인쇄 결과 폴더")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Chart.Preset = preset
	p := config.NewPrinter()
	p.ID, p.Route, p.Target, p.PaperSize = "t", config.RouteSpooler, pdfPrinter, paper
	req, err := NewRequest(cfg, p, config.PaperA4, "2026-12-01", 3)
	if err != nil {
		t.Fatal(err)
	}
	req.Output = filepath.Join(dir, "색상표.pdf")
	req.Poll = 100 * time.Millisecond
	req.Timeout = time.Minute
	return req, req.Output
}

// mustBeSafe는 보내기 직전에 한 번 더 확인한다.
func mustBeSafe(t *testing.T, req Request) {
	t.Helper()
	if req.Printer.Target != pdfPrinter || req.Output == "" {
		t.Fatalf("시험이 진짜 프린터로 보내려 함: %q %q", req.Printer.Target, req.Output)
	}
}

var mediaBox = regexp.MustCompile(`/MediaBox\s*\[\s*0(?:\.0*)?\s+0(?:\.0*)?\s+([\d.]+)\s+([\d.]+)\s*\]`)

// 시나리오 2·3·6: 색상표를 드라이버로 보내면 정한 용지 크기의 PDF가 나오고, 결과는 "보냄"이다.
func TestPrintToPDF(t *testing.T) {
	cases := []struct {
		paper  config.PaperSize
		preset config.Preset
		w, h   float64
	}{
		{config.PaperA4, config.PresetColor, 595, 842},
		{config.PaperLetter, config.PresetColor, 612, 792},
		{config.PaperAuto, config.PresetMono, 595, 842}, // auto는 지역 설정(시험에서는 A4)
	}
	for _, c := range cases {
		req, out := pdfRequest(t, c.paper, c.preset)
		mustBeSafe(t, req)
		start := time.Now()
		res := Print(context.Background(), req)
		if res.Status != StatusSent || res.JobID == 0 {
			t.Fatalf("%s/%s: 결과 %+v", c.paper, c.preset, res)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatalf("%s: 결과 파일이 없음: %v", c.paper, err)
		}
		if dir := os.Getenv(samplesEnv); dir != "" {
			os.MkdirAll(dir, 0o755)
			os.WriteFile(filepath.Join(dir, "print-"+string(c.paper)+"-"+string(c.preset)+".pdf"), data, 0o644)
		}
		m := mediaBox.FindSubmatch(data)
		if len(data) < 1000 || string(data[:5]) != "%PDF-" || m == nil {
			t.Fatalf("%s: PDF가 아님(%d바이트)", c.paper, len(data))
		}
		w, _ := strconv.ParseFloat(string(m[1]), 64)
		h, _ := strconv.ParseFloat(string(m[2]), 64)
		if abs(w-c.w) > 2 || abs(h-c.h) > 2 {
			t.Errorf("%s: 쪽 크기 %gx%g, 기대 %gx%g", c.paper, w, h, c.w, c.h)
		}
		t.Logf("%s/%s: 작업 %d, %d바이트, %v", c.paper, c.preset, res.JobID, len(data), time.Since(start).Round(time.Millisecond))
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// 시나리오 4: 대기열에서 제한 시간을 넘기면 작업을 취소한다(시험에서는 작업을 일시 정지해 머물게 한다).
func TestPrintTimeoutCancels(t *testing.T) {
	req, _ := pdfRequest(t, config.PaperA4, config.PresetColor)
	var mu sync.Mutex
	var details []string
	req.Progress = func(d string) {
		mu.Lock()
		details = append(details, d)
		mu.Unlock()
	}
	req.afterStart = func(job uint32) {
		if err := pauseJob(pdfPrinter, job); err != nil {
			t.Errorf("일시 정지 실패: %v", err)
		}
	}
	req.Timeout = 1500 * time.Millisecond
	mustBeSafe(t, req)
	start := time.Now()
	res := Print(context.Background(), req)
	if res.Status != StatusTimedOut {
		t.Fatalf("결과 %+v", res)
	}
	if took := time.Since(start); took < req.Timeout || took > 10*time.Second {
		t.Errorf("취소까지 %v", took)
	}
	mustBeGone(t, res.JobID)
	mu.Lock()
	defer mu.Unlock()
	if len(details) == 0 || details[len(details)-1] != QueuePaused {
		t.Errorf("대기열 상태 알림: %v", details)
	}
}

// 시나리오 4: 프로그램이 끝나면(ctx 취소) 대기열의 작업을 남기지 않고 취소한다.
func TestPrintStopsWithContext(t *testing.T) {
	req, _ := pdfRequest(t, config.PaperA4, config.PresetColor)
	req.afterStart = func(job uint32) { pauseJob(pdfPrinter, job) }
	mustBeSafe(t, req)
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	res := Print(ctx, req)
	if res.Status != StatusCancelled {
		t.Fatalf("결과 %+v", res)
	}
	mustBeGone(t, res.JobID)
}

func mustBeGone(t *testing.T, job uint32) {
	t.Helper()
	h, err := openPrinter(pdfPrinter)
	if err != nil {
		t.Fatal(err)
	}
	defer procClosePrinter.Call(uintptr(h))
	if _, ok, _ := jobStatus(h, job); ok {
		cancelJob(h, job) // 시험이 실패해도 사용자의 대기열에 남기지 않는다
		t.Errorf("작업 %d가 대기열에 남아 있음", job)
	}
}

// 시나리오 5: 없는 프린터는 이유와 함께 실패한다.
func TestPrintUnknownPrinter(t *testing.T) {
	p := config.NewPrinter()
	p.ID, p.Route, p.Target = "x", config.RouteSpooler, "없는 프린터 PrinterCleaner 시험"
	req, err := NewRequest(config.Default(), p, config.PaperA4, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	res := Print(context.Background(), req)
	if res.Status != StatusFailed || res.Detail == "" {
		t.Fatalf("결과 %+v", res)
	}
	t.Logf("실패 이유: %s", res.Detail)
}

// pauseJob은 작업을 일시 정지해 대기열에 머물게 한다.
func pauseJob(printerName string, job uint32) error {
	h, err := openPrinter(printerName)
	if err != nil {
		return err
	}
	defer procClosePrinter.Call(uintptr(h))
	if r, _, err := procSetJob.Call(uintptr(h), uintptr(job), 0, 0, jobControlPause); r == 0 {
		return err
	}
	return nil
}

// 프로그램이 갑자기 끝나 남은 작업은 다음 시작 때 지운다(시험: 작업을 멈춰 남긴 뒤 정리한다).
func TestCleanupJobs(t *testing.T) {
	req, _ := pdfRequest(t, config.PaperA4, config.PresetColor)
	mustBeSafe(t, req)
	started := make(chan uint32, 1)
	req.afterStart = func(job uint32) { pauseJob(pdfPrinter, job) }
	h, err := openPrinter(pdfPrinter)
	if err != nil {
		t.Fatal(err)
	}
	defer procClosePrinter.Call(uintptr(h))
	dm, err := devModeFor(h, req)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { spool(req, dm, started); close(done) }() // 멈춘 작업에서 EndDoc이 기다린다
	job := <-started
	time.Sleep(300 * time.Millisecond)
	if n := CleanupJobs([]string{pdfPrinter, "없는 프린터 PrinterCleaner 시험"}); n != 1 {
		t.Errorf("지운 작업 %d개, 기대 1개", n)
	}
	mustBeGone(t, job)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("작업을 지웠는데 EndDoc이 돌아오지 않음")
	}
}
