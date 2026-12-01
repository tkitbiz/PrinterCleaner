// Package schedule은 언제 인쇄할지 정한다. 시계를 받아 판단만 하는 순수 로직이라 시각을 바꿔 넣어 시험한다.
package schedule

import (
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

const (
	// Grace는 예정 시각에 PC가 켜져 있었다고 보는 여유다. 1분마다 판단하고 절전에서 깨어나는 시간을 넉넉히 덮는다.
	// "놓치면 건너뜀"일 때 이보다 늦으면 놓친 것으로 본다.
	Grace = 15 * time.Minute
	// RetryAfter는 실패한 뒤 다시 시도하기까지의 시간이다.
	RetryAfter = time.Hour
	// MaxFailuresPerDay번 실패한 날은 더 시도하지 않고 다음 날 인쇄 시각에 다시 한다.
	MaxFailuresPerDay = 3

	dateLayout = "2006-01-02"
)

// PrinterState는 프린터 하나의 인쇄 기록이다. 시각은 모두 절대 시각으로 저장한다(시간대가 바뀌어도 두 번 인쇄하지 않게).
type PrinterState struct {
	// FirstSeen은 이 프린터를 처음 본 때다. 인쇄한 적이 없으면 이때부터 다음 인쇄 시각에 첫 장을 찍는다.
	FirstSeen   time.Time `json:"firstSeen,omitzero"`
	LastSuccess time.Time `json:"lastSuccess,omitzero"`
	LastFailure time.Time `json:"lastFailure,omitzero"`
	FailDay     string    `json:"failDay,omitempty"`    // Failures를 센 날(지역 날짜)
	Failures    int       `json:"failures,omitempty"`   // FailDay에 실패한 횟수
	Rounds      int       `json:"rounds,omitempty"`     // 성공한 인쇄 횟수(색상표의 #번호)
	Streak      int       `json:"streak,omitempty"`     // 마지막 성공 뒤 연속 실패 수(날이 바뀌어도 이어 센다)
	Alerted     bool      `json:"alerted,omitempty"`    // 이번 연속 실패를 이미 알렸는지
	FailResult  string    `json:"failResult,omitempty"` // 마지막 실패의 결과(printer.Status)
	FailDetail  string    `json:"failDetail,omitempty"` // 마지막 실패의 자세한 이유
}

// RecordSuccess는 인쇄가 프린터로 간 것을 적는다. 사용자가 직접 인쇄한 것도 노즐을 쓴 것이라 주기를 새로 센다.
func (p *PrinterState) RecordSuccess(at time.Time) {
	p.LastSuccess = at
	p.Rounds++
	p.FailDay, p.Failures = "", 0
	p.Streak, p.Alerted = 0, false
	p.FailResult, p.FailDetail = "", ""
}

// RecordFailure는 인쇄하지 못한 것을 적는다(대기 시간 초과 포함). result·detail은 화면에 보일 이유다.
func (p *PrinterState) RecordFailure(at time.Time, result, detail string) {
	p.FailResult, p.FailDetail = result, detail
	day := at.Format(dateLayout)
	if p.FailDay != day {
		p.FailDay, p.Failures = day, 0
	}
	p.Failures++
	p.Streak++
	p.LastFailure = at
}

// Failing은 연속 실패가 threshold번 이상이라 경고를 보여야 하는지다(성공할 때까지 이어진다).
func (p PrinterState) Failing(threshold int) bool { return threshold > 0 && p.Streak >= threshold }

// NeedsAlert는 연속 실패가 threshold번에 이르렀는데 아직 알리지 않았는지다. 알린 뒤에는 Alerted를 켠다.
// 성공하면 다시 센다 — 같은 연속 실패 동안 알림은 한 번뿐이다.
func (p *PrinterState) NeedsAlert(threshold int) bool {
	return p.Failing(threshold) && !p.Alerted
}

// Why는 판단의 이유다. 트레이가 다음 인쇄를 설명할 때 쓴다.
type Why string

const (
	WhyOff     Why = "off"     // 자동 인쇄가 꺼짐
	WhyPaused  Why = "paused"  // 일시 중지 날짜 전
	WhyDue     Why = "due"     // 지금 인쇄
	WhyWaiting Why = "waiting" // 예정 시각이나 허용 시간을 기다림
	WhyRetry   Why = "retry"   // 실패해서 다시 시도를 기다림
)

// Decision은 지금 인쇄할지와 다음에 인쇄할 때다.
type Decision struct {
	Due  bool
	Next time.Time // Due면 now. 자동 인쇄가 꺼졌으면 0
	Why  Why
}

// Decide는 now에 이 프린터로 인쇄할지 정한다. now의 시간대를 지역 시간으로 쓴다.
//   - 마지막 성공에서 주기(일)가 지난 날의 인쇄 시각이 예정이다. 그날이 허용 요일이 아니면 다음 허용 요일로 민다.
//   - 인쇄한 적이 없으면 처음 본 때 뒤의 첫 인쇄 시각이 예정이다.
//   - 예정이 지났으면 허용 요일·시간대 안에서 인쇄한다. "놓치면 건너뜀"이면 Grace보다 늦은 예정은 다음 차례로 넘긴다.
//   - 실패했으면 RetryAfter 뒤에, 그날 MaxFailuresPerDay번 실패했으면 다음 날 인쇄 시각에 다시 한다.
func Decide(now time.Time, s config.Schedule, autoPrint bool, st PrinterState) Decision {
	if !autoPrint {
		return Decision{Why: WhyOff}
	}
	pt, err := s.PrintTime.Minutes()
	if err != nil {
		return Decision{Why: WhyOff} // 검증된 설정이면 없는 일이다
	}
	loc := now.Location()
	days := map[config.Weekday]bool{}
	for _, d := range s.Weekdays {
		days[d] = true
	}
	r := rules{loc: loc, pt: pt, days: days, window: s.Window}

	var sched time.Time
	if st.LastSuccess.IsZero() {
		base := st.FirstSeen
		if base.IsZero() {
			base = now
		}
		sched = r.slotOnOrAfter(base.In(loc))
	} else {
		sched = r.slotOnDate(dateOf(st.LastSuccess.In(loc)).AddDate(0, 0, s.IntervalDays))
	}

	failedThisSlot := !st.LastFailure.IsZero() && st.LastFailure.After(st.LastSuccess) && !st.LastFailure.Before(sched)
	if s.Missed == config.MissedSkip && !failedThisSlot {
		for i := 0; i < 10000 && now.Sub(sched) > Grace; i++ {
			sched = r.slotOnDate(dateOf(sched).AddDate(0, 0, s.IntervalDays))
		}
	}

	earliest, why := sched, WhyWaiting
	if !st.LastFailure.IsZero() && st.LastFailure.After(st.LastSuccess) {
		lf := st.LastFailure.In(loc)
		retry := lf.Add(RetryAfter)
		if st.FailDay == lf.Format(dateLayout) && st.Failures >= MaxFailuresPerDay {
			retry = r.slotOnDate(dateOf(lf).AddDate(0, 0, 1))
		}
		if retry.After(earliest) {
			earliest, why = retry, WhyRetry
		}
	}

	if s.PausedUntil != "" {
		if until, err := time.ParseInLocation(dateLayout, s.PausedUntil, loc); err == nil {
			resume := until.AddDate(0, 0, 1)
			if now.Before(resume) {
				next := earliest
				if resume.After(next) {
					next = resume
				}
				return Decision{Next: r.nextAllowed(next), Why: WhyPaused}
			}
		}
	}

	if !now.Before(earliest) && r.allowed(now) {
		return Decision{Due: true, Next: now, Why: WhyDue}
	}
	if now.After(earliest) {
		earliest = now
	}
	return Decision{Next: r.nextAllowed(earliest), Why: why}
}

type rules struct {
	loc    *time.Location
	pt     int // 인쇄 시각(분)
	days   map[config.Weekday]bool
	window config.Window
}

var weekdays = [...]config.Weekday{config.Sun, config.Mon, config.Tue, config.Wed, config.Thu, config.Fri, config.Sat}

func (r rules) dayAllowed(t time.Time) bool { return r.days[weekdays[t.Weekday()]] }

func (r rules) allowed(t time.Time) bool {
	return r.dayAllowed(t) && r.window.Contains(t.Hour()*60+t.Minute())
}

// slotOnDate는 date 또는 그 뒤 첫 허용 요일의 인쇄 시각이다.
func (r rules) slotOnDate(date time.Time) time.Time {
	for d := 0; d < 8; d++ {
		day := date.AddDate(0, 0, d)
		if r.dayAllowed(day) {
			return time.Date(day.Year(), day.Month(), day.Day(), r.pt/60, r.pt%60, 0, 0, r.loc)
		}
	}
	return time.Date(date.Year(), date.Month(), date.Day(), r.pt/60, r.pt%60, 0, 0, r.loc)
}

// slotOnOrAfter는 t와 같거나 뒤인 첫 인쇄 시각이다.
func (r rules) slotOnOrAfter(t time.Time) time.Time {
	s := r.slotOnDate(dateOf(t))
	if s.Before(t) {
		s = r.slotOnDate(dateOf(t).AddDate(0, 0, 1))
	}
	return s
}

// nextAllowed는 t와 같거나 뒤인 첫 허용 시각(분 단위)이다. 시간대가 자정을 넘거나 서머타임이 있어도 맞도록 1분씩 찾는다.
func (r rules) nextAllowed(t time.Time) time.Time {
	for i := 0; i < 8*24*60; i++ {
		c := t.Add(time.Duration(i) * time.Minute)
		if r.allowed(c) {
			return c
		}
	}
	return t
}

func dateOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}
