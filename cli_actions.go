package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"bloodthorn-presence/internal/config"
	"bloodthorn-presence/internal/rpc"
)

// dispatch runs exactly one one-shot action or starts the service.
func dispatch(ctx context.Context, opts options, logger *log.Logger) error {
	if opts.headless && opts.gui {
		return errors.New("нельзя одновременно указывать --headless и --gui")
	}

	type action struct {
		name string
		on   bool
	}
	actions := []action{
		{"--init", opts.initMode},
		{"--doctor", opts.doctor},
		{"--check", opts.check},
		{"--pretty", opts.pretty},
		{"--status", opts.status},
		{"--pause", opts.pause},
		{"--resume", opts.resume},
		{"--next", opts.next},
		{"--reload", opts.reload},
		{"--rollback", opts.rollback},
		{"--stop", opts.stop},
		{"--show", opts.show},
		{"--switch-profile", opts.switchProfile != ""},
		{"--import", opts.importFile != ""},
		{"--export", opts.exportFile != ""},
	}
	var selected []string
	for _, a := range actions {
		if a.on {
			selected = append(selected, a.name)
		}
	}
	if len(selected) > 1 {
		return fmt.Errorf("можно выполнить только одно действие за раз: %s", strings.Join(selected, ", "))
	}
	if len(selected) > 0 && (opts.dryRun || opts.once) {
		return fmt.Errorf("%s нельзя сочетать с --dry-run/--once", selected[0])
	}

	if opts.logFile != "" {
		w, closer, err := setupLoggerOutput(opts.logFile)
		if err != nil {
			return err
		}
		logger.SetOutput(w)
		defer closer.Close()
	}

	if len(selected) == 0 {
		return run(ctx, opts, logger)
	}
	switch selected[0] {
	case "--init":
		return runInit(opts)
	case "--doctor":
		return runDoctor(opts, logger)
	case "--check":
		return runCheck(opts, logger)
	case "--pretty":
		return runPretty(opts)
	default:
		return runControlAction(opts, logger)
	}
}

// resolveInitPath picks where --init writes config.json.
func resolveInitPath(flagPath string) (string, error) {
	if flagPath != "" {
		return filepath.Abs(flagPath)
	}
	if env := os.Getenv(envConfigPath); env != "" {
		return filepath.Abs(env)
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		dir := filepath.Dir(exe)
		// When running via `go run`, the executable lives in a temporary build
		// directory; create the config in the current directory instead.
		if !strings.Contains(exe, "go-build") && !strings.HasPrefix(dir, os.TempDir()) {
			return filepath.Join(dir, "config.json"), nil
		}
	}
	if wd, err := os.Getwd(); err == nil {
		return filepath.Join(wd, "config.json"), nil
	}
	return "", errors.New("не удалось определить путь для config.json")
}

func runInit(opts options) error {
	path, err := resolveInitPath(opts.configPath)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(path); err == nil && !fi.IsDir() && !opts.initForce {
		return fmt.Errorf("файл %s уже существует (используйте --force для перезаписи)", path)
	}
	clientID := strings.TrimSpace(opts.initClientID)
	if clientID == "" {
		clientID = config.PlaceholderClientID
	}
	raw, err := renderTemplate(opts.initTemplate, clientID)
	if err != nil {
		return err
	}
	if _, err := config.Parse(raw); err != nil {
		return fmt.Errorf("получилась некорректная конфигурация: %w", err)
	}
	if err := atomicWriteFile(path, raw, 0o644); err != nil {
		return fmt.Errorf("не удалось записать %s: %w", path, err)
	}
	fmt.Printf("Создан %s (шаблон %q).\n", path, strings.TrimSpace(opts.initTemplate))
	if clientID == config.PlaceholderClientID {
		fmt.Printf("Впишите свой Application ID в поле client_id (сейчас там значение из примера %s)\n", config.PlaceholderClientID)
		fmt.Println("или создайте заново: bloodthorn-presence --init --force --client-id ВАШ_ID")
	}
	fmt.Println("Проверить конфигурацию: bloodthorn-presence --check")
	return nil
}

