package config

import (
	"errors"
	"fmt"
	"testing"
)

func validPrinter(id string) Printer {
	p := NewPrinter()
	p.ID = id
	p.Name = "Test printer"
	p.Route = RouteIPP
	p.Target = "ipp://192.168.0.10/ipp/print"
	return p
}

func baseConfig() Config {
	cfg := Default()
	cfg.Printers = []Printer{validPrinter("p1")}
	return cfg
}

func fieldErrors(t *testing.T, err error) []FieldError {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("검증 오류를 기대했는데 %v", err)
	}
	return ve.Fields
}

func hasField(fields []FieldError, field, code string) bool {
	for _, f := range fields {
		if f.Field == field && f.Code == code {
			return true
		}
	}
	return false
}

func TestDefaultIsValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("기본값이 검증을 통과하지 못함: %v", err)
	}
	if err := baseConfig().Validate(); err != nil {
		t.Fatalf("프린터 하나를 더한 기본값이 검증을 통과하지 못함: %v", err)
	}
}

func TestDefaultValues(t *testing.T) {
	d := Default()
	s := d.Schedule
	if s.IntervalDays != 7 || s.PrintTime != "10:00" || s.Window != (Window{"09:00", "21:00"}) ||
		len(s.Weekdays) != 7 || s.Missed != MissedASAP || s.PausedUntil != "" {
		t.Errorf("일정 기본값이 합의와 다름: %+v", s)
	}
	if d.Chart.Preset != PresetColor || d.Chart.InkUsage != InkNormal || !d.Chart.DiagnosticLines || !d.Chart.DateLabel {
		t.Errorf("색상표 기본값이 합의와 다름: %+v", d.Chart)
	}
	if d.Notify.FailureThreshold != 2 || d.History.Keep != 100 {
		t.Errorf("알림·기록 기본값이 합의와 다름: %+v %+v", d.Notify, d.History)
	}
	if d.General != (General{Language: LangAuto, AutoPrint: true, StartAtLogin: true}) {
		t.Errorf("일반 기본값이 합의와 다름: %+v", d.General)
	}
	p := NewPrinter()
	if p.PaperSize != PaperAuto || p.MediaType != MediaPlain || p.Quality != QualityNormal || p.QueueTimeoutMinutes != 30 {
		t.Errorf("프린터 기본값이 합의와 다름: %+v", p)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*Config)
		field string
		code  string
	}{
		{"주기 0일", func(c *Config) { c.Schedule.IntervalDays = 0 }, "schedule.intervalDays", CodeRange},
		{"주기 31일", func(c *Config) { c.Schedule.IntervalDays = 31 }, "schedule.intervalDays", CodeRange},
		{"인쇄 시각 비어 있음", func(c *Config) { c.Schedule.PrintTime = "" }, "schedule.printTime", CodeRequired},
		{"인쇄 시각 한 자리", func(c *Config) { c.Schedule.PrintTime = "9:00" }, "schedule.printTime", CodeFormat},
		{"인쇄 시각 24시", func(c *Config) { c.Schedule.PrintTime = "24:00" }, "schedule.printTime", CodeFormat},
		{"시간대 시작이 형식 밖", func(c *Config) { c.Schedule.Window.Start = "9시" }, "schedule.window.start", CodeFormat},
		{"시간대 시작과 끝이 같음", func(c *Config) { c.Schedule.Window = Window{"09:00", "09:00"} }, "schedule.window", CodeConflict},
		{"인쇄 시각이 시간대 시작 전", func(c *Config) { c.Schedule.PrintTime = "08:59" }, "schedule.printTime", CodeConflict},
		{"시간대 끝 시각은 포함하지 않음", func(c *Config) { c.Schedule.PrintTime = "21:00" }, "schedule.printTime", CodeConflict},
		{"요일 없음", func(c *Config) { c.Schedule.Weekdays = nil }, "schedule.weekdays", CodeRequired},
		{"모르는 요일", func(c *Config) { c.Schedule.Weekdays = []Weekday{"xyz"} }, "schedule.weekdays[0]", CodeChoice},
		{"요일 중복", func(c *Config) { c.Schedule.Weekdays = []Weekday{Mon, Mon} }, "schedule.weekdays[1]", CodeDup},
		{"놓친 인쇄 값", func(c *Config) { c.Schedule.Missed = "later" }, "schedule.missed", CodeChoice},
		{"일시 중지 날짜", func(c *Config) { c.Schedule.PausedUntil = "2026-13-01" }, "schedule.pausedUntil", CodeFormat},
		{"프린터 id 없음", func(c *Config) { c.Printers[0].ID = "" }, "printers[0].id", CodeRequired},
		{"프린터 id 중복", func(c *Config) { c.Printers = append(c.Printers, validPrinter("p1")) }, "printers[1].id", CodeDup},
		{"인쇄 경로", func(c *Config) { c.Printers[0].Route = "usb" }, "printers[0].route", CodeChoice},
		{"대상 비어 있음", func(c *Config) { c.Printers[0].Target = "  " }, "printers[0].target", CodeRequired},
		{"IPP 주소에 스킴 없음", func(c *Config) { c.Printers[0].Target = "192.168.0.10" }, "printers[0].target", CodeFormat},
		{"IPP 주소 스킴", func(c *Config) { c.Printers[0].Target = "ftp://printer/" }, "printers[0].target", CodeFormat},
		{"용지 크기", func(c *Config) { c.Printers[0].PaperSize = "a3" }, "printers[0].paperSize", CodeChoice},
		{"용지 종류", func(c *Config) { c.Printers[0].MediaType = "glossy" }, "printers[0].mediaType", CodeChoice},
		{"초안 품질은 고를 수 없음", func(c *Config) { c.Printers[0].Quality = "draft" }, "printers[0].quality", CodeChoice},
		{"대기 제한 4분", func(c *Config) { c.Printers[0].QueueTimeoutMinutes = 4 }, "printers[0].queueTimeoutMinutes", CodeRange},
		{"대기 제한 241분", func(c *Config) { c.Printers[0].QueueTimeoutMinutes = 241 }, "printers[0].queueTimeoutMinutes", CodeRange},
		{"색상표 구성", func(c *Config) { c.Chart.Preset = "rainbow" }, "chart.preset", CodeChoice},
		{"잉크 사용량", func(c *Config) { c.Chart.InkUsage = "max" }, "chart.inkUsage", CodeChoice},
		{"추가 색 형식", func(c *Config) { c.Chart.ExtraColors = []string{"#12345"} }, "chart.extraColors[0]", CodeFormat},
		{"추가 색 중복(대소문자 무시)", func(c *Config) { c.Chart.ExtraColors = []string{"#ff8000", "#FF8000"} }, "chart.extraColors[1]", CodeDup},
		{"추가 색 9개", func(c *Config) {
			for i := 0; i < 9; i++ {
				c.Chart.ExtraColors = append(c.Chart.ExtraColors, fmt.Sprintf("#0000%02X", i))
			}
		}, "chart.extraColors", CodeRange},
		{"알림 기준 0", func(c *Config) { c.Notify.FailureThreshold = 0 }, "notify.failureThreshold", CodeRange},
		{"기록 보관 9회", func(c *Config) { c.History.Keep = 9 }, "history.keep", CodeRange},
		{"언어", func(c *Config) { c.General.Language = "fr" }, "general.language", CodeChoice},
		{"형식 버전", func(c *Config) { c.Version = 2 }, "version", CodeVersion},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseConfig()
			tc.edit(&cfg)
			fields := fieldErrors(t, cfg.Validate())
			if !hasField(fields, tc.field, tc.code) {
				t.Errorf("%s/%s 오류를 기대했는데 %+v", tc.field, tc.code, fields)
			}
			for _, f := range fields {
				if f.Message == "" {
					t.Errorf("%s 오류에 문구가 없음", f.Field)
				}
			}
		})
	}
}

