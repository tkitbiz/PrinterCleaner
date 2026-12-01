package install

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	printercleaner "github.com/tkitbiz/PrinterCleaner"
	"github.com/tkitbiz/PrinterCleaner/internal/app"
)

// fakeUI는 진짜 창 대신 묻고 알린 문구를 모은다. answers를 차례로 답한다.
type fakeUI struct {
	answers           []bool
	asked, told, fail []string
}

func (u *fakeUI) Ask(text string) bool {
	u.asked = append(u.asked, text)
	if len(u.answers) == 0 {
		return false
	}
	a := u.answers[0]
	u.answers = u.answers[1:]
	return a
}
func (u *fakeUI) Tell(text string) { u.told = append(u.told, text) }
func (u *fakeUI) Fail(text string) { u.fail = append(u.fail, text) }

// rig는 시험용 설치 자리(임시 폴더·시험용 레지스트리 키)와 가짜 창·실행이다. 실제 시작 메뉴·앱 목록·자동 시작은 건드리지 않는다.
type rig struct {
	t        *testing.T
	o        Options
	ui       *fakeUI
	src      string // "내려받은" 실행 파일
	launched [][]string
	quits    int
	later    [][2]string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	b := make([]byte, 6)
	rand.Read(b)
	key := `Software\PrinterCleaner-test-` + hex.EncodeToString(b)
	t.Cleanup(func() {
		registry.DeleteKey(registry.CURRENT_USER, key)
		registry.DeleteKey(registry.CURRENT_USER, key+"-run")
	})
	root := t.TempDir()
	src := filepath.Join(root, "받은 파일", "PrinterCleaner-0.1.0-windows-amd64.exe")
	os.MkdirAll(filepath.Dir(src), 0o755)
	if err := os.WriteFile(src, []byte("MZ 시험용 실행 파일"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 인터넷에서 받은 파일 표시
	if err := os.WriteFile(src+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, ui: &fakeUI{}, src: src}
	r.o = Options{
		Layout: Layout{
			Dir:       filepath.Join(root, "프로그램 & 100% 폴더", "PrinterCleaner"),
			Shortcut:  filepath.Join(root, "시작 메뉴", "PrinterCleaner.lnk"),
			Uninstall: key,
			Run:       app.RunKey{Path: key + "-run", Name: "PrinterCleaner"},
		},
		Self:        src,
		Version:     "0.1.0",
		Lang:        "ko",
		ConfigDir:   filepath.Join(root, "설정"),
		Legal:       printercleaner.Legal,
		UI:          r.ui,
		QuitRunning: func() error { r.quits++; return nil },
		Launch: func(exe string, args ...string) error {
			r.launched = append(r.launched, append([]string{exe}, args...))
			return nil
		},
		RemoveLater: func(dir, exe string) error { r.later = append(r.later, [2]string{dir, exe}); return nil },
	}
	return r
}

func (r *rig) startup(answers ...bool) (bool, int) {
	r.ui.answers = answers
	return Startup(r.o, nil)
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func (r *rig) entry(name string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, r.o.Layout.Uninstall, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(name)
	return v
}

// 아무것도 만들지 않았다(폴더·바로 가기·앱 목록 항목).
func (r *rig) assertNothing(when string) {
	r.t.Helper()
	l := r.o.Layout
	if exists(l.Dir) || exists(l.Shortcut) || r.entry("DisplayName") != "" {
		r.t.Errorf("%s: 남은 것 — 폴더 %v, 바로 가기 %v, 앱 목록 %q", when, exists(l.Dir), exists(l.Shortcut), r.entry("DisplayName"))
	}
}

// 시나리오 1~5: 묻고, 예면 설치하고 설치된 쪽의 설정 화면을 연다. 아니요면 아무것도 바꾸지 않는다.
func TestInstall(t *testing.T) {
	r := newRig(t)
	l := r.o.Layout

	if handled, _ := Startup(r.o, []string{"-config-dir", t.TempDir()}); handled || len(r.ui.asked) != 0 {
		t.Fatal("옵션을 붙인 실행에서 설치를 다룸")
	}

	if handled, code := r.startup(false); !handled || code != 0 {
		t.Fatalf("아니요: %v %d", handled, code)
	}
	if len(r.ui.asked) != 1 || !strings.Contains(r.ui.asked[0], "설치할까요") || !strings.Contains(r.ui.asked[0], l.Dir) {
		t.Errorf("질문: %q", r.ui.asked)
	}
	r.assertNothing("아니요")
	if len(r.launched) != 0 {
		t.Error("아니요인데 실행함")
	}

	if handled, code := r.startup(true); !handled || code != 0 || len(r.ui.fail) != 0 {
		t.Fatalf("예: %v %d %q", handled, code, r.ui.fail)
	}
	exe := l.Exe()
	if got, _ := os.ReadFile(exe); string(got) != "MZ 시험용 실행 파일" {
		t.Errorf("실행 파일 내용: %q", got)
	}
	if exists(exe + ":Zone.Identifier") {
		t.Error("설치본에 인터넷에서 받은 파일 표시가 따라옴")
	}
	if exists(exe + ".new") {
		t.Error("임시 파일이 남음")
	}
	for _, f := range legalFiles {
		want, _ := fs.ReadFile(printercleaner.Legal, f[0])
		if got, _ := os.ReadFile(filepath.Join(l.Dir, f[1])); len(want) == 0 || !bytes.Equal(got, want) {
			t.Errorf("%s: %d바이트, 기대 %d바이트", f[1], len(got), len(want))
		}
	}
	if target, err := readShortcut(l.Shortcut); err != nil || !strings.EqualFold(target, exe) {
		t.Errorf("바로 가기: %q %v", target, err)
	}
	for name, want := range map[string]string{
		"DisplayName":     "PrinterCleaner",
		"DisplayVersion":  "0.1.0",
		"Publisher":       Publisher,
		"InstallLocation": l.Dir,
		"UninstallString": `"` + exe + `" uninstall`,
		"DisplayIcon":     exe,
	} {
		if got := r.entry(name); got != want {
			t.Errorf("앱 목록 %s: %q, 기대 %q", name, got, want)
		}
	}
	k, _ := registry.OpenKey(registry.CURRENT_USER, l.Uninstall, registry.QUERY_VALUE)
	noModify, _, _ := k.GetIntegerValue("NoModify")
	size, _, _ := k.GetIntegerValue("EstimatedSize")
	k.Close()
	if noModify != 1 || size == 0 {
		t.Errorf("앱 목록 NoModify %d, EstimatedSize %d", noModify, size)
	}
	if len(r.launched) != 1 || r.launched[0][0] != exe || r.launched[0][1] != "settings" {
		t.Errorf("설치 뒤 실행: %q", r.launched)
	}

	// 설치되어 있으면 묻지 않고 설치된 쪽의 설정 화면을 연다.
	asked := len(r.ui.asked)
	if handled, code := r.startup(); !handled || code != 0 || len(r.ui.asked) != asked || len(r.launched) != 2 {
		t.Errorf("설치된 뒤 다시 실행: %v %d, 질문 %d, 실행 %q", handled, code, len(r.ui.asked)-asked, r.launched)
	}
	// 설치된 실행 파일 자신은 그냥 돈다.
	r.o.Self = exe
	if handled, _ := r.startup(); handled {
		t.Error("설치된 실행 파일에서 설치를 다룸")
	}
}

// 시나리오 12: 앱 목록에는 있는데 실행 파일이 지워졌으면 설치한 적 없는 것처럼 묻는다.
// 그 자리에 실행 파일이 있으면(손으로 넣은 것) 바꾸기 전에 떠 있는 프로그램을 끝낸다.
func TestInstallRepairs(t *testing.T) {
	r := newRig(t)
	if handled, code := r.startup(true); !handled || code != 0 {
		t.Fatal(handled, code)
	}
	os.Remove(r.o.Layout.Exe())
	if _, code := r.startup(true); code != 0 || len(r.ui.asked) != 2 {
		t.Fatalf("실행 파일이 지워진 뒤: %d, 질문 %d", code, len(r.ui.asked))
	}
	if !exists(r.o.Layout.Exe()) {
		t.Fatal("다시 설치하지 않음")
	}
	if r.quits != 0 {
		t.Errorf("빈 자리에 설치하는데 끝내기 %d번", r.quits)
	}

	registry.DeleteKey(registry.CURRENT_USER, r.o.Layout.Uninstall)
	if _, code := r.startup(true); code != 0 || r.quits != 1 {
		t.Errorf("실행 파일만 있을 때: %d, 끝내기 %d번", code, r.quits)
	}
	if r.entry("DisplayVersion") != "0.1.0" {
		t.Error("앱 목록 항목을 다시 쓰지 않음")
	}

	r2 := newRig(t)
	r2.o.QuitRunning = func() error { return app.ErrStillRunning }
	os.MkdirAll(r2.o.Layout.Dir, 0o755)
	os.WriteFile(r2.o.Layout.Exe(), []byte("떠 있는 옛 파일"), 0o755)
	if _, code := r2.startup(true); code != 1 || len(r2.ui.fail) != 1 {
		t.Errorf("끝나지 않을 때: %d %q", code, r2.ui.fail)
	}
	if got, _ := os.ReadFile(r2.o.Layout.Exe()); string(got) != "떠 있는 옛 파일" {
		t.Error("끝나지 않았는데 실행 파일을 바꿈")
	}
}

// 시나리오 8~11: 같은 버전이면 묻지 않고, 받은 것이 새 버전이면 바꿀지 묻고, 설치된 것이 새 버전이면 알린다.
// 바꿀 때는 떠 있는 프로그램을 끝내고 실행 파일을 통째로 바꾼 뒤 설치된 쪽을 다시 띄운다.
func TestUpdate(t *testing.T) {
	r := newRig(t)
	r.startup(true)
	l := r.o.Layout
	exe := l.Exe()

	os.WriteFile(r.src, []byte("MZ 새 버전"), 0o755)
	r.o.Version = "0.1.1"
	r.ui.asked, r.launched = nil, nil
	if handled, code := r.startup(false); !handled || code != 0 {
		t.Fatalf("아니요: %v %d", handled, code)
	}
	if len(r.ui.asked) != 1 || !strings.Contains(r.ui.asked[0], "버전 0.1.0)를 이 파일(버전 0.1.1)로 바꿀까요") {
		t.Errorf("질문: %q", r.ui.asked)
	}
	if got, _ := os.ReadFile(exe); string(got) != "MZ 시험용 실행 파일" || r.quits != 0 || len(r.launched) != 0 {
		t.Errorf("아니요인데 바뀜: %q, 끝내기 %d, 실행 %q", got, r.quits, r.launched)
	}

	if _, code := r.startup(true); code != 0 || len(r.ui.fail) != 0 {
		t.Fatalf("예: %d %q", code, r.ui.fail)
	}
	if got, _ := os.ReadFile(exe); string(got) != "MZ 새 버전" || r.quits != 1 {
		t.Errorf("바꾸기: %q, 끝내기 %d", got, r.quits)
	}
	if r.entry("DisplayVersion") != "0.1.1" {
		t.Errorf("앱 목록 버전: %q", r.entry("DisplayVersion"))
	}
	if len(r.launched) != 1 || r.launched[0][1] != "settings" {
		t.Errorf("바꾼 뒤 실행: %q", r.launched)
	}

	// 같은 버전: 묻지 않는다.
	r.ui.asked, r.launched = nil, nil
	if _, code := r.startup(); code != 0 || len(r.ui.asked) != 0 || len(r.launched) != 1 {
		t.Errorf("같은 버전: %d, 질문 %q, 실행 %q", code, r.ui.asked, r.launched)
	}

	// 설치된 것이 더 새 버전: 알리고 설치된 쪽을 연다. 바꾸지 않는다.
	r.o.Version = "0.1.0"
	os.WriteFile(r.src, []byte("MZ 옛 버전"), 0o755)
	r.launched = nil
	if _, code := r.startup(); code != 0 || len(r.ui.asked) != 0 || len(r.ui.told) != 1 || !strings.Contains(r.ui.told[0], "0.1.1") {
		t.Errorf("더 새 버전이 설치됨: %d, 질문 %q, 알림 %q", code, r.ui.asked, r.ui.told)
	}
	if got, _ := os.ReadFile(exe); string(got) != "MZ 새 버전" || len(r.launched) != 1 {
		t.Errorf("옛 버전으로 바꿈: %q, 실행 %q", got, r.launched)
	}

	// 떠 있는 프로그램이 끝나지 않으면 바꾸지 않고 끝낸 뒤 다시 하라고 알린다.
	r.o.Version = "0.2.0"
	r.o.QuitRunning = func() error { return app.ErrStillRunning }
	r.launched = nil
	if _, code := r.startup(true); code != 1 || len(r.ui.fail) != 1 || !strings.Contains(r.ui.fail[0], "알림 영역에서") {
		t.Errorf("끝나지 않을 때: %d %q", code, r.ui.fail)
	}
	if got, _ := os.ReadFile(exe); string(got) != "MZ 새 버전" || r.entry("DisplayVersion") != "0.1.1" || len(r.launched) != 0 {
		t.Errorf("끝나지 않았는데 바뀜: %q, 앱 목록 %q", got, r.entry("DisplayVersion"))
	}
}

// 방금 끝낸 프로그램의 실행 파일이 잠깐 잠겨 있어도 풀리면 바꾼다. 끝내 풀리지 않으면 옛 파일을 그대로 둔다.
func TestReplaceWaitsForLock(t *testing.T) {
	old := replaceTimeout
	replaceTimeout = 2 * time.Second
	t.Cleanup(func() { replaceTimeout = old })
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "새.exe"), filepath.Join(dir, ExeName)
	os.WriteFile(src, []byte("새"), 0o755)
	os.WriteFile(dst, []byte("옛"), 0o755)

	f, err := os.Open(dst) // 지우기 공유 없이 열어 두면 이름 바꾸기로 덮어쓸 수 없다
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(500 * time.Millisecond); f.Close() }()
	if err := copyFile(src, dst); err != nil {
		t.Fatalf("풀린 뒤: %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "새" {
		t.Errorf("내용: %q", got)
	}

	f2, _ := os.Open(dst)
	defer f2.Close()
	os.WriteFile(src, []byte("더 새"), 0o755)
	if err := copyFile(src, dst); err == nil {
		t.Fatal("잠긴 채인데 성공")
	}
	if got, _ := os.ReadFile(dst); string(got) != "새" || exists(dst+".new") {
		t.Errorf("실패 뒤: 내용 %q, 임시 파일 %v", got, exists(dst+".new"))
	}
}

// 시나리오 6: 도중에 실패하면 이번에 만든 것을 지우고(앱 목록에 깨진 항목 없음) 오류 창에 이유를 보인다.
// 원래 있던 폴더와 그 안의 다른 파일은 남긴다.
func TestInstallRollsBack(t *testing.T) {
	r := newRig(t)
	block := filepath.Join(t.TempDir(), "파일")
	os.WriteFile(block, nil, 0o644)
	r.o.Layout.Shortcut = filepath.Join(block, "PrinterCleaner.lnk") // 폴더 자리에 파일이 있어 바로 가기를 못 만든다
	if handled, code := r.startup(true); !handled || code != 1 {
		t.Fatalf("%v %d", handled, code)
	}
	if len(r.ui.fail) != 1 || !strings.Contains(r.ui.fail[0], "설치하지 못했습니다") {
		t.Errorf("오류 창: %q", r.ui.fail)
	}
	r.assertNothing("실패")
	if len(r.launched) != 0 {
		t.Error("실패했는데 실행함")
	}

	r2 := newRig(t)
	r2.o.Layout.Shortcut = r.o.Layout.Shortcut
	os.MkdirAll(r2.o.Layout.Dir, 0o755)
	mine := filepath.Join(r2.o.Layout.Dir, "내 메모.txt")
	os.WriteFile(mine, []byte("메모"), 0o644)
	r2.startup(true)
	if !exists(mine) || exists(r2.o.Layout.Exe()) || exists(filepath.Join(r2.o.Layout.Dir, "LICENSE.txt")) {
		t.Errorf("원래 있던 폴더: 메모 %v, 실행 파일 %v", exists(mine), exists(r2.o.Layout.Exe()))
	}
}

// 시나리오 14~16: 묻고, 떠 있는 프로그램을 끝내고, 설치한 것을 지운다. 설정 폴더는 끝 창에 알리고 남긴다.
// 자동 시작은 설치된 실행 파일을 가리키는 값만 지운다.
func TestUninstall(t *testing.T) {
	r := newRig(t)
	r.startup(true)
	l := r.o.Layout
	run := l.Run
	run.Exe = l.Exe()
	if err := run.Sync(true); err != nil {
		t.Fatal(err)
	}

	r.ui.answers = []bool{false}
	if code := Uninstall(r.o); code != 0 || r.quits != 0 || !exists(l.Exe()) || r.entry("DisplayName") == "" {
		t.Fatalf("아니요: %d, 끝내기 %d", code, r.quits)
	}
	if !strings.Contains(r.ui.asked[len(r.ui.asked)-1], "제거할까요") {
		t.Errorf("질문: %q", r.ui.asked)
	}

	r.ui.answers = []bool{true}
	if code := Uninstall(r.o); code != 0 || len(r.ui.fail) != 0 {
		t.Fatalf("예: %d %q", code, r.ui.fail)
	}
	if r.quits != 1 {
		t.Errorf("끝내기 %d번", r.quits)
	}
	r.assertNothing("제거")
	if v := runValue(t, run.Path); v != "" {
		t.Errorf("자동 시작 값이 남음: %q", v)
	}
	if len(r.ui.told) != 1 || !strings.Contains(r.ui.told[0], r.o.ConfigDir) || !strings.Contains(r.ui.told[0], "남겨 두었습니다") {
		t.Errorf("끝 창: %q", r.ui.told)
	}
	if len(r.later) != 0 {
		t.Error("설치된 실행 파일이 아닌데 나중에 지우기를 부탁함")
	}

	// 다른 곳의 PrinterCleaner를 가리키는 자동 시작 값과, 사용자가 넣어 둔 파일은 남긴다.
	r2 := newRig(t)
	r2.startup(true)
	other := app.RunKey{Path: r2.o.Layout.Run.Path, Name: "PrinterCleaner", Exe: `D:\다른 곳\printercleaner.exe`}
	other.Sync(true)
	mine := filepath.Join(r2.o.Layout.Dir, "내 메모.txt")
	os.WriteFile(mine, []byte("메모"), 0o644)
	r2.ui.answers = []bool{true}
	Uninstall(r2.o)
	if v := runValue(t, other.Path); !strings.Contains(v, `D:\다른 곳`) {
		t.Errorf("다른 곳의 자동 시작 값을 지움: %q", v)
	}
	if !exists(mine) || exists(r2.o.Layout.Exe()) {
		t.Errorf("메모 %v, 실행 파일 %v", exists(mine), exists(r2.o.Layout.Exe()))
	}

	// 설치된 실행 파일이 스스로 제거하면, 끝 창을 보인 뒤 실행 파일과 폴더를 나중에 지우게 한다.
	r3 := newRig(t)
	r3.startup(true)
	r3.o.Self = r3.o.Layout.Exe()
	r3.ui.answers = []bool{true}
	if code := Uninstall(r3.o); code != 0 {
		t.Fatal(code)
	}
	if len(r3.later) != 1 || r3.later[0] != [2]string{r3.o.Layout.Dir, r3.o.Layout.Exe()} || len(r3.ui.told) != 1 {
		t.Errorf("나중에 지우기: %q, 끝 창 %d", r3.later, len(r3.ui.told))
	}
	if !exists(r3.o.Layout.Exe()) {
		t.Error("실행 중인 자기 파일을 바로 지우려 함")
	}

	// 떠 있는 프로그램이 끝나지 않으면 아무것도 지우지 않는다.
	r4 := newRig(t)
	r4.startup(true)
	r4.o.QuitRunning = func() error { return app.ErrStillRunning }
	r4.ui.answers = []bool{true}
	if code := Uninstall(r4.o); code != 1 || !strings.Contains(strings.Join(r4.ui.fail, ""), "끝나지 않았습니다") {
		t.Errorf("끝나지 않을 때: %d %q", code, r4.ui.fail)
	}
	if !exists(r4.o.Layout.Exe()) || r4.entry("DisplayName") == "" {
		t.Error("끝나지 않았는데 지움")
	}
}

func runValue(t *testing.T, path string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue("PrinterCleaner")
	return v
}

// 이 프로세스가 끝난 뒤 지우는 cmd: 실행 파일을 지우고, 폴더가 비면 폴더도 지운다. 경로에 &·%·^·한글·공백이 있어도 된다.
func TestRemoveLater(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "프로그램 & 100% ^ 폴더")
	other := filepath.Join(root, "남길 폴더")
	for _, d := range []string{dir, other} {
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, ExeName), []byte("MZ"), 0o755)
	}
	os.WriteFile(filepath.Join(other, "내 메모.txt"), []byte("메모"), 0o644)
	if err := RemoveLater(dir, filepath.Join(dir, ExeName)); err != nil {
		t.Fatal(err)
	}
	if err := RemoveLater(other, filepath.Join(other, ExeName)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for (exists(dir) || exists(filepath.Join(other, ExeName))) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if exists(dir) {
		t.Error("폴더가 남음")
	}
	if exists(filepath.Join(other, ExeName)) || !exists(filepath.Join(other, "내 메모.txt")) {
		t.Error("다른 파일이 있는 폴더: 실행 파일이 남았거나 메모를 지움")
	}
	if !exists(root) {
		t.Error("위 폴더까지 지움")
	}
}

