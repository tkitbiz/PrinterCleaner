package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"

	"fyne.io/systray"

	"github.com/tkitbiz/PrinterCleaner/internal/schedule"
)

// RunTray는 트레이 아이콘과 메뉴를 띄우고, "끝내기"를 누르거나 Windows가 끝나거나(로그오프·종료) ctx가 끝날 때까지
// 돌아오지 않는다. 끝날 때 cancel로 상주 프로그램을 멈추고, done(인쇄 취소까지 끝남)을 잠깐 기다린다.
func RunTray(ctx context.Context, cancel context.CancelFunc, a *App, done <-chan struct{}) {
	systray.Run(func() { onReady(ctx, cancel, a) }, func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second): // Windows가 끝날 때는 오래 기다릴 수 없다
		}
	})
}

func onReady(ctx context.Context, cancel context.CancelFunc, a *App) {
	systray.SetIcon(trayIcon(false))
	systray.SetTitle("PrinterCleaner")
	lang := a.language()

	// 연속 실패 경고 줄은 맨 위에 미리 만들어 숨겨 둔다(라이브러리는 끝에만 붙일 수 있고, 다시 보이면 제자리에 온다).
	// 숨긴 줄에 SetTitle을 부르면 다시 보이므로 보일 줄에만 부른다.
	warnItems := make([]*systray.MenuItem, maxWarnItems)
	shown := make([]bool, maxWarnItems)
	for i := range warnItems {
		it := systray.AddMenuItem("", "")
		it.Hide()
		warnItems[i] = it
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-it.ClickedCh:
					a.OpenSettings(ctx)
				}
			}
		}()
	}
	warned := false

	next := systray.AddMenuItem("", "")
	next.Disable()
	systray.AddSeparator()
	open := systray.AddMenuItem(tr(lang, "Open settings"), "")
	printNow := systray.AddMenuItem(tr(lang, "Print now"), "")
	pause := systray.AddMenuItem("", "")
	systray.AddSeparator()
	quit := systray.AddMenuItem(tr(lang, "Quit"), "")
	systray.SetOnTapped(func() { a.OpenSettings(ctx) }) // 아이콘을 누르면 설정 화면

	refresh := func() {
		lang = a.language()
		st := a.Status()
		now := time.Now()
		next.SetTitle(statusLine(lang, st, now))
		systray.SetTooltip(tooltip(lang, st, now))
		lines := warningMenu(lang, st.Failing)
		for i, it := range warnItems {
			if i < len(lines) {
				it.SetTitle(lines[i])
				shown[i] = true
			} else if shown[i] {
				it.Hide()
				shown[i] = false
			}
		}
		if w := len(st.Failing) > 0; w != warned {
			systray.SetIcon(trayIcon(w))
			warned = w
		}
		open.SetTitle(tr(lang, "Open settings"))
		printNow.SetTitle(tr(lang, "Print now"))
		quit.SetTitle(tr(lang, "Quit"))
		if st.AutoPrint {
			pause.SetTitle(tr(lang, "Pause automatic printing"))
		} else {
			pause.SetTitle(tr(lang, "Resume automatic printing"))
		}
		if st.Printers == 0 || st.Printing > 0 {
			printNow.Disable()
		} else {
			printNow.Enable()
		}
	}
	refresh()

	go func() {
		clock := time.NewTicker(30 * time.Second) // "오늘·내일" 같은 말이 날이 바뀌면 맞게
		defer clock.Stop()
		for {
			select {
			case <-ctx.Done():
				systray.Quit()
				return
			case <-a.Changed():
			case <-clock.C:
			case <-open.ClickedCh:
				a.OpenSettings(ctx)
			case <-printNow.ClickedCh:
				a.PrintNow(ctx)
			case <-pause.ClickedCh:
				a.SetAutoPrint(!a.Status().AutoPrint)
				a.Check(ctx)
			case <-quit.ClickedCh:
				cancel()
				systray.Quit()
				return
			}
			refresh()
		}
	}()
}

// OSLanguage는 OS 화면 언어다("ko" 또는 "en"). 설치·제거 창이 쓴다(그때는 설정을 읽지 않는다).
func OSLanguage() string { return osLanguage() }

// language는 화면 언어다. 설정이 auto면 OS 언어를 따른다.
func (a *App) language() string {
	a.mu.Lock()
	l := a.cfg.General.Language
	a.mu.Unlock()
	if l == "en" || l == "ko" {
		return string(l)
	}
	return osLanguage()
}

