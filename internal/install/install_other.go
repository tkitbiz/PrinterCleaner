//go:build !windows

package install

import "errors"

var errUnsupported = errors.New("installing is only for Windows")

// DefaultLayout은 Windows에만 있다.
func DefaultLayout() (Layout, error) { return Layout{}, errUnsupported }

// Startup은 Windows가 아니면 아무것도 하지 않는다.
func Startup(Options, []string) (bool, int) { return false, 0 }

// Uninstall은 Windows에만 있다.
func Uninstall(Options) int { return 1 }

// RemoveLater는 Windows에만 있다.
func RemoveLater(string, string) error { return errUnsupported }

// Launch는 Windows에만 있다.
func Launch(string, ...string) error { return errUnsupported }

// MessageBox는 Windows에만 있다.
type MessageBox struct{}

func (MessageBox) Ask(string) bool { return false }
func (MessageBox) Tell(string)     {}
func (MessageBox) Fail(string)     {}
