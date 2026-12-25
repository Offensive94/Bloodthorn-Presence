//go:build !windows

package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// controlDir returns a private per-user runtime directory for the control
// socket. It prefers $XDG_RUNTIME_DIR and falls back to a uid-suffixed
// directory in the system temp dir.
func controlDir() (string, error) {
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		return filepath.Join(runtimeDir, "bloodthorn-presence"), nil
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("bloodthorn-presence-%d", os.Getuid())), nil
}

func controlSocketPath() (string, error) {
	dir, err := controlDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "control.sock"), nil
}

// lockedUnixListener keeps the instance lock file open for as long as the
// control socket is alive, closing it (and removing the socket) on Close.
type lockedUnixListener struct {
	net.Listener
	lock *os.File
	path string
}

func (l *lockedUnixListener) Close() error {
	err := l.Listener.Close()
	if l.lock != nil {
		_ = syscall.Flock(int(l.lock.Fd()), syscall.LOCK_UN)
		_ = l.lock.Close()
		l.lock = nil
	}
	_ = os.Remove(l.path)
	return err
}

// listenControl binds the control socket. A live socket means another
// instance is running; a stale socket file is removed and replaced.
func listenControl() (net.Listener, error) {
	path, err := controlSocketPath()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("не удалось создать каталог управления %s: %w", dir, err)
	}
	if fi, err := os.Lstat(dir); err == nil {
		if !fi.IsDir() {
			return nil, fmt.Errorf("%s не является каталогом", dir)
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
			return nil, fmt.Errorf("каталог управления %s принадлежит другому пользователю", dir)
		}
		_ = os.Chmod(dir, 0o700)
	}

	// An exclusive lock makes the single-instance check race-free even when
	// two copies are started at the same moment.
	lockPath := filepath.Join(dir, "instance.lock")
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть файл блокировки %s: %w", lockPath, err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, errAlreadyRunning
		}
		return nil, fmt.Errorf("не удалось заблокировать %s: %w", lockPath, err)
	}
	releaseLock := func() {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		_ = lock.Close()
	}

	if conn, err := net.DialTimeout("unix", path, 300*time.Millisecond); err == nil {
		_ = conn.Close()
		releaseLock()
		return nil, errAlreadyRunning
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		releaseLock()
		return nil, fmt.Errorf("не удалось удалить старый сокет управления %s: %w", path, err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		releaseLock()
		return nil, fmt.Errorf("не удалось открыть сокет управления %s: %w", path, err)
	}
	_ = os.Chmod(path, 0o600)
	return &lockedUnixListener{Listener: ln, lock: lock, path: path}, nil
}

// removeControlPath removes the socket file on graceful shutdown.
func removeControlPath() {
	if path, err := controlSocketPath(); err == nil {
		_ = os.Remove(path)
	}
}

func dialControl() (net.Conn, error) {
	path, err := controlSocketPath()
	if err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("unix", path, 700*time.Millisecond)
	if err != nil {
		return nil, fmt.Errorf("bloodthorn-presence не запущен")
	}
	return conn, nil
}
