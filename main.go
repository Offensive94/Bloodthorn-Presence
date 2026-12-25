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
	// defaultMode is "gui" for the main binary and "console" for the
	// separate console build (set via -ldflags "-X main.defaultMode=console").
	defaultMode = "gui"
)

const (
	envConfigPath       = "BLOODTHORN_PRESENCE_CONFIG"
	configCheckInterval = 2 * time.Second
	sendTimeout         = 5 * time.Second
	clearTimeout        = 1500 * time.Millisecond
)

type options struct {
	configPath  string
	profile     string
	dryRun      bool
	once        bool
	verbose     bool
	showVersion bool
	logFile     string
	headless    bool
	gui         bool

	// One-shot actions.
	initMode      bool
	initTemplate  string
	initClientID  string
	initForce     bool
	check         bool
	pretty        bool
	doctor        bool
	status        bool
	pause         bool
	resume        bool
	next          bool
	reload        bool
	stop          bool
	show          bool
	rollback      bool
	switchProfile string
	importFile    string
	exportFile    string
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
	err := dispatch(ctx, opts, logger)
	stop()
	if err != nil {
		logger.Printf("Ошибка: %v", err)
		os.Exit(1)
	}
}

func parseFlags() options {
	fs := flag.NewFlagSet("bloodthorn-presence", flag.ExitOnError)
	var opts options
	fs.StringVar(&opts.configPath, "config", "", "путь к config.json (по умолчанию: рядом с программой, в текущей папке, затем в каталоге конфигурации пользователя)")
	fs.StringVar(&opts.profile, "profile", "", "профиль из папки profiles (запуск с ним или переключение уже запущенного экземпляра)")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "не подключаться к Discord, а печатать сгенерированные активности (JSON) в stdout")
	fs.BoolVar(&opts.once, "once", false, "сгенерировать одно обновление, отправить его (или напечатать с --dry-run) и выйти")
	fs.BoolVar(&opts.verbose, "verbose", false, "подробный лог: каждая отправленная активность и ответы Discord")
	fs.StringVar(&opts.logFile, "log-file", "", "писать лог в файл с ротацией (1 МиБ × 3 файла)")
	fs.BoolVar(&opts.headless, "headless", false, "запустить без окна и трея (консольный режим)")
	fs.BoolVar(&opts.gui, "gui", false, "запустить с окном (по умолчанию для GUI-сборки)")
	fs.BoolVar(&opts.showVersion, "version", false, "показать версию и выйти")

	fs.BoolVar(&opts.initMode, "init", false, "создать config.json из шаблона и выйти (--template, --client-id, --force)")
	fs.StringVar(&opts.initTemplate, "template", "full", "шаблон для --init: minimal, full, buttons, images, streamer")
	fs.StringVar(&opts.initClientID, "client-id", "", "Application ID для --init (если не указан, останется placeholder)")
	fs.BoolVar(&opts.initForce, "force", false, "перезаписать существующий файл при --init")
	fs.BoolVar(&opts.check, "check", false, "проверить конфигурацию и выйти")
	fs.BoolVar(&opts.pretty, "pretty", false, "напечатать конфигурацию в отформатированном виде и выйти")
	fs.BoolVar(&opts.doctor, "doctor", false, "диагностика: конфигурация, Discord IPC, запущенный экземпляр, окружение")

	fs.BoolVar(&opts.status, "status", false, "показать состояние запущенного экземпляра")
	fs.BoolVar(&opts.pause, "pause", false, "приостановить обновления запущенного экземпляра")
	fs.BoolVar(&opts.resume, "resume", false, "продолжить обновления запущенного экземпляра")
	fs.BoolVar(&opts.next, "next", false, "отправить следующее обновление прямо сейчас")
	fs.BoolVar(&opts.reload, "reload", false, "перечитать конфигурацию запущенного экземпляра")
	fs.BoolVar(&opts.stop, "stop", false, "остановить запущенный экземпляр")
	fs.BoolVar(&opts.show, "show", false, "показать окно запущенного экземпляра")
	fs.BoolVar(&opts.rollback, "rollback", false, "откатить конфигурацию к резервной копии")
	fs.StringVar(&opts.switchProfile, "switch-profile", "", "переключить профиль запущенного экземпляра")
	fs.StringVar(&opts.importFile, "import", "", "импортировать конфигурацию из файла в запущенный экземпляр")
	fs.StringVar(&opts.exportFile, "export", "", "экспортировать конфигурацию запущенного экземпляра в файл (или - в stdout)")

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

// run executes the engine in the foreground (used by --dry-run, --once and
// the normal service run).
func run(ctx context.Context, opts options, logger *log.Logger) error {
	res, err := resolveInitialConfig(opts.configPath, opts.profile)
	if err != nil {
		return err
	}
	cfg := res.Config

	if cfg.ClientID == config.PlaceholderClientID {
		if !opts.dryRun {
			return fmt.Errorf("в %s указан client_id из примера (%s). Создайте приложение на https://discord.com/developers/applications и впишите его Application ID (или запустите --init --client-id ВАШ_ID)", res.Path, config.PlaceholderClientID)
		}
		logger.Print("Внимание: client_id пока равен примеру — для реального запуска замените его на Application ID.")
	}

	if opts.dryRun {
		return runDryRun(ctx, opts, cfg, res.Path, res.Raw, logger)
	}
	if opts.once {
		gen := generator.New(cfg.Activity, newSeed())
		return sendOnce(ctx, opts, cfg, gen, logger)
	}
	return runDaemon(ctx, opts, res, logger)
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

	return "", fmt.Errorf("config.json не найден. Поиск выполнялся здесь:\n  - %s\nСкопируйте config.example.json в config.json рядом с программой и укажите client_id (или передайте путь через --config, либо создайте файл через --init)",
		strings.Join(candidates, "\n  - "))
}

// configWatcher polls the configuration file every configCheckInterval and
// reports changes. An invalid new file is logged once and ignored, so the
// program keeps running with the last valid configuration.
type configWatcher struct {
	path           string
	modTime        time.Time
	size           int64
	hash           [32]byte
	lastErr        string
	lastAppliedRaw []byte
}

func newConfigWatcher(path string, raw []byte) *configWatcher {
	w := &configWatcher{path: path, hash: sha256.Sum256(raw), lastAppliedRaw: append([]byte(nil), raw...)}
	if fi, err := os.Stat(path); err == nil {
		w.modTime = fi.ModTime()
		w.size = fi.Size()
	}
	return w
}

// raw returns the content of the last successfully applied version.
func (w *configWatcher) raw() []byte {
	return append([]byte(nil), w.lastAppliedRaw...)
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
	w.lastAppliedRaw = append(w.lastAppliedRaw[:0], raw...)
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
