package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
	"github.com/tkitbiz/PrinterCleaner/internal/history"
	"github.com/tkitbiz/PrinterCleaner/internal/printer"
)

// printing은 인쇄가 아직 끝나지 않은 상태다. 끝나면 printer.Status 값(sent·timedOut·cancelled·failed)이 된다.
const printing = "printing"

// printState는 프린터 하나의 마지막 "지금 인쇄"다. 화면이 2초마다 읽어 보인다.
type printState struct {
	PrinterID      string     `json:"printerId"`
	State          string     `json:"state"`
	Detail         string     `json:"detail"` // 인쇄 중이면 대기열 상태(printer.Queue…), 실패면 이유
	TimeoutMinutes int        `json:"timeoutMinutes"`
	Started        time.Time  `json:"started"`
	Ended          *time.Time `json:"ended,omitempty"`
}

// handlePrint는 저장된 설정의 프린터 하나로 색상표 한 장을 보낸다. 사용자가 단추를 눌러 부르는 것이라 바로 보낸다.
// 인쇄는 대기열에서 빠질 때까지(최대 그 프린터의 대기 제한 시간) 걸리므로 기다리지 않고 202를 돌려준다.
func (s *Server) handlePrint(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PrinterID string `json:"printerId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": err.Error()})
		return
	}

	s.mu.Lock()
	cfg := s.saved
	if p := s.prints[body.PrinterID]; p != nil && p.State == printing {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"status": "busy"})
		return
	}
	s.mu.Unlock()

	idx := -1
	for i, p := range cfg.Printers {
		if p.ID == body.PrinterID {
			idx = i
		}
	}
	if idx < 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "notSaved"})
		return
	}
	p := cfg.Printers[idx]
	round := 0
	if s.opt.NextRound != nil {
		round = s.opt.NextRound(p.ID)
	}
	req, err := printer.NewRequest(cfg, p, s.opt.DefaultPaper(), s.opt.Now().Format("2006-01-02"), round)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": err.Error()})
		return
	}

	st := &printState{PrinterID: p.ID, State: printing, TimeoutMinutes: p.QueueTimeoutMinutes, Started: s.opt.Now()}
	s.mu.Lock()
	if cur := s.prints[p.ID]; cur != nil && cur.State == printing { // 두 번 누른 요청이 동시에 들어온 경우
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"status": "busy"})
		return
	}
	s.prints[p.ID] = st
	snapshot := *st
	s.mu.Unlock()

	req.Progress = func(detail string) {
		s.mu.Lock()
		st.Detail = detail
		s.mu.Unlock()
	}
	s.printing.Add(1)
	go func() {
		defer s.printing.Done()
		res := s.opt.Print(s.printCtx, req)
		end := s.opt.Now()
		s.mu.Lock()
		st.State, st.Detail, st.Ended = string(res.Status), res.Detail, &end
		s.mu.Unlock()
	}()
	writeJSON(w, http.StatusAccepted, snapshot)
}

func (s *Server) handlePrints(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	list := make([]printState, 0, len(s.prints))
	for _, p := range s.prints {
		list = append(list, *p)
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"prints": list})
}

// handlePreferences는 저장된 프린터 하나의 드라이버 "인쇄 기본 설정" 창을 연다(헤드 청소 같은 유지 관리는 거기서 한다).
// 저장된 설정의 이름으로만 열므로 화면이 아무 이름이나 넘길 수 없다.
func (s *Server) handlePreferences(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cfg := s.saved
	s.mu.Unlock()
	id := r.PathValue("id")
	for _, p := range cfg.Printers {
		if p.ID != id {
			continue
		}
		if p.Route != config.RouteSpooler {
			writeJSON(w, http.StatusBadRequest, map[string]string{"status": "unsupported"})
			return
		}
		switch err := s.opt.OpenPreferences(p.Target); {
		case errors.Is(err, printer.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "notFound"})
		case err != nil:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": err.Error()})
		default:
			writeJSON(w, http.StatusOK, map[string]string{"status": "opened"})
		}
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"status": "notSaved"})
}

// historyLimit은 화면에 보일 최근 기록 수다.
const historyLimit = 30

// Failing은 알림 기준만큼 잇달아 인쇄하지 못한 프린터의 상태다. 성공할 때까지 카드에 경고로 보인다.
type Failing struct {
	Streak int       `json:"streak"`
	At     time.Time `json:"at"`
	Result string    `json:"result"`
	Detail string    `json:"detail,omitempty"`
}

// handleHistory는 최근 실행 기록(새것부터), 프린터별 마지막으로 보낸 때, 연속 실패 경고다.
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	entries := []history.Entry{}
	if s.opt.History != nil {
		if got, err := s.opt.History(historyLimit); err == nil && got != nil {
			entries = got
		}
	}
	last := map[string]time.Time{}
	if s.opt.LastSent != nil {
		last = s.opt.LastSent()
	}
	failing := map[string]Failing{}
	if s.opt.Failing != nil {
		failing = s.opt.Failing()
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "lastSent": last, "failing": failing})
}
