// printercleaner는 잉크젯 노즐이 마르지 않게 색상표를 정기적으로 인쇄하는 상주 프로그램이다.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	printercleaner "github.com/tkitbiz/PrinterCleaner"
	"github.com/tkitbiz/PrinterCleaner/internal/app"
	"github.com/tkitbiz/PrinterCleaner/internal/config"
	"github.com/tkitbiz/PrinterCleaner/internal/install"
	"github.com/tkitbiz/PrinterCleaner/internal/version"
)

const usage = `Usage:
  printercleaner [-config-dir DIR]
      Run in the background with an icon in the notification area and print on schedule.
  printercleaner settings [-no-browser] [-config-dir DIR]
      Open the settings page (starts PrinterCleaner if it is not running).
  printercleaner uninstall
      Remove PrinterCleaner from this PC (Windows). Settings and print history are kept.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "uninstall" {
		o, err := installOptions()
		if err != nil {
			fmt.Fprintln(stderr, "cannot uninstall:", err)
			return 1
		}
		return install.Uninstall(o)
	}
	// 그냥 실행(더블클릭)하면 설치를 다룬다. 설치된 실행 파일이나 옵션을 붙인 실행은 아래로 간다.
	if len(args) == 0 {
		if o, err := installOptions(); err == nil {
			if handled, code := install.Startup(o, args); handled {
				return code
			}
		}
	}
	settings := len(args) > 0 && args[0] == "settings"
	if settings {
		args = args[1:]
	}
	fs := flag.NewFlagSet("printercleaner", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	noBrowser := fs.Bool("no-browser", false, "print the settings address instead of opening the browser")
	dir := fs.String("config-dir", "", "folder of the settings file (default: the user's settings folder)")
	autostart := fs.Bool("autostart", false, "started at sign-in (do not open any window)")
	showVersion := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, "PrinterCleaner", version.Version)
		return 0
	}
	if fs.NArg() > 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	if *dir == "" {
		d, err := config.DefaultDir()
		if err != nil {
			fmt.Fprintln(stderr, "cannot find the settings folder:", err)
			return 1
		}
		*dir = d
	}

	release, already, err := app.Lock(*dir)
	if err != nil {
		fmt.Fprintln(stderr, "cannot start:", err)
		return 1
	}
	if already {
		if *autostart {
			return 0 // 로그인 때 또 시작됐다 — 이미 떠 있으니 할 일이 없다
		}
		// 다시 실행하면 떠 있는 프로그램이 설정 화면을 연다. 막 뜨는 중이면 통로가 생길 때까지 잠깐 기다린다.
		for i := 0; i < 10; i++ {
			var url string
			if url, err = app.AskRunning(*dir, *noBrowser); err == nil {
				if url != "" {
					fmt.Fprintln(stdout, url)
				}
				return 0
			}
			time.Sleep(300 * time.Millisecond)
		}
		fmt.Fprintln(stderr, "PrinterCleaner is already running but did not answer:", err)
		return 1
	}
	defer release()

	opt := app.Options{ConfigDir: *dir, Autostart: app.DefaultRunKey()}
	if !*noBrowser {
		opt.OpenBrowser = openBrowser
	}
	a, err := app.New(opt)
	if err != nil {
		fmt.Fprintln(stderr, "cannot read the settings:", err)
		return 1
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	openSettings := func() {
		url, err := a.OpenSettings(ctx)
		if *noBrowser || err != nil {
			fmt.Fprintln(stdout, url)
		}
		if err != nil {
			fmt.Fprintln(stderr, "cannot open the browser; open the address above yourself:", err)
		}
	}
	stopIPC, err := app.ServeIPC(*dir, openSettings, func() (string, error) { return a.SettingsURL(ctx) }, cancel)
	if err != nil {
		fmt.Fprintln(stderr, "cannot start:", err)
		return 1
	}
	defer stopIPC()

	done := make(chan struct{})
	go func() {
		a.Run(ctx)
		close(done)
	}()
	// 직접 실행했는데 아직 프린터가 없으면 설정 화면부터 연다(로그인 때 자동 시작이면 열지 않는다).
	if settings || (!*autostart && !a.HasPrinters()) {
		openSettings()
	}
	app.RunTray(ctx, cancel, a, done)
	cancel()
	<-done
	return 0
}

// installOptions는 실제 설치 자리와 창으로 설치·제거를 준비한다.
func installOptions() (install.Options, error) {
	layout, err := install.DefaultLayout()
	if err != nil {
		return install.Options{}, err
	}
	self, err := os.Executable()
	if err != nil {
		return install.Options{}, err
	}
	dir, err := config.DefaultDir()
	if err != nil {
		return install.Options{}, err
	}
	return install.Options{
		Layout:      layout,
		Self:        self,
		Version:     version.Version,
		Lang:        app.OSLanguage(),
		ConfigDir:   dir,
		Legal:       printercleaner.Legal,
		UI:          install.MessageBox{},
		QuitRunning: func() error { return app.QuitRunning(dir, 10*time.Second) },
		Launch:      install.Launch,
		RemoveLater: install.RemoveLater,
	}, nil
}
