package main

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"bloodthorn-presence/internal/config"
	"bloodthorn-presence/internal/generator"
	"bloodthorn-presence/internal/jsonx"
	"bloodthorn-presence/internal/rpc"
)

// Set by the release workflow via -ldflags "-X main.version=...".
var (
	version   = "dev"
	commit    = "none"
	buildDate = "unknown"
)

const (
	envConfigPath       = "BLOODTHORN_PRESENCE_CONFIG"
	configCheckInterval = 2 * time.Second
	sendTimeout         = 5 * time.Second
	clearTimeout        = 1500 * time.Millisecond
)

type options struct {
	configPath  string
	dryRun      bool
	once        bool
	verbose     bool
	showVersion bool
}

func main() {
	opts := parseFlags()
	if opts.showVersion {
		fmt.Printf("bloodthorn-presence %s (commit %s, built %s, %s/%s, %s)\n",
			version, commit, buildDate, runtime.GOOS, runtime.GOARCH, runtime.Version())
		return
	}

	logger := log.New(os.Stderr, "", log.LstdFlags)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	if err := run(ctx, opts, logger); err != nil {
		logger.Printf("Ошибка: %v", err)
		stop()
		os.Exit(1)
	}
	stop()
}

func parseFlags() options {
	fs := flag.NewFlagSet("bloodthorn-presence", flag.ExitOnError)
	var opts options
	fs.StringVar(&opts.configPath, "config", "", "путь к config.json (по умолчанию: рядом с программой, в текущей папке, затем в каталоге конфигурации пользователя)")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "не подключаться к Discord, а печатать сгенерированные активности (JSON) в stdout")
	fs.BoolVar(&opts.once, "once", false, "сгенерировать одно обновление, отправить его (или напечатать с --dry-run) и выйти")
	fs.BoolVar(&opts.verbose, "verbose", false, "подробный лог: каждая отправленная активность и ответы Discord")
	fs.BoolVar(&opts.showVersion, "version", false, "показать версию и выйти")
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintf(out, "Bloodthorn Presence %s — ротация настроек Discord Rich Presence.\n\n", version)
		fmt.Fprintf(out, "Использование: bloodthorn-presence [опции]\n\nОпции:\n")
		fs.PrintDefaults()
		fmt.Fprintf(out, "\nПеременная окружения %s тоже задаёт путь к config.json (флаг --config важнее).\n", envConfigPath)
	}
	if err := fs.Parse(os.Args[1:]); err != nil {
		return opts // unreachable with ExitOnError
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(fs.Output(), "Лишние аргументы: %s\n\n", strings.Join(fs.Args(), " "))
		fs.Usage()
		os.Exit(2)
	}
	return opts
}

func run(ctx context.Context, opts options, logger *log.Logger) error {
	cfgPath, err := findConfigPath(opts.configPath)
	if err != nil {
		return err
	}
	cfg, raw, err := config.Load(cfgPath)
	if err != nil {
		return err
	}

	if cfg.ClientID == config.PlaceholderClientID {
		if !opts.dryRun {
			return fmt.Errorf("в %s указан client_id из примера (%s). Создайте приложение на https://discord.com/developers/applications и впишите его Application ID", cfgPath, config.PlaceholderClientID)
		}
		logger.Print("Внимание: client_id пока равен примеру — для реального запуска замените его на Application ID.")
	}

	if opts.dryRun {
		return runDryRun(ctx, opts, cfg, cfgPath, raw, logger)
	}
	if opts.once {
		gen := generator.New(cfg.Activity, newSeed())
		return sendOnce(ctx, opts, cfg, gen, logger)
	}
	return runLive(ctx, opts, cfg, cfgPath, raw, logger)
}

