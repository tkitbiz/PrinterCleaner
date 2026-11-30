package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 저장 시험은 모두 한글·공백이 든 폴더에서 한다.
func testDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "프린터 설정 폴더", "하위 폴더")
}

var fixedNow = time.Date(2026, 12, 1, 15, 30, 0, 0, time.Local)

func newStore(dir string) *Store {
	s := NewStore(dir)
	s.now = func() time.Time { return fixedNow }
	return s
}

func mustLoad(t *testing.T, s *Store) (Config, LoadResult) {
	t.Helper()
	cfg, res, err := s.Load()
	if err != nil {
		t.Fatalf("Load 실패: %v", err)
	}
	return cfg, res
}

func mustSave(t *testing.T, s *Store, cfg Config) {
	t.Helper()
	if err := s.Save(cfg); err != nil {
		t.Fatalf("Save 실패: %v", err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s 읽기 실패: %v", path, err)
	}
	return b
}

func fileInterval(t *testing.T, path string) int {
	t.Helper()
	cfg, _, err := parse(readFile(t, path))
	if err != nil {
		t.Fatalf("%s가 온전하지 않음: %v", path, err)
	}
	return cfg.Schedule.IntervalDays
}

func listNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestDefaultDir(t *testing.T) {
	dir, err := DefaultDir()
	if err != nil {
		t.Skipf("이 환경에는 설정 폴더가 없음: %v", err)
	}
	want := "printercleaner"
	if runtime.GOOS == "windows" {
		want = "PrinterCleaner"
	}
	if filepath.Base(dir) != want {
		t.Errorf("설정 폴더 %s, 기대 끝 이름 %s", dir, want)
	}
}

// 시나리오 1: 설정 파일이 없으면 기본값으로 시작하고 파일을 만든다.
func TestLoadCreatesDefaultWhenMissing(t *testing.T) {
	dir := testDir(t)
	cfg, res := mustLoad(t, newStore(dir))
	if res.Status != CreatedDefault {
		t.Fatalf("상태 %v, 기대 CreatedDefault", res.Status)
	}
	if !reflect.DeepEqual(cfg, Default()) {
		t.Errorf("기본값이 아님: %+v", cfg)
	}
	if got := fileInterval(t, filepath.Join(dir, fileName)); got != 7 {
		t.Errorf("파일의 주기 %d, 기대 7", got)
	}
	again, res2 := mustLoad(t, newStore(dir))
	if res2.Status != Loaded || !reflect.DeepEqual(again, Default()) {
		t.Errorf("다시 읽으면 정상이어야 함: %v %+v", res2.Status, again)
	}
}

func TestSaveAndReload(t *testing.T) {
	dir := testDir(t)
	s := newStore(dir)
	cfg, _ := mustLoad(t, s)
	cfg.Schedule.IntervalDays = 3
	p := validPrinter("living-room")
	p.Route = RouteSpooler
	p.Target = "SABB3C5D (Samsung SL-T1670W Series)"
	p.Name = "거실 프린터"
	cfg.Printers = append(cfg.Printers, p)
	cfg.Chart.ExtraColors = []string{"#FF8000"}
	mustSave(t, s, cfg)

	got, res := mustLoad(t, newStore(dir))
	if res.Status != Loaded || !reflect.DeepEqual(got, cfg) {
		t.Fatalf("저장한 설정과 다름\n저장: %+v\n읽음: %+v", cfg, got)
	}
	if b := fileInterval(t, filepath.Join(dir, backupName)); b != 7 {
		t.Errorf("직전 사본의 주기 %d, 기대 7(저장 전 내용)", b)
	}
}

// 시나리오 2: 잘못된 값은 저장하지 않고, 어느 항목이 왜 틀렸는지 알려 준다.
func TestSaveRejectsInvalid(t *testing.T) {
	dir := testDir(t)
	s := newStore(dir)
	cfg, _ := mustLoad(t, s)
	before := readFile(t, s.Path())

	cfg.Schedule.IntervalDays = 0
	cfg.Schedule.Window = Window{"09:00", "09:00"}
	fields := fieldErrors(t, s.Save(cfg))
	if !hasField(fields, "schedule.intervalDays", CodeRange) || !hasField(fields, "schedule.window", CodeConflict) {
		t.Errorf("두 항목 모두 알려야 함: %+v", fields)
	}
	if after := readFile(t, s.Path()); string(after) != string(before) {
		t.Error("잘못된 값인데 파일이 바뀜")
	}
}

func TestSaveSameContentKeepsBackup(t *testing.T) {
	dir := testDir(t)
	s := newStore(dir)
	cfg, _ := mustLoad(t, s)
	cfg.Schedule.IntervalDays = 3
	mustSave(t, s, cfg)
	mustSave(t, s, cfg) // 자동 저장이 같은 내용을 다시 저장
	if b := fileInterval(t, filepath.Join(dir, backupName)); b != 7 {
		t.Errorf("같은 내용을 다시 저장했더니 직전 사본이 바뀜(주기 %d)", b)
	}
}

func TestMissingFieldsGetDefaults(t *testing.T) {
	dir := testDir(t)
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, fileName), []byte(`{
  "version": 1,
  "schedule": {"intervalDays": 14},
  "printers": [{"id": "p1", "route": "spooler", "target": "프린터"}]
}`), 0o600)
	cfg, res := mustLoad(t, newStore(dir))
	if res.Status != Loaded {
		t.Fatalf("상태 %v, 문제 %v", res.Status, res.Problem)
	}
	if cfg.Schedule.IntervalDays != 14 || cfg.Schedule.PrintTime != "10:00" || cfg.Chart.InkUsage != InkNormal {
		t.Errorf("빠진 항목이 기본값으로 채워지지 않음: %+v", cfg)
	}
	p := cfg.Printers[0]
	if p.QueueTimeoutMinutes != 30 || p.PaperSize != PaperAuto || p.Quality != QualityNormal {
		t.Errorf("빠진 프린터 항목이 기본값으로 채워지지 않음: %+v", p)
	}
}

