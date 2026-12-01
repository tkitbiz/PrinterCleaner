// printercleaner는 잉크젯 노즐이 마르지 않게 색상표를 정기적으로 인쇄하는 프로그램이다.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/tkitbiz/PrinterCleaner/internal/config"
	"github.com/tkitbiz/PrinterCleaner/internal/web"
)

const usage = `Usage:
  printercleaner settings [-no-browser] [-config-dir DIR]
      Open the settings page in your web browser.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "settings" {
		fmt.Fprint(stderr, usage)
		return 2
	}
	fs := flag.NewFlagSet("settings", flag.ContinueOnError)
	fs.SetOutput(stderr)
	noBrowser := fs.Bool("no-browser", false, "print the address instead of opening the browser")
	dir := fs.String("config-dir", "", "folder of the settings file (default: the user's settings folder)")
	if err := fs.Parse(args[1:]); err != nil {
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

	srv, err := web.New(config.NewStore(*dir), web.Options{})
	if err != nil {
		fmt.Fprintln(stderr, "cannot open the settings:", err)
		return 1
	}
	fmt.Fprintln(stdout, srv.URL())
	if !*noBrowser {
		if err := openBrowser(srv.URL()); err != nil {
			fmt.Fprintln(stderr, "cannot open the browser; open the address above yourself:", err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := srv.Run(ctx); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