// findConfigPath resolves the configuration file location. An explicit flag or
// environment variable is used as-is; otherwise config.json is searched next
// to the executable, in the working directory and in the user config dir.
func findConfigPath(flagPath string) (string, error) {
	if flagPath != "" {
		abs, err := filepath.Abs(flagPath)
		if err != nil {
			return "", err
		}
		fi, err := os.Stat(abs)
		if err != nil || fi.IsDir() {
			return "", fmt.Errorf("файл конфигурации не найден: %s", flagPath)
		}
		return abs, nil
	}
	if envPath := os.Getenv(envConfigPath); envPath != "" {
		abs, err := filepath.Abs(envPath)
		if err != nil {
			return "", err
		}
		fi, err := os.Stat(abs)
		if err != nil || fi.IsDir() {
			return "", fmt.Errorf("файл конфигурации из %s не найден: %s", envConfigPath, envPath)
		}
		return abs, nil
	}

	var candidates []string
	seen := make(map[string]bool)
	add := func(p string) {
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			candidates = append(candidates, p)
		}
	}

	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		add(filepath.Join(filepath.Dir(exe), "config.json"))
	}
	if wd, err := os.Getwd(); err == nil {
		add(filepath.Join(wd, "config.json"))
	}
	if dir, err := os.UserConfigDir(); err == nil {
		add(filepath.Join(dir, "bloodthorn-presence", "config.json"))
	}

	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}

	return "", fmt.Errorf("config.json не найден. Поиск выполнялся здесь:\n  - %s\nСкопируйте config.example.json в config.json рядом с программой и укажите client_id (или передайте путь через --config)",
		strings.Join(candidates, "\n  - "))
}

// configWatcher polls the configuration file every configCheckInterval and
// reports changes. An invalid new file is logged once and ignored, so the
// program keeps running with the last valid configuration.
type configWatcher struct {
	path    string
	modTime time.Time
	size    int64
	hash    [32]byte
	lastErr string
}

func newConfigWatcher(path string, raw []byte) *configWatcher {
	w := &configWatcher{path: path, hash: sha256.Sum256(raw)}
	if fi, err := os.Stat(path); err == nil {
		w.modTime = fi.ModTime()
		w.size = fi.Size()
	}
	return w
}

func (w *configWatcher) check() (newCfg *config.Config, changed bool, logMsg string) {
	fi, err := os.Stat(w.path)
	if err != nil {
		msg := fmt.Sprintf("Не удалось проверить %s: %v", w.path, err)
		if msg == w.lastErr {
			return nil, false, ""
		}
		w.lastErr = msg
		return nil, false, msg
	}
	if fi.IsDir() {
		msg := fmt.Sprintf("%s является каталогом, а не файлом", w.path)
		if msg == w.lastErr {
			return nil, false, ""
		}
		w.lastErr = msg
		return nil, false, msg
	}
	if fi.ModTime().Equal(w.modTime) && fi.Size() == w.size {
		return nil, false, ""
	}

	raw, err := os.ReadFile(w.path)
	if err != nil {
		msg := fmt.Sprintf("Не удалось прочитать %s: %v", w.path, err)
		if msg == w.lastErr {
			return nil, false, ""
		}
		w.lastErr = msg
		return nil, false, msg
	}
	// Remember the new stat values even when the content turns out to be
	// invalid, so the same broken file is not re-parsed every two seconds.
	w.modTime = fi.ModTime()
	w.size = fi.Size()

	h := sha256.Sum256(raw)
	if h == w.hash {
		w.lastErr = ""
		return nil, false, ""
	}
	newCfg, err = config.Parse(raw)
	if err != nil {
		msg := fmt.Sprintf("Новая конфигурация %s не применена, продолжаю со старой:\n%v", w.path, err)
		if msg == w.lastErr {
			return nil, false, ""
		}
		w.lastErr = msg
		return nil, false, msg
	}
	w.hash = h
	w.lastErr = ""
	return newCfg, true, ""
}

