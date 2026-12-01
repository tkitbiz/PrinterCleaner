package install

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/tkitbiz/PrinterCleaner/internal/app"
)

// DefaultLayout은 실제 설치 자리다: %LOCALAPPDATA%\Programs\PrinterCleaner, 시작 메뉴, 앱 목록, 로그인 때 시작.
func DefaultLayout() (Layout, error) {
	progs, err := windows.KnownFolderPath(windows.FOLDERID_UserProgramFiles, windows.KF_FLAG_CREATE)
	if err != nil {
		return Layout{}, err
	}
	menu, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	if err != nil {
		return Layout{}, err
	}
	run := app.DefaultRunKey()
	run.Exe = ""
	return Layout{
		Dir:       filepath.Join(progs, "PrinterCleaner"),
		Shortcut:  filepath.Join(menu, "PrinterCleaner.lnk"),
		Uninstall: `Software\Microsoft\Windows\CurrentVersion\Uninstall\PrinterCleaner`,
		Run:       run,
	}, nil
}

// Startup은 그냥 실행(더블클릭)했을 때 설치를 다룬다. handled면 main은 code로 바로 끝낸다.
// 설치되어 있지 않으면 설치할지, 설치된 것이 옛 버전이면 바꿀지 묻는다. 같은 버전이면 묻지 않고, 더 새 버전이
// 설치되어 있으면 그렇다고 알린 뒤 설치된 쪽의 설정 화면을 연다.
func Startup(o Options, args []string) (handled bool, code int) {
	if !offers(args, o.Self, o.Layout.Exe()) {
		return false, 0
	}
	if v, ok := installedVersion(o.Layout); ok {
		switch c := compareVersions(o.Version, v); {
		case c == 0:
			return true, o.launchSettings()
		case c < 0:
			o.UI.Tell(o.text(msgNewerInstalled, v))
			return true, o.launchSettings()
		}
		if !o.UI.Ask(o.text(msgAskUpdate, v, o.Version)) {
			return true, 0
		}
	} else if !o.UI.Ask(o.text(msgAskInstall, o.Layout.Dir)) {
		return true, 0
	}
	if err := o.install(); err != nil {
		if errors.Is(err, app.ErrStillRunning) {
			o.UI.Fail(o.text(msgNotClosed))
		} else {
			o.UI.Fail(o.text(msgInstallFailed, err))
		}
		return true, 1
	}
	return true, o.launchSettings()
}

// installedVersion은 앱 목록에 적힌 설치된 버전이다. 항목이 없거나 실행 파일이 지워졌으면 설치되지 않은 것이다.
func installedVersion(l Layout) (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, l.Uninstall, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue("DisplayVersion")
	if err != nil {
		return "", false
	}
	if _, err := os.Stat(l.Exe()); err != nil {
		return "", false
	}
	return v, true
}

func (o Options) launchSettings() int {
	if err := o.Launch(o.Layout.Exe(), "settings"); err != nil {
		o.UI.Fail(o.text(msgStartFailed, err))
		return 1
	}
	return 0
}

// install은 실행 파일·라이선스 문서·시작 메뉴 바로 가기를 만들고 마지막에 앱 목록 항목을 적는다.
// 도중에 실패하면 이번에 새로 만든 것을 지운다(앱 목록에 깨진 항목이 남지 않게).
func (o Options) install() (err error) {
	l := o.Layout
	var undo []func()
	defer func() {
		if err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
		}
	}()
	created := func(path string, remove func()) {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			undo = append(undo, remove)
		}
	}

	created(l.Dir, func() { os.Remove(l.Dir) }) // 비었을 때만 지워진다
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return err
	}
	exe := l.Exe()
	if _, err := os.Stat(exe); err == nil {
		// 그 자리의 실행 파일이 떠 있으면 바꿀 수 없다 — 먼저 끝낸다
		if err := o.QuitRunning(); err != nil {
			return err
		}
	}
	created(exe, func() { os.Remove(exe) })
	if err := copyFile(o.Self, exe); err != nil {
		return err
	}
	for _, f := range legalFiles {
		data, err := fs.ReadFile(o.Legal, f[0])
		if err != nil {
			return err
		}
		p := filepath.Join(l.Dir, f[1])
		created(p, func() { os.Remove(p) })
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	created(l.Shortcut, func() { os.Remove(l.Shortcut) })
	if err := createShortcut(l.Shortcut, exe, "PrinterCleaner"); err != nil {
		return err
	}
	return o.writeEntry(exe)
}