// 시나리오 4: 파일이 깨져 있으면 직전 사본으로 되살리고, 깨진 파일은 다른 이름으로 남긴다.
func TestCorruptFileRestoresBackup(t *testing.T) {
	dir := testDir(t)
	s := newStore(dir)
	cfg, _ := mustLoad(t, s)
	cfg.Schedule.IntervalDays = 5
	mustSave(t, s, cfg)
	cfg.Schedule.IntervalDays = 6
	mustSave(t, s, cfg) // 이제 사본은 5, 파일은 6

	broken := []byte(`{"version": 1, "schedule": {"intervalDays": 6`)
	os.WriteFile(s.Path(), broken, 0o600)

	got, res := mustLoad(t, newStore(dir))
	if res.Status != RestoredBackup || res.Problem == nil {
		t.Fatalf("상태 %v 문제 %v, 기대 RestoredBackup", res.Status, res.Problem)
	}
	if got.Schedule.IntervalDays != 5 || fileInterval(t, s.Path()) != 5 {
		t.Errorf("직전 사본(5)으로 되살아나지 않음: %d", got.Schedule.IntervalDays)
	}
	if len(res.Preserved) != 1 || !strings.Contains(filepath.Base(res.Preserved[0]), "config.json.broken-20261201-153000") {
		t.Fatalf("깨진 파일을 남긴 경로가 이상함: %v", res.Preserved)
	}
	if string(readFile(t, res.Preserved[0])) != string(broken) {
		t.Error("남겨 둔 깨진 파일의 내용이 바뀜")
	}
}

