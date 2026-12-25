package rpc

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"bloodthorn-presence/internal/jsonx"
)

// Discord IPC opcodes.
const (
	OpHandshake uint32 = 0
	OpFrame     uint32 = 1
	OpClose     uint32 = 2
	OpPing      uint32 = 3
	OpPong      uint32 = 4

	maxFrameSize = 8 << 20 // sanity limit for frames read from Discord
	framesBuffer = 64
)

type frame struct {
	op      uint32
	payload []byte
}

type message struct {
	Cmd   string          `json:"cmd"`
	Evt   string          `json:"evt"`
	Nonce string          `json:"nonce"`
	Data  json.RawMessage `json:"data"`
}

type errorData struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Client is one connection to Discord's RPC server. A background goroutine
// reads frames, answers PINGs and closes Done when the connection ends.
type Client struct {
	conn       io.ReadWriteCloser
	frames     chan frame
	done       chan struct{}
	writeMu    sync.Mutex
	closeOnce  sync.Once
	closeFrame *CloseError
	readErr    error
}

// NewClient wraps an open IPC connection and starts its reader goroutine.
func NewClient(conn io.ReadWriteCloser) *Client {
	c := &Client{
		conn:   conn,
		frames: make(chan frame, framesBuffer),
		done:   make(chan struct{}),
	}
	go c.readLoop()
	return c
}

// Done is closed when the connection has ended (EOF, error or CLOSE frame).
func (c *Client) Done() <-chan struct{} {
	return c.done
}

// Err returns the reason the connection ended. It is nil while the connection
// is still alive and must only be inspected after Done is closed.
func (c *Client) Err() error {
	select {
	case <-c.done:
	default:
		return nil
	}
	if c.closeFrame != nil {
		return c.closeFrame
	}
	if c.readErr != nil {
		return fmt.Errorf("ошибка чтения RPC-соединения: %w", c.readErr)
	}
	return errors.New("RPC-соединение закрыто")
}

// Close closes the underlying connection. It is safe to call multiple times.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err = c.conn.Close()
	})
	return err
}

func (c *Client) readLoop() {
	defer close(c.done)
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(c.conn, header); err != nil {
			c.readErr = err
			return
		}
		op := binary.LittleEndian.Uint32(header[0:4])
		length := binary.LittleEndian.Uint32(header[4:8])
		if length > maxFrameSize {
			c.readErr = fmt.Errorf("слишком большой RPC-фрейм: %d байт", length)
			return
		}
		payload := make([]byte, int(length))
		if _, err := io.ReadFull(c.conn, payload); err != nil {
			c.readErr = err
			return
		}
		switch op {
		case OpPing:
			if err := c.writeFrame(OpPong, payload); err != nil {
				c.readErr = err
				return
			}
		case OpPong:
			// Nothing to do.
		case OpClose:
			var ed errorData
			_ = json.Unmarshal(payload, &ed)
			c.closeFrame = &CloseError{Code: ed.Code, Message: ed.Message}
			return
		case OpFrame:
			select {
			case c.frames <- frame{op: op, payload: payload}:
			default:
				// Nobody is draining frames. Dropping is better than blocking
				// the reader, which would also stop PING answers.
			}
		default:
			// Unknown opcodes are ignored.
		}
	}
}

func (c *Client) writeFrame(op uint32, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if uint64(len(payload)) > uint64(^uint32(0)) {
		return errors.New("RPC-фрейм слишком большой")
	}
	buf := make([]byte, 8+len(payload))
	binary.LittleEndian.PutUint32(buf[0:4], op)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(payload)))
	copy(buf[8:], payload)
	_, err := c.conn.Write(buf)
	return err
}

// Handshake sends the RPC handshake for clientID and waits for READY.
func (c *Client) Handshake(ctx context.Context, clientID string, timeout time.Duration) error {
	payload, err := jsonx.Marshal(map[string]any{
		"v":         1,
		"client_id": clientID,
	})
	if err != nil {
		return err
	}
	if err := c.writeFrame(OpHandshake, payload); err != nil {
		return fmt.Errorf("не удалось отправить handshake: %w", err)
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("таймаут ожидания READY от Discord")
		case <-c.done:
			return c.Err()
		case f := <-c.frames:
			if f.op != OpFrame {
				continue
			}
			var msg message
			if err := json.Unmarshal(f.payload, &msg); err != nil {
				continue
			}
			switch msg.Evt {
			case "READY":
				return nil
			case "ERROR":
				return msg.toRPCError()
			}
		}
	}
}

// SetActivity sends SET_ACTIVITY and waits for the matching response. Pass
// activity == nil to clear the presence. The RPC command is always sent even
// if ctx is already done; ctx only cancels waiting for the response.
func (c *Client) SetActivity(ctx context.Context, activity any, timeout time.Duration) error {
	nonce := newNonce()
	req := map[string]any{
		"cmd": "SET_ACTIVITY",
		"args": map[string]any{
			"pid":      os.Getpid(),
			"activity": activity,
		},
		"nonce": nonce,
	}
	payload, err := jsonx.Marshal(req)
	if err != nil {
		return err
	}
	if err := c.writeFrame(OpFrame, payload); err != nil {
		return fmt.Errorf("не удалось отправить SET_ACTIVITY: %w", err)
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("таймаут ответа Discord на SET_ACTIVITY")
		case <-c.done:
			return c.Err()
		case f := <-c.frames:
			if f.op != OpFrame {
				continue
			}
			var msg message
			if err := json.Unmarshal(f.payload, &msg); err != nil {
				continue
			}
			if msg.Nonce != nonce {
				continue
			}
			if msg.Evt == "ERROR" {
				return msg.toRPCError()
			}
			return nil
		}
	}
}

func (m *message) toRPCError() *RPCError {
	var ed errorData
	if len(m.Data) > 0 {
		_ = json.Unmarshal(m.Data, &ed)
	}
	return &RPCError{Code: ed.Code, Message: ed.Message}
}

var nonceFallback atomic.Uint64

func newNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("%d-%d", time.Now().UnixNano(), nonceFallback.Add(1))
}