// trayTexts는 트레이 문구의 한국어다. 키는 영어 원문이다(시험이 빠진 번역을 잡는다).
var trayTexts = map[string]string{
	"Open settings":                            "설정 열기",
	"Print now":                                "지금 인쇄",
	"Pause automatic printing":                 "자동 인쇄 멈추기",
	"Resume automatic printing":                "자동 인쇄 다시 켜기",
	"Quit":                                     "끝내기",
	"Next print: %s":                           "다음 인쇄: %s",
	"Last print failed. Next try: %s":          "지난 인쇄 실패. 다시 시도: %s",
	"Automatic printing is off":                "자동 인쇄 꺼짐",
	"Paused until %s":                          "%s까지 일시 중지",
	"Printing…":                                "인쇄 중…",
	"Add a printer in the settings":            "설정에서 프린터를 추가하세요",
	"Add a printer installed on this computer": "이 컴퓨터에 설치된 프린터를 추가하세요",
	"today %s":                                 "오늘 %s",
	"%s: could not print %d times in a row. Check that the printer is on and has paper.": "%s: %d번 연속 인쇄하지 못했습니다. 프린터가 켜져 있고 용지가 있는지 확인하세요.",
	"tomorrow %s":                           "내일 %s",
	"%s: could not print %d times in a row": "%s: %d번 연속 인쇄하지 못함",
	"%s: could not print %d times in a row — open settings": "%s: %d번 연속 인쇄하지 못함 — 설정 열기",
	"%d printers could not print several times in a row":    "프린터 %d대가 연속으로 인쇄하지 못함",
	"%d more printers could not print — open settings":      "그 밖에 %d대도 인쇄하지 못함 — 설정 열기",
}

func tr(lang, en string, args ...any) string {
	s := en
	if lang == "ko" {
		if k, ok := trayTexts[en]; ok {
			s = k
		}
	}
	if len(args) > 0 {
		s = fmt.Sprintf(s, args...)
	}
	return s
}

// alertText는 연속 실패 알림의 제목과 내용이다.
func alertText(lang, printerName string, n int) (string, string) {
	return "PrinterCleaner", tr(lang, "%s: could not print %d times in a row. Check that the printer is on and has paper.", printerName, n)
}

// maxWarnItems는 메뉴에 둘 경고 줄의 최대 수다. 넘치면 마지막 줄을 "그 밖에 N대"로 쓴다.
const maxWarnItems = 5

// warningMenu는 메뉴 맨 위의 경고 줄들이다(누르면 설정 화면).
func warningMenu(lang string, f []Failing) []string {
	var out []string
	for i, p := range f {
		if i == maxWarnItems-1 && len(f) > maxWarnItems {
			return append(out, tr(lang, "%d more printers could not print — open settings", len(f)-i))
		}
		out = append(out, tr(lang, "%s: could not print %d times in a row — open settings", p.Name, p.Streak))
	}
	return out
}

// tooltip은 아이콘에 마우스를 올렸을 때의 글이다. 경고가 있으면 첫 줄에 둔다.
func tooltip(lang string, st Status, now time.Time) string {
	line := statusLine(lang, st, now)
	switch n := len(st.Failing); {
	case n == 1:
		line = tr(lang, "%s: could not print %d times in a row", st.Failing[0].Name, st.Failing[0].Streak) + "\n" + line
	case n > 1:
		line = tr(lang, "%d printers could not print several times in a row", n) + "\n" + line
	}
	return clipUTF16("PrinterCleaner — "+line, tooltipMax)
}

// tooltipMax는 트레이 글의 최대 길이다. Windows는 끝의 0을 포함해 UTF-16 128칸을 받고, 넘치면 라이브러리가 0 없이 잘라 넣는다.
const tooltipMax = 127

