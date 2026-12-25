package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func decodeStatus(resp Response) (Status, error) {
	var st Status
	if !resp.OK {
		if resp.Error == "" {
			return st, fmt.Errorf("неизвестная ошибка")
		}
		return st, fmt.Errorf("%s", resp.Error)
	}
	if err := json.Unmarshal(resp.Data, &st); err != nil {
		return st, fmt.Errorf("не удалось разобрать ответ: %w", err)
	}
	return st, nil
}

func decodeStatusData(data json.RawMessage) (Status, error) {
	var st Status
	if err := json.Unmarshal(data, &st); err != nil {
		return st, err
	}
	return st, nil
}

func relativeTime(t *time.Time, now time.Time, future bool) string {
	if t == nil || t.IsZero() {
		return "—"
	}
	var d time.Duration
	if future {
		d = t.Sub(now)
	} else {
		d = now.Sub(*t)
	}
	if d < 0 {
		return "сейчас"
	}
	if d < time.Second {
		return "сейчас"
	}
	sec := int(d.Round(time.Second) / time.Second)
	if sec < 60 {
		return fmt.Sprintf("%d с", sec)
	}
	min := sec / 60
	s := sec % 60
	if min < 60 {
		return fmt.Sprintf("%d:%02d", min, s)
	}
	h := min / 60
	min %= 60
	return fmt.Sprintf("%d:%02d:%02d", h, min, s)
}

// statusLine returns a one-line Russian summary, used by the CLI.
func statusLine(st Status) string {
	parts := []string{}
	if st.Connected {
		parts = append(parts, "Discord: подключён")
	} else {
		parts = append(parts, "Discord: нет")
	}
	if st.Paused {
		parts = append(parts, "пауза")
	} else {
		parts = append(parts, "работает")
	}
	if st.Profile != "" {
		parts = append(parts, "профиль: "+st.Profile)
	}
	return strings.Join(parts, " · ")
}

// formatStatus returns a detailed human-readable status for `--status`.
func formatStatus(st Status) string {
	var b strings.Builder
	now := time.Now()
	fmt.Fprintf(&b, "Bloodthorn Presence %s (PID %d)\n", st.Version, st.PID)
	fmt.Fprintf(&b, "Профиль: %s (доступны: %s)\n", st.Profile, strings.Join(st.Profiles, ", "))
	fmt.Fprintf(&b, "Конфигурация: %s\n", st.ConfigPath)
	if st.Connected {
		fmt.Fprintf(&b, "Discord: подключён (%s)\n", st.DiscordPath)
	} else {
		b.WriteString("Discord: не подключён\n")
	}
	if st.Paused {
		b.WriteString("Состояние: пауза (активность остаётся в Discord)\n")
	} else {
		b.WriteString("Состояние: работает\n")
	}
	fmt.Fprintf(&b, "Интервал: %s\n", time.Duration(st.EffectiveIntervalMS)*time.Millisecond)
	fmt.Fprintf(&b, "Отправлено: %d (последняя: %s)\n", st.Sent, relativeTime(st.LastSendAt, now, false))
	if st.NextSendAt != nil && !st.Paused {
		fmt.Fprintf(&b, "Следующая отправка: через %s\n", relativeTime(st.NextSendAt, now, true))
	}
	if st.PauseUntil != nil && time.Now().Before(*st.PauseUntil) {
		fmt.Fprintf(&b, "Пауза после ограничения Discord: ещё %s\n", relativeTime(st.PauseUntil, now, true))
	}
	if st.LastError != "" {
		fmt.Fprintf(&b, "Последняя ошибка: %s\n", st.LastError)
	}
	if st.ConfigError != "" {
		fmt.Fprintf(&b, "Ошибка конфигурации: %s\n", st.ConfigError)
	}
	if st.LogFile != "" {
		fmt.Fprintf(&b, "Лог-файл: %s\n", st.LogFile)
	}
	fmt.Fprintf(&b, "Shuffle bag: %v; полей текста: %s; текстов в пуле: %d\n",
		st.ShuffleBag, strings.Join(st.TextFields, ", "), len(st.Texts))
	fmt.Fprintf(&b, "Резервная копия: %v\n", st.BackupAvailable)
	return strings.TrimRight(b.String(), "\n")
}

// compactStatus is the short line shown at the top of the GUI window.
func compactStatus(st Status, now time.Time) string {
	interval := time.Duration(st.EffectiveIntervalMS) * time.Millisecond
	var parts []string
	if st.Paused {
		parts = append(parts, "Пауза")
	} else if !st.Connected {
		parts = append(parts, "Нет Discord")
	} else {
		parts = append(parts, "Подключено")
	}
	if st.Paused {
		parts = append(parts, "интервал "+interval.Round(time.Second).String())
	} else {
		if st.Connected {
			if st.LastSendAt != nil {
				parts = append(parts, "отправлено "+relativeTime(st.LastSendAt, now, false)+" назад")
			}
			if st.NextSendAt != nil {
				parts = append(parts, "следующий тик через "+relativeTime(st.NextSendAt, now, true))
			}
		}
	}
	parts = append(parts, "профиль: "+st.Profile)
	if st.ShuffleBag {
		parts = append(parts, "shuffle bag")
	}
	return strings.Join(parts, " · ")
}
