// Package app은 상주 프로그램이다. 1분마다 인쇄할 때인지 판단해 인쇄하고, 결과를 기록하고,
// 트레이와 설정 화면에 상태를 내준다.
package app

import (
	"context"
	"errors"
	"runtime/debug"
	"sync"
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
	"github.com/tkitbiz/PrinterCleaner/internal/history"
	"github.com/tkitbiz/PrinterCleaner/internal/printer"
	"github.com/tkitbiz/PrinterCleaner/internal/schedule"
	"github.com/tkitbiz/PrinterCleaner/internal/web"
)

// Options는 상주 프로그램이 바깥에 기대는 것이다. 비워 두면 실제 PC의 것을 쓴다(시험에서는 가짜를 넣는다).
type Options struct {
	ConfigDir       string
	Now             func() time.Time
	Tick            time.Duration // 판단 간격(기본 1분)
	Print           func(ctx context.Context, req printer.Request) printer.Result
	Printers        func() ([]printer.Installed, error)
	DefaultPaper    func() config.PaperSize
	OpenBrowser     func(url string) error
	OpenPreferences func(name string) error
	Autostart       Autostart
	CleanupJobs     func(printerNames []string) int
	SettingsIdle    time.Duration // 설정 화면 서버가 내려가기까지(기본 web.DefaultIdleTimeout)
	// Notify는 연속 실패를 알린다(기본: 트레이 풍선).
	Notify func(title, message string) error
}

// Autostart는 로그인 때 시작하도록 등록하거나 지운다.
type Autostart interface {
	Sync(enable bool) error
}

// Status는 트레이가 보일 지금 상태다.
type Status struct {
	Printers  int
	Printing  int
	AutoPrint bool
	Why       schedule.Why // 가장 이른 프린터의 이유
	Next      time.Time    // 가장 이른 다음 인쇄
	PausedTo  string       // 일시 중지 날짜(YYYY-MM-DD)
	Failing   []Failing    // 연속 실패로 경고 중인 프린터(설정 순서)
}

// Failing은 알림 기준만큼 잇달아 인쇄하지 못한 프린터다. 성공할 때까지 트레이와 설정 화면에 경고를 둔다
// (트레이 풍선은 잠깐 떴다 사라지고 알림 센터에 남지 않아서).
type Failing struct {
	ID, Name string
	Streak   int
	At       time.Time // 마지막 실패
	Result   string    // 마지막 실패의 결과(printer.Status)
	Detail   string
}

// failingPrinters는 설정에 있는 프린터 중 경고할 것을 설정 순서로 고른다. 지운 프린터의 기록은 보지 않는다.
func failingPrinters(cfg config.Config, st schedule.State) []Failing {
	var out []Failing
	for _, p := range cfg.Printers {
		ps := st.Printers[p.ID]
		if ps.Failing(cfg.Notify.FailureThreshold) {
			out = append(out, Failing{ID: p.ID, Name: displayName(p), Streak: ps.Streak, At: ps.LastFailure, Result: ps.FailResult, Detail: ps.FailDetail})
		}
	}
	return out
}

// App은 상주 프로그램 하나다.
type App struct {
	opt    Options
	store  *config.Store // 설정 화면 서버와 따로 쓰는 Store다. 서로의 저장을 "밖에서 바뀜"으로 보고 다시 읽는다.
	states *schedule.StateStore
	log    *history.Log

	mu        sync.Mutex
	cfg       config.Config
	loadRes   *config.LoadResult // 설정 화면이 처음 열릴 때 알릴 읽기 결과
	busy      map[string]bool
	server    *web.Server
	status    Status
	autostart *bool // 마지막으로 맞춘 값
	changed   chan struct{}

	printing sync.WaitGroup // 인쇄
	bg       sync.WaitGroup // 설정 화면 서버
}

