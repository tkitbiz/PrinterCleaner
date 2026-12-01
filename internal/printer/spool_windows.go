package printer

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/tkitbiz/PrinterCleaner/internal/chart"
	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

// Windows 스풀러로 인쇄한다. 드라이버가 글자·도형·사진을 구분해 잉크를 고르도록
// 띠·도형은 GDI 도형(PatBlt), 글자는 진짜 글자(TextOut, Arial), 사진은 이미지(StretchDIBits)로 그린다.

var (
	gdi32                 = windows.NewLazySystemDLL("gdi32.dll")
	procCreateDC          = gdi32.NewProc("CreateDCW")
	procDeleteDC          = gdi32.NewProc("DeleteDC")
	procStartDoc          = gdi32.NewProc("StartDocW")
	procEndDoc            = gdi32.NewProc("EndDoc")
	procAbortDoc          = gdi32.NewProc("AbortDoc")
	procStartPage         = gdi32.NewProc("StartPage")
	procEndPage           = gdi32.NewProc("EndPage")
	procGetDeviceCaps     = gdi32.NewProc("GetDeviceCaps")
	procGetStockObject    = gdi32.NewProc("GetStockObject")
	procSelectObject      = gdi32.NewProc("SelectObject")
	procDeleteObject      = gdi32.NewProc("DeleteObject")
	procSetDCBrushColor   = gdi32.NewProc("SetDCBrushColor")
	procPatBlt            = gdi32.NewProc("PatBlt")
	procCreateFont        = gdi32.NewProc("CreateFontW")
	procSetTextColor      = gdi32.NewProc("SetTextColor")
	procSetBkMode         = gdi32.NewProc("SetBkMode")
	procSetTextAlign      = gdi32.NewProc("SetTextAlign")
	procTextOut           = gdi32.NewProc("TextOutW")
	procStretchDIBits     = gdi32.NewProc("StretchDIBits")
	procSetStretchBltMode = gdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx     = gdi32.NewProc("SetBrushOrgEx")

	procOpenPrinter        = winspool.NewProc("OpenPrinterW")
	procClosePrinter       = winspool.NewProc("ClosePrinter")
	procDocumentProperties = winspool.NewProc("DocumentPropertiesW")
	procDeviceCapabilities = winspool.NewProc("DeviceCapabilitiesW")
	procGetJob             = winspool.NewProc("GetJobW")
	procSetJob             = winspool.NewProc("SetJobW")
)

const (
	dmOutBuffer = 2
	dmInBuffer  = 8

	dmFieldOrientation  = 0x1
	dmFieldPaperSize    = 0x2
	dmFieldPrintQuality = 0x400
	dmFieldColor        = 0x800
	dmFieldDuplex       = 0x1000
	dmFieldMediaType    = 0x2000000

	dmOrientPortrait = 1
	dmPaperLetter    = 1
	dmPaperA4        = 9
	dmResHigh        = -4
	dmColorMono      = 1
	dmColorColor     = 2
	dmDupSimplex     = 1
	dmMediaGlossy    = 3

	dcMediaTypeNames = 34
	dcMediaTypes     = 35
	mediaNameLen     = 64

	logPixelsX      = 88
	logPixelsY      = 90
	physicalWidth   = 110
	physicalHeight  = 111
	physicalOffsetX = 112
	physicalOffsetY = 113

	dcBrush      = 18
	nullPen      = 8
	patCopy      = 0x00F00021
	srcCopy      = 0x00CC0020
	transparent  = 1
	taBaseline   = 24
	halftone     = 4
	dibRGBColors = 0

	fwNormal       = 400
	defaultCharset = 1
	outTTPrecis    = 4
	proofQuality   = 2
	ffSwiss        = 0x20

	jobControlPause  = 1
	jobControlDelete = 5
)

// devMode는 DEVMODEW의 앞부분이다. 드라이버가 뒤에 자기 몫(dmDriverExtra)을 붙이므로 버퍼는 드라이버가 알려 준 크기로 잡는다.
type devMode struct {
	deviceName    [32]uint16
	specVersion   uint16
	driverVersion uint16
	size          uint16
	driverExtra   uint16
	fields        uint32
	orientation   int16
	paperSize     int16
	paperLength   int16
	paperWidth    int16
	scale         int16
	copies        int16
	defaultSource int16
	printQuality  int16
	color         int16
	duplex        int16
	yResolution   int16
	ttOption      int16
	collate       int16
	formName      [32]uint16
	logPixels     uint16
	bitsPerPel    uint32
	pelsWidth     uint32
	pelsHeight    uint32
	nup           uint32
	displayFreq   uint32
	icmMethod     uint32
	icmIntent     uint32
	mediaType     uint32
	ditherType    uint32
	reserved1     uint32
	reserved2     uint32
	panningWidth  uint32
	panningHeight uint32
}

