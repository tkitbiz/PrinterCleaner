# PrinterCleaner

[한국어](README.ko.md)

PrinterCleaner keeps a rarely used inkjet printer healthy. It prints a small color chart on a schedule so the nozzles don't dry out and clog.

> **Status:** early development. There is nothing to download yet.

## Why

Home inkjet printers often sit unused for weeks. Ink dries in the nozzles, and when you finally need to print, you get streaks or missing colors. The printer's built-in cleaning helps, but it uses a lot of ink and isn't enough on its own. Printing a little on a regular schedule is the simplest way to keep the nozzles working.

## How it works

- **A color chart, not a cartridge list.** Your printer driver turns colors into whatever inks your printer has, so the chart works with any brand or model. It covers:
  - primaries and secondaries
  - light tints and grays
  - black drawn as text, as shapes and as a photo-like image
- **Every nozzle fires.** The color stripes run in the paper-feed direction, so every nozzle fires on each pass while the chart uses little ink.
- **Easy to check.** Thin line patterns let you spot a clogged nozzle at a glance.
- **Stays out of your way.**
  - It runs quietly in the background, with a tray icon on desktops.
  - It prints only during the hours you allow.
  - If a job waits too long, it cancels the job so your printer doesn't start printing unexpectedly later.
- **Stays local.** It sends nothing anywhere except to your printer: no usage statistics, no crash reports, no update checks.

## Planned platforms

| Platform | Prints through |
| --- | --- |
| Windows 10 / 11 | Installed printer drivers |
| Linux | CUPS, or IPP directly to the printer |
| Synology NAS (DSM 7) | IPP directly to a network printer (AirPrint, Mopria or IPP Everywhere) |

## Limitations

- **The driver picks the inks.** PrinterCleaner can't force a specific ink, such as photo black instead of text black. It draws the chart in several ways so that all inks are likely to be used.
- **No built-in maintenance commands.** It doesn't run the printer's own nozzle check or head cleaning, because those commands differ by manufacturer.
- **No NAS USB printers.** Printers connected to a NAS by USB aren't supported.

## License

[MIT](LICENSE)
