package schedule

import (
	"testing"
	"time"
	_ "time/tzdata" // 서머타임 시험용 시간대를 OS와 무관하게

	"github.com/tkitbiz/PrinterCleaner/internal/config"
)

var kst = time.FixedZone("KST", 9*3600)

// at은 KST 시각이다. 2026-12-01은 화요일이다.
func at(day int, hh, mm int) time.Time { return time.Date(2026, 12, day, hh, mm, 0, 0, kst) }

func nov(day int, hh, mm int) time.Time { return time.Date(2026, 11, day, hh, mm, 0, 0, kst) }

func base() config.Schedule { return config.Default().Schedule } // 7일마다 10:00, 09:00~21:00, 매일, 놓치면 바로

func TestDecide(t *testing.T) {
	weekdaysOnly := base()
	weekdaysOnly.IntervalDays = 1
	weekdaysOnly.Weekdays = []config.Weekday{config.Mon, config.Tue, config.Wed, config.Thu, config.Fri}
	skip := base()
	skip.Missed = config.MissedSkip
	paused := base()
	paused.PausedUntil = "2026-12-03"
	pausedPast := base()
	pausedPast.PausedUntil = "2026-11-30"
	night := base()
	night.Window = config.Window{Start: "22:00", End: "06:00"}
	night.PrintTime = "23:00"

	cases := []struct {
		name string
		s    config.Schedule
		st   PrinterState
		now  time.Time
		due  bool
		next time.Time
		why  Why
	}{
		{"처음: 인쇄 시각 전이면 기다림", base(), PrinterState{FirstSeen: at(1, 9, 0)}, at(1, 9, 0), false, at(1, 10, 0), WhyWaiting},
		{"처음: 인쇄 시각이 되면 인쇄", base(), PrinterState{FirstSeen: at(1, 8, 0)}, at(1, 10, 0), true, at(1, 10, 0), WhyDue},
		{"처음: 인쇄 시각 뒤에 켰으면 다음 날 인쇄 시각", base(), PrinterState{FirstSeen: at(1, 15, 0)}, at(1, 15, 0), false, at(2, 10, 0), WhyWaiting},
		{"주기가 지난 날 인쇄 시각 전", base(), PrinterState{LastSuccess: nov(24, 10, 5)}, at(1, 9, 59), false, at(1, 10, 0), WhyWaiting},
		{"주기가 지난 날 인쇄 시각", base(), PrinterState{LastSuccess: nov(24, 10, 5)}, at(1, 10, 0), true, at(1, 10, 0), WhyDue},
		{"주기 전", base(), PrinterState{LastSuccess: nov(25, 10, 0)}, at(1, 10, 0), false, at(2, 10, 0), WhyWaiting},
		{"허용 요일이 아니면 다음 허용 요일", weekdaysOnly, PrinterState{LastSuccess: nov(27, 10, 0)}, nov(28, 10, 0), false, nov(30, 10, 0), WhyWaiting},
		{"놓친 인쇄(바로): 허용 시간이면 인쇄", base(), PrinterState{LastSuccess: nov(20, 10, 0)}, at(1, 15, 0), true, at(1, 15, 0), WhyDue},
		{"놓친 인쇄(바로): 허용 시간 밖이면 다음 시간대 시작", base(), PrinterState{LastSuccess: nov(20, 10, 0)}, at(1, 22, 0), false, at(2, 9, 0), WhyWaiting},
		{"놓친 인쇄(건너뜀): 다음 차례로", skip, PrinterState{LastSuccess: nov(20, 10, 0)}, at(1, 15, 0), false, at(4, 10, 0), WhyWaiting},
		{"건너뜀: 여유 안이면 인쇄", skip, PrinterState{LastSuccess: nov(24, 10, 0)}, at(1, 10, 10), true, at(1, 10, 10), WhyDue},
		{"건너뜀: 여유가 지나면 다음 차례", skip, PrinterState{LastSuccess: nov(24, 10, 0)}, at(1, 10, 20), false, at(8, 10, 0), WhyWaiting},
		{"실패 뒤 1시간 전", base(), failed(nov(24, 10, 0), at(1, 10, 0), 1), at(1, 10, 30), false, at(1, 11, 0), WhyRetry},
		{"실패 뒤 1시간", base(), failed(nov(24, 10, 0), at(1, 10, 0), 1), at(1, 11, 0), true, at(1, 11, 0), WhyDue},
		{"건너뜀이어도 실패한 인쇄는 1시간 뒤 다시", skip, failed(nov(24, 10, 0), at(1, 10, 0), 1), at(1, 11, 0), true, at(1, 11, 0), WhyDue},
		{"하루 3번 실패하면 다음 날 인쇄 시각", base(), failed(nov(24, 10, 0), at(1, 12, 0), 3), at(1, 13, 0), false, at(2, 10, 0), WhyRetry},
		{"어제 3번 실패했으면 오늘 인쇄 시각에 다시", base(), failed(nov(20, 10, 0), nov(30, 12, 0), 3), at(1, 10, 0), true, at(1, 10, 0), WhyDue},
		{"일시 중지 중", paused, PrinterState{LastSuccess: nov(20, 10, 0)}, at(1, 15, 0), false, at(4, 9, 0), WhyPaused},
		{"일시 중지 날짜가 지났으면 그대로", pausedPast, PrinterState{LastSuccess: nov(20, 10, 0)}, at(1, 15, 0), true, at(1, 15, 0), WhyDue},
		{"자정을 넘는 시간대: 밤", night, PrinterState{LastSuccess: nov(20, 23, 0)}, at(1, 23, 30), true, at(1, 23, 30), WhyDue},
		{"자정을 넘는 시간대: 새벽", night, PrinterState{LastSuccess: nov(20, 23, 0)}, at(2, 3, 0), true, at(2, 3, 0), WhyDue},
		{"자정을 넘는 시간대: 낮이면 밤까지", night, PrinterState{LastSuccess: nov(20, 23, 0)}, at(1, 12, 0), false, at(1, 22, 0), WhyWaiting},
		{"시계가 뒤로 가도 두 번 인쇄하지 않음", base(), PrinterState{LastSuccess: at(1, 10, 0)}, at(1, 9, 0), false, at(8, 10, 0), WhyWaiting},
	}
	for _, c := range cases {
		got := Decide(c.now, c.s, true, c.st)
		if got.Due != c.due || !got.Next.Equal(c.next) || got.Why != c.why {
			t.Errorf("%s: %+v, 기대 due=%v next=%v why=%s", c.name, got, c.due, c.next, c.why)
		}
	}
}

