package config

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Clock은 하루 중 시각이며 "HH:MM"(24시간, 두 자리)으로 쓴다.
// 문자열로 두는 것은 잘못된 값도 읽어서 어느 항목이 왜 틀렸는지 알려 주기 위해서다.
type Clock string

// Minutes는 자정부터의 분이다. 형식이 틀리면 오류를 낸다.
func (c Clock) Minutes() (int, error) {
	s := string(c)
	if len(s) != 5 || s[2] != ':' || !isDigits(s[:2]) || !isDigits(s[3:]) {
		return 0, fmt.Errorf("time %q must be HH:MM", s)
	}
	h := int(s[0]-'0')*10 + int(s[1]-'0')
	m := int(s[3]-'0')*10 + int(s[4]-'0')
	if h > 23 || m > 59 {
		return 0, fmt.Errorf("time %q is out of range", s)
	}
	return h*60 + m, nil
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Contains는 하루 중 분 m이 시간대 안에 있는지 본다. 검증을 통과한 Window에만 쓴다.
func (w Window) Contains(m int) bool {
	start, _ := w.Start.Minutes()
	end, _ := w.End.Minutes()
	if start < end {
		return m >= start && m < end
	}
	return m >= start || m < end // 자정을 넘는 시간대
}

// 숫자 항목의 허용 범위. 화면도 이 값을 쓴다.
const (
	MinIntervalDays     = 1
	MaxIntervalDays     = 30
	MinQueueTimeout     = 5
	MaxQueueTimeout     = 240
	MinFailureThreshold = 1
	MaxFailureThreshold = 10
	MinHistoryKeep      = 10
	MaxHistoryKeep      = 1000
	MaxExtraColors      = 8
	maxIDLen            = 64
	maxTargetLen        = 512
)

// 오류 종류. 화면은 Field와 Code로 번역된 문구를 고른다.
const (
	CodeRequired = "required"  // 값이 비어 있다
	CodeFormat   = "format"    // 형식이 틀렸다
	CodeRange    = "range"     // 허용 범위 밖이다
	CodeChoice   = "choice"    // 고를 수 있는 값이 아니다
	CodeDup      = "duplicate" // 같은 값이 두 번 있다
	CodeConflict = "conflict"  // 다른 항목과 맞지 않는다
	CodeVersion  = "version"   // 형식 버전이 이 프로그램과 맞지 않는다
)

// FieldError는 항목 하나의 문제다. Message는 영어 원문이고,
// 화면은 Format을 번역한 뒤 Args를 채워 보인다.
type FieldError struct {
	Field   string `json:"field"` // 예: "schedule.intervalDays", "printers[0].target"
	Code    string `json:"code"`
	Message string `json:"message"`
	Format  string `json:"format"`
	Args    []any  `json:"args"`
}

// ValidationError는 검증에서 찾은 문제 전부다. 첫 문제에서 멈추지 않고 모두 모은다.
type ValidationError struct {
	Fields []FieldError
}

func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		parts[i] = f.Field + ": " + f.Message
	}
	return "invalid settings: " + strings.Join(parts, "; ")
}

type checker struct{ errs []FieldError }

func (c *checker) add(field, code, format string, args ...any) {
	if args == nil {
		args = []any{}
	}
	c.errs = append(c.errs, FieldError{Field: field, Code: code, Message: fmt.Sprintf(format, args...), Format: format, Args: args})
}

func (c *checker) intRange(field string, v, lo, hi int) {
	if v < lo || v > hi {
		c.add(field, CodeRange, "must be between %d and %d", lo, hi)
	}
}

func (c *checker) clock(field string, v Clock) (int, bool) {
	if v == "" {
		c.add(field, CodeRequired, "is required")
		return 0, false
	}
	m, err := v.Minutes()
	if err != nil {
		c.add(field, CodeFormat, "must be a time like 09:30")
		return 0, false
	}
	return m, true
}

func choice[T ~string](c *checker, field string, v T, allowed ...T) {
	for _, a := range allowed {
		if v == a {
			return
		}
	}
	names := make([]string, len(allowed))
	for i, a := range allowed {
		names[i] = string(a)
	}
	c.add(field, CodeChoice, "must be one of: %s", strings.Join(names, ", "))
}