// copyFile은 src의 내용을 dst로 쓴다. 옆에 임시 파일로 다 쓴 뒤 이름을 바꾸므로 중간에 끊겨도 반쯤 쓴 dst가 남지 않는다.
// 내용만 새로 쓰므로 "인터넷에서 받은 파일" 표시(Zone.Identifier 스트림)는 따라오지 않는다.
func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			out.Close()
			os.Remove(tmp)
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	// 방금 끝낸 프로그램의 실행 파일은 프로세스가 다 내려갈 때까지 잠깐 잠겨 있다.
	deadline := time.Now().Add(replaceTimeout)
	for {
		if err = os.Rename(tmp, dst); err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// replaceTimeout은 잠긴 실행 파일이 풀리기를 기다리는 시간이다(시험이 줄인다).
var replaceTimeout = 5 * time.Second

// writeEntry는 설정 > 앱 목록의 항목을 적는다(현재 사용자 것이라 관리자 권한이 필요 없다).
func (o Options) writeEntry(exe string) (err error) {
	l := o.Layout
	k, _, err := registry.CreateKey(registry.CURRENT_USER, l.Uninstall, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() {
		k.Close()
		if err != nil {
			registry.DeleteKey(registry.CURRENT_USER, l.Uninstall)
		}
	}()
	size := uint32(0)
	for _, name := range []string{ExeName, legalFiles[0][1], legalFiles[1][1]} {
		if fi, err := os.Stat(filepath.Join(l.Dir, name)); err == nil {
			size += uint32(fi.Size() / 1024)
		}
	}
	for name, v := range map[string]string{
		"DisplayName":     "PrinterCleaner",
		"DisplayVersion":  o.Version,
		"Publisher":       Publisher,
		"DisplayIcon":     exe,
		"InstallLocation": l.Dir,
		"UninstallString": `"` + exe + `" uninstall`,
		"URLInfoAbout":    "https://github.com/tkitbiz/PrinterCleaner",
		"InstallDate":     time.Now().Format("20060102"),
	} {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	for name, v := range map[string]uint32{"NoModify": 1, "NoRepair": 1, "EstimatedSize": size} {
		if err := k.SetDWordValue(name, v); err != nil {
			return err
		}
	}
	return nil
}

// Uninstall은 "uninstall" 명령이다(앱 목록의 제거 단추). 묻고, 떠 있는 프로그램을 끝내고, 설치한 것을 지운다.
// 설정과 인쇄 기록은 남긴다. 실행 중인 자기 파일은 끝 창을 닫은 뒤 이 프로세스가 끝나면 지운다.
func Uninstall(o Options) int {
	if !o.UI.Ask(o.text(msgAskRemove)) {
		return 0
	}
	if err := o.QuitRunning(); err != nil {
		o.UI.Fail(o.text(msgNotClosed))
		return 1
	}
	l := o.Layout
	exe := l.Exe()
	var errs []error
	keep := func(err error) {
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	run := l.Run
	run.Exe = exe
	keep(run.Sync(false)) // 설치된 실행 파일을 가리키는 값만 지운다
	keep(os.Remove(l.Shortcut))
	keep(registry.DeleteKey(registry.CURRENT_USER, l.Uninstall))
	for _, f := range legalFiles {
		keep(os.Remove(filepath.Join(l.Dir, f[1])))
	}
	later := sameFile(o.Self, exe)
	if !later {
		keep(os.Remove(exe))
		os.Remove(l.Dir) // 다른 파일이 남아 있으면 지워지지 않고 폴더는 남는다
	}
	code := 0
	if len(errs) > 0 {
		o.UI.Fail(o.text(msgRemovePartly, errors.Join(errs...)))
		code = 1
	} else {
		o.UI.Tell(o.text(msgRemoved, o.ConfigDir))
	}
	if later {
		if err := o.RemoveLater(l.Dir, exe); err != nil {
			o.UI.Fail(o.text(msgRemovePartly, err))
			return 1
		}
	}
	return code
}

func sameFile(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}
	fb, err := os.Stat(b)
	return err == nil && os.SameFile(fa, fb)
}

// RemoveLater는 실행 파일을 지우고 폴더가 비었으면 폴더도 지우는 cmd를 띄운다. 이 프로세스가 끝나 파일이 풀릴 때까지
// 1초마다 30번까지 다시 해 본다. 폴더를 통째로 지우지 않으므로 사용자가 넣어 둔 다른 파일은 남는다.
// 경로는 환경 변수로 넘겨 따옴표 안에서만 펼친다(경로의 &·%·^가 명령으로 읽히지 않게).
func RemoveLater(dir, exe string) error {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	start := func(flags uint32) error {
		cmd := exec.Command(filepath.Join(sys, "cmd.exe"))
		cmd.Env = append(os.Environ(), "PRINTERCLEANER_EXE="+exe, "PRINTERCLEANER_DIR="+dir)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CmdLine:       `cmd.exe /d /q /c "for /l %i in (1,1,30) do @(del /f /q "%PRINTERCLEANER_EXE%" 2>nul & rd "%PRINTERCLEANER_DIR%" 2>nul & (if not exist "%PRINTERCLEANER_EXE%" exit) & ping -n 2 127.0.0.1 >nul)"`,
			CreationFlags: flags,
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	// 이 프로세스가 끝날 때 함께 끝나는 작업 묶음 안이면 빠져나와야 한다. 빠져나올 수 없는 묶음이면 그냥 띄운다.
	if err := start(windows.CREATE_NO_WINDOW | windows.CREATE_BREAKAWAY_FROM_JOB); err == nil {
		return nil
	}
	return start(windows.CREATE_NO_WINDOW)
}

// Launch는 프로그램을 띄우고 기다리지 않는다.
func Launch(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// MessageBox는 Windows 기본 질문 창이다.
type MessageBox struct{}

const idYes = 6

func (MessageBox) Ask(text string) bool {
	return messageBox(text, windows.MB_YESNO|windows.MB_ICONQUESTION) == idYes
}
func (MessageBox) Tell(text string) { messageBox(text, windows.MB_OK|windows.MB_ICONINFORMATION) }
func (MessageBox) Fail(text string) { messageBox(text, windows.MB_OK|windows.MB_ICONWARNING) }

func messageBox(text string, flags uint32) int32 {
	t, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return 0
	}
	c, _ := windows.UTF16PtrFromString("PrinterCleaner")
	r, _ := windows.MessageBox(0, t, c, flags|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return r
}
