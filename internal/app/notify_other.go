//go:build !windows

package app

import "errors"

// ShowNotice는 리눅스에서는 아직 띄우지 않는다(데스크톱 알림은 리눅스 단계에서).
func ShowNotice(title, message string) error {
	return errors.New("notifications are not supported on this system yet")
}
