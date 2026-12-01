# PrinterCleaner

[한국어](README.ko.md)

PrinterCleaner keeps a rarely used inkjet printer healthy. It prints a small color chart on a schedule so the nozzles don't dry out and clog.

> **Status:** 0.1 preview for Windows 10 and 11. Linux and Synology NAS come later.

## Why

Home inkjet printers often sit unused for weeks. Ink dries in the nozzles, and when you finally need to print, you get streaks or missing colors. The printer's built-in cleaning helps, but it uses a lot of ink and isn't enough on its own. Printing a little on a regular schedule is the simplest way to keep the nozzles working.

## How it works

- **A color chart, not a cartridge list.** Your printer driver turns colors into whatever inks your printer has, so the chart works with any brand or model. It covers:
  - cyan, magenta, yellow, black, red, green and blue at full strength and as light tints
  - a gray scale
  - the same black drawn as text, as a shape and as a photo-like image
  - a color photo-like image
- **Every nozzle fires.** The color stripes run in the paper-feed direction, so every nozzle fires on each pass while the chart uses little ink (about 5%, 10% or 20% of the page — you choose).
- **Easy to check.** Fine line patterns let you spot a clogged nozzle at a glance.
- **Stays out of your way.**
  - It runs quietly in the background with an icon in the notification area.
  - It prints only on the days and hours you allow.
  - If a job waits too long in the print queue (for example because the printer is off), it cancels the job, so your printer doesn't start printing unexpectedly later.
- **Stays local.** It sends nothing anywhere except to your printer: no usage statistics, no crash reports, no update checks.

## Install (Windows)

1. Download `PrinterCleaner-<version>-windows-amd64.exe` from [Releases](https://github.com/tkitbiz/PrinterCleaner/releases). Use `arm64` on ARM PCs.
2. Run the downloaded file. Windows may show "Windows protected your PC" because the program isn't code-signed yet: choose **More info**, then **Run anyway**.
3. When asked "Install PrinterCleaner on this PC?", choose **Yes**. No administrator rights are needed. PrinterCleaner is installed in `%LOCALAPPDATA%\Programs\PrinterCleaner` and added to the Start menu. You can delete the downloaded file afterwards.
4. The settings page opens in your browser. Click **Add printer**, pick your printer and close the page. That's it.

Nothing else needs to be installed. PrinterCleaner starts again when you sign in (you can turn this off in the settings).

**To update:** download the new version and run it, then choose **Yes** to replace the installed one. Your settings and history are kept. PrinterCleaner doesn't check for updates by itself.

## Using it

- **Notification area icon.** Hover over it to see when the next print is. Right-click for:
  - **Open settings**
  - **Print now** — one chart on every printer, right away
  - **Pause automatic printing** / **Resume automatic printing**
  - **Quit**
- **Settings page.** Click the icon or run `printercleaner settings`. Changes are saved as you make them.
  - Schedule: how often (default every 7 days), at what time (10:00), allowed hours (09:00–21:00) and days.
  - Printers: paper size and type, quality, and how long a job may wait in the queue (default 30 minutes).
  - Color chart: color or black only, ink use, extra colors for printers with special inks, and a preview you can save as PDF.
  - History: recent prints and their results.
- **If a print keeps failing** (two times in a row by default), you get a Windows notification. Until that printer prints again, the icon shows a red mark, and the tooltip, the top of the menu and the printer's card in the settings say how many times it failed.
- **Reading the chart.** Solid stripes in the right colors mean the nozzles are fine. Thin white lines across a stripe, or a missing or wrong color, mean clogged nozzles: run your printer's head cleaning (**Open printer tools** on the printer card opens the driver's settings, where many printers have a maintenance tab; for a network printer, **Open printer web page** opens the printer's own page, which may also offer cleaning), then print the chart again to compare. The settings page explains this in more detail.

Your settings and history are in `%APPDATA%\PrinterCleaner`.

**To uninstall:** in Windows Settings > Apps > Installed apps, choose **Uninstall** for PrinterCleaner. Your settings and history stay in `%APPDATA%\PrinterCleaner` so a reinstall can use them; delete that folder if you don't need them.

## Limitations

- **Windows printers only for now.** This version prints to printers installed on the PC. Printing to a network printer address (IPP) and Linux come later.
- **The driver picks the inks.** PrinterCleaner can't force a specific ink, such as photo black instead of text black. It draws the chart in several ways so that all inks are likely to be used.
- **"Sent" is not "printed".** Windows tells PrinterCleaner when the printer has taken the job, not whether the page came out well. Look at the chart now and then.
- **No automatic head cleaning.** Cleaning uses a lot of ink and the commands differ by manufacturer, so PrinterCleaner doesn't clean on its own.
- **No NAS USB printers** (when NAS support arrives). Printers connected to a NAS by USB won't be supported.

## Planned platforms

| Platform | Prints through | Status |
| --- | --- | --- |
| Windows 10 / 11 | Installed printer drivers | 0.1 preview |
| Linux | CUPS, or IPP directly to the printer | planned |
| Synology NAS (DSM 7) | IPP directly to a network printer (AirPrint, Mopria or IPP Everywhere) | planned |

## Building from source

You need [Go](https://go.dev/dl/) 1.27 or later. No C compiler is needed.

```
go build -trimpath -ldflags "-H=windowsgui" -o printercleaner.exe ./cmd/printercleaner
```

`packaging/build-windows.sh` (run it in Git Bash) builds the release files (one `.exe` per architecture) into `dist/`.

## Development

```
git config core.hooksPath .githooks    # turn on the commit and push checks
go test ./...                          # unit tests, a few seconds
go test -short ./...                   # without the slower tests
go test -tags browser ./internal/web   # settings page tests in a headless Chrome or Edge
```

- The tests never print on a real printer. Printing tests use the "Microsoft Print to PDF" printer and always print to a file.
- The commit hook checks formatting (`gofmt`), runs `go vet` and the tests. The push hook runs the browser tests when the settings page or its parts change.
- To look at the color chart: `PRINTERCLEANER_CHART_SAMPLES=<folder> go test ./internal/chart -run TestWriteSamples` writes PNG, JPEG and PDF samples.
- To look at the settings page: `PRINTERCLEANER_UI_SHOTS=<folder> go test -tags browser ./internal/web` saves screenshots.

## License

[MIT](LICENSE). Third-party components are listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