func logStartup(logger *log.Logger, cfg *config.Config, eff time.Duration) {
	logger.Printf("Bloodthorn Presence %s", version)
	base := time.Duration(cfg.IntervalMS) * time.Millisecond
	rl := cfg.RateLimit
	if !rl.Enabled {
		logger.Printf("Интервал отправки: %s (rate_limit выключен)", eff)
		if eff < 2*time.Second {
			logger.Print("Внимание: интервал меньше 2 с при выключенном rate_limit — Discord может ограничить обновления (5010 / 4002).")
		}
		return
	}
	if eff > base {
		logger.Printf("Интервал отправки: %s (interval_ms=%d; ограничение Discord: не более %d обновлений за %d с)",
			eff, cfg.IntervalMS, rl.MaxUpdates, rl.WindowSeconds)
	} else {
		logger.Printf("Интервал отправки: %s", eff)
	}
}

func runDryRun(ctx context.Context, opts options, cfg *config.Config, cfgPath string, raw []byte, logger *log.Logger) error {
	gen := generator.New(cfg.Activity, newSeed())
	eff := cfg.EffectiveInterval()

	if opts.once {
		res := gen.Next()
		out, err := jsonx.Marshal(res.Activity)
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	}

	logStartup(logger, cfg, eff)
	watcher := newConfigWatcher(cfgPath, raw)

	emit := func() error {
		res := gen.Next()
		out, err := jsonx.Marshal(res.Activity)
		if err != nil {
			return err
		}
		out = append(out, '\n')
		if _, err := os.Stdout.Write(out); err != nil {
			return err
		}
		gen.Commit(res)
		return nil
	}

	if err := emit(); err != nil {
		return err
	}

	timer := time.NewTimer(eff)
	defer timer.Stop()
	cfgTicker := time.NewTicker(configCheckInterval)
	defer cfgTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
			if err := emit(); err != nil {
				return err
			}
			timer.Reset(eff)
		case <-cfgTicker.C:
			newCfg, changed, msg := watcher.check()
			if msg != "" {
				logger.Print(msg)
			}
			if changed {
				cfg = newCfg
				gen.Update(cfg.Activity)
				eff = cfg.EffectiveInterval()
				logger.Printf("Конфигурация перезагружена: интервал отправки %s", eff)
				resetTimer(timer, eff)
			}
		}
	}
}

func sendOnce(ctx context.Context, opts options, cfg *config.Config, gen *generator.Generator, logger *log.Logger) error {
	client, path, err := rpc.Open(ctx, rpc.Candidates(cfg.IPCPath), cfg.ClientID, rpc.DefaultDialTimeout, rpc.DefaultHandshakeTimeout)
	if err != nil {
		return describeRPCError(err)
	}
	defer client.Close()
	logger.Printf("Подключено к Discord (%s)", path)

	res := gen.Next()
	if opts.verbose {
		if payload, err := jsonx.Marshal(res.Activity); err == nil {
			logger.Printf("SET_ACTIVITY → %s", payload)
		}
	}

	sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if err := client.SetActivity(sendCtx, res.Activity, sendTimeout); err != nil {
		return describeRPCError(err)
	}
	gen.Commit(res)
	logger.Print("Активность отправлена.")
	return nil
}