// clipUTF16은 s를 UTF-16 n칸 안으로 자른다. 잘리면 끝에 …을 둔다.
func clipUTF16(s string, n int) string {
	if len(utf16.Encode([]rune(s))) <= n {
		return s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		w := utf16.RuneLen(r)
		if used+w > n-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + "…"
}

// statusLine은 트레이에 보일 한 줄이다.
func statusLine(lang string, st Status, now time.Time) string {
	switch {
	case st.Printers == 0:
		return tr(lang, "Add a printer in the settings")
	case st.Printing > 0:
		return tr(lang, "Printing…")
	case !st.AutoPrint || st.Why == schedule.WhyOff:
		return tr(lang, "Automatic printing is off")
	case st.Why == schedule.WhyPaused:
		if d, err := time.ParseInLocation("2006-01-02", st.PausedTo, now.Location()); err == nil {
			return tr(lang, "Paused until %s", formatDate(lang, d))
		}
		return tr(lang, "Automatic printing is off")
	case st.Next.IsZero():
		return tr(lang, "Add a printer installed on this computer")
	case st.Why == schedule.WhyRetry:
		return tr(lang, "Last print failed. Next try: %s", formatWhen(lang, st.Next, now))
	}
	return tr(lang, "Next print: %s", formatWhen(lang, st.Next, now))
}

var koWeekdays = [...]string{"일", "월", "화", "수", "목", "금", "토"}

func formatDate(lang string, t time.Time) string {
	if lang == "ko" {
		return fmt.Sprintf("%d월 %d일 (%s)", int(t.Month()), t.Day(), koWeekdays[t.Weekday()])
	}
	return t.Format("Mon, Jan 2")
}

// formatWhen은 "오늘 10:00", "내일 10:00", "12월 8일 (화) 10:00"처럼 쓴다.
func formatWhen(lang string, t, now time.Time) string {
	t = t.In(now.Location())
	clock := t.Format("15:04")
	ty, tm, td := t.Date()
	ny, nm, nd := now.Date()
	switch {
	case ty == ny && tm == nm && td == nd:
		return tr(lang, "today %s", clock)
	case now.AddDate(0, 0, 1).Day() == td && now.AddDate(0, 0, 1).Month() == tm && now.AddDate(0, 0, 1).Year() == ty:
		return tr(lang, "tomorrow %s", clock)
	}
	return formatDate(lang, t) + " " + clock
}

// trayIcon은 트레이 아이콘 파일이다. warn이면 경고 표시를 더한다. Windows는 ICO를, 그 밖은 PNG를 받는다.
// Windows용은 압축 없는 BMP를 담은 ICO로 쓴다 — PNG로 쓰면 압축기가 한 번에 약 1.1MB를 잡아 대기 메모리가 늘었다.
func trayIcon(warn bool) []byte {
	img := trayImage(warn)
	if runtime.GOOS != "windows" {
		var p bytes.Buffer
		png.Encode(&p, img)
		return p.Bytes()
	}
	const n = trayIconSize
	pixels, mask := n*n*4, n*4 // 32비트 색(BGRA), 1비트 가림막(한 줄 4바이트, 모두 0 — 투명도는 색의 알파로)
	var ico bytes.Buffer
	ico.Grow(6 + 16 + 40 + pixels + mask)
	binary.Write(&ico, binary.LittleEndian, []uint16{0, 1, 1}) // ICONDIR: 예약, 아이콘, 1장
	ico.Write([]byte{n, n, 0, 0})                              // 폭, 높이, 색 수, 예약
	binary.Write(&ico, binary.LittleEndian, []uint16{1, 32})   // 면, 비트
	binary.Write(&ico, binary.LittleEndian, []uint32{uint32(40 + pixels + mask), 6 + 16})
	// BITMAPINFOHEADER: 높이는 색과 가림막을 합친 두 배다.
	binary.Write(&ico, binary.LittleEndian, []uint32{40, n, 2 * n})
	binary.Write(&ico, binary.LittleEndian, []uint16{1, 32})
	binary.Write(&ico, binary.LittleEndian, []uint32{0, uint32(pixels + mask), 0, 0, 0, 0})
	for y := n - 1; y >= 0; y-- { // 아래 줄부터
		for x := 0; x < n; x++ {
			c := img.NRGBAAt(x, y)
			ico.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	ico.Write(make([]byte, mask))
	return ico.Bytes()
}

const trayIconSize = 32

// trayImage는 아이콘 그림이다. 그림 파일을 따로 두지 않고 C·M·Y·K 네 줄을 그린다.
func trayImage(warn bool) *image.NRGBA {
	const n = trayIconSize
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	inks := []color.NRGBA{{0, 174, 239, 255}, {236, 0, 140, 255}, {255, 221, 0, 255}, {35, 31, 32, 255}}
	for y := 3; y < n-3; y++ {
		for x := 3; x < n-3; x++ {
			img.SetNRGBA(x, y, inks[(x-3)*len(inks)/(n-6)])
		}
	}
	if warn {
		drawBadge(img)
	}
	return img
}

// drawBadge는 32×32 아이콘 오른쪽 아래에 흰 테두리를 두른 빨간 원과 흰 느낌표를 그린다(작업 표시줄이 밝든 어둡든 보이게).
func drawBadge(img *image.NRGBA) {
	const cx, cy = 24.0, 24.0
	red, white := color.NRGBA{220, 38, 38, 255}, color.NRGBA{255, 255, 255, 255}
	for y := 15; y < 32; y++ {
		for x := 15; x < 32; x++ {
			switch d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy); {
			case d <= 6.5:
				img.SetNRGBA(x, y, red)
			case d <= 8:
				img.SetNRGBA(x, y, white)
			}
		}
	}
	for y := 19; y <= 28; y++ {
		if y == 26 { // 느낌표의 막대와 점 사이
			continue
		}
		img.SetNRGBA(23, y, white)
		img.SetNRGBA(24, y, white)
	}
}
