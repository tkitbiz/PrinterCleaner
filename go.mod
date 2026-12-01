module github.com/tkitbiz/PrinterCleaner

go 1.27.4

require (
	fyne.io/systray v1.12.2
	github.com/chromedp/cdproto v0.160.12
	github.com/chromedp/chromedp v0.24.1
	golang.org/x/image v0.48.0
	golang.org/x/sys v0.50.0
)

require (
	github.com/go-json-experiment/json v0.0.0-20260213210345-44df1a37e875 // indirect
	github.com/godbus/dbus/v5 v5.1.0 // indirect
)

replace fyne.io/systray => ./third_party/fyne-systray