func runLive(ctx context.Context, opts options, cfg *config.Config, cfgPath string, raw []byte, logger *log.Logger) error {
	gen := generator.New(cfg.Activity, newSeed())
	watcher := newConfigWatcher(cfgPath, raw)
	eff := cfg.EffectiveInterval()
	logStartup(logger, cfg, eff)

	var (
		client        *rpc.Client
		nextConnectAt time.Time
		nextSendAt    time.Time
		lastSendAt    time.Time
		pauseUntil    time.Time
		backoffIdx    int
		lastConnLog   string
		lastSendErr   string
	)

	backoffSteps := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second}
	nextBackoff := func() time.Duration {
		if backoffIdx >= len(backoffSteps) {
			return backoffSteps[len(backoffSteps)-1]
		}
		d := backoffSteps[backoffIdx]
		if backoffIdx < len(backoffSteps)-1 {
			backoffIdx++
		}
		return d
	}
	resetBackoff := func() {
		backoffIdx = 0
		lastConnLog = ""
	}
	rateLimitPause := func() time.Duration {
		return time.Duration(cfg.RateLimit.PauseSeconds) * time.Second
	}

	applyReload := func() {
		newCfg, changed, msg := watcher.check()
		if msg != "" {
			logger.Print(msg)
		}
		if !changed {
			return
		}
		if newCfg.ClientID == config.PlaceholderClientID {
			logger.Printf("Новая конфигурация %s не применена: client_id равен значению из примера (%s)", cfgPath, config.PlaceholderClientID)
			return
		}

		old := cfg
		cfg = newCfg
		gen.Update(cfg.Activity)
		eff = cfg.EffectiveInterval()
		logger.Printf("Конфигурация перезагружена: интервал отправки %s", eff)

		now := time.Now()
		if client != nil {
			cand := now
			if !lastSendAt.IsZero() {
				if next := lastSendAt.Add(eff); next.After(cand) {
					cand = next
				}
			}
			if pauseUntil.After(cand) {
				cand = pauseUntil
			}
			nextSendAt = cand
		}

		if cfg.ClientID != old.ClientID || cfg.IPCPath != old.IPCPath {
			if client != nil {
				// Best-effort clear of the old presence before switching apps.
				clearCtx, cancel := context.WithTimeout(context.Background(), clearTimeout)
				_ = client.SetActivity(clearCtx, nil, clearTimeout)
				cancel()
				client.Close()
				client = nil
				logger.Print("client_id или ipc_path изменён — переподключаюсь к Discord")
			}
			resetBackoff()
			nextConnectAt = now
			if pauseUntil.After(nextConnectAt) {
				nextConnectAt = pauseUntil
			}
		}
	}

	waitTimer := time.NewTimer(time.Hour)
	if !waitTimer.Stop() {
		<-waitTimer.C
	}
	defer waitTimer.Stop()
	cfgTicker := time.NewTicker(configCheckInterval)
	defer cfgTicker.Stop()