// 실제 설치 자리: 사용자 프로그램 폴더, 시작 메뉴, 현재 사용자의 앱 목록, 로그인 때 시작(읽기만 한다).
func TestDefaultLayout(t *testing.T) {
	l, err := DefaultLayout()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.ToLower(l.Dir), strings.ToLower(`\Programs\PrinterCleaner`)) || !filepath.IsAbs(l.Dir) {
		t.Errorf("설치 폴더: %q", l.Dir)
	}
	if !strings.HasSuffix(strings.ToLower(l.Shortcut), strings.ToLower(`\Start Menu\Programs\PrinterCleaner.lnk`)) {
		t.Errorf("바로 가기: %q", l.Shortcut)
	}
	if l.Uninstall != `Software\Microsoft\Windows\CurrentVersion\Uninstall\PrinterCleaner` {
		t.Errorf("앱 목록: %q", l.Uninstall)
	}
	if def := app.DefaultRunKey(); l.Run.Path != def.Path || l.Run.Name != def.Name || l.Run.Exe != "" {
		t.Errorf("자동 시작: %+v", l.Run)
	}
}

// readShortcut은 바로 가기가 여는 파일이다(시험이 만든 바로 가기를 다시 읽는다).
func readShortcut(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var target string
	err = withShellLink(func(link, file *comObject) error {
		if err := hresult("Load", file.call(pfLoad, uintptr(unsafe.Pointer(p)), 0)); err != nil {
			return err
		}
		buf := make([]uint16, windows.MAX_LONG_PATH)
		if err := hresult("GetPath", link.call(slGetPath, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)); err != nil {
			return err
		}
		target = windows.UTF16ToString(buf)
		return nil
	})
	if err == nil && target == "" {
		err = errors.New("빈 대상")
	}
	return target, err
}
