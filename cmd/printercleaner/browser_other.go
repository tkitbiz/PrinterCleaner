//go:build !windows

package main

import (
	"os/exec"
	"runtime"
)

// openBrowser는 기본 브라우저로 주소를 연다.
func openBrowser(url string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, url)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