func runCheck(opts options, logger *log.Logger) error {
	res, err := resolveInitialConfig(opts.configPath, opts.profile)
	if err != nil {
		return err
	}
	cfg := res.Config
	for _, w := range res.Warnings {
		logger.Print(w)
	}
	fmt.Printf("OK: %s\n", res.Path)
	fmt.Printf("профиль: %s\n", res.Profile)
	fmt.Printf("client_id: %s\n", cfg.ClientID)
	fmt.Printf("интервал: %s (interval_ms=%d)\n", cfg.EffectiveInterval(), cfg.IntervalMS)
	fmt.Printf("shuffle_bag: %v; текстов: %d; полей текста: %s\n",
		cfg.Activity.ShuffleBag, len(cfg.Activity.Texts), strings.Join(cfg.Activity.ActiveTextFields(), ", "))
	if cfg.ClientID == config.PlaceholderClientID {
		fmt.Println("предупреждение: client_id равен значению из примера — для запуска замените его на Application ID")
	}
	return nil
}

func runPretty(opts options) error {
	res, err := resolveInitialConfig(opts.configPath, opts.profile)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	dec := json.NewDecoder(bytes.NewReader(res.Raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return err
	}
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	_, err = os.Stdout.Write(buf.Bytes())
	return err
}

func runDoctor(opts options, logger *log.Logger) error {
	fmt.Printf("Bloodthorn Presence %s (%s/%s, %s)\n", version, runtime.GOOS, runtime.GOARCH, runtime.Version())
	for _, line := range diagnoseUI() {
		fmt.Println(line)
	}
	critical := false

	base, err := findConfigPath(opts.configPath)
	if err != nil {
		fmt.Println("Конфигурация: не найдена")
		fmt.Println("  подсказка: создайте её командой --init")
		critical = true
	} else {
		res, err := resolveInitialConfig(opts.configPath, opts.profile)
		if err != nil {
			fmt.Printf("Конфигурация: %s\n", base)
			fmt.Printf("  ошибка загрузки: %v\n", err)
			critical = true
		} else {
			cfg := res.Config
			fmt.Printf("Конфигурация: %s\n", res.Path)
			fmt.Printf("  профиль: %s (доступны: %s)\n", res.Profile, strings.Join(listProfiles(res.BasePath), ", "))
			fmt.Printf("  интервал: %s (interval_ms=%d)\n", cfg.EffectiveInterval(), cfg.IntervalMS)
			fmt.Printf("  shuffle_bag: %v, текстов: %d\n", cfg.Activity.ShuffleBag, len(cfg.Activity.Texts))
			for _, w := range res.Warnings {
				fmt.Printf("  предупреждение: %s\n", w)
			}
			if cfg.ClientID == config.PlaceholderClientID {
				fmt.Println("  ошибка: client_id равен значению из примера — впишите Application ID")
				critical = true
			}
			if fi, err := os.Stat(backupPath(res.Path)); err == nil && !fi.IsDir() {
				fmt.Printf("  резервная копия: %s (%d байт)\n", backupPath(res.Path), fi.Size())
			} else {
				fmt.Println("  резервная копия: нет")
			}
			fmt.Println("Discord IPC:")
			found := ""
			for _, c := range rpc.Candidates(cfg.IPCPath) {
				conn, err := rpc.Dial(c, 300*time.Millisecond)
				if err == nil {
					_ = conn.Close()
					found = c
					break
				}
			}
			if found != "" {
				fmt.Printf("  найден: %s\n", found)
			} else {
				fmt.Println("  не найден (Discord не запущен? проверьте client_id и ipc_path)")
			}
		}
	}

	resp, err := sendControl(Command{Cmd: "status"}, 2*time.Second)
	if err != nil {
		fmt.Println("Запущенный экземпляр: нет")
	} else if st, err := decodeStatus(resp); err != nil {
		fmt.Printf("Запущенный экземпляр: ошибка ответа: %v\n", err)
	} else {
		fmt.Printf("Запущенный экземпляр: %s\n", statusLine(st))
	}

	if opts.logFile != "" {
		if fi, err := os.Stat(opts.logFile); err == nil {
			fmt.Printf("Лог-файл: %s (%d байт)\n", opts.logFile, fi.Size())
		} else {
			fmt.Printf("Лог-файл: %s (ещё не создан)\n", opts.logFile)
		}
	}

	if critical {
		_ = logger
		return errors.New("обнаружены проблемы с конфигурацией (подробности выше)")
	}
	fmt.Println("Проблем не обнаружено.")
	return nil
}

func runControlAction(opts options, logger *log.Logger) error {
	var cmd Command
	switch {
	case opts.status:
		cmd.Cmd = "status"
	case opts.pause:
		cmd.Cmd = "pause"
	case opts.resume:
		cmd.Cmd = "resume"
	case opts.next:
		cmd.Cmd = "next"
	case opts.reload:
		cmd.Cmd = "reload"
	case opts.rollback:
		cmd.Cmd = "rollback"
	case opts.stop:
		cmd.Cmd = "stop"
	case opts.show:
		cmd.Cmd = "show"
	case opts.switchProfile != "":
		cmd.Cmd = "switch-profile"
		cmd.Arg = opts.switchProfile
	case opts.importFile != "":
		raw, err := os.ReadFile(opts.importFile)
		if err != nil {
			return fmt.Errorf("не удалось прочитать %s: %w", opts.importFile, err)
		}
		data, err := json.Marshal(importRequest{Raw: string(raw)})
		if err != nil {
			return err
		}
		cmd.Cmd = "import"
		cmd.Data = data
	case opts.exportFile != "":
		cmd.Cmd = "config-raw"
	}

	resp, err := sendControl(cmd, 10*time.Second)
	if err != nil {
		return err
	}
	if !resp.OK {
		return errors.New(resp.Error)
	}

	switch cmd.Cmd {
	case "status":
		st, err := decodeStatus(resp)
		if err != nil {
			return err
		}
		fmt.Println(formatStatus(st))
	case "next":
		var nr nextResult
		if err := json.Unmarshal(resp.Data, &nr); err != nil {
			return err
		}
		fmt.Println(statusLine(nr.Status))
		if len(nr.Activity) > 0 {
			fmt.Println(string(nr.Activity))
		}
	case "profiles":
		var list []string
		if err := json.Unmarshal(resp.Data, &list); err == nil {
			fmt.Println(strings.Join(list, "\n"))
		}
	case "config-raw":
		var res rawConfigResult
		if err := json.Unmarshal(resp.Data, &res); err != nil {
			return err
		}
		if opts.exportFile == "-" {
			_, err = os.Stdout.WriteString(res.Raw)
			return err
		}
		target := absOrSelf(opts.exportFile)
		if err := atomicWriteFile(target, []byte(res.Raw), 0o644); err != nil {
			return fmt.Errorf("не удалось сохранить экспорт: %w", err)
		}
		fmt.Printf("Конфигурация экспортирована: %s\n", target)
	case "stop":
		fmt.Println("Остановлено.")
	case "show":
		fmt.Println("Окно показано.")
	case "pause", "resume", "reload", "rollback", "switch-profile", "import", "add-text", "remove-text":
		if st, err := decodeStatus(resp); err == nil {
			fmt.Println(statusLine(st))
		} else {
			fmt.Println("Готово.")
		}
	default:
		if len(resp.Data) > 0 {
			fmt.Println(string(resp.Data))
		} else {
			fmt.Println("Готово.")
		}
	}
	_ = logger
	return nil
}

// doExportToFile asks the engine for the current configuration and writes it
// to path (used by the GUI Export button).
func doExportToFile(eng *engine, path string) error {
	resp := eng.do(Command{Cmd: "config-raw"})
	if !resp.OK {
		return errors.New(resp.Error)
	}
	var res rawConfigResult
	if err := json.Unmarshal(resp.Data, &res); err != nil {
		return err
	}
	if err := atomicWriteFile(absOrSelf(path), []byte(res.Raw), 0o644); err != nil {
		return fmt.Errorf("не удалось сохранить экспорт: %w", err)
	}
	return nil
}

// doImportFromFile reads a configuration file and imports it into the engine.
func doImportFromFile(eng *engine, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("не удалось прочитать %s: %w", path, err)
	}
	data, err := json.Marshal(importRequest{Raw: string(raw)})
	if err != nil {
		return err
	}
	resp := eng.do(Command{Cmd: "import", Data: data})
	if !resp.OK {
		return errors.New(resp.Error)
	}
	return nil
}
