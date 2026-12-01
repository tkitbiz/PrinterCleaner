// Package history는 인쇄 결과를 한 줄씩 쌓는 실행 기록이다(JSON Lines). 최근 N회만 남긴다.
package history

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

const fileName = "history.jsonl"

// Entry는 인쇄 한 번의 결과다.
type Entry struct {
	Time      time.Time `json:"time"`
	PrinterID string    `json:"printerId"`
	Printer   string    `json:"printer"`          // 그때의 프린터 이름(표시용)
	Trigger   string    `json:"trigger"`          // scheduled(예약) | manual(지금 인쇄)
	Result    string    `json:"result"`           // sent | failed | timedOut | cancelled
	Detail    string    `json:"detail,omitempty"` // 실패 이유 등
	Round     int       `json:"round,omitempty"`  // 색상표의 #번호
}

const (
	TriggerScheduled = "scheduled"
	TriggerManual    = "manual"
)

// Log는 기록 파일 하나다. 한 프로세스(상주 프로그램)만 쓴다.
type Log struct {
	dir string
	mu  sync.Mutex
}

func New(dir string) *Log { return &Log{dir: dir} }

func (l *Log) Path() string { return filepath.Join(l.dir, fileName) }

// Append는 한 줄을 더하고, 줄이 keep개를 넘으면 오래된 줄을 지워 keep개만 남긴다.
// 더하기는 파일 끝에 붙이기라 도중에 꺼져도 앞의 기록은 그대로다. 줄이기는 임시 파일에 쓴 뒤 바꿔치기한다.
func (l *Log) Append(e Entry, keep int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(l.Path(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(line, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	lines, err := l.lines()
	if err != nil || keep <= 0 || len(lines) <= keep {
		return err
	}
	return l.rewrite(lines[len(lines)-keep:])
}

// Read는 최근 기록을 새것부터 limit개 돌려준다(limit이 0 이하면 전부). 깨진 줄은 건너뛰고 그 수를 broken으로 알린다.
func (l *Log) Read(limit int) (entries []Entry, broken int, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lines, err := l.lines()
	if err != nil {
		return nil, 0, err
	}
	for i := len(lines) - 1; i >= 0; i-- {
		var e Entry
		if json.Unmarshal(lines[i], &e) != nil || e.Time.IsZero() {
			broken++
			continue
		}
		entries = append(entries, e)
		if limit > 0 && len(entries) == limit {
			break
		}
	}
	return entries, broken, nil
}

// lines는 비지 않은 줄들이다. 파일이 없으면 빈 목록이다.
func (l *Log) lines() ([][]byte, error) {
	data, err := os.ReadFile(l.Path())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out [][]byte
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		if b := bytes.TrimSpace(sc.Bytes()); len(b) > 0 {
			out = append(out, append([]byte{}, b...))
		}
	}
	return out, sc.Err()
}

func (l *Log) rewrite(lines [][]byte) error {
	f, err := os.CreateTemp(l.dir, fileName+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	w := bufio.NewWriter(f)
	for _, b := range lines {
		w.Write(b)
		w.WriteByte('\n')
	}
	werr := w.Flush()
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = rename(tmp, l.Path())
	}
	if werr != nil {
		os.Remove(tmp)
	}
	return werr
}

func rename(from, to string) error {
	var err error
	for i := 0; i < 10; i++ {
		if err = os.Rename(from, to); err == nil || runtime.GOOS != "windows" {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}
