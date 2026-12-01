package printer

import (
	"errors"
	"math"
	"time"

	"github.com/tkitbiz/PrinterCleaner/internal/chart"
	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

// Status는 인쇄 한 번의 결과다.
type Status string

const (
	// StatusSent: 프린터가 작업을 받아 갔다(대기열에서 빠짐). Windows는 종이가 실제로 나왔는지까지는 알려 주지 않는다.
	StatusSent      Status = "sent"
	StatusTimedOut  Status = "timedOut"  // 대기열에서 제한 시간을 넘겨 취소했다
	StatusCancelled Status = "cancelled" // 누군가 지웠거나 프로그램이 끝나 취소했다
	StatusFailed    Status = "failed"    // 보내지 못했다
)

// 대기열에서 기다리는 동안의 상태. 화면이 번역해 보인다.
const (
	QueueWaiting   = "waiting"
	QueuePrinting  = "printing"
	QueueOffline   = "offline"
	QueuePaperOut  = "paperOut"
	QueueError     = "error"
	QueuePaused    = "paused"
	QueueAttention = "attention"
)

// ErrUnsupported는 이 OS나 이 연결 방법으로는 아직 인쇄할 수 없다는 뜻이다.
var ErrUnsupported = errors.New("printing with this connection method is not supported yet")

// Request는 인쇄 한 번이다.
type Request struct {
	Printer config.Printer
	Page    *chart.Page
	// Mono면 드라이버에 흑백 인쇄를 요청한다. 흑백 구성의 회색을 컬러 잉크로 섞지 않고 검정으로만 찍게 한다.
	Mono bool
	// Timeout이 지나도 대기열에 남아 있으면 취소한다.
	Timeout time.Duration
	// Poll은 대기열을 들여다보는 간격이다(기본 2초).
	Poll time.Duration
	// Progress는 대기열 상태가 바뀔 때 Queue… 값으로 불린다.
	Progress func(detail string)
	// Output을 주면 프린터 대신 그 파일로 인쇄한다(시험에서 Microsoft Print to PDF와 함께 쓴다).
	Output string

	afterStart func(job uint32) // 시험용: 작업을 만든 직후
}

// Result는 인쇄 결과다. Detail은 실패 이유나 마지막 대기열 상태다.
type Result struct {
	Status Status
	Detail string
	JobID  uint32
}

// NewRequest는 설정으로 색상표를 만들어 프린터 p로 보낼 요청을 만든다.
// 용지가 auto면 defaultPaper(지역 설정)를 쓴다. date·round는 색상표에 찍는 날짜와 회차다.
func NewRequest(cfg config.Config, p config.Printer, defaultPaper config.PaperSize, date string, round int) (Request, error) {
	paper := p.PaperSize
	if paper == config.PaperAuto {
		paper = defaultPaper
	}
	page, err := chart.Build(chart.Options{Chart: cfg.Chart, Paper: paper, Date: date, Round: round})
	if err != nil {
		return Request{}, err
	}
	return Request{
		Printer: p,
		Page:    page,
		Mono:    cfg.Chart.Preset == config.PresetMono,
		Timeout: time.Duration(p.QueueTimeoutMinutes) * time.Minute,
	}, nil
}

// 대기열 작업 상태 비트(JOB_STATUS_*). Windows 값이지만 판단은 OS와 무관한 순수 함수라 여기 둔다.
const (
	jobPaused           = 0x1
	jobError            = 0x2
	jobDeleting         = 0x4
	jobSpooling         = 0x8
	jobPrinting         = 0x10
	jobOffline          = 0x20
	jobPaperOut         = 0x40
	jobPrinted          = 0x80
	jobDeleted          = 0x100
	jobBlockedDevQ      = 0x200
	jobUserIntervention = 0x400
	jobComplete         = 0x1000
)

// queueDetail은 작업 상태 비트를 화면에 보일 상태 하나로 줄인다. 문제가 있으면 문제를 먼저 보인다.
func queueDetail(status uint32) string {
	switch {
	case status&jobOffline != 0:
		return QueueOffline
	case status&jobPaperOut != 0:
		return QueuePaperOut
	// 전원을 끈 WSD 프린터는 프린터 상태가 "정상"인 채 작업에만 오류 비트가 붙는다. 그래서 화면 문구는 "꺼져 있거나 문제"다.
	case status&(jobError|jobBlockedDevQ) != 0:
		return QueueError
	case status&jobUserIntervention != 0:
		return QueueAttention
	case status&jobPaused != 0:
		return QueuePaused
	case status&jobPrinting != 0:
		return QueuePrinting
	}
	return QueueWaiting
}

// jobDone은 작업이 끝났는지(프린터가 받아 갔는지)다. 끝난 작업이 대기열에 "완료·보관됨"으로 한동안 남기도 한다
// ("인쇄한 문서 보관"을 꺼 둔 WSD 프린터에서도 그랬다). 그래서 대기열에서 빠지기를 기다리지 않고 상태 비트로 판단한다.
func jobDone(status uint32) bool { return status&(jobPrinted|jobComplete) != 0 }

// jobGoingAway는 누군가 작업을 지우는 중인지다.
func jobGoingAway(status uint32) bool { return status&(jobDeleting|jobDeleted) != 0 }

// deviceBox는 용지 기준 mm 영역을 프린터 장치 화소로 바꾼다. 장치 좌표의 원점은 인쇄 가능 영역의 왼쪽 위라
// 용지 가장자리에서 그만큼(offset) 뺀다. shift는 실제 용지와 색상표 용지의 차이를 가운데 맞추는 양(mm)이다.
func deviceBox(b chart.Box, dpiX, dpiY float64, offX, offY int, shiftX, shiftY float64) (x, y, w, h int32) {
	px := func(mm, dpi float64) float64 { return mm / 25.4 * dpi }
	x0 := math.Round(px(b.X+shiftX, dpiX)) - float64(offX)
	y0 := math.Round(px(b.Y+shiftY, dpiY)) - float64(offY)
	w0 := math.Max(1, math.Round(px(b.W, dpiX)))
	h0 := math.Max(1, math.Round(px(b.H, dpiY)))
	return int32(x0), int32(y0), int32(w0), int32(h0)
}
