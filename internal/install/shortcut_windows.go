package install

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 시작 메뉴 바로 가기는 Windows의 셸 바로 가기 객체(COM IShellLinkW·IPersistFile)로 만든다. 추가 설치가 필요 없다.

var procCoCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

var (
	clsidShellLink = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW  = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// 가상 함수 표의 차례(shobjidl.h, objidl.h).
const (
	vtQueryInterface      = 0
	vtRelease             = 2
	slGetPath             = 3
	slSetDescription      = 7
	slSetWorkingDirectory = 9
	slSetPath             = 20
	pfLoad                = 5
	pfSave                = 6
)

// comObject는 COM 객체다. 첫 칸이 가상 함수 표를 가리킨다.
type comObject struct{ vtbl *[32]uintptr }

func (o *comObject) call(i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func hresult(what string, r uintptr) error {
	if int32(r) < 0 {
		return fmt.Errorf("%s: 0x%08x", what, uint32(r))
	}
	return nil
}

// withShellLink는 바로 가기 객체를 만들어 f에 넘기고 다 쓰면 놓는다.
func withShellLink(f func(link, file *comObject) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	switch err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err {
	case nil, syscall.Errno(1): // S_OK, S_FALSE(이미 초기화됨) — 둘 다 짝을 맞춰 푼다
		defer windows.CoUninitialize()
	}
	var link *comObject
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&link)))
	if err := hresult("CoCreateInstance", r); err != nil {
		return err
	}
	defer link.call(vtRelease)
	var file *comObject
	if err := hresult("QueryInterface", link.call(vtQueryInterface, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&file)))); err != nil {
		return err
	}
	defer file.call(vtRelease)
	return f(link, file)
}

// createShortcut은 target을 여는 바로 가기를 path에 만든다(시작 폴더는 target의 폴더).
func createShortcut(path, target, description string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	w, _ := windows.UTF16PtrFromString(filepath.Dir(target))
	d, _ := windows.UTF16PtrFromString(description)
	return withShellLink(func(link, file *comObject) error {
		if err := hresult("SetPath", link.call(slSetPath, uintptr(unsafe.Pointer(t)))); err != nil {
			return err
		}
		if err := hresult("SetWorkingDirectory", link.call(slSetWorkingDirectory, uintptr(unsafe.Pointer(w)))); err != nil {
			return err
		}
		if err := hresult("SetDescription", link.call(slSetDescription, uintptr(unsafe.Pointer(d)))); err != nil {
			return err
		}
		return hresult("Save", file.call(pfSave, uintptr(unsafe.Pointer(p)), 1))
	})
}
