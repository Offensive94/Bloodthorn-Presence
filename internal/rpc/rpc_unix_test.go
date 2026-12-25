//go:build !windows

package rpc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCandidatesExplicitPath(t *testing.T) {
	got := Candidates("/custom/discord-ipc-0")
	if len(got) != 1 || got[0] != "/custom/discord-ipc-0" {
		t.Fatalf("Candidates с явным путём = %v, ожидалось ровно [/custom/discord-ipc-0]", got)
	}
}

func TestCandidatesUnixDirs(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	t.Setenv("TMPDIR", "")
	t.Setenv("TMP", "")
	t.Setenv("TEMP", "")

	got := Candidates("")
	if len(got) == 0 {
		t.Fatal("Candidates вернул пустой список")
	}
	if want := filepath.Join(xdg, "discord-ipc-0"); got[0] != want {
		t.Errorf("первый путь = %q, ожидалось %q", got[0], want)
	}

	want := []string{
		filepath.Join(xdg, "discord-ipc-0"),
		filepath.Join(xdg, "discord-ipc-9"),
		filepath.Join(xdg, "app", "com.discordapp.Discord", "discord-ipc-0"),
		filepath.Join(xdg, "app", "com.discordapp.DiscordCanary", "discord-ipc-0"),
		filepath.Join(xdg, "app", "com.discordapp.DiscordPTB", "discord-ipc-0"),
		filepath.Join(xdg, "snap.discord", "discord-ipc-0"),
		filepath.Join(xdg, "snap.discord-canary", "discord-ipc-0"),
		filepath.Join(xdg, "snap.discord-ptb", "discord-ipc-0"),
		filepath.Join("/tmp", "discord-ipc-0"),
		filepath.Join("/tmp", "discord-ipc-9"),
	}
	present := make(map[string]bool, len(got))
	for _, p := range got {
		if present[p] {
			t.Errorf("путь %q встречается дважды", p)
		}
		present[p] = true
	}
	for _, w := range want {
		if !present[w] {
			t.Errorf("в списке нет пути %q", w)
		}
	}
}

func TestOpenSelectsFirstWorkingEndpoint(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "discord-ipc-0")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("unix-сокеты недоступны: %v", err)
	}
	defer ln.Close()

	srvErr := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			srvErr <- err
			return
		}
		defer conn.Close()
		srvErr <- func() error {
			if err := serverHandshake(conn); err != nil {
				return err
			}
			req, err := serverReadSetActivity(conn)
			if err != nil {
				return err
			}
			return serverRespondOK(conn, req.Nonce)
		}()
	}()

	missing := filepath.Join(dir, "discord-ipc-1")
	client, path, err := Open(context.Background(), []string{missing, sock}, testClientID, 300*time.Millisecond, 2*time.Second)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer client.Close()
	if path != sock {
		t.Errorf("Open выбрал путь %q, ожидалось %q", path, sock)
	}
	if err := client.SetActivity(context.Background(), map[string]any{"details": "привет"}, 2*time.Second); err != nil {
		t.Fatalf("SetActivity: %v", err)
	}
	waitServer(t, srvErr)
}

func TestOpenReportsMissingDiscord(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "discord-ipc-0")
	_, _, err := Open(context.Background(), []string{missing}, testClientID, 200*time.Millisecond, time.Second)
	if err == nil {
		t.Fatal("ожидалась ошибка подключения")
	}
	msg := err.Error()
	for _, want := range []string{"не удалось подключиться к Discord", "проверено путей: 1", missing} {
		if !strings.Contains(msg, want) {
			t.Errorf("ошибка %q не содержит %q", msg, want)
		}
	}
}

