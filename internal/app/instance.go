package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// 이미 떠 있는 프로그램에 "설정 화면을 열어 달라"고 부탁하는 통로다. 떠 있는 쪽이 127.0.0.1의 임의 포트를 열고
// 주소와 토큰을 설정 폴더의 instance.json에 적는다(그 폴더는 그 사용자만 읽는다). 다시 실행된 쪽은 그 파일을 읽어 부탁한다.

const instanceName = "instance.json"

type instanceInfo struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// ServeIPC는 통로를 연다. open은 부탁을 받을 때마다 불린다. stop은 통로를 닫고 instance.json을 지운다.
func ServeIPC(dir string, open func()) (stop func(), err error) {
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
		w.WriteHeader(http.StatusNoContent)
		go open()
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

// AskRunning은 떠 있는 프로그램에 설정 화면을 열어 달라고 한다. 떠 있지 않으면 오류다.
func AskRunning(dir string) error {
	info, err := readInstance(dir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/open-settings", info.Port), nil)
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
