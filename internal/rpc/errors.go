// Package rpc implements the small subset of the Discord local RPC protocol
// needed for Rich Presence: the IPC handshake, SET_ACTIVITY and error handling.
package rpc

import (
	"errors"
	"fmt"
)

// RPCError is an ERROR frame returned by Discord in response to a command.
type RPCError struct {
	Code    int
	Message string
}

func (e *RPCError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("Discord RPC error %d", e.Code)
	}
	return fmt.Sprintf("Discord RPC error %d: %s", e.Code, e.Message)
}

// CloseError is a CLOSE frame (opcode 2) sent by Discord.
type CloseError struct {
	Code    int
	Message string
}

func (e *CloseError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("Discord closed the RPC connection (code %d)", e.Code)
	}
	return fmt.Sprintf("Discord closed the RPC connection (code %d: %s)", e.Code, e.Message)
}

// IsRateLimited reports whether err is Discord's presence rate limit:
// RPC ERROR 5010 or CLOSE 4002 ("Rate limited").
func IsRateLimited(err error) bool {
	var re *RPCError
	if errors.As(err, &re) && re.Code == 5010 {
		return true
	}
	var ce *CloseError
	if errors.As(err, &ce) && ce.Code == 4002 {
		return true
	}
	return false
}

// IsInvalidClientID reports whether Discord rejected the client_id
// (CLOSE 4000 "Invalid Client ID").
func IsInvalidClientID(err error) bool {
	var ce *CloseError
	return errors.As(err, &ce) && ce.Code == 4000
}