type docInfo struct {
	size     int32
	docName  *uint16
	output   *uint16
	datatype *uint16
	fwType   uint32
}

type jobInfo1 struct {
	jobID       uint32
	printerName *uint16
	machineName *uint16
	userName    *uint16
	document    *uint16
	datatype    *uint16
	statusText  *uint16
	status      uint32
}

type bitmapInfoHeader struct {
	size          uint32
	width         int32
	height        int32
	planes        uint16
	bitCount      uint16
	compression   uint32
	sizeImage     uint32
	xPelsPerMeter int32
	yPelsPerMeter int32
	clrUsed       uint32
	clrImportant  uint32
}

type bitmapInfo struct {
	header bitmapInfoHeader
	colors [1]uint32
}

// Print는 색상표를 프린터로 보내고, 대기열에서 빠지거나 제한 시간이 지날 때까지 지켜본다.
// ctx가 끝나면(프로그램 종료 등) 작업을 취소한다 — 남겨 두면 나중에 프린터가 켜질 때 예고 없이 인쇄된다.
func Print(ctx context.Context, req Request) Result {
	if req.Printer.Route != config.RouteSpooler {
		return Result{Status: StatusFailed, Detail: ErrUnsupported.Error()}
	}
	if req.Poll <= 0 {
		req.Poll = 2 * time.Second
	}
	if err := ctx.Err(); err != nil {
		return Result{Status: StatusCancelled, Detail: err.Error()}
	}
	h, err := openPrinter(req.Printer.Target)
	if err != nil {
		return Result{Status: StatusFailed, Detail: err.Error()}
	}
	defer procClosePrinter.Call(uintptr(h))

	dm, err := devModeFor(h, req)
	if err != nil {
		return Result{Status: StatusFailed, Detail: err.Error()}
	}

	// 대기열에 넣는 일(EndDoc)은 작업이 일시 정지되는 등으로 끝없이 기다릴 수 있다.
	// 그래서 따로 돌리고, 제한 시간이 지나거나 ctx가 끝나면 작업을 지워 풀어 준다.
	deadline := time.Now().Add(req.Timeout)
	started := make(chan uint32, 1)
	done := make(chan spoolResult, 1)
	go func() {
		job, err := spool(req, dm, started)
		done <- spoolResult{job, err}
	}()
	var timeout <-chan time.Time
	if req.Timeout > 0 {
		t := time.NewTimer(req.Timeout)
		defer t.Stop()
		timeout = t.C
	}
	tick := time.NewTicker(req.Poll)
	defer tick.Stop()
	var job uint32
	last := ""
	for {
		select {
		case job = <-started:
			started = nil
		case <-tick.C: // 대기열에 넣는 중에도 상태(일시 정지 등)를 알린다
			if job == 0 || req.Progress == nil {
				continue
			}
			if st, ok, err := jobStatus(h, job); ok && err == nil {
				if d := queueDetail(st); d != last {
					last = d
					req.Progress(d)
				}
			}
		case r := <-done:
			if r.err != nil {
				if r.job != 0 {
					cancelJob(h, r.job)
				}
				return Result{Status: StatusFailed, Detail: r.err.Error(), JobID: r.job}
			}
			return watch(ctx, h, r.job, req, deadline)
		case <-timeout:
			return abandon(h, job, done, Result{Status: StatusTimedOut, JobID: job})
		case <-ctx.Done():
			return abandon(h, job, done, Result{Status: StatusCancelled, JobID: job})
		}
	}
}

type spoolResult struct {
	job uint32
	err error
}

// abandon은 대기열에 넣는 중인 작업을 지우고, 묶여 있던 EndDoc이 돌아오기를 잠깐 기다린다.
func abandon(h windows.Handle, job uint32, done <-chan spoolResult, res Result) Result {
	if job != 0 {
		cancelJob(h, job)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		res.Detail = "the printer driver did not return after the job was cancelled"
	}
	return res
}

func utf16(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil { // 글자 사이에 NUL이 있을 때뿐이다 — 프린터 이름 검증에서 걸러지지 않은 값
		p, _ = windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	}
	return p
}

