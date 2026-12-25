//go:build !windows

package rpc

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Candidates returns the IPC endpoints to try, in order. Discord itself looks
// for its socket in XDG_RUNTIME_DIR, TMPDIR, TMP, TEMP and /tmp; Flatpak and
// Snap builds of Discord keep their socket in a subdirectory of
// XDG_RUNTIME_DIR, which is checked here as well.
func Candidates(ipcPath string) []string {
	if ipcPath != "" {
		return []string{ipcPath}
	}

	var dirs []string
	addDir := func(d string) {
		if d == "" {
			return
		}
		for _, existing := range dirs {
			if existing == d {
				return
			}
		}
		dirs = append(dirs, d)
	}

	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" {
		addDir(xdg)
		for _, sub := range []string{
			"app/com.discordapp.Discord",
			"app/com.discordapp.DiscordCanary",
			"app/com.discordapp.DiscordPTB",
			"snap.discord",
			"snap.discord-canary",
			"snap.discord-ptb",
		} {
			addDir(filepath.Join(xdg, sub))
		}
	}
	addDir(os.Getenv("TMPDIR"))
	addDir(os.Getenv("TMP"))
	addDir(os.Getenv("TEMP"))
	addDir("/tmp")

	paths := make([]string, 0, len(dirs)*10)
	for _, dir := range dirs {
		for i := 0; i < 10; i++ {
			paths = append(paths, filepath.Join(dir, "discord-ipc-"+strconv.Itoa(i)))
		}
	}
	return paths
}

// Dial connects to a Unix domain socket.
func Dial(path string, timeout time.Duration) (io.ReadWriteCloser, error) {
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.Dial("unix", path)
	if err != nil {
		return nil, err
	}
	return conn, nil
}
