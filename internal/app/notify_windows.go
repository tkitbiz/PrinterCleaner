package app

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 알림은 트레이 아이콘의 풍선으로 띄운다(Windows 10·11에서는 알림 센터에도 남는다).
// 트레이 라이브러리가 아이콘을 창 클래스 "SystrayClass", 번호 100으로 등록하므로, 이 프로세스의 그 창을 찾아
// 같은 아이콘에 알림만 덧붙인다(NIM_MODIFY + NIF_INFO). 다른 프로그램도 같은 라이브러리를 쓰면 클래스 이름이 같아
// 반드시 이 프로세스의 창만 고른다.

var (
	shell32              = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
)

const (
	trayClass   = "SystrayClass"
	trayIconID  = 100
	nimModify   = 0x1
	nifInfo     = 0x10
	niifWarning = 0x2
)

// notifyIconData는 NOTIFYICONDATAW다. uTimeout과 uVersion은 C에서 한 자리를 나눠 쓰는 union이라 한 칸이다.
// 트레이 라이브러리처럼 두 칸으로 두면 크기가 984바이트(정상 976)가 되고, Windows는 모르는 크기를 옛 형식으로 보아
// 알림 칸(NIF_INFO)을 조용히 무시한다 — 호출은 성공을 돌려주는데 알림이 뜨지 않았다.
// 아이콘을 처음 등록할 때의 크기가 중요해서 라이브러리 쪽도 고친 복사본을 쓴다(third_party/fyne-systray).
type notifyIconData struct {
	Size                       uint32
	Wnd                        windows.Handle
	ID, Flags, CallbackMessage uint32
	Icon                       windows.Handle
	Tip                        [128]uint16
	State, StateMask           uint32
	Info                       [256]uint16
	TimeoutOrVersion           uint32
	InfoTitle                  [64]uint16
	InfoFlags                  uint32
	GuidItem                   windows.GUID
	BalloonIcon                windows.Handle
}

// ShowNotice는 트레이 아이콘에 알림 풍선을 띄운다. 트레이가 없으면(시험 등) 오류다.
func ShowNotice(title, message string) error {
	w := trayWindow()
	if w == 0 {
		return errors.New("the notification area icon was not found")
	}
	nid := notifyIconData{Wnd: w, ID: trayIconID, Flags: nifInfo, InfoFlags: niifWarning}
	nid.Size = uint32(unsafe.Sizeof(nid))
	copyUTF16(nid.InfoTitle[:], title)
	copyUTF16(nid.Info[:], message)
	if r, _, err := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid))); r == 0 {
		return err
	}
	return nil
}

// copyUTF16은 s를 dst에 넣는다. 넘치면 자르고 끝에 0을 둔다.
func copyUTF16(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

// trayWindow는 이 프로세스의 트레이 창이다.
func trayWindow() windows.Handle {
	pid := uint32(os.Getpid())
	var found windows.HWND
	cb := windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		var wpid uint32
		windows.GetWindowThreadProcessId(h, &wpid)
		if wpid != pid {
			return 1
		}
		var name [64]uint16
		if n, _ := windows.GetClassName(h, &name[0], int32(len(name))); n > 0 && windows.UTF16ToString(name[:n]) == trayClass {
			found = h
			return 0
		}
		return 1
	})
	windows.EnumWindows(cb, nil)
	return windows.Handle(found)
}
