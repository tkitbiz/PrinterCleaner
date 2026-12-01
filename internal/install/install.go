// Package install은 실행 파일이 스스로 설치하고 제거하는 일을 한다(Windows).
// 사용자 폴더와 HKCU에만 쓰므로 관리자 권한이 필요 없다. 설정과 인쇄 기록(설정 폴더)은 건드리지 않는다.
package install

import (
	"cmp"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tkitbiz/PrinterCleaner/internal/app"
)

// ExeName은 설치 폴더의 실행 파일 이름이다.
const ExeName = "printercleaner.exe"

// Publisher는 앱 목록에 보이는 게시자다(LICENSE의 저작권자).
const Publisher = "tkitbiz"

// Layout은 설치가 쓰는 자리다. 시험은 시험용 폴더·레지스트리 자리로 바꿔 실제 설치를 건드리지 않는다.
type Layout struct {
	Dir       string     // 설치 폴더
	Shortcut  string     // 시작 메뉴 바로 가기(.lnk)
	Uninstall string     // 앱 목록 항목(HKCU 아래 경로)
	Run       app.RunKey // 로그인 때 시작(Exe는 쓰지 않는다 — 설치된 실행 파일을 넣어 지운다)
}

// Exe는 설치된 실행 파일이다.
func (l Layout) Exe() string { return filepath.Join(l.Dir, ExeName) }

// UI는 사용자에게 묻고 알리는 창이다. 시험은 가짜를 넣어 진짜 창을 띄우지 않는다.
type UI interface {
	Ask(text string) bool // 예/아니요
	Tell(text string)     // 알림
	Fail(text string)     // 오류
}

// Options는 설치·제거에 필요한 것이다.
type Options struct {
	Layout    Layout
	Self      string // 지금 실행 파일
	Version   string
	Lang      string // "ko" 또는 "en"
	ConfigDir string // 설정과 인쇄 기록 폴더(제거해도 남긴다 — 끝 창에 알린다)
	Legal     fs.FS  // 설치 폴더에 쓸 라이선스 문서(LICENSE, THIRD_PARTY_NOTICES.md)
	UI        UI
	// QuitRunning은 떠 있는 프로그램을 끝내고 끝날 때까지 기다린다. 떠 있지 않으면 nil이다.
	QuitRunning func() error
	// Launch는 프로그램을 띄우고 기다리지 않는다.
	Launch func(exe string, args ...string) error
	// RemoveLater는 이 프로세스가 끝난 뒤 실행 파일을 지우고 폴더가 비면 폴더도 지운다(실행 중인 파일은 바로 못 지운다).
	RemoveLater func(dir, exe string) error
}

// legalFiles는 실행 파일 안의 문서와 설치 폴더에 쓸 이름이다.
var legalFiles = [][2]string{{"LICENSE", "LICENSE.txt"}, {"THIRD_PARTY_NOTICES.md", "THIRD_PARTY_NOTICES.md"}}

// offers는 이번 실행에서 설치를 다룰지다. 인자 없이(더블클릭) 실행했고, 설치된 실행 파일 자신이 아니고,
// `go run`의 임시 실행 파일이 아닐 때만이다. 옵션을 붙인 실행(자동 시작, 시험, settings)은 지금처럼 돈다.
func offers(args []string, self, installed string) bool {
	if len(args) > 0 {
		return false
	}
	s := strings.ToLower(filepath.Clean(self))
	return s != strings.ToLower(filepath.Clean(installed)) && !strings.Contains(s, `\go-build`)
}

// 설치·제거 창의 문구(영어 원문)다.
const (
	msgAskInstall    = "Install PrinterCleaner on this PC?\n\nFolder: %s\nNo administrator rights are needed."
	msgInstallFailed = "Could not install PrinterCleaner.\n\n%v"
	msgStartFailed   = "Could not start PrinterCleaner.\n\n%v"
	msgAskRemove     = "Remove PrinterCleaner from this PC?"
	msgNotClosed     = "PrinterCleaner did not close. Quit it from the notification area, then try again."
	msgRemoved       = "PrinterCleaner was removed.\n\nYour settings and print history are kept in %s. If you install it again, it will use them."
	msgRemovePartly  = "Some parts of PrinterCleaner could not be removed.\n\n%v"

	msgAskUpdate      = "Replace the installed PrinterCleaner (version %s) with this one (version %s)?\n\nYour settings and print history are kept."
	msgNewerInstalled = "A newer PrinterCleaner (version %s) is already installed. Opening it instead."
)

// texts는 설치·제거 창의 한국어다. 키는 영어 원문이다(시험이 빠진 번역을 잡는다).
var texts = map[string]string{
	msgAskInstall:    "PrinterCleaner를 이 PC에 설치할까요?\n\n설치 폴더: %s\n관리자 권한은 필요 없습니다.",
	msgInstallFailed: "PrinterCleaner를 설치하지 못했습니다.\n\n%v",
	msgStartFailed:   "PrinterCleaner를 시작하지 못했습니다.\n\n%v",
	msgAskRemove:     "PrinterCleaner를 이 PC에서 제거할까요?",
	msgNotClosed:     "PrinterCleaner가 끝나지 않았습니다. 알림 영역에서 PrinterCleaner를 끝낸 뒤 다시 해 보세요.",
	msgRemoved:       "PrinterCleaner를 제거했습니다.\n\n설정과 인쇄 기록은 %s에 남겨 두었습니다. 다시 설치하면 이어서 씁니다.",
	msgRemovePartly:  "PrinterCleaner의 일부를 지우지 못했습니다.\n\n%v",

	msgAskUpdate:      "설치된 PrinterCleaner(버전 %s)를 이 파일(버전 %s)로 바꿀까요?\n\n설정과 인쇄 기록은 그대로 남습니다.",
	msgNewerInstalled: "더 새 PrinterCleaner(버전 %s)가 이미 설치되어 있습니다. 설치된 쪽을 엽니다.",
}

// compareVersions는 "주.부.수[-preview.N]" 두 버전을 견준다(a가 앞이면 음수, 같으면 0).
// 시험판은 같은 주.부.수의 정식판보다 앞이다. 읽을 수 없는 자리는 0으로 본다.
func compareVersions(a, b string) int {
	na, pa := parseVersion(a)
	nb, pb := parseVersion(b)
	if c := slices.Compare(na[:], nb[:]); c != 0 {
		return c
	}
	switch {
	case pa == pb:
		return 0
	case pa == "":
		return 1
	case pb == "":
		return -1
	}
	xa, xb := strings.Split(pa, "."), strings.Split(pb, ".")
	for i := 0; i < len(xa) && i < len(xb); i++ {
		ia, ea := strconv.Atoi(xa[i])
		ib, eb := strconv.Atoi(xb[i])
		var c int
		if ea == nil && eb == nil {
			c = cmp.Compare(ia, ib)
		} else {
			c = strings.Compare(xa[i], xb[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(xa), len(xb))
}

func parseVersion(s string) ([3]int, string) {
	s, pre, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(s), "v"), "-")
	var n [3]int
	for i, part := range strings.SplitN(s, ".", 3) {
		n[i], _ = strconv.Atoi(part)
	}
	return n, pre
}

func (o Options) text(en string, args ...any) string {
	s := en
	if o.Lang == "ko" {
		if ko, ok := texts[en]; ok {
			s = ko
		}
	}
	if len(args) == 0 {
		return s
	}
	return fmt.Sprintf(s, args...)
}
