package main

import "golang.org/x/sys/windows"

// openBrowser는 기본 브라우저로 주소를 연다.
func openBrowser(url string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