func TestValidateAccepts(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Config)
	}{
		{"주기 1일", func(c *Config) { c.Schedule.IntervalDays = 1 }},
		{"주기 30일", func(c *Config) { c.Schedule.IntervalDays = 30 }},
		{"자정을 넘는 시간대 — 자정 전", func(c *Config) {
			c.Schedule.Window = Window{"22:00", "06:00"}
			c.Schedule.PrintTime = "23:30"
		}},
		{"자정을 넘는 시간대 — 자정 뒤", func(c *Config) {
			c.Schedule.Window = Window{"22:00", "06:00"}
			c.Schedule.PrintTime = "05:59"
		}},
		{"시간대 시작 시각에 인쇄", func(c *Config) { c.Schedule.PrintTime = "09:00" }},
		{"일시 중지 날짜", func(c *Config) { c.Schedule.PausedUntil = "2026-12-31" }},
		{"주말만", func(c *Config) { c.Schedule.Weekdays = []Weekday{Sat, Sun} }},
		{"한글 이름의 스풀러 프린터", func(c *Config) {
			c.Printers[0].Route = RouteSpooler
			c.Printers[0].Target = "거실 프린터 (삼성 SL-T1670W)"
			c.Printers[0].Name = "거실 프린터"
		}},
		{"ipps 주소", func(c *Config) { c.Printers[0].Target = "ipps://printer.local:631/ipp/print" }},
		{"http 주소", func(c *Config) { c.Printers[0].Target = "http://192.168.45.131:631/ipp/print" }},
		{"프린터 없음", func(c *Config) { c.Printers = nil }},
		{"추가 색 8개", func(c *Config) {
			for i := 0; i < 8; i++ {
				c.Chart.ExtraColors = append(c.Chart.ExtraColors, fmt.Sprintf("#00%02xff", i))
			}
		}},
		{"대기 제한 경계", func(c *Config) { c.Printers[0].QueueTimeoutMinutes = 5 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseConfig()
			tc.edit(&cfg)
			if err := cfg.Validate(); err != nil {
				t.Errorf("통과해야 하는데 %v", err)
			}
		})
	}
}

