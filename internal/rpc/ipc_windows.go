//go:build windows

package rpc

import (
	"fmt"
	"io"
	"time"

	"github.com/Microsoft/go-winio"
)

// Candidates returns the IPC named pipes to try, in order.
func Candidates(ipcPath string) []string {
	if ipcPath != "" {
		return []string{ipcPath}
	}
	paths := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		paths = append(paths, fmt.Sprintf(`\\.\pipe\discord-ipc-%d`, i))
	}
	return paths
}

// Dial connects to a Windows named pipe. go-winio uses overlapped I/O, so
// deadlines and Close interrupting a pending Read work reliably.
func Dial(path string, timeout time.Duration) (io.ReadWriteCloser, error) {
	return winio.DialPipe(path, &timeout)
}
