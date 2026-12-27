package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"
)

func useGUIFor(opts options) bool {
	if opts.headless {
		return false
	}
	if opts.gui {
		return true
	}
	return defaultMode != "console"
}

func runDaemon(ctx context.Context, opts options, res *resolvedConfig, logger *log.Logger) error {
	useGUI := useGUIFor(opts)

	ln, err := listenControl()
	if err != nil {
		if !errors.Is(err, errAlreadyRunning) {
			return err
		}
		// Another instance owns the control channel. A normal GUI launch
		// brings its window up; --profile switches it on the fly.
		switched := false
		if opts.profile != "" {
			resp, e := sendControl(Command{Cmd: "switch-profile", Arg: opts.profile}, 10*time.Second)
			if e != nil {
				return fmt.Errorf("bloodthorn-presence уже запущен, не удалось переключить профиль: %w", e)
			}
			if !resp.OK {
				return fmt.Errorf("не удалось переключить профиль: %s", resp.Error)
			}
			switched = true
			fmt.Printf("Профиль переключён: %s\n", opts.profile)
		}
		if useGUI {
			resp, e := sendControl(Command{Cmd: "show"}, 2*time.Second)
			if e == nil && resp.OK {
				if !switched {
					fmt.Println("Окно запущенного экземпляра показано.")
				}
				return nil
			}
			if switched {
				// The profile was already switched successfully; showing the
				// window is best-effort (a headless instance has no window).
				return nil
			}
			if e == nil && resp.Error != "" {
				return fmt.Errorf("bloodthorn-presence уже запущен: %s", resp.Error)
			}
		}
		if switched {
			return nil
		}
		return errAlreadyRunning
	}
	defer func() {
		_ = ln.Close()
		removeControlPath()
	}()

	engineCtx, engineCancel := context.WithCancel(ctx)
	defer engineCancel()

	bridge := &uiBridge{}
	eng := newEngine(engineCtx, engineCancel, opts, logger, bridge)

	server := startControlServer(ln, func(cmd Command) controlResult {
		if cmd.Cmd == "show" {
			if bridge.requestShow() {
				return controlResult{Resp: Response{OK: true}}
			}
			if !useGUI {
				return controlResult{Resp: Response{Error: "экземпляр запущен в консольном режиме (--headless)"}}
			}
			return controlResult{Resp: Response{Error: "окно ещё не готово"}}
		}
		return controlResult{Resp: eng.do(cmd)}
	})
	defer server.Close()

	eng.start(res)

	if useGUI {
		go func() {
			select {
			case <-engineCtx.Done():
				bridge.quitUI()
			case <-eng.done:
				bridge.quitUI()
			}
		}()

		uiErr := runUI(engineCtx, eng, bridge, logger)
		if uiErr != nil {
			engineCancel()
			eng.wait()
			return uiErr
		}
	}

	eng.wait()
	return nil
}