func openPrinter(name string) (windows.Handle, error) {
	var h windows.Handle
	if r, _, err := procOpenPrinter.Call(uintptr(unsafe.Pointer(utf16(name))), uintptr(unsafe.Pointer(&h)), 0); r == 0 {
		return 0, fmt.Errorf("cannot open the printer %q: %w", name, err)
	}
	return h, nil
}

// devModeFor는 드라이버의 기본 설정에서 시작해 용지·방향·단면·색·품질·용지 종류만 바꾼다.
func devModeFor(h windows.Handle, req Request) ([]byte, error) {
	name := utf16(req.Printer.Target)
	n, _, err := procDocumentProperties.Call(0, uintptr(h), uintptr(unsafe.Pointer(name)), 0, 0, 0)
	if int32(n) <= 0 {
		return nil, fmt.Errorf("cannot read the printer settings: %w", err)
	}
	buf := make([]byte, max(int(int32(n)), int(unsafe.Sizeof(devMode{}))))
	if r, _, err := procDocumentProperties.Call(0, uintptr(h), uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&buf[0])), 0, dmOutBuffer); int32(r) < 0 {
		return nil, fmt.Errorf("cannot read the printer settings: %w", err)
	}
	dm := (*devMode)(unsafe.Pointer(&buf[0]))
	dm.fields |= dmFieldOrientation | dmFieldPaperSize | dmFieldDuplex | dmFieldColor
	dm.orientation = dmOrientPortrait
	dm.paperSize = dmPaperA4
	if req.Page.Paper.Name == chart.Letter.Name {
		dm.paperSize = dmPaperLetter
	}
	dm.duplex = dmDupSimplex
	dm.color = dmColorColor
	if req.Mono {
		dm.color = dmColorMono
	}
	if req.Printer.Quality == config.QualityHigh {
		dm.fields |= dmFieldPrintQuality
		dm.printQuality = dmResHigh
	}
	if id, ok := mediaTypeFor(req.Printer.Target, req.Printer.MediaType); ok {
		dm.fields |= dmFieldMediaType
		dm.mediaType = id
	}
	if r, _, err := procDocumentProperties.Call(0, uintptr(h), uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&buf[0])), dmInBuffer|dmOutBuffer); int32(r) < 0 {
		return nil, fmt.Errorf("the printer rejected the settings: %w", err)
	}
	return buf, nil
}

// 용지 종류는 드라이버마다 번호가 달라 이름으로 찾는다.
var mediaKeywords = map[config.MediaType][]string{
	config.MediaPlain: {"plain", "일반", "보통"},
	config.MediaPhoto: {"photo", "glossy", "사진", "광택"},
}

// mediaTypeFor는 드라이버가 아는 용지 종류 중 m에 맞는 것의 번호다. 일반 용지를 못 찾으면 드라이버 기본값을 그대로 둔다.
func mediaTypeFor(printerName string, m config.MediaType) (uint32, bool) {
	name := utf16(printerName)
	n, _, _ := procDeviceCapabilities.Call(uintptr(unsafe.Pointer(name)), 0, dcMediaTypeNames, 0, 0)
	if count := int(int32(n)); count > 0 && count < 1000 {
		names := make([]uint16, count*mediaNameLen)
		ids := make([]uint32, count)
		r1, _, _ := procDeviceCapabilities.Call(uintptr(unsafe.Pointer(name)), 0, dcMediaTypeNames, uintptr(unsafe.Pointer(&names[0])), 0)
		r2, _, _ := procDeviceCapabilities.Call(uintptr(unsafe.Pointer(name)), 0, dcMediaTypes, uintptr(unsafe.Pointer(&ids[0])), 0)
		if int32(r1) == int32(count) && int32(r2) == int32(count) {
			for _, kw := range mediaKeywords[m] {
				for i := 0; i < count; i++ {
					s := strings.ToLower(windows.UTF16ToString(names[i*mediaNameLen : (i+1)*mediaNameLen]))
					if strings.Contains(s, kw) {
						return ids[i], true
					}
				}
			}
		}
	}
	if m == config.MediaPhoto {
		return dmMediaGlossy, true
	}
	return 0, false
}