// Validate는 설정 전체를 검사한다. 문제가 없으면 nil, 있으면 *ValidationError다.
func (cfg Config) Validate() error {
	c := &checker{}
	if cfg.Version != CurrentVersion {
		c.add("version", CodeVersion, "must be %d", CurrentVersion)
	}
	cfg.Schedule.validate(c)
	ids := map[string]bool{}
	for i, p := range cfg.Printers {
		p.validate(c, fmt.Sprintf("printers[%d]", i), ids)
	}
	cfg.Chart.validate(c)
	c.intRange("notify.failureThreshold", cfg.Notify.FailureThreshold, MinFailureThreshold, MaxFailureThreshold)
	c.intRange("history.keep", cfg.History.Keep, MinHistoryKeep, MaxHistoryKeep)
	choice(c, "general.language", cfg.General.Language, LangAuto, LangEN, LangKO)
	if len(c.errs) > 0 {
		return &ValidationError{Fields: c.errs}
	}
	return nil
}

func (s Schedule) validate(c *checker) {
	c.intRange("schedule.intervalDays", s.IntervalDays, MinIntervalDays, MaxIntervalDays)
	pt, okPT := c.clock("schedule.printTime", s.PrintTime)
	ws, okS := c.clock("schedule.window.start", s.Window.Start)
	we, okE := c.clock("schedule.window.end", s.Window.End)
	if okS && okE && ws == we {
		c.add("schedule.window", CodeConflict, "start and end must differ")
	} else if okPT && okS && okE && !s.Window.Contains(pt) {
		c.add("schedule.printTime", CodeConflict, "must be inside the allowed hours")
	}

	if len(s.Weekdays) == 0 {
		c.add("schedule.weekdays", CodeRequired, "choose at least one day")
	}
	seen := map[Weekday]bool{}
	for i, d := range s.Weekdays {
		field := fmt.Sprintf("schedule.weekdays[%d]", i)
		choice(c, field, d, AllWeekdays...)
		if seen[d] {
			c.add(field, CodeDup, "is listed twice")
		}
		seen[d] = true
	}

	choice(c, "schedule.missed", s.Missed, MissedASAP, MissedSkip)
	if s.PausedUntil != "" {
		if _, err := time.Parse("2006-01-02", s.PausedUntil); err != nil {
			c.add("schedule.pausedUntil", CodeFormat, "must be a date like 2026-12-31")
		}
	}
}

func (p Printer) validate(c *checker, at string, ids map[string]bool) {
	switch {
	case p.ID == "":
		c.add(at+".id", CodeRequired, "is required")
	case len(p.ID) > maxIDLen:
		c.add(at+".id", CodeRange, "must be at most %d characters", maxIDLen)
	case ids[p.ID]:
		c.add(at+".id", CodeDup, "is used by another printer")
	}
	ids[p.ID] = true

	choice(c, at+".route", p.Route, RouteSpooler, RouteCUPS, RouteIPP)
	switch {
	case strings.TrimSpace(p.Target) == "":
		c.add(at+".target", CodeRequired, "is required")
	case len(p.Target) > maxTargetLen:
		c.add(at+".target", CodeRange, "must be at most %d characters", maxTargetLen)
	case p.Route == RouteIPP && !validPrinterURL(p.Target):
		c.add(at+".target", CodeFormat, "must be a printer address like ipp://192.168.0.10/ipp/print")
	}

	choice(c, at+".paperSize", p.PaperSize, PaperAuto, PaperA4, PaperLetter)
	choice(c, at+".mediaType", p.MediaType, MediaPlain, MediaPhoto)
	choice(c, at+".quality", p.Quality, QualityNormal, QualityHigh)
	c.intRange(at+".queueTimeoutMinutes", p.QueueTimeoutMinutes, MinQueueTimeout, MaxQueueTimeout)
}

func validPrinterURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return false
	}
	switch u.Scheme {
	case "ipp", "ipps", "http", "https":
		return true
	}
	return false
}

func (ch Chart) validate(c *checker) {
	choice(c, "chart.preset", ch.Preset, PresetColor, PresetMono)
	choice(c, "chart.inkUsage", ch.InkUsage, InkLight, InkNormal, InkHeavy)
	if len(ch.ExtraColors) > MaxExtraColors {
		c.add("chart.extraColors", CodeRange, "at most %d colors", MaxExtraColors)
	}
	seen := map[string]bool{}
	for i, col := range ch.ExtraColors {
		field := fmt.Sprintf("chart.extraColors[%d]", i)
		if !validHexColor(col) {
			c.add(field, CodeFormat, "must be a color like #FF8000")
			continue
		}
		key := strings.ToUpper(col)
		if seen[key] {
			c.add(field, CodeDup, "is listed twice")
		}
		seen[key] = true
	}
}

func validHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		ch := s[i]
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f' || ch >= 'A' && ch <= 'F') {
			return false
		}
	}
	return true
}
