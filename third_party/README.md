# third_party

## fyne-systray

A copy of [fyne.io/systray](https://github.com/fyne-io/systray) v1.12.2 (Apache-2.0, see its `LICENSE`), used through a `replace` directive in `go.mod`.

Changed file: `systray_windows.go` — `notifyIconData` now has one `TimeoutOrVersion` field instead of separate `Timeout` and `Version` fields. In the Windows `NOTIFYICONDATAW` structure these two share one place (a union). With two fields the structure was 984 bytes instead of 976, and Windows ignored balloon notifications for the icon. The `example` folder and the library's own tests were left out. Nothing else was changed.
