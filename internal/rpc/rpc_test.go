package rpc

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"bloodthorn-presence/internal/activity"
)

const testClientID = "123456789012345678"

func newPipeClient(t *testing.T) (*Client, net.Conn) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() {
		clientConn.Close()
		serverConn.Close()
	})
	return NewClient(clientConn), serverConn
}

func readFrame(conn net.Conn) (uint32, []byte, error) {
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return 0, nil, err
	}
	header := make([]byte, 8)
	if _, err := io.ReadFull(conn, header); err != nil {
		return 0, nil, fmt.Errorf("чтение заголовка фрейма: %w", err)
	}
	op := binary.LittleEndian.Uint32(header[0:4])
	length := binary.LittleEndian.Uint32(header[4:8])
	if length > maxFrameSize {
		return 0, nil, fmt.Errorf("слишком большая длина фрейма: %d", length)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(conn, payload); err != nil {
		return 0, nil, fmt.Errorf("чтение тела фрейма: %w", err)
	}
	return op, payload, nil
}

func writeFrame(conn net.Conn, op uint32, payload []byte) error {
	if err := conn.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	buf := make([]byte, 8+len(payload))
	binary.LittleEndian.PutUint32(buf[0:4], op)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(payload)))
	copy(buf[8:], payload)
	_, err := conn.Write(buf)
	return err
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

type setActivityRequest struct {
	Cmd   string `json:"cmd"`
	Nonce string `json:"nonce"`
	Args  struct {
		PID      int             `json:"pid"`
		Activity json.RawMessage `json:"activity"`
	} `json:"args"`
}

// serverHandshake выполняет серверную часть handshake: читает фрейм 0,
// проверяет v и client_id и отправляет READY.
func serverHandshake(conn net.Conn) error {
	op, payload, err := readFrame(conn)
	if err != nil {
		return err
	}
	if op != OpHandshake {
		return fmt.Errorf("ожидался opcode %d (handshake), получен %d", OpHandshake, op)
	}
	var hs struct {
		V        int    `json:"v"`
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(payload, &hs); err != nil {
		return fmt.Errorf("разбор handshake: %w (payload: %s)", err, payload)
	}
	if hs.V != 1 || hs.ClientID != testClientID {
		return fmt.Errorf("неожиданный handshake: %s", payload)
	}
	return writeFrame(conn, OpFrame, []byte(`{"cmd":"DISPATCH","evt":"READY","data":{"v":1,"user":{"id":"1","username":"test"}}}`))
}

func serverReadSetActivity(conn net.Conn) (*setActivityRequest, error) {
	op, payload, err := readFrame(conn)
	if err != nil {
		return nil, err
	}
	if op != OpFrame {
		return nil, fmt.Errorf("ожидался opcode %d (frame), получен %d", OpFrame, op)
	}
	var req setActivityRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("разбор SET_ACTIVITY: %w (payload: %s)", err, payload)
	}
	if req.Cmd != "SET_ACTIVITY" {
		return nil, fmt.Errorf("ожидалась команда SET_ACTIVITY, получена %q", req.Cmd)
	}
	if req.Nonce == "" {
		return nil, errors.New("пустой nonce в SET_ACTIVITY")
	}
	if req.Args.PID != os.Getpid() {
		return nil, fmt.Errorf("pid = %d, ожидался %d", req.Args.PID, os.Getpid())
	}
	return &req, nil
}

func serverRespondOK(conn net.Conn, nonce string) error {
	return writeFrame(conn, OpFrame, mustJSON(map[string]any{
		"cmd":   "SET_ACTIVITY",
		"evt":   nil,
		"nonce": nonce,
		"data":  map[string]any{"name": "Test App", "type": 0},
	}))
}