// New는 설정과 인쇄 기록을 읽는다.
func New(opt Options) (*App, error) {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Tick <= 0 {
		opt.Tick = time.Minute
	}
	if opt.Print == nil {
		opt.Print = printer.Print
	}
	if opt.Printers == nil {
		opt.Printers = printer.List
	}
	if opt.DefaultPaper == nil {
		opt.DefaultPaper = printer.DefaultPaper
	}
	if opt.OpenPreferences == nil {
		opt.OpenPreferences = printer.OpenPreferences
	}
	if opt.CleanupJobs == nil {
		opt.CleanupJobs = printer.CleanupJobs
	}
	if opt.Notify == nil {
		opt.Notify = ShowNotice
	}
	a := &App{
		opt:     opt,
		store:   config.NewStore(opt.ConfigDir),
		states:  schedule.NewStateStore(opt.ConfigDir),
		log:     history.New(opt.ConfigDir),
		busy:    map[string]bool{},
		changed: make(chan struct{}, 1),
	}
	cfg, res, err := a.store.Load()
	if err != nil {
		return nil, err
	}
	a.cfg = cfg
	if res.Status == config.RestoredBackup || res.Status == config.ResetToDefault || res.Status == config.ReadOnlyNewer {
		a.loadRes = &res
	}
	return a, nil
}

// Changed는 상태가 바뀔 때 알린다(트레이가 다시 그린다). 신호는 쌓이지 않는다.
func (a *App) Changed() <-chan struct{} { return a.changed }

func (a *App) notify() {
	select {
	case a.changed <- struct{}{}:
	default:
	}
}

// Status는 트레이가 보일 상태다.
func (a *App) Status() Status {
	a.mu.Lock()
	s, cfg := a.status, a.cfg
	a.mu.Unlock()
	s.Failing = failingPrinters(cfg, a.states.Load()) // 설정을 바꾸거나(기준·프린터 삭제) 인쇄가 끝나면 바로 맞게
	return s
}

// Run은 ctx가 끝날 때까지 Tick마다 판단해 인쇄한다. 시작할 때 이전에 남은 작업을 지운다.
// 돌아오기 전에 진행 중인 인쇄를 모두 취소한다(대기열에 남기지 않는다).
func (a *App) Run(ctx context.Context) {
	a.opt.CleanupJobs(a.spoolerNames())
	tick := time.NewTicker(a.opt.Tick)
	defer tick.Stop()
	for {
		a.Check(ctx)
		select {
		case <-ctx.Done():
			a.printing.Wait()
			a.bg.Wait()
			return
		case <-tick.C:
		}
	}
}

func (a *App) spoolerNames() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var names []string
	for _, p := range a.cfg.Printers {
		if p.Route == config.RouteSpooler {
			names = append(names, p.Target)
		}
	}
	return names
}

// Check는 한 번 판단한다: 설정이 밖에서 바뀌었으면 다시 읽고, 로그인 때 시작을 맞추고, 때가 된 프린터로 인쇄한다.
func (a *App) Check(ctx context.Context) {
	a.reloadIfChanged()
	now := a.opt.Now()
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	a.syncAutostart(cfg.General.StartAtLogin)

	// 처음 보는 프린터는 지금을 "처음 본 때"로 적는다(첫 장은 그 뒤 첫 인쇄 시각에).
	st := a.states.Load()
	var fresh []string
	for _, p := range cfg.Printers {
		if ps := st.Printers[p.ID]; ps.FirstSeen.IsZero() && ps.LastSuccess.IsZero() {
			fresh = append(fresh, p.ID)
		}
	}
	if len(fresh) > 0 {
		a.states.Update(func(s *schedule.State) {
			for _, id := range fresh {
				ps := s.Printers[id]
				if ps.FirstSeen.IsZero() {
					ps.FirstSeen = now
				}
				s.Printers[id] = ps
			}
		})
		st = a.states.Load()
	}

	status := Status{Printers: len(cfg.Printers), AutoPrint: cfg.General.AutoPrint, PausedTo: cfg.Schedule.PausedUntil}
	for _, p := range cfg.Printers {
		if p.Route != config.RouteSpooler { // 이 버전은 설치된 프린터로만 인쇄한다
			continue
		}
		d := schedule.Decide(now, cfg.Schedule, cfg.General.AutoPrint, st.Printers[p.ID])
		if status.Why == "" || (!d.Next.IsZero() && (status.Next.IsZero() || d.Next.Before(status.Next))) {
			status.Why, status.Next = d.Why, d.Next
		}
		if d.Due {
			a.start(ctx, cfg, p, false)
		}
	}
	a.mu.Lock()
	status.Printing = len(a.busy)
	a.status = status
	a.mu.Unlock()
	a.notify()
}

// PrintNow는 설치된 프린터 모두로 지금 한 장씩 보낸다(트레이의 "지금 인쇄"). 사용자가 누른 것이라 시간대·요일을 따지지 않는다.
func (a *App) PrintNow(ctx context.Context) int {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	n := 0
	for _, p := range cfg.Printers {
		if p.Route == config.RouteSpooler && a.start(ctx, cfg, p, true) {
			n++
		}
	}
	return n
}

