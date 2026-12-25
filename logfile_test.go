package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingWriterRotation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "logs", "app.log")
	w, err := newRotatingWriter(path, 20, 3)
	if err != nil {
		t.Fatalf("newRotatingWriter: %v", err)
	}
	defer w.Close()

	chunk := []byte("0123456789") // 10 bytes
	// First write fills the file to 10 bytes; second write would exceed 20
	// only after size>0 check: 10+10 is not > 20, so both fit.
	for i := 0; i < 2; i++ {
		if n, err := w.Write(chunk); err != nil || n != len(chunk) {
			t.Fatalf("write %d: n=%d err=%v", i, n, err)
		}
	}
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Fatalf("ротация не должна была произойти: %v", err)
	}
	// The third write rotates the existing 20-byte file to .1 and starts fresh.
	if _, err := w.Write([]byte("abcdef")); err != nil {
		t.Fatalf("write after rotation: %v", err)
	}
	main, _ := os.ReadFile(path)
	rot1, _ := os.ReadFile(path + ".1")
	if string(main) != "abcdef" {
		t.Errorf("основной файл = %q, ожидалось abcdef", main)
	}
	if string(rot1) != "01234567890123456789" {
		t.Errorf(".1 = %q", rot1)
	}

	// Fill and rotate enough times to create .2, .3 and drop older files.
	for i := 0; i < 10; i++ {
		if _, err := w.Write([]byte("XXXXXXXXXXXXXXXXXXXX")); err != nil {
			t.Fatalf("rotate loop %d: %v", i, err)
		}
	}
	for _, name := range []string{path, path + ".1", path + ".2", path + ".3"} {
		if _, err := os.Stat(name); err != nil {
			t.Errorf("ожидался файл %s: %v", name, err)
		}
	}
	if _, err := os.Stat(path + ".4"); !os.IsNotExist(err) {
		t.Errorf("файл .4 не должен существовать: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 4 {
		t.Errorf("в каталоге %d файлов, ожидалось 4", len(entries))
	}
	for _, e := range entries {
		fi, _ := e.Info()
		if fi.Size() > 20 {
			t.Errorf("файл %s больше лимита: %d байт", e.Name(), fi.Size())
		}
	}
}

func TestRotatingWriterReopenAndClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	w, err := newRotatingWriter(path, 100, 2)
	if err != nil {
		t.Fatalf("newRotatingWriter: %v", err)
	}
	// Existing content is preserved and its size is taken into account.
	if _, err := w.Write([]byte("new\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "old\nnew\n" {
		t.Errorf("содержимое = %q", data)
	}
	if err := w.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("повторный Close: %v", err)
	}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Error("запись после Close должна вернуть ошибку")
	}
}

func TestSetupLoggerOutput(t *testing.T) {
	w, closer, err := setupLoggerOutput("")
	if err != nil || closer != nil || w != os.Stderr {
		t.Fatalf("пустой log-file: writer=%v closer=%v err=%v", w, closer, err)
	}

	path := filepath.Join(t.TempDir(), "sub", "run.log")
	w, closer, err = setupLoggerOutput(path)
	if err != nil {
		t.Fatalf("setupLoggerOutput: %v", err)
	}
	if closer == nil {
		t.Fatal("ожидался closer для файлового лога")
	}
	if _, err := w.Write([]byte("hello log\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(data), "hello log") {
		t.Errorf("лог не записан в файл: %q", data)
	}
}
