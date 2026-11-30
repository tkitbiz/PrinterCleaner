// Package config는 설정의 형식·기본값·검증과 안전한 저장을 맡는다.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
)

// CurrentVersion은 이 프로그램이 읽고 쓰는 설정 형식 버전이다.
// 필드를 더하기만 할 때는 올리지 않는다 — 파일에 없는 필드는 기본값으로 채워진다.
const CurrentVersion = 1

// Config는 설정 파일 하나의 내용 전체다.
type Config struct {
	Version  int       `json:"version"`
	Schedule Schedule  `json:"schedule"`
	Printers []Printer `json:"printers"`
	Chart    Chart     `json:"chart"`
	Notify   Notify    `json:"notify"`
	History  History   `json:"history"`
	General  General   `json:"general"`
}

// Schedule은 언제 인쇄할지를 정한다. 시각은 모두 그 기기의 현지 시각이다.
type Schedule struct {
	IntervalDays int       `json:"intervalDays"`
	PrintTime    Clock     `json:"printTime"`
	Window       Window    `json:"window"`
	Weekdays     []Weekday `json:"weekdays"`
	Missed       Missed    `json:"missed"`
	// PausedUntil은 "YYYY-MM-DD"이며 그날까지 포함해 쉰다. 비어 있으면 쉬지 않는다.
	PausedUntil string `json:"pausedUntil"`
}

// Window는 인쇄해도 되는 시간대다. Start가 End보다 늦으면 자정을 넘는 시간대다.
// Start는 포함, End는 포함하지 않는다.
type Window struct {
	Start Clock `json:"start"`
	End   Clock `json:"end"`
}

type Weekday string

const (
	Mon Weekday = "mon"
	Tue Weekday = "tue"
	Wed Weekday = "wed"
	Thu Weekday = "thu"
	Fri Weekday = "fri"
	Sat Weekday = "sat"
	Sun Weekday = "sun"
)

// AllWeekdays는 월요일부터 일요일까지다.
var AllWeekdays = []Weekday{Mon, Tue, Wed, Thu, Fri, Sat, Sun}

// Missed는 예정 시각에 인쇄하지 못했을 때(기기가 꺼져 있었음 등) 어떻게 할지다.
type Missed string

const (
	MissedASAP Missed = "asap" // 켜진 뒤 허용 시간대에 바로
	MissedSkip Missed = "skip" // 다음 예정까지 건너뜀
)

// Printer는 인쇄할 프린터 하나와 그 프린터용 설정이다.
type Printer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Route는 인쇄 경로이고, Target은 그 경로에서의 대상이다.
	// spooler·cups는 큐 이름, ipp는 프린터 주소(ipp://, ipps://, http://, https://).
	Route               Route     `json:"route"`
	Target              string    `json:"target"`
	PaperSize           PaperSize `json:"paperSize"`
	MediaType           MediaType `json:"mediaType"`
	Quality             Quality   `json:"quality"`
	QueueTimeoutMinutes int       `json:"queueTimeoutMinutes"`
}

type Route string

const (
	RouteSpooler Route = "spooler"
	RouteCUPS    Route = "cups"
	RouteIPP     Route = "ipp"
)

type PaperSize string

const (
	PaperAuto   PaperSize = "auto" // 인쇄할 때 지역 설정을 보고 A4·Letter 중 고른다
	PaperA4     PaperSize = "a4"
	PaperLetter PaperSize = "letter"
)

type MediaType string

const (
	MediaPlain MediaType = "plain"
	MediaPhoto MediaType = "photo"
)

// Quality에 "초안"이 없는 것은 일부 잉크·노즐을 덜 쓸 수 있어서다.
type Quality string

const (
	QualityNormal Quality = "normal"
	QualityHigh   Quality = "high"
)

// Chart는 색상표 구성이다.
type Chart struct {
	Preset          Preset   `json:"preset"`
	InkUsage        InkUsage `json:"inkUsage"`
	DiagnosticLines bool     `json:"diagnosticLines"`
	DateLabel       bool     `json:"dateLabel"`
	// ExtraColors는 기본 구성에 더할 색이며 "#RRGGBB"로 쓴다.
	ExtraColors []string `json:"extraColors"`
}

type Preset string

const (
	PresetColor Preset = "color"
	PresetMono  Preset = "mono"
)

type InkUsage string

const (
	InkLight  InkUsage = "light"
	InkNormal InkUsage = "normal"
	InkHeavy  InkUsage = "heavy"
)

type Notify struct {
	// FailureThreshold번 잇달아 실패하면 한 번 알린다.
	FailureThreshold int `json:"failureThreshold"`
}

type History struct {
	Keep int `json:"keep"`
}

type General struct {
	Language     Language `json:"language"`
	AutoPrint    bool     `json:"autoPrint"`
	StartAtLogin bool     `json:"startAtLogin"`
}

type Language string

const (
	LangAuto Language = "auto"
	LangEN   Language = "en"
	LangKO   Language = "ko"
)

// Default는 처음 실행할 때의 설정이다. 프린터는 사용자가 고를 때까지 비어 있다.
func Default() Config {
	return Config{
		Version: CurrentVersion,
		Schedule: Schedule{
			IntervalDays: 7,
			PrintTime:    "10:00",
			Window:       Window{Start: "09:00", End: "21:00"},
			Weekdays:     append([]Weekday(nil), AllWeekdays...),
			Missed:       MissedASAP,
		},
		Printers: []Printer{},
		Chart: Chart{
			Preset:          PresetColor,
			InkUsage:        InkNormal,
			DiagnosticLines: true,
			DateLabel:       true,
			ExtraColors:     []string{},
		},
		Notify:  Notify{FailureThreshold: 2},
		History: History{Keep: 100},
		General: General{Language: LangAuto, AutoPrint: true, StartAtLogin: true},
	}
}

// NewPrinter는 새로 더하는 프린터의 기본값이다. 경로와 대상은 부르는 쪽이 채운다.
func NewPrinter() Printer {
	return Printer{
		PaperSize:           PaperAuto,
		MediaType:           MediaPlain,
		Quality:             QualityNormal,
		QueueTimeoutMinutes: 30,
	}
}

// UnmarshalJSON은 파일에 없는 프린터 필드를 기본값으로 채운다.
func (p *Printer) UnmarshalJSON(b []byte) error {
	type plain Printer
	v := plain(NewPrinter())
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*p = Printer(v)
	return nil
}

// DefaultDir은 이 기기에서 설정 파일을 두는 폴더다.
// Windows는 %APPDATA%\PrinterCleaner, 그 밖에는 $XDG_CONFIG_HOME/printercleaner(없으면 ~/.config/printercleaner).
func DefaultDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(base, "PrinterCleaner"), nil
	}
	return filepath.Join(base, "printercleaner"), nil
}
