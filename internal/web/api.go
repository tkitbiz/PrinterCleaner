package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	"github.com/tkitbiz/PrinterCleaner/internal/chart"
	"github.com/tkitbiz/PrinterCleaner/internal/config"
	"github.com/tkitbiz/PrinterCleaner/internal/printer"
	"github.com/tkitbiz/PrinterCleaner/internal/version"
)

// PreviewDPI는 미리보기 해상도다. 100dpi에서는 진단 선(0.1mm·0.5mm 간격)이 뭉쳐 보인다.
const PreviewDPI = 150

const maxBody = 256 << 10

// notice는 설정 파일을 읽을 때 생긴 일 중 사용자에게 한 번 알릴 것이다.
type notice struct {
	Kind      string   `json:"kind"` // restored | reset | newer
	Preserved []string `json:"preserved"`
}

func noticeFrom(res config.LoadResult) *notice {
	kind := map[config.LoadStatus]string{
		config.RestoredBackup: "restored",
		config.ResetToDefault: "reset",
		config.ReadOnlyNewer:  "newer",
	}[res.Status]
	if kind == "" {
		return nil
	}
	return &notice{Kind: kind, Preserved: append([]string{}, res.Preserved...)}
}

type limits struct {
	IntervalDays     [2]int `json:"intervalDays"`
	QueueTimeout     [2]int `json:"queueTimeout"`
	FailureThreshold [2]int `json:"failureThreshold"`
	HistoryKeep      [2]int `json:"historyKeep"`
	ExtraColors      int    `json:"extraColors"`
}

type state struct {
	Config       config.Config    `json:"config"`
	ReadOnly     bool             `json:"readOnly"`
	Notice       *notice          `json:"notice"`
	ConfigPath   string           `json:"configPath"`
	DefaultPaper config.PaperSize `json:"defaultPaper"`
	Platform     string           `json:"platform"`
	Version      string           `json:"version"`
	Limits       limits           `json:"limits"`
}

// state는 화면이 처음 그릴 때 쓰는 값이다. 읽기 결과 알림은 한 번만 내보낸다.
func (s *Server) state() state {
	s.mu.Lock()
	cfg, n := s.saved, s.notice
	s.notice = nil
	s.mu.Unlock()
	return state{
		Config:       cfg,
		ReadOnly:     s.store.ReadOnly(),
		Notice:       n,
		ConfigPath:   s.store.Path(),
		DefaultPaper: s.opt.DefaultPaper(),
		Platform:     s.opt.Platform,
		Version:      version.Version,
		Limits: limits{
			IntervalDays:     [2]int{config.MinIntervalDays, config.MaxIntervalDays},
			QueueTimeout:     [2]int{config.MinQueueTimeout, config.MaxQueueTimeout},
			FailureThreshold: [2]int{config.MinFailureThreshold, config.MaxFailureThreshold},
			HistoryKeep:      [2]int{config.MinHistoryKeep, config.MaxHistoryKeep},
			ExtraColors:      config.MaxExtraColors,
		},
	}
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.state())
}

func (s *Server) handleReload(w http.ResponseWriter, r *http.Request) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	cfg, res, err := s.store.Load()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": err.Error()})
		return
	}
	s.mu.Lock()
	s.saved, s.notice = cfg, noticeFrom(res)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.state())
}

type saveResult struct {
	// Status: saved(모두 저장), partial(틀린 항목만 빼고 저장), invalid(틀린 항목뿐이라 바뀐 것 없음),
	// conflict(다른 프로그램이 파일을 바꿈), readonly, error
	Status  string              `json:"status"`
	Errors  []config.FieldError `json:"errors"`
	Saved   *config.Config      `json:"saved,omitempty"`
	Message string              `json:"message,omitempty"`
}

