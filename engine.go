package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bloodthorn-presence/internal/activity"
	"bloodthorn-presence/internal/config"
	"bloodthorn-presence/internal/generator"
	"bloodthorn-presence/internal/jsonx"
	"bloodthorn-presence/internal/rpc"
)

// Status is a snapshot of the running engine. It is returned by the "status"
// control command and used by the CLI, GUI and tray.
type Status struct {
	Version             string     `json:"version"`
	PID                 int        `json:"pid"`
	BaseConfigPath      string     `json:"base_config_path"`
	ConfigPath          string     `json:"config_path"`
	Profile             string     `json:"profile"`
	Profiles            []string   `json:"profiles"`
	ConfigError         string     `json:"config_error,omitempty"`
	Connected           bool       `json:"connected"`
	DiscordPath         string     `json:"discord_path,omitempty"`
	Paused              bool       `json:"paused"`
	EffectiveIntervalMS int64      `json:"effective_interval_ms"`
	LastSendAt          *time.Time `json:"last_send_at,omitempty"`
	NextSendAt          *time.Time `json:"next_send_at,omitempty"`
	PauseUntil          *time.Time `json:"pause_until,omitempty"`
	Sent                int64      `json:"sent"`
	LastError           string     `json:"last_error,omitempty"`
	ClientID            string     `json:"client_id"`
	Texts               []string   `json:"texts"`
	TextFields          []string   `json:"text_fields"`
	ShuffleBag          bool       `json:"shuffle_bag"`
	LogFile             string     `json:"log_file,omitempty"`
	BackupAvailable     bool       `json:"backup_available"`
}

type nextResult struct {
	Status   Status          `json:"status"`
	Activity json.RawMessage `json:"activity,omitempty"`
}

type rawConfigResult struct {
	Path    string `json:"path"`
	Profile string `json:"profile"`
	Raw     string `json:"raw"`
}

type importRequest struct {
	Raw string `json:"raw"`
}

type engineCommand struct {
	cmd   Command
	reply chan Response
}

type engine struct {
	ctx    context.Context
	cancel context.CancelFunc
	opts   options
	logger *log.Logger
	bridge *uiBridge

	cmdCh chan engineCommand
	done  chan struct{}
	once  sync.Once
}

func newEngine(ctx context.Context, cancel context.CancelFunc, opts options, logger *log.Logger, bridge *uiBridge) *engine {
	return &engine{
		ctx:    ctx,
		cancel: cancel,
		opts:   opts,
		logger: logger,
		bridge: bridge,
		cmdCh:  make(chan engineCommand, 32),
		done:   make(chan struct{}),
	}
}

func (e *engine) start(res *resolvedConfig) {
	go e.run(res)
}

func (e *engine) wait() { <-e.done }

// do sends a command to the engine loop and waits for its reply.
func (e *engine) do(cmd Command) Response {
	ec := engineCommand{cmd: cmd, reply: make(chan Response, 1)}
	select {
	case e.cmdCh <- ec:
	case <-e.done:
		return Response{Error: "программа остановлена"}
	case <-e.ctx.Done():
		return Response{Error: "программа остановлена"}
	}
	select {
	case resp := <-ec.reply:
		return resp
	case <-e.done:
		// The loop replies before it exits (e.g. for "stop"), so prefer a
		// ready reply over the shutdown signal.
		select {
		case resp := <-ec.reply:
			return resp
		default:
			return Response{Error: "программа остановлена"}
		}
	case <-e.ctx.Done():
		select {
		case resp := <-ec.reply:
			return resp
		default:
			return Response{Error: "программа остановлена"}
		}
	}
}

func okStatus(st Status) Response {
	raw, err := json.Marshal(st)
	if err != nil {
		return Response{Error: err.Error()}
	}
	return Response{OK: true, Data: raw}
}

func okJSON(v any) Response {
	raw, err := json.Marshal(v)
	if err != nil {
		return Response{Error: err.Error()}
	}
	return Response{OK: true, Data: raw}
}

func errorResponse(format string, args ...any) Response {
	return Response{Error: fmt.Sprintf(format, args...)}
}