// start는 인쇄 하나를 따로 돌린다. 그 프린터가 이미 인쇄 중이면 하지 않는다.
func (a *App) start(ctx context.Context, cfg config.Config, p config.Printer, manual bool) bool {
	a.mu.Lock()
	if a.busy[p.ID] {
		a.mu.Unlock()
		return false
	}
	a.busy[p.ID] = true
	a.mu.Unlock()
	round := a.NextRound(p.ID)
	req, err := printer.NewRequest(cfg, p, a.opt.DefaultPaper(), a.opt.Now().Format("2006-01-02"), round)
	if err != nil {
		a.release(p.ID)
		return false
	}
	trigger := history.TriggerScheduled
	if manual {
		trigger = history.TriggerManual
	}
	a.printing.Add(1)
	go func() {
		defer a.printing.Done()
		defer a.release(p.ID)
		a.record(ctx, p, trigger, round, a.opt.Print(ctx, req))
	}()
	a.notify()
	return true
}

func (a *App) release(id string) {
	a.mu.Lock()
	delete(a.busy, id)
	a.status.Printing = len(a.busy)
	a.mu.Unlock()
	a.notify()
}

// record는 결과를 프린터별 기록과 실행 기록에 남긴다. 보냈으면 성공, 보내지 못했거나 시간 초과·누가 지웠으면
// 실패(1시간 뒤 다시)다. 프로그램이 끝나서 취소한 것은 적지 않는다.
// 연속 실패가 설정한 횟수에 이르면 한 번 알린다(성공하면 다시 센다).
func (a *App) record(ctx context.Context, p config.Printer, trigger string, round int, res printer.Result) {
	if res.Status == printer.StatusCancelled && ctx.Err() != nil {
		return
	}
	now := a.opt.Now()
	a.mu.Lock()
	threshold, keep := a.cfg.Notify.FailureThreshold, a.cfg.History.Keep
	a.mu.Unlock()
	alert, streak := false, 0
	a.states.Update(func(s *schedule.State) {
		ps := s.Printers[p.ID]
		if res.Status == printer.StatusSent {
			ps.RecordSuccess(now)
		} else {
			ps.RecordFailure(now, string(res.Status), res.Detail)
			if ps.NeedsAlert(threshold) {
				ps.Alerted, alert, streak = true, true, ps.Streak
			}
		}
		s.Printers[p.ID] = ps
	})
	a.log.Append(history.Entry{Time: now, PrinterID: p.ID, Printer: displayName(p), Trigger: trigger,
		Result: string(res.Status), Detail: res.Detail, Round: round}, keep)
	if alert {
		title, msg := alertText(a.language(), displayName(p), streak)
		a.opt.Notify(title, msg)
	}
	a.notify() // 트레이 경고를 바로 바꾼다
}

func displayName(p config.Printer) string {
	if p.Name != "" {
		return p.Name
	}
	return p.Target
}

// NextRound는 그 프린터로 찍을 다음 회차다.
func (a *App) NextRound(id string) int { return a.states.Load().Printers[id].Rounds + 1 }

// printFromSettings는 설정 화면의 "지금 한 장 인쇄"다. 예약 인쇄와 같은 프린터에 겹치지 않게 하고 결과를 기록한다.
func (a *App) printFromSettings(ctx context.Context, req printer.Request) printer.Result {
	id := req.Printer.ID
	a.mu.Lock()
	if a.busy[id] {
		a.mu.Unlock()
		return printer.Result{Status: printer.StatusFailed, Detail: "this printer is already printing"}
	}
	a.busy[id] = true
	a.mu.Unlock()
	defer a.release(id)
	round := a.NextRound(id)
	res := a.opt.Print(ctx, req)
	a.record(ctx, req.Printer, history.TriggerManual, round, res)
	return res
}

// History는 최근 실행 기록이다(설정 화면).
func (a *App) History(limit int) ([]history.Entry, error) {
	entries, _, err := a.log.Read(limit)
	return entries, err
}

// FailingByID는 경고 중인 프린터의 연속 실패와 마지막 이유다(설정 화면 카드).
func (a *App) FailingByID() map[string]web.Failing {
	out := map[string]web.Failing{}
	for _, f := range a.Status().Failing {
		out[f.ID] = web.Failing{Streak: f.Streak, At: f.At, Result: f.Result, Detail: f.Detail}
	}
	return out
}

