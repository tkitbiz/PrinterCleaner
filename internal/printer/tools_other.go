//go:build !windows

package printer

// OpenPreferences는 Windows 밖에서는 아직 지원하지 않는다(CUPS 관리 화면은 리눅스 단계에서).
func OpenPreferences(name string) error { return ErrUnsupported }
