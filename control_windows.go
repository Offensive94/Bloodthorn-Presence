//go:build windows

package main

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const (
	controlPipeName = `\\.\pipe\bloodthorn-presence-control`
	instanceMutex   = `Local\BloodthornPresenceInstance`
)

var (
	controlMutexOnce sync.Once
	controlMutex     windows.Handle
	controlMutexErr  error
)

func acquireInstanceMutex() error {
	controlMutexOnce.Do(func() {
		name, err := windows.UTF16PtrFromString(instanceMutex)
		if err != nil {
			controlMutexErr = err
			return
		}
		// CreateMutex returns a valid handle together with
		// ERROR_ALREADY_EXISTS when the named mutex already exists; the
		// handle must be closed in that case as well.
		h, err := windows.CreateMutex(nil, false, name)
		if err != nil {
			if h != 0 {
				_ = windows.CloseHandle(h)
			}
			if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
				controlMutexErr = errAlreadyRunning
				return
			}
			controlMutexErr = fmt.Errorf("не удалось создать мьютекс: %w", err)
			return
		}
		controlMutex = h
	})
	return controlMutexErr
}

// listenControl checks the single-instance mutex and opens the control pipe.
func listenControl() (net.Listener, error) {
	if err := acquireInstanceMutex(); err != nil {
		return nil, err
	}
	ln, err := winio.ListenPipe(controlPipeName, nil)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть канал управления: %w", err)
	}
	return ln, nil
}

// removeControlPath is a no-op on Windows: named pipes disappear when the
// owning process closes them.
func removeControlPath() {}

func dialControl() (net.Conn, error) {
	timeout := 700 * time.Millisecond
	conn, err := winio.DialPipe(controlPipeName, &timeout)
	if err != nil {
		return nil, fmt.Errorf("bloodthorn-presence не запущен")
	}
	return conn, nil
}