// LastSent는 프린터별 마지막으로 보낸 때다(설정 화면).
func (a *App) LastSent() map[string]time.Time {
	out := map[string]time.Time{}
	for id, ps := range a.states.Load().Printers {
		if !ps.LastSuccess.IsZero() {
			out[id] = ps.LastSuccess
		}
	}
	return out
}

// reloadIfChanged는 설정 파일이 바뀌었으면(설정 화면의 저장 포함) 다시 읽는다.
func (a *App) reloadIfChanged() {
	if changed, err := a.store.Changed(); err != nil || !changed {
		return
	}
	cfg, _, err := a.store.Load()
	if err != nil {
		return
	}
	a.mu.Lock()
	a.cfg = cfg
	a.mu.Unlock()
}

func (a *App) syncAutostart(enable bool) {
	if a.opt.Autostart == nil {
		return
	}
	a.mu.Lock()
	same := a.autostart != nil && *a.autostart == enable
	a.mu.Unlock()
	if same {
		return
	}
	if err := a.opt.Autostart.Sync(enable); err == nil {
		a.mu.Lock()
		a.autostart = &enable
		a.mu.Unlock()
	}
}

// SetAutoPrint는 자동 인쇄를 켜고 끈다(트레이). 설정 파일을 막 읽은 값 위에 바꿔 저장한다.
func (a *App) SetAutoPrint(on bool) error {
	for i := 0; i < 3; i++ {
		cfg, _, err := a.store.Load()
		if err != nil {
			return err
		}
		cfg.General.AutoPrint = on
		err = a.store.Save(cfg)
		if errors.Is(err, config.ErrConflict) {
			continue // 그 사이 설정 화면이 저장했다. 다시 읽어 그 위에 바꾼다
		}
		if err != nil {
			return err
		}
		a.mu.Lock()
		a.cfg = cfg
		a.mu.Unlock()
		return nil
	}
	return config.ErrConflict
}

// OpenSettings는 설정 화면을 연다. 서버가 없으면 띄우고, 있으면 새 일회용 주소로 다시 연다. 연 주소를 돌려준다.
func (a *App) OpenSettings(ctx context.Context) (string, error) {
	url, err := a.SettingsURL(ctx)
	if err != nil {
		return "", err
	}
	if a.opt.OpenBrowser != nil {
		if err := a.opt.OpenBrowser(url); err != nil {
			return url, err
		}
	}
	return url, nil
}

// SettingsURL은 브라우저를 열지 않고 설정 화면의 새 일회용 주소만 만든다. 서버가 없으면 띄운다.
func (a *App) SettingsURL(ctx context.Context) (string, error) {
	a.mu.Lock()
	srv := a.server
	pending := a.loadRes
	a.mu.Unlock()
	var url string
	if srv != nil {
		url = srv.NewURL()
	} else {
		s, err := web.New(config.NewStore(a.opt.ConfigDir), web.Options{
			IdleTimeout:     a.opt.SettingsIdle,
			Printers:        a.opt.Printers,
			DefaultPaper:    a.opt.DefaultPaper,
			Now:             a.opt.Now,
			Print:           a.printFromSettings,
			OpenPreferences: a.opt.OpenPreferences,
			NextRound:       a.NextRound,
			History:         a.History,
			LastSent:        a.LastSent,
			Failing:         a.FailingByID,
			OnSaved:         func() { a.reloadIfChanged(); a.notify() },
			PendingLoad:     pending,
		})
		if err != nil {
			return "", err
		}
		a.mu.Lock()
		a.server, a.loadRes = s, nil
		a.mu.Unlock()
		a.bg.Add(1)
		go func() {
			defer a.bg.Done()
			s.Run(ctx)
			a.mu.Lock()
			if a.server == s {
				a.server = nil
			}
			a.mu.Unlock()
			debug.FreeOSMemory() // 화면을 닫으면 쓰던 메모리를 OS에 돌려준다
		}()
		url = s.URL()
	}
	return url, nil
}

// HasPrinters는 설정에 프린터가 하나라도 있는지다.
func (a *App) HasPrinters() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.cfg.Printers) > 0
}

// SettingsOpen은 설정 화면 서버가 떠 있는지다.
func (a *App) SettingsOpen() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.server != nil
}
