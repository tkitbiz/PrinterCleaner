//go:build !windows

package app

import "errors"

// RunKey는 리눅스에서는 아직 쓰지 않는다(XDG 자동 시작은 리눅스 단계에서).
type RunKey struct{ Path, Name, Exe string }

func DefaultRunKey() RunKey { return RunKey{} }

func (k RunKey) Sync(enable bool) error {
	return errors.New("start at login is not supported on this system yet")
}
