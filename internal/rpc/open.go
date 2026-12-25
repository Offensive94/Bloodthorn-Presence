package rpc

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	// DefaultDialTimeout is how long one IPC endpoint is given to accept a connection.
	DefaultDialTimeout = 750 * time.Millisecond
	// DefaultHandshakeTimeout is how long Discord is given to answer the handshake with READY.
	DefaultHandshakeTimeout = 4 * time.Second
)

// Open tries each IPC endpoint in order, connects to the first one that
// completes the RPC handshake and returns the connected client and the path
// that was used.
func Open(ctx context.Context, paths []string, clientID string, dialTimeout, handshakeTimeout time.Duration) (*Client, string, error) {
	if len(paths) == 0 {
		return nil, "", errors.New("не найдено ни одного пути к Discord IPC")
	}
	var lastErr error
	tried := 0

	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		tried++

		conn, err := Dial(path, dialTimeout)
		if err != nil {
			lastErr = fmt.Errorf("%s: %w", path, err)
			continue
		}
		client := NewClient(conn)
		if err := client.Handshake(ctx, clientID, handshakeTimeout); err != nil {
			client.Close()

			// An explicit rejection from Discord (RPC error or CLOSE frame)
			// will not get better on another pipe: stop immediately.
			var rpcErr *RPCError
			var closeErr *CloseError
			if errors.As(err, &rpcErr) || errors.As(err, &closeErr) || ctx.Err() != nil {
				return nil, path, fmt.Errorf("%s: %w", path, err)
			}
			lastErr = fmt.Errorf("%s: %w", path, err)
			continue
		}
		return client, path, nil
	}

	if lastErr == nil {
		lastErr = errors.New("нет доступных IPC-сокетов")
	}
	return nil, "", fmt.Errorf("не удалось подключиться к Discord (проверено путей: %d): %w", tried, lastErr)
}
