package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

const (
	defaultLogMaxBytes = 1 << 20 // 1 MiB
	defaultLogMaxFiles = 3
)

// rotatingWriter writes to a file and rotates it when it grows past maxBytes:
// path -> path.1 -> ... -> path.N, dropping the oldest file.
type rotatingWriter struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	maxFiles int
	file     *os.File
	size     int64
	closed   bool
}

func newRotatingWriter(path string, maxBytes int64, maxFiles int) (*rotatingWriter, error) {
	if maxBytes <= 0 {
		maxBytes = defaultLogMaxBytes
	}
	if maxFiles < 1 {
		maxFiles = defaultLogMaxFiles
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, fmt.Errorf("не удалось создать каталог для лога: %w", err)
	}
	f, err := os.OpenFile(abs, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть файл лога %s: %w", abs, err)
	}
	size := int64(0)
	if fi, err := f.Stat(); err == nil {
		size = fi.Size()
	}
	return &rotatingWriter{path: abs, maxBytes: maxBytes, maxFiles: maxFiles, file: f, size: size}, nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if w.file == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// openLocked reopens the log file in append mode after a failed rotation so
// that logging can recover once the underlying problem is gone.
func (w *rotatingWriter) openLocked() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	size := int64(0)
	if fi, err := f.Stat(); err == nil {
		size = fi.Size()
	}
	w.file = f
	w.size = size
	return nil
}

func (w *rotatingWriter) rotateLocked() error {
	_ = w.file.Close()
	w.file = nil
	_ = os.Remove(fmt.Sprintf("%s.%d", w.path, w.maxFiles))
	for i := w.maxFiles - 1; i >= 1; i-- {
		oldPath := fmt.Sprintf("%s.%d", w.path, i)
		newPath := fmt.Sprintf("%s.%d", w.path, i+1)
		_ = os.Rename(oldPath, newPath)
	}
	_ = os.Rename(w.path, w.path+".1")
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	w.file = f
	w.size = 0
	return nil
}

func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

// setupLoggerOutput returns the writer for the logger and a closer for the
// optional log file.
func setupLoggerOutput(logFile string) (io.Writer, io.Closer, error) {
	if logFile == "" {
		return os.Stderr, nil, nil
	}
	rw, err := newRotatingWriter(logFile, defaultLogMaxBytes, defaultLogMaxFiles)
	if err != nil {
		return nil, nil, err
	}
	// The file goes first so that an invalid stderr handle (for example when
	// the GUI build of the Windows binary is launched without a console)
	// cannot prevent records from reaching the file.
	return io.MultiWriter(rw, os.Stderr), rw, nil
}