// spool은 그리기 장치를 열어 한 쪽을 그리고 대기열에 넣는다. 작업 번호를 돌려주고, 작업이 생기자마자 started로도 알린다.
// GDI 장치는 만든 스레드에서 쓰는 것이 안전하므로 이 고루틴을 OS 스레드 하나에 묶는다.
func spool(req Request, dm []byte, started chan<- uint32) (uint32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hdc, _, err := procCreateDC.Call(uintptr(unsafe.Pointer(utf16("WINSPOOL"))),
		uintptr(unsafe.Pointer(utf16(req.Printer.Target))), 0, uintptr(unsafe.Pointer(&dm[0])))
	if hdc == 0 {
		return 0, fmt.Errorf("cannot open the printer for drawing: %w", err)
	}
	defer procDeleteDC.Call(hdc)

	doc := docInfo{docName: utf16("PrinterCleaner nozzle chart")}
	doc.size = int32(unsafe.Sizeof(doc))
	if req.Output != "" {
		doc.output = utf16(req.Output)
	}
	r, _, err := procStartDoc.Call(hdc, uintptr(unsafe.Pointer(&doc)))
	if int32(r) <= 0 {
		return 0, fmt.Errorf("cannot start the print job: %w", err)
	}
	job := uint32(r)
	started <- job
	if req.afterStart != nil {
		req.afterStart(job)
	}
	if err := drawPage(hdc, req.Page); err != nil {
		procAbortDoc.Call(hdc)
		return job, err
	}
	if r, _, err := procEndDoc.Call(hdc); int32(r) <= 0 {
		return job, fmt.Errorf("cannot finish the print job: %w", err)
	}
	return job, nil
}

func colorRef(c chart.RGB) uintptr { return uintptr(c.R) | uintptr(c.G)<<8 | uintptr(c.B)<<16 }

// i는 음수 좌표도 그대로 넘기도록 int32를 레지스터 크기로 늘린다.
func i(v int32) uintptr { return uintptr(int(v)) }

func drawPage(hdc uintptr, p *chart.Page) error {
	if r, _, err := procStartPage.Call(hdc); int32(r) <= 0 {
		return fmt.Errorf("cannot start the page: %w", err)
	}
	caps := func(idx uintptr) int {
		r, _, _ := procGetDeviceCaps.Call(hdc, idx)
		return int(int32(r))
	}
	dpiX, dpiY := float64(caps(logPixelsX)), float64(caps(logPixelsY))
	if dpiX <= 0 || dpiY <= 0 {
		return errors.New("the printer did not report its resolution")
	}
	offX, offY := caps(physicalOffsetX), caps(physicalOffsetY)
	// 드라이버가 요청한 용지를 못 쓰면 다른 용지가 될 수 있다. 그때는 가운데에 맞춘다.
	shift := func(phys int, dpi, want float64) float64 {
		d := (float64(phys)/dpi*25.4 - want) / 2
		if math.Abs(d) < 1 {
			return 0
		}
		return d
	}
	sx, sy := shift(caps(physicalWidth), dpiX, p.Paper.W), shift(caps(physicalHeight), dpiY, p.Paper.H)
	box := func(b chart.Box) (int32, int32, int32, int32) { return deviceBox(b, dpiX, dpiY, offX, offY, sx, sy) }

	brush, _, _ := procGetStockObject.Call(dcBrush)
	pen, _, _ := procGetStockObject.Call(nullPen)
	oldBrush, _, _ := procSelectObject.Call(hdc, brush)
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	for _, r := range p.Rects {
		procSetDCBrushColor.Call(hdc, colorRef(r.Color))
		x, y, w, h := box(r.Box)
		if ok, _, err := procPatBlt.Call(hdc, i(x), i(y), i(w), i(h), patCopy); ok == 0 {
			return fmt.Errorf("cannot draw on the page: %w", err)
		}
	}
	procSelectObject.Call(hdc, oldBrush)
	procSelectObject.Call(hdc, oldPen)

	procSetStretchBltMode.Call(hdc, halftone)
	procSetBrushOrgEx.Call(hdc, 0, 0, 0)
	for _, im := range p.Images {
		bits := dibRows(im)
		bmi := bitmapInfo{header: bitmapInfoHeader{
			width: int32(im.Cols), height: -int32(im.Rows), // 음수면 위에서 아래로
			planes: 1, bitCount: 24,
		}}
		bmi.header.size = uint32(unsafe.Sizeof(bmi.header))
		x, y, w, h := box(im.Box)
		if r, _, err := procStretchDIBits.Call(hdc, i(x), i(y), i(w), i(h), 0, 0, uintptr(im.Cols), uintptr(im.Rows),
			uintptr(unsafe.Pointer(&bits[0])), uintptr(unsafe.Pointer(&bmi)), dibRGBColors, srcCopy); r == 0 {
			return fmt.Errorf("cannot draw the picture: %w", err)
		}
	}

	procSetBkMode.Call(hdc, transparent)
	procSetTextAlign.Call(hdc, taBaseline)
	for _, t := range p.Texts {
		em := math.Round(t.Size / 25.4 * dpiY)
		font, _, err := procCreateFont.Call(i(-int32(em)), 0, 0, 0, fwNormal, 0, 0, 0, defaultCharset, outTTPrecis, 0,
			proofQuality, ffSwiss, uintptr(unsafe.Pointer(utf16("Arial"))))
		if font == 0 {
			return fmt.Errorf("cannot make the font: %w", err)
		}
		old, _, _ := procSelectObject.Call(hdc, font)
		procSetTextColor.Call(hdc, colorRef(t.Color))
		x, y, _, _ := box(chart.Box{X: t.X, Y: t.Y})
		s := windows.StringToUTF16(t.S)
		ok, _, err := procTextOut.Call(hdc, i(x), i(y), uintptr(unsafe.Pointer(&s[0])), uintptr(len(s)-1))
		procSelectObject.Call(hdc, old)
		procDeleteObject.Call(font)
		if ok == 0 {
			return fmt.Errorf("cannot write text on the page: %w", err)
		}
	}

	if r, _, err := procEndPage.Call(hdc); int32(r) <= 0 {
		return fmt.Errorf("cannot finish the page: %w", err)
	}
	return nil
}