loop:
	for {
		// 1. Detect a connection that ended while we were idle.
		if client != nil {
			select {
			case <-client.Done():
				connErr := client.Err()
				client.Close()
				client = nil
				if rpc.IsRateLimited(connErr) {
					pause := rateLimitPause()
					pauseUntil = time.Now().Add(pause)
					nextConnectAt = pauseUntil
					logger.Printf("Discord ограничил частоту обновлений (close 4002). Пауза %s, затем переподключение.", pause)
				} else {
					logger.Printf("Соединение с Discord потеряно (%v). Переподключение...", describeRPCError(connErr))
					nextConnectAt = time.Now().Add(nextBackoff())
				}
			default:
			}
		}

		// 2. Connect when disconnected and the retry time has come.
		now := time.Now()
		if client == nil && !now.Before(nextConnectAt) && !now.Before(pauseUntil) {
			c, path, err := rpc.Open(ctx, rpc.Candidates(cfg.IPCPath), cfg.ClientID, rpc.DefaultDialTimeout, rpc.DefaultHandshakeTimeout)
			if ctx.Err() != nil {
				break loop
			}
			if err != nil {
				now = time.Now()
				if rpc.IsRateLimited(err) {
					pause := rateLimitPause()
					pauseUntil = now.Add(pause)
					nextConnectAt = pauseUntil
					msg := fmt.Sprintf("Discord ограничил частоту (close 4002 при подключении). Пауза %s.", pause)
					if msg != lastConnLog {
						logger.Print(msg)
						lastConnLog = msg
					}
				} else {
					msg := fmt.Sprintf("Не удалось подключиться к Discord: %v", describeRPCError(err))
					if msg != lastConnLog {
						logger.Printf("%s. Повторяю попытки в фоне.", msg)
						lastConnLog = msg
					}
					nextConnectAt = now.Add(nextBackoff())
				}
			} else {
				client = c
				resetBackoff()
				logger.Printf("Подключено к Discord (%s)", path)
				if pauseUntil.After(now) {
					nextSendAt = pauseUntil
				} else {
					nextSendAt = now
				}
			}
		}

		// 3. Send the next generated activity when it is due.
		now = time.Now()
		if client != nil && !now.Before(nextSendAt) && !now.Before(pauseUntil) {
			res := gen.Next()
			if opts.verbose {
				if payload, err := jsonx.Marshal(res.Activity); err == nil {
					logger.Printf("SET_ACTIVITY → %s", payload)
				}
			}
			sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
			err := client.SetActivity(sendCtx, res.Activity, sendTimeout)
			cancel()
			if ctx.Err() != nil {
				break loop
			}
			now = time.Now()

			var rpcErr *rpc.RPCError
			switch {
			case err == nil:
				gen.Commit(res)
				lastSendAt = now
				nextSendAt = now.Add(eff)
				lastSendErr = ""
			case rpc.IsRateLimited(err):
				pause := rateLimitPause()
				pauseUntil = now.Add(pause)
				nextSendAt = pauseUntil
				// Если Discord закрыл соединение (close 4002), переподключаемся
				// после паузы. Иначе (ERROR 5010) соединение остаётся живым.
				var closeErr *rpc.CloseError
				if errors.As(err, &closeErr) {
					client.Close()
					client = nil
					nextConnectAt = pauseUntil
				}
				logger.Printf("Discord ограничил частоту обновлений (%v). Пауза %s, затем продолжу.", err, pause)
			case errors.As(err, &rpcErr):
				nextSendAt = now.Add(eff)
				msg := fmt.Sprintf("Discord отклонил обновление: %v", err)
				if msg != lastSendErr {
					logger.Print(msg)
					lastSendErr = msg
				}
			default:
				client.Close()
				client = nil
				logger.Printf("Соединение с Discord потеряно при отправке: %v. Переподключение...", err)
				nextConnectAt = now.Add(nextBackoff())
			}
		}

		// 4. Sleep until the next timer, config check, signal or disconnect.
		wake := now
		if client == nil {
			if nextConnectAt.After(wake) {
				wake = nextConnectAt
			}
		} else {
			if nextSendAt.After(wake) {
				wake = nextSendAt
			}
		}
		if pauseUntil.After(wake) {
			wake = pauseUntil
		}
		delay := time.Until(wake)
		if delay < 0 {
			delay = 0
		}

		if !waitTimer.Stop() {
			select {
			case <-waitTimer.C:
			default:
			}
		}
		waitTimer.Reset(delay)

		var clientDone <-chan struct{}
		if client != nil {
			clientDone = client.Done()
		}

		select {
		case <-ctx.Done():
			break loop
		case <-cfgTicker.C:
			applyReload()
		case <-waitTimer.C:
		case <-clientDone:
		}
	}

	// Graceful shutdown: try to remove the presence, then close the pipe.
	if client != nil {
		clearCtx, cancel := context.WithTimeout(context.Background(), clearTimeout)
		if err := client.SetActivity(clearCtx, nil, clearTimeout); err != nil {
			if opts.verbose {
				logger.Printf("Не удалось сбросить активность: %v", err)
			}
		} else if opts.verbose {
			logger.Print("Активность сброшена.")
		}
		cancel()
		client.Close()
	}
	logger.Print("Остановлено.")
	return nil
}

func describeRPCError(err error) error {
	if err == nil {
		return nil
	}
	var ce *rpc.CloseError
	switch {
	case rpc.IsInvalidClientID(err):
		return fmt.Errorf("%w — Discord отклонил client_id. Проверьте Application ID в config.json", err)
	case errors.As(err, &ce) && ce.Code == 4004:
		return fmt.Errorf("%w — неподдерживаемая версия RPC", err)
	case rpc.IsRateLimited(err):
		return fmt.Errorf("%w — Discord ограничил частоту обновлений", err)
	default:
		return err
	}
}

func resetTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}

func newSeed() int64 {
	var b [8]byte
	if _, err := cryptorand.Read(b[:]); err == nil {
		return int64(binary.LittleEndian.Uint64(b[:]))
	}
	return time.Now().UnixNano()
}