func TestOpenStopsOnRejectedClientID(t *testing.T) {
	dir := t.TempDir()
	sock1 := filepath.Join(dir, "discord-ipc-0")
	sock2 := filepath.Join(dir, "discord-ipc-1")

	ln1, err := net.Listen("unix", sock1)
	if err != nil {
		t.Skipf("unix-сокеты недоступны: %v", err)
	}
	defer ln1.Close()
	ln2, err := net.Listen("unix", sock2)
	if err != nil {
		t.Fatalf("listen %s: %v", sock2, err)
	}
	defer ln2.Close()

	srvErr := make(chan error, 1)
	go func() {
		conn, err := ln1.Accept()
		if err != nil {
			srvErr <- err
			return
		}
		defer conn.Close()
		if _, _, err := readFrame(conn); err != nil {
			srvErr <- err
			return
		}
		srvErr <- writeFrame(conn, OpClose, []byte(`{"code":4000,"message":"Invalid Client ID"}`))
	}()

	_, _, err = Open(context.Background(), []string{sock1, sock2}, testClientID, 300*time.Millisecond, 2*time.Second)
	if err == nil {
		t.Fatal("ожидалась ошибка отклонённого client_id")
	}
	if !IsInvalidClientID(err) {
		t.Errorf("IsInvalidClientID = false для %v", err)
	}
	if IsRateLimited(err) {
		t.Errorf("close 4000 не должен считаться rate limit")
	}
	var closeErr *CloseError
	if !errors.As(err, &closeErr) || closeErr.Code != 4000 {
		t.Fatalf("ожидался *CloseError 4000, получено %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), sock1) {
		t.Errorf("ошибка %q не содержит путь %q", err, sock1)
	}
	waitServer(t, srvErr)

	// Второй сокет не должен был использоваться после явного отказа Discord.
	if err := ln2.(*net.UnixListener).SetDeadline(time.Now().Add(80 * time.Millisecond)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	conn, err := ln2.Accept()
	if err == nil {
		conn.Close()
		t.Fatal("Open не должен был пробовать следующий сокет после CLOSE 4000")
	}
}

func TestOpenStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	_, _, err := Open(ctx, []string{filepath.Join(dir, "discord-ipc-0")}, testClientID, 200*time.Millisecond, time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Open с отменённым контекстом вернул %v, ожидалось context.Canceled", err)
	}
}

func TestOpenSkipsSocketThatNeverAnswersHandshake(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "discord-ipc-0")
	good := filepath.Join(dir, "discord-ipc-1")

	lnStale, err := net.Listen("unix", stale)
	if err != nil {
		t.Skipf("unix-сокеты недоступны: %v", err)
	}
	defer lnStale.Close()
	lnGood, err := net.Listen("unix", good)
	if err != nil {
		t.Fatalf("listen %s: %v", good, err)
	}
	defer lnGood.Close()

	// «Занятый» сокет принимает соединение и читает handshake, но молчит.
	staleErr := make(chan error, 1)
	go func() {
		conn, err := lnStale.Accept()
		if err != nil {
			staleErr <- err
			return
		}
		defer conn.Close()
		if _, _, err := readFrame(conn); err != nil {
			staleErr <- err
			return
		}
		// Держим соединение, пока тест не закончится.
		buf := make([]byte, 1)
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		conn.Read(buf)
		staleErr <- nil
	}()

	srvErr := make(chan error, 1)
	go func() {
		conn, err := lnGood.Accept()
		if err != nil {
			srvErr <- err
			return
		}
		defer conn.Close()
		if err := serverHandshake(conn); err != nil {
			srvErr <- err
			return
		}
		srvErr <- nil
	}()

	start := time.Now()
	// Таймаут handshake короткий, чтобы тест не ждал 4 секунды.
	client, path, err := Open(context.Background(), []string{stale, good}, testClientID, 300*time.Millisecond, 150*time.Millisecond)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer client.Close()
	if path != good {
		t.Errorf("Open выбрал %q, ожидалось %q", path, good)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("Open занял %s — слишком долго для одного молчащего сокета", elapsed)
	}
	waitServer(t, srvErr)

	// Закрываем «занятый» сокет, чтобы его горутина завершилась.
	lnStale.Close()
	select {
	case <-staleErr:
	case <-time.After(3 * time.Second):
		t.Fatal("горутина занятого сокета не завершилась")
	}
}

func TestOpenErrorFormatting(t *testing.T) {
	// Проверяем, что ошибки оборачиваются с путём и не теряют тип.
	wrapped := fmt.Errorf("%s: %w", "/tmp/discord-ipc-0", &CloseError{Code: 4002, Message: "Rate limited"})
	if !IsRateLimited(wrapped) {
		t.Fatal("обёрнутая ошибка close 4002 должна распознаваться")
	}
}