// dibRows는 사진을 DIB 화소(BGR, 줄마다 4바이트로 맞춤)로 만든다. 사진은 작아(24×16mm, 240×160화소) 한 번에 만든다.
func dibRows(im chart.Image) []byte {
	stride := (im.Cols*3 + 3) &^ 3
	b := make([]byte, stride*im.Rows)
	for j := 0; j < im.Rows; j++ {
		row := b[j*stride:]
		for k := 0; k < im.Cols; k++ {
			c := im.Pixel(k, j)
			row[k*3], row[k*3+1], row[k*3+2] = c.B, c.G, c.R
		}
	}
	return b
}

// jobStatus는 작업의 상태 비트다. 대기열에 없으면 ok가 false다.
func jobStatus(h windows.Handle, job uint32) (status uint32, ok bool, err error) {
	var need uint32
	r, _, e := procGetJob.Call(uintptr(h), uintptr(job), 1, 0, 0, uintptr(unsafe.Pointer(&need)))
	if r == 0 && e == windows.ERROR_INVALID_PARAMETER {
		return 0, false, nil
	}
	if need == 0 {
		return 0, false, fmt.Errorf("cannot read the print job: %w", e)
	}
	buf := make([]byte, max(int(need), int(unsafe.Sizeof(jobInfo1{}))))
	r, _, e = procGetJob.Call(uintptr(h), uintptr(job), 1, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&need)))
	if r == 0 {
		if e == windows.ERROR_INVALID_PARAMETER {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("cannot read the print job: %w", e)
	}
	return (*jobInfo1)(unsafe.Pointer(&buf[0])).status, true, nil
}

// cancelJob은 작업을 지우고 대기열에서 빠질 때까지 잠깐 기다린다.
func cancelJob(h windows.Handle, job uint32) {
	procSetJob.Call(uintptr(h), uintptr(job), 0, 0, jobControlDelete)
	for k := 0; k < 50; k++ {
		if _, ok, err := jobStatus(h, job); !ok || err != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// watch는 대기열에 들어간 작업을 지켜본다. deadline은 인쇄를 시작한 때부터 잰 제한 시각이다.
func watch(ctx context.Context, h windows.Handle, job uint32, req Request, deadline time.Time) Result {
	res := Result{JobID: job}
	goingAway := false
	tick := time.NewTicker(req.Poll)
	defer tick.Stop()
	for {
		st, ok, err := jobStatus(h, job)
		switch {
		case err != nil:
			res.Status, res.Detail = StatusFailed, err.Error()
			return res
		case !ok && goingAway:
			res.Status = StatusCancelled
			return res
		case !ok || jobDone(st):
			res.Status = StatusSent
			return res
		}
		goingAway = goingAway || jobGoingAway(st)
		if d := queueDetail(st); d != res.Detail {
			res.Detail = d
			if req.Progress != nil {
				req.Progress(d)
			}
		}
		if req.Timeout > 0 && time.Now().After(deadline) {
			cancelJob(h, job)
			res.Status = StatusTimedOut
			return res
		}
		select {
		case <-ctx.Done():
			cancelJob(h, job)
			res.Status = StatusCancelled
			return res
		case <-tick.C:
		}
	}
}