func shortMessage(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if utf8.RuneCountInString(s) <= 350 {
		return s
	}
	r := []rune(s)
	return string(r[:350]) + "…"
}

func (e *engine) run(res *resolvedConfig) {
	defer close(e.done)

	cfg := res.Config
	basePath := res.BasePath
	activePath := res.Path
	profile := res.Profile
	lastGoodRaw := append([]byte(nil), res.Raw...)
	gen := generator.New(cfg.Activity, newSeed())
	watcher := newConfigWatcher(activePath, res.Raw)
	eff := cfg.EffectiveInterval()
	logStartup(e.logger, cfg, eff)
	for _, w := range res.Warnings {
		e.logger.Print(w)
	}
	if err := saveActiveProfile(basePath, profile); err != nil && e.opts.verbose {
		e.logger.Printf("Не удалось сохранить выбранный профиль: %v", err)
	}

	var (
		client        *rpc.Client
		discordPath   string
		nextConnectAt time.Time
		nextSendAt    time.Time
		lastSendAt    time.Time
		pauseUntil    time.Time
		backoffIdx    int
		lastConnLog   string
		lastSendErr   string
		configError   string
		paused        bool
		sent          int64
		lastError     string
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

	buildStatus := func() Status {
		backupAvailable := false
		if fi, err := os.Stat(backupPath(activePath)); err == nil && !fi.IsDir() {
			backupAvailable = true
		}
		st := Status{
			Version:             version,
			PID:                 os.Getpid(),
			BaseConfigPath:      basePath,
			ConfigPath:          activePath,
			Profile:             profile,
			Profiles:            listProfiles(basePath),
			ConfigError:         configError,
			Connected:           client != nil,
			DiscordPath:         discordPath,
			Paused:              paused,
			EffectiveIntervalMS: eff.Milliseconds(),
			LastSendAt:          nowPtr(lastSendAt),
			PauseUntil:          nowPtr(pauseUntil),
			Sent:                sent,
			LastError:           lastError,
			ClientID:            cfg.ClientID,
			Texts:               append([]string(nil), cfg.Activity.Texts...),
			TextFields:          append([]string(nil), cfg.Activity.ActiveTextFields()...),
			ShuffleBag:          cfg.Activity.ShuffleBag,
			LogFile:             e.opts.logFile,
			BackupAvailable:     backupAvailable,
		}
		if client != nil && !paused {
			st.NextSendAt = nowPtr(nextSendAt)
		}
		return st
	}

	adjustNextSend := func(now time.Time) {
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

	notifyError := func(msg string) {
		e.bridge.notify("Bloodthorn Presence", shortMessage(msg))
	}

	var applyNewConfig func(newCfg *config.Config, newRaw []byte, newPath, newProfile string, backupOld bool, logMsg string)
	applyNewConfig = func(newCfg *config.Config, newRaw []byte, newPath, newProfile string, backupOld bool, logMsg string) {
		if backupOld && activePath == newPath && len(lastGoodRaw) > 0 {
			if err := writeBackup(activePath, lastGoodRaw); err != nil {
				e.logger.Printf("Не удалось создать резервную копию %s: %v", activePath, err)
			}
		}
		old := cfg
		cfg = newCfg
		activePath = newPath
		profile = newProfile
		lastGoodRaw = append([]byte(nil), newRaw...)
		gen.Update(cfg.Activity)
		eff = cfg.EffectiveInterval()
		watcher = newConfigWatcher(activePath, newRaw)
		configError = ""
		if logMsg != "" {
			e.logger.Print(logMsg)
		}

		if cfg.ClientID != old.ClientID || cfg.IPCPath != old.IPCPath {
			if client != nil {
				// Best-effort clear of the old presence before switching apps.
				clearCtx, cancel := context.WithTimeout(context.Background(), clearTimeout)
				_ = client.SetActivity(clearCtx, nil, clearTimeout)
				cancel()
				client.Close()
				client = nil
				discordPath = ""
				e.logger.Print("client_id или ipc_path изменён — переподключаюсь к Discord")
			}
			resetBackoff()
			nextConnectAt = time.Now()
			if pauseUntil.After(nextConnectAt) {
				nextConnectAt = pauseUntil
			}
		}
		adjustNextSend(time.Now())
		if err := saveActiveProfile(basePath, profile); err != nil && e.opts.verbose {
			e.logger.Printf("Не удалось сохранить выбранный профиль: %v", err)
		}
	}

	failReload := func(msg string) {
		configError = msg
		e.logger.Print(msg)
		notifyError(msg)
	}

	reloadFromWatcher := func(force bool) error {
		if force {
			data, err := os.ReadFile(activePath)
			if err != nil {
				msg := fmt.Sprintf("Не удалось прочитать %s: %v", activePath, err)
				if msg != configError {
					failReload(msg)
				}
				return errors.New(msg)
			}
			if bytes.Equal(data, lastGoodRaw) {
				configError = ""
				return nil
			}
			newCfg, err := config.Parse(data)
			if err != nil {
				msg := fmt.Sprintf("Новая конфигурация %s не применена, продолжаю со старой:\n%v", activePath, err)
				if msg != configError {
					failReload(msg)
				}
				return err
			}
			if newCfg.ClientID == config.PlaceholderClientID {
				msg := fmt.Sprintf("Новая конфигурация %s не применена: client_id равен значению из примера (%s)", activePath, config.PlaceholderClientID)
				if msg != configError {
					failReload(msg)
				}
				return errors.New("client_id из примера")
			}
			applyNewConfig(newCfg, data, activePath, profile, true,
				fmt.Sprintf("Конфигурация перезагружена: интервал отправки %s", newCfg.EffectiveInterval()))
			return nil
		}

		res := watcher.check()
		if res.logMsg != "" {
			if res.logMsg != configError {
				failReload(res.logMsg)
			}
			return nil
		}
		if res.restored {
			configError = ""
			return nil
		}
		if !res.changed {
			return nil
		}
		newCfg := res.cfg
		if newCfg.ClientID == config.PlaceholderClientID {
			msg := fmt.Sprintf("Новая конфигурация %s не применена: client_id равен значению из примера (%s)", activePath, config.PlaceholderClientID)
			if msg != configError {
				failReload(msg)
			}
			return nil
		}
		applyNewConfig(newCfg, res.raw, activePath, profile, true,
			fmt.Sprintf("Конфигурация перезагружена: интервал отправки %s", newCfg.EffectiveInterval()))
		return nil
	}

	// sendCurrent generates and sends one activity right now. The caller has
	// already checked that the client is connected and sending is allowed.
	sendCurrent := func() (*activity.Activity, error) {
		if client == nil {
			return nil, errors.New("нет подключения к Discord")
		}
		res := gen.Next()
		if e.opts.verbose {
			if payload, err := jsonx.Marshal(res.Activity); err == nil {
				e.logger.Printf("SET_ACTIVITY → %s", payload)
			}
		}
		sendCtx, cancel := context.WithTimeout(e.ctx, sendTimeout)
		err := client.SetActivity(sendCtx, res.Activity, sendTimeout)
		cancel()
		if e.ctx.Err() != nil {
			return nil, e.ctx.Err()
		}
		now := time.Now()
		var rpcErr *rpc.RPCError
		switch {
		case err == nil:
			gen.Commit(res)
			lastSendAt = now
			nextSendAt = now.Add(eff)
			lastSendErr = ""
			lastError = ""
			sent++
			return res.Activity, nil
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
				discordPath = ""
				nextConnectAt = pauseUntil
			}
			e.logger.Printf("Discord ограничил частоту обновлений (%v). Пауза %s, затем продолжу.", err, pause)
			lastError = fmt.Sprintf("Discord ограничил частоту обновлений (%v)", err)
			return nil, errors.New(lastError)
		case errors.As(err, &rpcErr):
			nextSendAt = now.Add(eff)
			msg := fmt.Sprintf("Discord отклонил обновление: %v", err)
			if msg != lastSendErr {
				e.logger.Print(msg)
				lastSendErr = msg
			}
			lastError = msg
			return nil, errors.New(msg)
		default:
			client.Close()
			client = nil
			discordPath = ""
			msg := fmt.Sprintf("Соединение с Discord потеряно при отправке: %v", err)
			e.logger.Printf("%s. Переподключение...", msg)
			lastError = msg
			nextConnectAt = now.Add(nextBackoff())
			return nil, fmt.Errorf("%v", err)
		}
	}

	mutateActive := func(fn func(raw []byte) ([]byte, error), logMsg string) Response {
		newRaw, err := fn(lastGoodRaw)
		if err != nil {
			return Response{Error: err.Error()}
		}
		newCfg, err := config.Parse(newRaw)
		if err != nil {
			return Response{Error: err.Error()}
		}
		if newCfg.ClientID == config.PlaceholderClientID {
			return errorResponse("нельзя сохранить конфигурацию с client_id из примера (%s)", config.PlaceholderClientID)
		}
		if err := writeBackup(activePath, lastGoodRaw); err != nil {
			return errorResponse("не удалось создать резервную копию: %v", err)
		}
		if err := atomicWriteFile(activePath, newRaw, 0o644); err != nil {
			return errorResponse("не удалось сохранить конфигурацию: %v", err)
		}
		applyNewConfig(newCfg, newRaw, activePath, profile, false, logMsg)
		return okStatus(buildStatus())
	}

	switchProfile := func(name string) Response {
		name = strings.TrimSpace(name)
		if name == "" {
			return errorResponse("не указано имя профиля")
		}
		if name == profile {
			return okStatus(buildStatus())
		}
		target, err := profilePath(basePath, name)
		if err != nil {
			return Response{Error: err.Error()}
		}
		newCfg, newRaw, err := config.Load(target)
		if err != nil {
			return Response{Error: err.Error()}
		}
		if newCfg.ClientID == config.PlaceholderClientID {
			return errorResponse("в профиле %q указан client_id из примера (%s)", name, config.PlaceholderClientID)
		}
		if err := writeBackup(activePath, lastGoodRaw); err != nil && e.opts.verbose {
			e.logger.Printf("Не удалось создать резервную копию %s: %v", activePath, err)
		}
		applyNewConfig(newCfg, newRaw, target, name, false,
			fmt.Sprintf("Профиль переключён: %s (интервал отправки %s)", name, newCfg.EffectiveInterval()))
		return okStatus(buildStatus())
	}

	rollbackActive := func() Response {
		raw, err := os.ReadFile(backupPath(activePath))
		if err != nil {
			return errorResponse("резервная копия недоступна: %v", err)
		}
		newCfg, err := config.Parse(raw)
		if err != nil {
			return errorResponse("резервная копия повреждена: %v", err)
		}
		if newCfg.ClientID == config.PlaceholderClientID {
			return errorResponse("в резервной копии указан client_id из примера (%s)", config.PlaceholderClientID)
		}
		if err := atomicWriteFile(activePath, raw, 0o644); err != nil {
			return errorResponse("не удалось записать конфигурацию: %v", err)
		}
		applyNewConfig(newCfg, raw, activePath, profile, false, "Конфигурация восстановлена из резервной копии")
		return okStatus(buildStatus())
	}

	removeText := func(index int) Response {
		return mutateActive(func(raw []byte) ([]byte, error) {
			return withTexts(raw, func(texts []string) ([]string, error) {
				if index < 0 || index >= len(texts) {
					return nil, fmt.Errorf("текст с номером %d не найден", index+1)
				}
				out := append(append([]string(nil), texts[:index]...), texts[index+1:]...)
				return out, nil
			})
		}, fmt.Sprintf("Конфигурация сохранена: удалён текст №%d", index+1))
	}

	addText := func(value string) Response {
		value = strings.TrimSpace(value)
		if value == "" {
			return errorResponse("введите непустой текст")
		}
		return mutateActive(func(raw []byte) ([]byte, error) {
			return withTexts(raw, func(texts []string) ([]string, error) {
				for _, t := range texts {
					if t == value {
						return nil, fmt.Errorf("такой текст уже есть в пуле")
					}
				}
				if n := utf8.RuneCountInString(value); n > config.MaxTextRunes {
					return nil, fmt.Errorf("текст длиннее %d символов", config.MaxTextRunes)
				}
				if strings.ContainsAny(value, "\r\n") {
					return nil, fmt.Errorf("текст должен быть в одну строку")
				}
				return append(append([]string(nil), texts...), value), nil
			})
		}, "Конфигурация сохранена: пул текстов обновлён")
	}

	importRaw := func(rawText string) Response {
		parsed, err := config.Parse([]byte(rawText))
		if err != nil {
			return Response{Error: err.Error()}
		}
		if parsed.ClientID == config.PlaceholderClientID {
			return errorResponse("нельзя импортировать конфигурацию с client_id из примера (%s)", config.PlaceholderClientID)
		}
		normalized := []byte(rawText)
		if len(normalized) == 0 || normalized[len(normalized)-1] != '\n' {
			normalized = append(normalized, '\n')
		}
		return mutateActive(func([]byte) ([]byte, error) { return normalized, nil }, "Конфигурация импортирована")
	}

	handleCommand := func(ec engineCommand) (stop bool) {
		cmd := ec.cmd
		var resp Response
		switch cmd.Cmd {
		case "status":
			resp = okStatus(buildStatus())
		case "pause":
			paused = true
			e.logger.Print("Пауза: обновления приостановлены.")
			resp = okStatus(buildStatus())
		case "resume":
			if paused {
				paused = false
				nextSendAt = time.Now()
				if pauseUntil.After(nextSendAt) {
					nextSendAt = pauseUntil
				}
				e.logger.Print("Пауза снята.")
			}
			resp = okStatus(buildStatus())
		case "next":
			switch {
			case paused:
				resp = errorResponse("обновления на паузе — сначала продолжите (--resume)")
			case client == nil:
				resp = errorResponse("нет подключения к Discord")
			case time.Now().Before(pauseUntil):
				resp = errorResponse("пауза после ограничения Discord, подождите %s", time.Until(pauseUntil).Round(time.Second))
			default:
				act, err := sendCurrent()
				if err != nil {
					resp = errorResponse("не удалось отправить активность: %v", err)
				} else {
					rawAct, err := jsonx.Marshal(act)
					if err != nil {
						resp = Response{Error: err.Error()}
					} else {
						resp = okJSON(nextResult{Status: buildStatus(), Activity: rawAct})
					}
				}
			}
		case "reload":
			if err := reloadFromWatcher(true); err != nil {
				resp = Response{Error: err.Error()}
			} else {
				resp = okStatus(buildStatus())
			}
		case "rollback":
			resp = rollbackActive()
		case "switch-profile":
			resp = switchProfile(cmd.Arg)
		case "profiles":
			resp = okJSON(listProfiles(basePath))
		case "export", "config-raw":
			resp = okJSON(rawConfigResult{Path: activePath, Profile: profile, Raw: string(lastGoodRaw)})
		case "add-text":
			resp = addText(cmd.Arg)
		case "remove-text":
			idx, err := strconv.Atoi(strings.TrimSpace(cmd.Arg))
			if err != nil {
				resp = errorResponse("некорректный номер текста: %q", cmd.Arg)
			} else {
				resp = removeText(idx)
			}
		case "import":
			var req importRequest
			if err := json.Unmarshal(cmd.Data, &req); err != nil {
				resp = errorResponse("некорректные данные импорта: %v", err)
			} else {
				resp = importRaw(req.Raw)
			}
		case "stop":
			resp = Response{OK: true}
			stop = true
		default:
			resp = errorResponse("неизвестная команда %q", cmd.Cmd)
		}
		ec.reply <- resp
		return stop
	}

	// One ticker for file watching is kept for the whole run so that config
	// checks happen reliably every configCheckInterval, regardless of how
	// short the reconnect/send sleeps are.
	cfgTicker := time.NewTicker(configCheckInterval)
	defer cfgTicker.Stop()

	var stopRequested bool
loop:
	for {
		if e.ctx.Err() != nil {
			break loop
		}

		// 0. Control commands from the CLI client, GUI and tray.
		select {
		case ec := <-e.cmdCh:
			if handleCommand(ec) {
				e.cancel()
				break loop
			}
		default:
		}

		// 1. Detect a connection that ended while we were idle.
		if client != nil {
			select {
			case <-client.Done():
				connErr := client.Err()
				client.Close()
				client = nil
				discordPath = ""
				if rpc.IsRateLimited(connErr) {
					pause := rateLimitPause()
					pauseUntil = time.Now().Add(pause)
					nextConnectAt = pauseUntil
					msg := fmt.Sprintf("Discord ограничил частоту обновлений (close 4002). Пауза %s, затем переподключение.", pause)
					e.logger.Print(msg)
					lastError = msg
				} else {
					msg := fmt.Sprintf("Соединение с Discord потеряно (%v). Переподключение...", describeRPCError(connErr))
					e.logger.Print(msg)
					lastError = msg
					notifyError(msg)
					nextConnectAt = time.Now().Add(nextBackoff())
				}
			default:
			}
		}

		// 2. Connect when disconnected and the retry time has come.
		now := time.Now()
		if client == nil && !now.Before(nextConnectAt) && !now.Before(pauseUntil) {
			c, path, err := rpc.Open(e.ctx, rpc.Candidates(cfg.IPCPath), cfg.ClientID, rpc.DefaultDialTimeout, rpc.DefaultHandshakeTimeout)
			if e.ctx.Err() != nil {
				break loop
			}
			if err != nil {
				now = time.Now()
				if rpc.IsRateLimited(err) {
					pause := rateLimitPause()
					pauseUntil = now.Add(pause)
					nextConnectAt = pauseUntil
					msg := fmt.Sprintf("Discord ограничил частоту (close 4002 при подключении). Пауза %s.", pause)
					lastError = msg
					if msg != lastConnLog {
						e.logger.Print(msg)
						lastConnLog = msg
					}
				} else {
					msg := fmt.Sprintf("Не удалось подключиться к Discord: %v", describeRPCError(err))
					lastError = msg
					if msg != lastConnLog {
						e.logger.Printf("%s. Повторяю попытки в фоне.", msg)
						lastConnLog = msg
						notifyError(msg)
					}
					nextConnectAt = now.Add(nextBackoff())
				}
			} else {
				client = c
				discordPath = path
				resetBackoff()
				lastError = ""
				e.logger.Printf("Подключено к Discord (%s)", path)
				if pauseUntil.After(now) {
					nextSendAt = pauseUntil
				} else {
					nextSendAt = now
				}
			}
		}

		// 3. Send the next generated activity when it is due.
		now = time.Now()
		if client != nil && !paused && !now.Before(nextSendAt) && !now.Before(pauseUntil) {
			if _, err := sendCurrent(); err != nil && e.ctx.Err() != nil {
				break loop
			}
		}

		// 4. Sleep until the next timer, config check, signal, command or disconnect.
		now = time.Now()
		wake := now
		if client == nil {
			if nextConnectAt.After(wake) {
				wake = nextConnectAt
			}
		} else if !paused {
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
		if delay > configCheckInterval {
			delay = configCheckInterval
		}
		waitTimer := time.NewTimer(delay)

		var clientDone <-chan struct{}
		if client != nil {
			clientDone = client.Done()
		}

		select {
		case <-e.ctx.Done():
			waitTimer.Stop()
			break loop
		case <-cfgTicker.C:
			waitTimer.Stop()
			_ = reloadFromWatcher(false)
		case <-waitTimer.C:
		case <-clientDone:
			waitTimer.Stop()
		case ec := <-e.cmdCh:
			waitTimer.Stop()
			if handleCommand(ec) {
				stopRequested = true
				e.cancel()
				break loop
			}
		}
	}
	_ = stopRequested

	// Graceful shutdown: try to remove the presence, then close the pipe.
	if client != nil {
		clearCtx, cancel := context.WithTimeout(context.Background(), clearTimeout)
		if err := client.SetActivity(clearCtx, nil, clearTimeout); err != nil {
			if e.opts.verbose {
				e.logger.Printf("Не удалось сбросить активность: %v", err)
			}
		} else if e.opts.verbose {
			e.logger.Print("Активность сброшена.")
		}
		cancel()
		client.Close()
	}
	e.logger.Print("Остановлено.")
}
