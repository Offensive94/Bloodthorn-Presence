package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// Command is a request sent over the local control channel (Unix socket or
// Windows named pipe). CLI control flags, the GUI and the tray all use the
// same protocol.
type Command struct {
	Cmd  string          `json:"cmd"`
	Arg  string          `json:"arg,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Response is the reply to a Command. Data holds command-specific JSON.
type Response struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

var errAlreadyRunning = errors.New("bloodthorn-presence уже запущен")

// controlResult lets the server send a reply first and only then run an
// action such as stopping the engine.
type controlResult struct {
	Resp  Response
	After func()
}

type controlServer struct {
	ln      net.Listener
	handler func(Command) controlResult
	done    chan struct{}
	conns   sync.WaitGroup
	once    sync.Once
}

func startControlServer(ln net.Listener, handler func(Command) controlResult) *controlServer {
	s := &controlServer{ln: ln, handler: handler, done: make(chan struct{})}
	go s.serve()
	return s
}

func (s *controlServer) serve() {
	defer close(s.done)
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.conns.Add(1)
		go func() {
			defer s.conns.Done()
			s.handleConn(conn)
		}()
	}
}

func (s *controlServer) handleConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	reader := bufio.NewReaderSize(conn, 64*1024)
	line, err := reader.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var cmd Command
	if err := json.Unmarshal(line, &cmd); err != nil {
		writeControlResponse(conn, Response{Error: "некорректная команда: " + err.Error()})
		return
	}
	res := s.handler(cmd)
	writeControlResponse(conn, res.Resp)
	if res.After != nil {
		res.After()
	}
}

func writeControlResponse(conn net.Conn, resp Response) {
	data, err := json.Marshal(resp)
	if err != nil {
		data, _ = json.Marshal(Response{Error: "внутренняя ошибка: " + err.Error()})
	}
	data = append(data, '\n')
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, _ = conn.Write(data)
}

func (s *controlServer) Close() {
	s.once.Do(func() {
		_ = s.ln.Close()
	})
	<-s.done
	// Let in-flight handlers finish writing their replies before the process
	// exits (important for "stop").
	s.conns.Wait()
}

// sendControl connects to a running instance and performs one request.
func sendControl(cmd Command, timeout time.Duration) (Response, error) {
	conn, err := dialControl()
	if err != nil {
		return Response{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	raw, err := json.Marshal(cmd)
	if err != nil {
		return Response{}, err
	}
	raw = append(raw, '\n')
	if _, err := conn.Write(raw); err != nil {
		return Response{}, err
	}
	reader := bufio.NewReaderSize(conn, 1<<20)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return Response{}, fmt.Errorf("нет ответа от запущенного экземпляра: %w", err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return Response{}, fmt.Errorf("некорректный ответ запущенного экземпляра: %w", err)
	}
	return resp, nil
}

func isRunning() bool {
	conn, err := dialControl()
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
