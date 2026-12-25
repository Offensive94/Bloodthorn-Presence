//go:build !windows

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestControlSingleInstanceAndProtocol(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)

	ln, err := listenControl()
	if err != nil {
		t.Fatalf("listenControl: %v", err)
	}
	sockPath, err := controlSocketPath()
	if err != nil {
		t.Fatalf("controlSocketPath: %v", err)
	}
	if _, err := os.Stat(sockPath); err != nil {
		t.Fatalf("сокет не создан: %v", err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(sockPath); err == nil && fi.Mode().Perm() != 0o600 {
			t.Errorf("права сокета %o, ожидалось 600", fi.Mode().Perm())
		}
		if fi, err := os.Stat(filepath.Dir(sockPath)); err == nil && fi.Mode().Perm() != 0o700 {
			t.Errorf("права каталога управления %o, ожидалось 700", fi.Mode().Perm())
		}
	}

	// A second instance must be rejected while the first one is alive.
	if _, err := listenControl(); !errors.Is(err, errAlreadyRunning) {
		t.Fatalf("повторный listenControl: %v, ожидалось errAlreadyRunning", err)
	}
	if !isRunning() {
		t.Error("isRunning должен быть true при активном сокете")
	}

	afterCalled := make(chan struct{}, 1)
	server := startControlServer(ln, func(cmd Command) controlResult {
		switch cmd.Cmd {
		case "status":
			raw, _ := json.Marshal(Status{Profile: "main", Texts: []string{"a"}, Connected: true})
			return controlResult{Resp: Response{OK: true, Data: raw}}
		case "echo":
			return controlResult{Resp: Response{OK: true, Data: json.RawMessage(`{"arg":"` + cmd.Arg + `"}`)}}
		case "fail":
			return controlResult{Resp: Response{Error: "нельзя"}}
		case "stop":
			return controlResult{Resp: Response{OK: true}, After: func() { afterCalled <- struct{}{} }}
		default:
			return controlResult{Resp: Response{Error: "неизвестная команда"}}
		}
	})

	resp, err := sendControl(Command{Cmd: "status"}, 2*time.Second)
	if err != nil {
		t.Fatalf("sendControl status: %v", err)
	}
	st, err := decodeStatus(resp)
	if err != nil || !st.Connected || st.Profile != "main" {
		t.Fatalf("неожиданный ответ status: %+v, %v", st, err)
	}

	resp, err = sendControl(Command{Cmd: "echo", Arg: "hello"}, 2*time.Second)
	if err != nil || !resp.OK || !strings.Contains(string(resp.Data), "hello") {
		t.Fatalf("echo: %+v, %v", resp, err)
	}
	resp, err = sendControl(Command{Cmd: "fail"}, 2*time.Second)
	if err != nil || resp.OK || resp.Error != "нельзя" {
		t.Fatalf("fail: %+v, %v", resp, err)
	}
	resp, err = sendControl(Command{Cmd: "unknown"}, 2*time.Second)
	if err != nil || resp.OK || !strings.Contains(resp.Error, "неизвестная") {
		t.Fatalf("unknown: %+v, %v", resp, err)
	}

	// Stop replies first, then runs After.
	resp, err = sendControl(Command{Cmd: "stop"}, 2*time.Second)
	if err != nil || !resp.OK {
		t.Fatalf("stop: %+v, %v", resp, err)
	}
	select {
	case <-afterCalled:
	case <-time.After(2 * time.Second):
		t.Fatal("After не был вызван после ответа на stop")
	}

	// Malformed JSON gets an error response instead of closing silently.
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	_, _ = conn.Write([]byte("{not json}\n"))
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	_ = conn.Close()
	if err != nil {
		t.Fatalf("чтение ответа на битую команду: %v", err)
	}
	var badResp Response
	if err := json.Unmarshal(line, &badResp); err != nil || badResp.OK || !strings.Contains(badResp.Error, "некорректная команда") {
		t.Fatalf("ответ на битую команду: %q (err=%v)", line, err)
	}

	// Closing the server removes the socket and releases the lock.
	server.Close()
	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Errorf("сокет не удалён после Close: %v", err)
	}
	if isRunning() {
		t.Error("isRunning должен быть false после Close")
	}
	if _, err := sendControl(Command{Cmd: "status"}, time.Second); err == nil {
		t.Error("sendControl после Close должен вернуть ошибку")
	}

	ln2, err := listenControl()
	if err != nil {
		t.Fatalf("listenControl после Close: %v", err)
	}
	_ = ln2.Close()
}

func TestControlServerWaitsForActiveHandlers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	ln, err := listenControl()
	if err != nil {
		t.Fatalf("listenControl: %v", err)
	}
	release := make(chan struct{})
	entered := make(chan struct{})
	server := startControlServer(ln, func(cmd Command) controlResult {
		close(entered)
		<-release
		return controlResult{Resp: Response{OK: true}}
	})
	done := make(chan Response, 1)
	go func() {
		resp, _ := sendControl(Command{Cmd: "slow"}, 5*time.Second)
		done <- resp
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("обработчик не получил команду")
	}
	closed := make(chan struct{})
	go func() {
		server.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close вернулся до завершения активного обработчика")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close не завершился после освобождения обработчика")
	}
	select {
	case resp := <-done:
		if !resp.OK {
			t.Errorf("неожиданный ответ: %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("клиент не получил ответ")
	}
}

func TestRemoveControlPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	path, err := controlSocketPath()
	if err != nil {
		t.Fatalf("controlSocketPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	removeControlPath()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("removeControlPath не удалил файл: %v", err)
	}
	// Calling it again is harmless.
	removeControlPath()
}
