package config

import (
	"errors"
	"os"
	"reflect"
	"testing"
)

// 틀린 항목만 이전 값으로 남고 나머지 변경은 저장할 수 있게 된다.
func TestKeepValidRevertsOnlyBadFields(t *testing.T) {
	base := baseConfig()
	cfg := baseConfig()
	cfg.Schedule.IntervalDays = 0    // 틀림
	cfg.Notify.FailureThreshold = 99 // 틀림
	cfg.Chart.InkUsage = InkHeavy    // 맞음
	cfg.Printers[0].Name = "거실 프린터"  // 맞음
	cfg.Printers[0].Target = "아무거나"  // 틀림 (IPP 주소 아님)

	got, verr := KeepValid(cfg, base)
	if verr == nil || len(verr.Fields) != 3 {
		t.Fatalf("문제 3개를 기대했는데 %+v", verr)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("돌려준 설정이 틀림: %v", err)
	}
	if got.Schedule.IntervalDays != base.Schedule.IntervalDays || got.Notify.FailureThreshold != base.Notify.FailureThreshold ||
		got.Printers[0].Target != base.Printers[0].Target {
		t.Errorf("틀린 항목이 되돌려지지 않음: %+v", got)
	}
	if got.Chart.InkUsage != InkHeavy || got.Printers[0].Name != "거실 프린터" {
		t.Errorf("맞는 변경을 잃음: %+v", got)
	}
}

func TestKeepValidValidConfigIsUnchanged(t *testing.T) {
	cfg := baseConfig()
	cfg.Schedule.IntervalDays = 3
	got, verr := KeepValid(cfg, baseConfig())
	if verr != nil || !reflect.DeepEqual(got, cfg) {
		t.Fatalf("맞는 설정이 바뀜: %+v %v", got, verr)
	}
}

// 아직 저장된 적 없는 프린터가 틀리면 그 프린터만 빼고 저장한다.
func TestKeepValidDropsNewBadPrinter(t *testing.T) {
	base := baseConfig()
	cfg := baseConfig()
	np := NewPrinter()
	np.ID, np.Route = "new", RouteIPP // 대상이 비었다
	cfg.Printers = append(cfg.Printers, np)
	cfg.History.Keep = 500
	got, verr := KeepValid(cfg, base)
	if verr == nil || len(got.Printers) != 1 || got.Printers[0].ID != "p1" || got.History.Keep != 500 {
		t.Fatalf("새 프린터를 빼지 않음: %+v / %v", got.Printers, verr)
	}
}

// 지운 프린터와 순서가 바뀐 프린터도 ID로 맞춰 되돌린다.
func TestKeepValidMatchesPrintersByID(t *testing.T) {
	base := baseConfig()
	base.Printers = append(base.Printers, validPrinter("p2"))
	base.Printers[1].Name = "두 번째"
	cfg := base
	cfg.Printers = []Printer{base.Printers[1]} // p1을 지우고 p2만 남김
	cfg.Printers[0].QueueTimeoutMinutes = 1    // 틀림
	got, _ := KeepValid(cfg, base)
	if len(got.Printers) != 1 || got.Printers[0].ID != "p2" || got.Printers[0].QueueTimeoutMinutes != base.Printers[1].QueueTimeoutMinutes {
		t.Fatalf("ID로 되돌리지 않음: %+v", got.Printers)
	}
}

// 틀린 추가 색은 그 색만 뺀다.
func TestKeepValidDropsBadExtraColor(t *testing.T) {
	cfg := baseConfig()
	cfg.Chart.ExtraColors = []string{"#FF8800", "#ff8800", "#00AA55"}
	got, verr := KeepValid(cfg, baseConfig())
	if verr == nil || !reflect.DeepEqual(got.Chart.ExtraColors, []string{"#FF8800", "#00AA55"}) {
		t.Fatalf("추가 색: %v / %v", got.Chart.ExtraColors, verr)
	}
}

// 항목 하나만 되돌려서는 맞지 않으면(시간대를 바꿔 인쇄 시각이 밖으로 나감) 그 묶음을 되돌리고,
// 다른 묶음의 변경은 남긴다.
func TestKeepValidRevertsSectionWhenFieldIsNotEnough(t *testing.T) {
	base := baseConfig()
	cfg := baseConfig()
	cfg.Schedule.Window = Window{Start: "13:00", End: "15:00"} // 인쇄 시각 10:00이 밖으로
	cfg.Schedule.IntervalDays = 3
	cfg.General.AutoPrint = false
	got, verr := KeepValid(cfg, base)
	if verr == nil || !hasField(verr.Fields, "schedule.printTime", CodeConflict) {
		t.Fatalf("문제: %+v", verr)
	}
	if !reflect.DeepEqual(got.Schedule, base.Schedule) || got.General.AutoPrint {
		t.Fatalf("되돌림: 일정 %+v, 자동 인쇄 %v", got.Schedule, got.General.AutoPrint)
	}
}

func TestFieldErrorCarriesFormat(t *testing.T) {
	cfg := baseConfig()
	cfg.Schedule.IntervalDays = 40
	f := fieldErrors(t, cfg.Validate())[0]
	if f.Format != "must be between %d and %d" || !reflect.DeepEqual(f.Args, []any{MinIntervalDays, MaxIntervalDays}) {
		t.Fatalf("형식·값: %q %v", f.Format, f.Args)
	}
}

// 밖에서 바뀐 것을 알아챈다. 지워진 것은 바뀐 것으로 보지 않는다.
func TestStoreChanged(t *testing.T) {
	s := newStore(testDir(t))
	mustLoad(t, s)
	if ch, err := s.Changed(); ch || err != nil {
		t.Fatalf("읽은 직후: %v %v", ch, err)
	}
	other := Default()
	other.Schedule.IntervalDays = 9
	os.WriteFile(s.Path(), encode(other), 0o600)
	if ch, _ := s.Changed(); !ch {
		t.Fatal("밖의 변경을 못 알아챔")
	}
	os.Remove(s.Path())
	if ch, _ := s.Changed(); ch {
		t.Fatal("지워진 것을 바뀐 것으로 봄")
	}
}

// 사용자가 고르면 밖에서 바뀐 파일을 덮어쓰고, 덮어쓴 내용은 사본에 남는다.
func TestStoreOverwrite(t *testing.T) {
	s := newStore(testDir(t))
	cfg, _ := mustLoad(t, s)
	other := Default()
	other.Schedule.IntervalDays = 9
	external := encode(other)
	os.WriteFile(s.Path(), external, 0o600)

	cfg.Schedule.IntervalDays = 3
	if err := s.Save(cfg); !errors.Is(err, ErrConflict) {
		t.Fatalf("먼저 충돌이어야 함: %v", err)
	}
	if err := s.Overwrite(cfg); err != nil {
		t.Fatal(err)
	}
	if fileInterval(t, s.Path()) != 3 {
		t.Error("덮어쓰지 않음")
	}
	if string(readFile(t, s.Path()+".bak")) != string(external) {
		t.Error("덮어쓴 내용이 사본에 남지 않음")
	}
	if ch, _ := s.Changed(); ch {
		t.Error("덮어쓴 뒤에도 바뀐 것으로 봄")
	}
}
