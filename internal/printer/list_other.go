//go:build !windows

package printer

import "github.com/tkitbiz/PrinterCleaner/internal/config"

// List는 설치된 프린터다. Windows 밖에서는 아직 목록을 읽지 않는다(CUPS 목록은 리눅스 단계에서).
func List() ([]Installed, error) { return nil, nil }

// DefaultPaper는 지역 설정에 맞는 용지다.
func DefaultPaper() config.PaperSize { return paperForLocale(localeFromEnv()) }
