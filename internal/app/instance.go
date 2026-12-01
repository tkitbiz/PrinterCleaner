package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// 이미 떠 있는 프로그램에 "설정 화면을 열어 달라"·"끝내 달라"고 부탁하는 통로다. 떠 있는 쪽이 127.0.0.1의 임의 포트를 열고
// 주소와 토큰을 설정 폴더의 instance.json에 적는다(그 폴더는 그 사용자만 읽는다). 다시 실행된 쪽은 그 파일을 읽어 부탁한다.

const instanceName = "instance.json"

type instanceInfo struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// ServeIPC는 통로를 연다. open은 설정 화면을 열어 달라는 부탁마다 불린다. settingsURL은 브라우저 없이
// 주소만 달라는 부탁(`printercleaner settings -no-browser`)에 답한다. quit은 끝내 달라는 부탁(업데이트·제거)에 불린다.
// stop은 통로를 닫고 instance.json을 지운다.
func ServeIPC(dir string, open func(), settingsURL func() (string, error), quit func()) (stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		ln.Close()
		return nil, err
	}
	token := hex.EncodeToString(b)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /open-settings", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-PrinterCleaner-Token")), []byte(token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Query().Get("noBrowser") == "1" {
			u, err := settingsURL()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			io.WriteString(w, u)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		go open()
	})
	mux.HandleFunc("POST /quit", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-PrinterCleaner-Token")), []byte(token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		go quit()
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)

	info := instanceInfo{Port: ln.Addr().(*net.TCPAddr).Port, Token: token, PID: os.Getpid()}
	data, _ := json.Marshal(info)
	path := filepath.Join(dir, instanceName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		srv.Close()
		return nil, err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		srv.Close()
		return nil, err
	}
	return func() {
		srv.Close()
		if cur, err := readInstance(dir); err == nil && cur.Token == token {
			os.Remove(path) // 다른 실행이 덮어쓴 파일은 지우지 않는다
		}
	}, nil
}

func readInstance(dir string) (instanceInfo, error) {
	var info instanceInfo
	data, err := os.ReadFile(filepath.Join(dir, instanceName))
	if err != nil {
		return info, err
	}
	err = json.Unmarshal(data, &info)
	return info, err
}

// AskRunning은 떠 있는 프로그램에 설정 화면을 열어 달라고 한다. noBrowser면 브라우저를 열지 않고 주소만 받아 돌려준다.
// 떠 있지 않으면 오류다.
func AskRunning(dir string, noBrowser bool) (string, error) {
	info, err := readInstance(dir)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u := fmt.Sprintf("http://127.0.0.1:%d/open-settings", info.Port)
	if noBrowser {
		u += "?noBrowser=1"
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	req.Header.Set("X-PrinterCleaner-Token", info.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return "", nil
	case http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return string(body), err
	}
	return "", errors.New(resp.Status)
}

// QuitRunning은 이 설정 폴더로 떠 있는 프로그램을 끝내고(정상 종료 — 설정 저장, 남은 인쇄 작업 정리) 끝날 때까지
// timeout만큼 기다린다. 떠 있지 않으면 바로 nil이다.
func QuitRunning(dir string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	asked := false
	for {
		release, already, err := Lock(dir)
		if err != nil {
			return err
		}
		if !already {
			release()
			return nil
		}
		if !asked {
			asked = askQuit(dir) == nil // 막 뜨는 중이라 통로가 아직 없으면 다음에 다시 부탁한다
		}
		if time.Now().After(deadline) {
			return ErrStillRunning
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// ErrStillRunning은 떠 있는 프로그램이 정해진 시간 안에 끝나지 않았다는 뜻이다.
var ErrStillRunning = errors.New("PrinterCleaner is still running")

func askQuit(dir string) error {
	info, err := readInstance(dir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/quit", info.Port), nil)
	req.Header.Set("X-PrinterCleaner-Token", info.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return errors.New(resp.Status)
	}
	return nil
}

// pingInstance는 그 통로가 살아 있는지다(잘못된 토큰으로 두드려 403이 오면 산 것이다).
func pingInstance(info instanceInfo) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/open-settings", info.Port), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusForbidden
}