func TestValidateCollectsAllProblems(t *testing.T) {
	cfg := baseConfig()
	cfg.Schedule.IntervalDays = 0
	cfg.General.Language = "fr"
	cfg.Printers[0].Target = ""
	fields := fieldErrors(t, cfg.Validate())
	for _, want := range []string{"schedule.intervalDays", "general.language", "printers[0].target"} {
		found := false
		for _, f := range fields {
			found = found || f.Field == want
		}
		if !found {
			t.Errorf("%s 오류가 빠짐: %+v", want, fields)
		}
	}
}

func TestClockMinutes(t *testing.T) {
	good := map[Clock]int{"00:00": 0, "09:30": 570, "23:59": 1439}
	for c, want := range good {
		if got, err := c.Minutes(); err != nil || got != want {
			t.Errorf("%s → %d, %v (기대 %d)", c, got, err, want)
		}
	}
	for _, c := range []Clock{"", "9:00", "24:00", "12:60", "ab:cd", "12-30", "12:300", "１２:００"} {
		if _, err := c.Minutes(); err == nil {
			t.Errorf("%q는 거부해야 함", c)
		}
	}
}

func TestWindowContains(t *testing.T) {
	day := Window{"09:00", "21:00"}
	night := Window{"22:00", "06:00"}
	cases := []struct {
		w    Window
		at   Clock
		want bool
	}{
		{day, "09:00", true}, {day, "20:59", true}, {day, "21:00", false}, {day, "08:59", false},
		{night, "22:00", true}, {night, "23:59", true}, {night, "00:00", true}, {night, "05:59", true},
		{night, "06:00", false}, {night, "21:59", false}, {night, "12:00", false},
	}
	for _, tc := range cases {
		m, _ := tc.at.Minutes()
		if got := tc.w.Contains(m); got != tc.want {
			t.Errorf("%v.Contains(%s) = %v, 기대 %v", tc.w, tc.at, got, tc.want)
		}
	}
}