func waitServer(t *testing.T, ch <-chan error) {
	t.Helper()
	select {
	case err := <-ch:
		if err != nil {
			t.Fatalf("фейковый Discord: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("фейковый Discord не завершился вовремя")
	}
}

func TestHandshakeAndSetActivity(t *testing.T) {
	client, server := newPipeClient(t)

	srvErr := make(chan error, 1)
	go func() {
		srvErr <- func() error {
			if err := serverHandshake(server); err != nil {
				return err
			}

			// Первый SET_ACTIVITY: полная активность.
			req, err := serverReadSetActivity(server)
			if err != nil {
				return err
			}
			var got map[string]any
			if err := json.Unmarshal(req.Args.Activity, &got); err != nil {
				return fmt.Errorf("разбор activity: %w (raw: %s)", err, req.Args.Activity)
			}
			if got["type"] != float64(0) {
				return fmt.Errorf("type = %v, ожидалось 0 (нулевой тип должен передаваться)", got["type"])
			}
			if got["details"] != "Привет" || got["state"] != "мир" {
				return fmt.Errorf("неожиданные тексты: details=%v state=%v", got["details"], got["state"])
			}
			if _, ok := got["party"]; ok {
				return fmt.Errorf("неожиданное поле party: %s", req.Args.Activity)
			}
			if err := serverRespondOK(server, req.Nonce); err != nil {
				return err
			}

			// Второй SET_ACTIVITY: сброс активности (activity: null).
			req, err = serverReadSetActivity(server)
			if err != nil {
				return err
			}
			if strings.TrimSpace(string(req.Args.Activity)) != "null" {
				return fmt.Errorf("при сбросе ожидалось activity: null, получено %s", req.Args.Activity)
			}
			if req.Nonce == "" {
				return errors.New("пустой nonce при сбросе")
			}
			return serverRespondOK(server, req.Nonce)
		}()
	}()

	ctx := context.Background()
	if err := client.Handshake(ctx, testClientID, 2*time.Second); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	zero := 0
	act := &activity.Activity{Type: &zero, Details: "Привет", State: "мир"}
	if err := client.SetActivity(ctx, act, 2*time.Second); err != nil {
		t.Fatalf("SetActivity: %v", err)
	}
	if err := client.SetActivity(ctx, nil, 2*time.Second); err != nil {
		t.Fatalf("SetActivity(nil): %v", err)
	}

	waitServer(t, srvErr)
}

func TestHandshakeTimeout(t *testing.T) {
	client, server := newPipeClient(t)

	readDone := make(chan error, 1)
	go func() {
		_, _, err := readFrame(server)
		readDone <- err
	}()

	start := time.Now()
	err := client.Handshake(context.Background(), testClientID, 80*time.Millisecond)
	if err == nil {
		t.Fatal("ожидалась ошибка таймаута")
	}
	if !strings.Contains(err.Error(), "таймаут") {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Handshake ждал %s, хотя таймаут 80 мс", elapsed)
	}
	select {
	case rerr := <-readDone:
		if rerr != nil {
			t.Fatalf("чтение handshake на сервере: %v", rerr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("сервер не получил handshake")
	}
}

func TestSetActivityTimeout(t *testing.T) {
	client, server := newPipeClient(t)

	release := make(chan struct{})
	srvErr := make(chan error, 1)
	go func() {
		srvErr <- func() error {
			if err := serverHandshake(server); err != nil {
				return err
			}
			if _, err := serverReadSetActivity(server); err != nil {
				return err
			}
			<-release // намеренно не отвечаем
			return nil
		}()
	}()

	ctx := context.Background()
	if err := client.Handshake(ctx, testClientID, 2*time.Second); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	start := time.Now()
	err := client.SetActivity(ctx, map[string]any{"details": "x"}, 80*time.Millisecond)
	if err == nil {
		t.Fatal("ожидалась ошибка таймаута")
	}
	if !strings.Contains(err.Error(), "таймаут") {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if IsRateLimited(err) {
		t.Fatalf("таймаут не должен считаться rate limit: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("SetActivity ждал %s, хотя таймаут 80 мс", elapsed)
	}
	close(release)
	waitServer(t, srvErr)
}

func TestRPCError5010IsRateLimit(t *testing.T) {
	client, server := newPipeClient(t)

	srvErr := make(chan error, 1)
	go func() {
		srvErr <- func() error {
			if err := serverHandshake(server); err != nil {
				return err
			}
			req, err := serverReadSetActivity(server)
			if err != nil {
				return err
			}
			if err := writeFrame(server, OpFrame, mustJSON(map[string]any{
				"cmd":   "SET_ACTIVITY",
				"evt":   "ERROR",
				"nonce": req.Nonce,
				"data":  map[string]any{"code": 5010, "message": "Rate limited"},
			})); err != nil {
				return err
			}
			// Соединение остаётся живым: следующий запрос должен пройти.
			req, err = serverReadSetActivity(server)
			if err != nil {
				return err
			}
			return serverRespondOK(server, req.Nonce)
		}()
	}()

	ctx := context.Background()
	if err := client.Handshake(ctx, testClientID, 2*time.Second); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	err := client.SetActivity(ctx, map[string]any{"details": "x"}, 2*time.Second)
	if err == nil {
		t.Fatal("ожидалась ошибка 5010")
	}
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("ожидался *RPCError, получено %T: %v", err, err)
	}
	if rpcErr.Code != 5010 || rpcErr.Message != "Rate limited" {
		t.Fatalf("RPCError = %+v", rpcErr)
	}
	if !IsRateLimited(err) {
		t.Errorf("IsRateLimited(5010) = false, ожидалось true")
	}
	if IsInvalidClientID(err) {
		t.Errorf("IsInvalidClientID(5010) = true, ожидалось false")
	}
	if !strings.Contains(err.Error(), "5010") || !strings.Contains(err.Error(), "Rate limited") {
		t.Errorf("текст ошибки не содержит код и сообщение: %v", err)
	}
	select {
	case <-client.Done():
		t.Fatalf("после ERROR 5010 соединение не должно закрываться: %v", client.Err())
	default:
	}

	if err := client.SetActivity(ctx, map[string]any{"details": "y"}, 2*time.Second); err != nil {
		t.Fatalf("повторный SetActivity после 5010: %v", err)
	}
	waitServer(t, srvErr)
}

func TestClose4002IsRateLimit(t *testing.T) {
	client, server := newPipeClient(t)

	srvErr := make(chan error, 1)
	go func() {
		srvErr <- func() error {
			if err := serverHandshake(server); err != nil {
				return err
			}
			if _, err := serverReadSetActivity(server); err != nil {
				return err
			}
			return writeFrame(server, OpClose, []byte(`{"code":4002,"message":"Rate limited"}`))
		}()
	}()

	ctx := context.Background()
	if err := client.Handshake(ctx, testClientID, 2*time.Second); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	err := client.SetActivity(ctx, map[string]any{"details": "x"}, 2*time.Second)
	if err == nil {
		t.Fatal("ожидалась ошибка закрытия 4002")
	}
	if !IsRateLimited(err) {
		t.Errorf("IsRateLimited(close 4002) = false, ожидалось true (%v)", err)
	}
	var closeErr *CloseError
	if !errors.As(err, &closeErr) || closeErr.Code != 4002 {
		t.Fatalf("ожидался *CloseError с кодом 4002, получено %T: %v", err, err)
	}
	if IsInvalidClientID(err) {
		t.Errorf("IsInvalidClientID(4002) = true, ожидалось false")
	}

	select {
	case <-client.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Done не закрылся после CLOSE-фрейма")
	}
	if connErr := client.Err(); !IsRateLimited(connErr) {
		t.Errorf("Err() после close 4002 не распознан как rate limit: %v", connErr)
	}
	if connErr := client.Err(); !strings.Contains(connErr.Error(), "4002") {
		t.Errorf("Err() не содержит код 4002: %v", connErr)
	}
	waitServer(t, srvErr)
}

func TestClose4000InvalidClientID(t *testing.T) {
	client, server := newPipeClient(t)

	srvErr := make(chan error, 1)
	go func() {
		_, _, err := readFrame(server)
		if err != nil {
			srvErr <- err
			return
		}
		srvErr <- writeFrame(server, OpClose, []byte(`{"code":4000,"message":"Invalid Client ID"}`))
	}()

	err := client.Handshake(context.Background(), testClientID, 2*time.Second)
	if err == nil {
		t.Fatal("ожидалась ошибка закрытия 4000")
	}
	if !IsInvalidClientID(err) {
		t.Errorf("IsInvalidClientID(close 4000) = false, ожидалось true (%v)", err)
	}
	if IsRateLimited(err) {
		t.Errorf("close 4000 не должен считаться rate limit")
	}
	var closeErr *CloseError
	if !errors.As(err, &closeErr) || closeErr.Code != 4000 {
		t.Fatalf("ожидался *CloseError 4000, получено %T: %v", err, err)
	}
	select {
	case <-client.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Done не закрылся после CLOSE-фрейма")
	}
	if connErr := client.Err(); !IsInvalidClientID(connErr) {
		t.Errorf("Err() после close 4000: %v", connErr)
	}
	waitServer(t, srvErr)
}

func TestHandshakeErrorFrame(t *testing.T) {
	client, server := newPipeClient(t)

	srvErr := make(chan error, 1)
	go func() {
		_, _, err := readFrame(server)
		if err != nil {
			srvErr <- err
			return
		}
		srvErr <- writeFrame(server, OpFrame, []byte(`{"cmd":"DISPATCH","evt":"ERROR","data":{"code":4000,"message":"Invalid Client ID"}}`))
	}()

	err := client.Handshake(context.Background(), testClientID, 2*time.Second)
	if err == nil {
		t.Fatal("ожидалась ошибка handshake")
	}
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != 4000 {
		t.Fatalf("ожидался *RPCError 4000, получено %T: %v", err, err)
	}
	waitServer(t, srvErr)
}

func TestPingAnsweredWithPong(t *testing.T) {
	client, server := newPipeClient(t)

	srvErr := make(chan error, 1)
	go func() {
		srvErr <- func() error {
			if err := serverHandshake(server); err != nil {
				return err
			}
			pingPayload := []byte("keepalive-123")
			if err := writeFrame(server, OpPing, pingPayload); err != nil {
				return err
			}
			op, payload, err := readFrame(server)
			if err != nil {
				return err
			}
			if op != OpPong {
				return fmt.Errorf("ожидался opcode %d (pong), получен %d", OpPong, op)
			}
			if string(payload) != string(pingPayload) {
				return fmt.Errorf("payload pong = %q, ожидалось %q", payload, pingPayload)
			}
			return nil
		}()
	}()

	if err := client.Handshake(context.Background(), testClientID, 2*time.Second); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	waitServer(t, srvErr)
}

func TestUnknownNonceAndNotificationFramesAreIgnored(t *testing.T) {
	client, server := newPipeClient(t)

	srvErr := make(chan error, 1)
	go func() {
		srvErr <- func() error {
			if err := serverHandshake(server); err != nil {
				return err
			}
			// Уведомление без nonce и чужой ответ не должны сбить ожидание.
			if err := writeFrame(server, OpFrame, []byte(`{"cmd":"DISPATCH","evt":"SOME_EVENT","data":{}}`)); err != nil {
				return err
			}
			if err := writeFrame(server, OpFrame, []byte(`{"cmd":"SET_ACTIVITY","evt":null,"nonce":"чужой","data":{}}`)); err != nil {
				return err
			}
			req, err := serverReadSetActivity(server)
			if err != nil {
				return err
			}
			return serverRespondOK(server, req.Nonce)
		}()
	}()

	ctx := context.Background()
	if err := client.Handshake(ctx, testClientID, 2*time.Second); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	if err := client.SetActivity(ctx, map[string]any{"details": "x"}, 2*time.Second); err != nil {
		t.Fatalf("SetActivity: %v", err)
	}
	waitServer(t, srvErr)
}

func TestOversizedFrameClosesConnection(t *testing.T) {
	client, server := newPipeClient(t)

	go func() {
		header := make([]byte, 8)
		binary.LittleEndian.PutUint32(header[0:4], OpFrame)
		binary.LittleEndian.PutUint32(header[4:8], maxFrameSize+1)
		server.Write(header)
	}()

	select {
	case <-client.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("соединение не закрылось после слишком большого фрейма")
	}
	if err := client.Err(); err == nil || !strings.Contains(err.Error(), "слишком большой") {
		t.Errorf("Err() = %v, ожидалась ошибка о слишком большом фрейме", err)
	}
	// Close безопасно вызывать несколько раз.
	if err := client.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	_ = client.Close()
}

func TestErrorHelpers(t *testing.T) {
	if IsRateLimited(nil) || IsInvalidClientID(nil) {
		t.Error("nil не должен определяться как ошибка Discord")
	}
	if IsRateLimited(errors.New("обычная ошибка")) {
		t.Error("обычная ошибка не должна считаться rate limit")
	}
	if !IsRateLimited(fmt.Errorf("обёртка: %w", &RPCError{Code: 5010})) {
		t.Error("обёрнутый RPCError 5010 должен распознаваться")
	}
	if !IsRateLimited(fmt.Errorf("обёртка: %w", &CloseError{Code: 4002})) {
		t.Error("обёрнутый CloseError 4002 должен распознаваться")
	}
	if got := (&RPCError{Code: 5010}).Error(); !strings.Contains(got, "5010") {
		t.Errorf("RPCError.Error() без сообщения = %q", got)
	}
	if got := (&RPCError{Code: 5010, Message: "Rate limited"}).Error(); !strings.Contains(got, "5010") || !strings.Contains(got, "Rate limited") {
		t.Errorf("RPCError.Error() = %q", got)
	}
	if got := (&CloseError{Code: 4000}).Error(); !strings.Contains(got, "4000") {
		t.Errorf("CloseError.Error() = %q", got)
	}
	if got := (&CloseError{Code: 4000, Message: "Invalid Client ID"}).Error(); !strings.Contains(got, "Invalid Client ID") {
		t.Errorf("CloseError.Error() = %q", got)
	}
}