func TestInvalidValuesAreTreatedAsBroken(t *testing.T) {
	dir := testDir(t)
	s := newStore(dir)
	cfg, _ := mustLoad(t, s)
	cfg.Schedule.IntervalDays = 5
	mustSave(t, s, cfg) // 사본은 기본값(7)
	os.WriteFile(s.Path(), []byte(`{"version": 1, "schedule": {"intervalDays": 0}}`), 0o600)

	got, res := mustLoad(t, newStore(dir))
	if res.Status != RestoredBackup || got.Schedule.IntervalDays != 7 {
		t.Errorf("상태 %v 주기 %d, 기대 RestoredBackup·7", res.Status, got.Schedule.IntervalDays)
	}
	var ve *ValidationError
	if !errors.As(res.Problem, &ve) {
		t.Errorf("문제가 검증 오류여야 함: %v", res.Problem)
	}
}

func TestCorruptFileWithoutBackupResets(t *testing.T) {
	dir := testDir(t)
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, fileName), []byte("not json"), 0o600)

	cfg, res := mustLoad(t, newStore(dir))
	if res.Status != ResetToDefault || !reflect.DeepEqual(cfg, Default()) {
		t.Fatalf("상태 %v, 기대 ResetToDefault와 기본값", res.Status)
	}
	if len(res.Preserved) != 1 || string(readFile(t, res.Preserved[0])) != "not json" {
		t.Errorf("깨진 파일이 남지 않음: %v", res.Preserved)
	}
	if fileInterval(t, filepath.Join(dir, fileName)) != 7 {
		t.Error("기본값 파일이 만들어지지 않음")
	}
}

func TestCorruptFileAndBackupBothPreserved(t *testing.T) {
	dir := testDir(t)
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, fileName), []byte("{main"), 0o600)
	os.WriteFile(filepath.Join(dir, backupName), []byte("{backup"), 0o600)

	_, res := mustLoad(t, newStore(dir))
	if res.Status != ResetToDefault || len(res.Preserved) != 2 {
		t.Fatalf("상태 %v 남긴 파일 %v", res.Status, res.Preserved)
	}
	if string(readFile(t, res.Preserved[0])) != "{main" || string(readFile(t, res.Preserved[1])) != "{backup" {
		t.Error("깨진 파일 내용이 그대로 남지 않음")
	}
}

func TestPreservedFilesAreNeverOverwritten(t *testing.T) {
	dir := testDir(t)
	os.MkdirAll(dir, 0o700)
	for _, content := range []string{"first broken", "second broken"} {
		os.WriteFile(filepath.Join(dir, fileName), []byte(content), 0o600)
		mustLoad(t, newStore(dir)) // 같은 시각에 두 번 깨짐
	}
	first := filepath.Join(dir, "config.json.broken-20261201-153000")
	second := first + "-2"
	if string(readFile(t, first)) != "first broken" || string(readFile(t, second)) != "second broken" {
		t.Errorf("같은 시각의 깨진 파일이 서로 덮어씀: %v", listNames(t, dir))
	}
}

// 시나리오 5: 다른 곳에서 파일이 바뀐 뒤 저장하려 하면 덮어쓰지 않고 알린다.
func TestSaveDoesNotOverwriteExternalChange(t *testing.T) {
	dir := testDir(t)
	s := newStore(dir)
	cfg, _ := mustLoad(t, s)

	other := Default()
	other.Schedule.IntervalDays = 9
	external := encode(other)
	os.WriteFile(s.Path(), external, 0o600)

	cfg.Schedule.IntervalDays = 3
	if err := s.Save(cfg); !errors.Is(err, ErrConflict) {
		t.Fatalf("ErrConflict를 기대했는데 %v", err)
	}
	if string(readFile(t, s.Path())) != string(external) {
		t.Fatal("밖에서 바꾼 내용을 덮어씀")
	}

	// 다시 읽으면 밖의 내용을 받아들이고, 그 위에 저장할 수 있다.
	got, _ := mustLoad(t, s)
	if got.Schedule.IntervalDays != 9 {
		t.Errorf("다시 읽은 주기 %d, 기대 9", got.Schedule.IntervalDays)
	}
	got.Schedule.IntervalDays = 4
	mustSave(t, s, got)
}