// handleSave는 화면의 설정을 저장한다. 틀린 항목은 이전 값으로 남기고 나머지는 저장한다.
// force=1이면 다른 프로그램이 바꾼 파일을 덮어쓴다(사용자가 "이 화면의 값 유지"를 골랐을 때).
func (s *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "content type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	cand := config.Default()
	cand.Printers = nil
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	if err := dec.Decode(&cand); err != nil {
		writeJSON(w, http.StatusBadRequest, saveResult{Status: "error", Message: err.Error(), Errors: []config.FieldError{}})
		return
	}

	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	base := s.saved
	s.mu.Unlock()

	toSave, verr := config.KeepValid(cand, base)
	res := saveResult{Status: "saved", Errors: []config.FieldError{}}
	if verr != nil {
		res.Errors = verr.Fields
		res.Status = "invalid"
		if !reflect.DeepEqual(toSave, base) {
			res.Status = "partial"
		}
	}
	var err error
	if r.URL.Query().Get("force") == "1" {
		err = s.store.Overwrite(toSave)
	} else {
		err = s.store.Save(toSave)
	}
	switch {
	case errors.Is(err, config.ErrConflict):
		writeJSON(w, http.StatusConflict, saveResult{Status: "conflict", Errors: res.Errors})
		return
	case errors.Is(err, config.ErrReadOnly):
		writeJSON(w, http.StatusConflict, saveResult{Status: "readonly", Errors: []config.FieldError{}})
		return
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, saveResult{Status: "error", Message: err.Error(), Errors: res.Errors})
		return
	}
	s.mu.Lock()
	s.saved = toSave
	s.mu.Unlock()
	res.Saved = &toSave
	if s.opt.OnSaved != nil {
		s.opt.OnSaved()
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	changed, _ := s.store.Changed()
	writeJSON(w, http.StatusOK, map[string]bool{"changed": changed})
}

func (s *Server) handlePrinters(w http.ResponseWriter, r *http.Request) {
	list, err := s.opt.Printers()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	if list == nil {
		list = []printer.Installed{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"printers": list})
}

// chartFromQuery는 미리보기 주소의 값으로 색상표를 만든다. 아직 저장하지 않은 화면 값으로도 미리 본다.
func (s *Server) chartFromQuery(q url.Values) (*chart.Page, error) {
	ch := config.Chart{
		Preset:          config.Preset(q.Get("preset")),
		InkUsage:        config.InkUsage(q.Get("ink")),
		DiagnosticLines: q.Get("diag") == "1",
		DateLabel:       q.Get("date") == "1",
	}
	if e := q.Get("extra"); e != "" {
		ch.ExtraColors = strings.Split(e, ",")
	}
	if len(ch.ExtraColors) > config.MaxExtraColors {
		return nil, errors.New("too many extra colors")
	}
	return chart.Build(chart.Options{
		Chart: ch,
		Paper: config.PaperSize(q.Get("paper")),
		Date:  s.opt.Now().Format("2006-01-02"),
	})
}

func (s *Server) handleChartPNG(w http.ResponseWriter, r *http.Request) {
	p, err := s.chartFromQuery(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	p.WritePNG(w, PreviewDPI)
}

func (s *Server) handleChartPDF(w http.ResponseWriter, r *http.Request) {
	p, err := s.chartFromQuery(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="printercleaner-chart.pdf"`)
	p.WritePDF(w)
}

// handleEstimate는 색별 예상 잉크 면적을 용지 면적 대비 %로 돌려준다.
func (s *Server) handleEstimate(w http.ResponseWriter, r *http.Request) {
	p, err := s.chartFromQuery(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	e := p.Estimate()
	pct := func(v float64) float64 { return v / e.PageArea * 100 }
	writeJSON(w, http.StatusOK, map[string]float64{
		"total": e.Percent(), "c": pct(e.Ink.C), "m": pct(e.Ink.M), "y": pct(e.Ink.Y), "k": pct(e.Ink.K),
		"stripeWidth": p.StripeWidth,
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
