package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"time"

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
	systray.SetIcon(trayIcon())
	systray.SetTitle("PrinterCleaner")
	lang := a.language()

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
		line := statusLine(lang, st, time.Now())
		next.SetTitle(line)
		systray.SetTooltip("PrinterCleaner — " + line)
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
	"tomorrow %s": "내일 %s",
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

// trayIcon은 트레이 아이콘이다. 그림 파일을 따로 두지 않고 C·M·Y·K 네 줄을 그린다.
// Windows는 ICO(안에 PNG를 담은)를, 그 밖은 PNG를 받는다.
func trayIcon() []byte {
	const n = 32
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	inks := []color.NRGBA{{0, 174, 239, 255}, {236, 0, 140, 255}, {255, 221, 0, 255}, {35, 31, 32, 255}}
	for y := 3; y < n-3; y++ {
		for x := 3; x < n-3; x++ {
			img.SetNRGBA(x, y, inks[(x-3)*len(inks)/(n-6)])
		}
	}
	var p bytes.Buffer
	png.Encode(&p, img)
	if runtime.GOOS != "windows" {
		return p.Bytes()
	}
	var ico bytes.Buffer
	binary.Write(&ico, binary.LittleEndian, []uint16{0, 1, 1})                 // ICONDIR: 예약, 아이콘, 1장
	ico.Write([]byte{n, n, 0, 0})                                              // 폭, 높이, 색 수, 예약
	binary.Write(&ico, binary.LittleEndian, []uint16{1, 32})                   // 면, 비트
	binary.Write(&ico, binary.LittleEndian, []uint32{uint32(p.Len()), 6 + 16}) // 크기, 위치
	ico.Write(p.Bytes())
	return ico.Bytes()
}