func failed(lastSuccess, lastFailure time.Time, n int) PrinterState {
	return PrinterState{LastSuccess: lastSuccess, LastFailure: lastFailure, FailDay: lastFailure.Format(dateLayout), Failures: n}
}

func TestAutoPrintOff(t *testing.T) {
	got := Decide(at(1, 10, 0), base(), false, PrinterState{LastSuccess: nov(1, 10, 0)})
	if got.Due || !got.Next.IsZero() || got.Why != WhyOff {
		t.Errorf("%+v", got)
	}
}

// 인쇄한 바로 뒤에는 다시 인쇄하지 않고, 다음 예정은 주기 뒤 인쇄 시각이다.
func TestNoDoublePrint(t *testing.T) {
	var st PrinterState
	st.RecordSuccess(at(1, 10, 0))
	for _, now := range []time.Time{at(1, 10, 1), at(1, 20, 0), at(7, 23, 59)} {
		if d := Decide(now, base(), true, st); d.Due || !d.Next.Equal(at(8, 10, 0)) {
			t.Errorf("%v: %+v", now, d)
		}
	}
}

// 서머타임이 바뀌어도 인쇄 시각은 지역 시각 10:00이다.
func TestDaylightSaving(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	st := PrinterState{LastSuccess: time.Date(2026, 3, 3, 10, 0, 0, 0, ny)} // 3월 8일에 서머타임 시작
	d := Decide(time.Date(2026, 3, 10, 9, 0, 0, 0, ny), base(), true, st)
	if want := time.Date(2026, 3, 10, 10, 0, 0, 0, ny); !d.Next.Equal(want) || d.Next.In(ny).Hour() != 10 {
		t.Errorf("서머타임 뒤 예정 %v, 기대 %v", d.Next.In(ny), want)
	}
}

func TestRecordFailureCountsPerDay(t *testing.T) {
	var st PrinterState
	st.RecordFailure(nov(30, 10, 0), "failed", "")
	st.RecordFailure(nov(30, 11, 0), "failed", "")
	st.RecordFailure(at(1, 10, 0), "failed", "")
	if st.Failures != 1 || st.FailDay != "2026-12-01" {
		t.Errorf("날이 바뀌면 새로 센다: %+v", st)
	}
	st.RecordSuccess(at(1, 11, 0))
	if st.Failures != 0 || st.Rounds != 1 || st.FailDay != "" {
		t.Errorf("성공하면 실패를 지운다: %+v", st)
	}
}

// 시나리오 3: 연속 실패가 기준에 이르면 한 번만 알리고, 성공하면 다시 센다. 날이 바뀌어도 연속 실패는 이어진다.
func TestAlertOncePerStreak(t *testing.T) {
	var st PrinterState
	st.RecordFailure(nov(30, 10, 0), "failed", "")
	if st.NeedsAlert(2) || st.Failing(2) {
		t.Fatal("1번 실패에 알림·경고")
	}
	st.RecordFailure(at(1, 10, 0), "failed", "") // 다음 날
	if !st.NeedsAlert(2) {
		t.Fatal("날을 넘긴 2번 연속 실패에 알리지 않음")
	}
	st.Alerted = true
	st.RecordFailure(at(1, 11, 0), "timedOut", "error")
	if st.NeedsAlert(2) {
		t.Error("같은 연속 실패에 또 알림")
	}
	// T-023: 알린 뒤에도 성공할 때까지 경고는 이어지고, 마지막 실패 이유를 남긴다
	if !st.Failing(2) || st.Failing(4) || st.Failing(0) || st.FailResult != "timedOut" || st.FailDetail != "error" {
		t.Errorf("연속 실패 경고: %+v", st)
	}
	st.RecordSuccess(at(1, 12, 0))
	if st.Failing(1) || st.FailResult != "" || st.FailDetail != "" {
		t.Errorf("성공했는데 경고가 남음: %+v", st)
	}
	st.RecordFailure(at(8, 10, 0), "failed", "")
	st.RecordFailure(at(8, 11, 0), "failed", "")
	if !st.NeedsAlert(2) || st.NeedsAlert(3) || st.NeedsAlert(0) {
		t.Errorf("성공 뒤 다시 센 연속 실패: %+v", st)
	}
}