func TestSaveAfterExternalDelete(t *testing.T) {
	dir := testDir(t)
	s := newStore(dir)
	cfg, _ := mustLoad(t, s)
	os.Remove(s.Path())
	cfg.Schedule.IntervalDays = 3
	mustSave(t, s, cfg)
	if fileInterval(t, s.Path()) != 3 {
		t.Error("지워진 뒤 저장한 내용이 파일에 없음")
	}
}

// 시나리오 6: 이 프로그램보다 새 버전이 만든 설정 파일은 읽기만 하고 덮어쓰지 않는다.
func TestNewerVersionIsReadOnly(t *testing.T) {
	dir := testDir(t)
	os.MkdirAll(dir, 0o700)
	newer := []byte(`{"version": 2, "schedule": {"intervalDays": 12}, "futureFeature": {"x": 1}}`)
	path := filepath.Join(dir, fileName)
	os.WriteFile(path, newer, 0o600)

	s := newStore(dir)
	cfg, res := mustLoad(t, s)
	if res.Status != ReadOnlyNewer || res.FileVersion != 2 || !s.ReadOnly() {
		t.Fatalf("상태 %v 버전 %d 읽기 전용 %v", res.Status, res.FileVersion, s.ReadOnly())
	}
	if cfg.Schedule.IntervalDays != 12 {
		t.Errorf("이 버전이 아는 항목은 읽어야 함: 주기 %d", cfg.Schedule.IntervalDays)
	}
	if err := s.Save(cfg); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("ErrReadOnly를 기대했는데 %v", err)
	}
	if string(readFile(t, path)) != string(newer) {
		t.Error("새 버전 파일이 바뀜")
	}
	if names := listNames(t, dir); len(names) != 1 {
		t.Errorf("사본·깨진 파일이 생기면 안 됨: %v", names)
	}
}

func TestNewerVersionWithUnknownShapeFallsBackToDefault(t *testing.T) {
	dir := testDir(t)
	os.MkdirAll(dir, 0o700)
	newer := []byte(`{"version": 3, "schedule": "a completely new shape"}`)
	os.WriteFile(filepath.Join(dir, fileName), newer, 0o600)

	cfg, res := mustLoad(t, newStore(dir))
	if res.Status != ReadOnlyNewer || !reflect.DeepEqual(cfg, Default()) {
		t.Errorf("상태 %v, 기대 ReadOnlyNewer와 기본값", res.Status)
	}
	if string(readFile(t, filepath.Join(dir, fileName))) != string(newer) {
		t.Error("새 버전 파일이 바뀜")
	}
}

// 시나리오 3(정해진 지점): 바꿔치기 직전에 꺼져도 이전 설정이 온전히 남고, 남은 임시 파일은 다음에 치운다.
func TestInterruptedSaveKeepsPreviousSettings(t *testing.T) {
	errStop := errors.New("꺼짐")
	for _, point := range []string{"backup", "main"} {
		t.Run(point, func(t *testing.T) {
			dir := testDir(t)
			s := newStore(dir)
			cfg, _ := mustLoad(t, s)
			cfg.Schedule.IntervalDays = 5
			mustSave(t, s, cfg)

			s.hook = func(p string) error {
				if p == point {
					return errStop
				}
				return nil
			}
			cfg.Schedule.IntervalDays = 6
			if err := s.Save(cfg); !errors.Is(err, errStop) {
				t.Fatalf("멈추지 않음: %v", err)
			}

			got, res := mustLoad(t, newStore(dir))
			if res.Status != Loaded || got.Schedule.IntervalDays != 5 {
				t.Errorf("상태 %v 주기 %d, 기대 Loaded·5", res.Status, got.Schedule.IntervalDays)
			}
			for _, name := range listNames(t, dir) {
				if strings.Contains(name, tmpMarker) {
					t.Errorf("임시 파일이 남음: %s", name)
				}
			}
		})
	}
}
