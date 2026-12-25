package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRelativeTime(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ts := func(d time.Duration) *time.Time {
		v := now.Add(d)
		return &v
	}
	zero := time.Time{}
	cases := []struct {
		name   string
		t      *time.Time
		future bool
		want   string
	}{
		{"nil", nil, false, "—"},
		{"zero", &zero, false, "—"},
		{"now", ts(0), false, "сейчас"},
		{"past_seconds", ts(-42 * time.Second), false, "42 с"},
		{"future_seconds", ts(30 * time.Second), true, "30 с"},
		{"future_subsecond", ts(400 * time.Millisecond), true, "сейчас"},
		{"past_rounding", ts(-1500 * time.Millisecond), false, "2 с"},
		{"past_minutes", ts(-90 * time.Second), false, "1:30"},
		{"future_minutes", ts(125 * time.Second), true, "2:05"},
		{"past_hours", ts(-(3*time.Hour + 2*time.Minute + 5*time.Second)), false, "3:02:05"},
		{"negative_interval", ts(10 * time.Second), false, "сейчас"},
	}
	for _, tc := range cases {
		if got := relativeTime(tc.t, now, tc.future); got != tc.want {
			t.Errorf("%s: relativeTime = %q, ожидалось %q", tc.name, got, tc.want)
		}
	}
}

func TestStatusLine(t *testing.T) {
	st := Status{Connected: true, Profile: "main"}
	if got, want := statusLine(st), "Discord: подключён · работает · профиль: main"; got != want {
		t.Errorf("statusLine = %q, ожидалось %q", got, want)
	}
	st = Status{Connected: false, Paused: true, Profile: "work"}
	if got, want := statusLine(st), "Discord: нет · пауза · профиль: work"; got != want {
		t.Errorf("statusLine = %q, ожидалось %q", got, want)
	}
	st = Status{Connected: false}
	if got, want := statusLine(st), "Discord: нет · работает"; got != want {
		t.Errorf("statusLine без профиля = %q, ожидалось %q", got, want)
	}
}

func TestCompactStatus(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	last := now.Add(-5 * time.Second)
	next := now.Add(30 * time.Second)

	st := Status{
		Connected:           true,
		Profile:             "main",
		EffectiveIntervalMS: 3000,
		LastSendAt:          &last,
		NextSendAt:          &next,
	}
	if got, want := compactStatus(st, now),
		"Подключено · отправлено 5 с назад · следующий тик через 30 с · профиль: main"; got != want {
		t.Errorf("compactStatus = %q, ожидалось %q", got, want)
	}

	st.Paused = true
	st.ShuffleBag = true
	st.Profile = "work"
	if got, want := compactStatus(st, now),
		"Пауза · интервал 3s · профиль: work · shuffle bag"; got != want {
		t.Errorf("compactStatus paused = %q, ожидалось %q", got, want)
	}

	st = Status{
		Connected:           false,
		Profile:             "main",
		EffectiveIntervalMS: 1500,
		LastSendAt:          &last,
		NextSendAt:          &next,
	}
	if got, want := compactStatus(st, now), "Нет Discord · профиль: main"; got != want {
		t.Errorf("compactStatus offline = %q, ожидалось %q", got, want)
	}

	st = Status{Connected: true, Profile: "main", EffectiveIntervalMS: 5000}
	if got, want := compactStatus(st, now), "Подключено · профиль: main"; got != want {
		t.Errorf("compactStatus без дат = %q, ожидалось %q", got, want)
	}
}

func TestDecodeStatus(t *testing.T) {
	if _, err := decodeStatus(Response{Error: "boom"}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("ошибка ответа не проброшена: %v", err)
	}
	if _, err := decodeStatus(Response{}); err == nil {
		t.Error("ожидалась ошибка для пустого ответа")
	}
	if _, err := decodeStatus(Response{OK: true, Data: []byte("{bad")}); err == nil {
		t.Error("ожидалась ошибка для битого JSON")
	}
	raw, _ := json.Marshal(Status{Profile: "work", Texts: []string{"a"}, Connected: true})
	st, err := decodeStatus(Response{OK: true, Data: raw})
	if err != nil {
		t.Fatalf("decodeStatus: %v", err)
	}
	if st.Profile != "work" || !st.Connected || len(st.Texts) != 1 {
		t.Errorf("декодирован неожиданный статус: %+v", st)
	}
	if _, err := decodeStatusData([]byte("{bad")); err == nil {
		t.Error("decodeStatusData должен вернуть ошибку")
	}
	if st, err := decodeStatusData(raw); err != nil || st.Profile != "work" {
		t.Errorf("decodeStatusData = %+v, %v", st, err)
	}
}

func TestFormatStatus(t *testing.T) {
	now := time.Now()
	last := now.Add(-10 * time.Second)
	next := now.Add(25 * time.Second)
	pauseUntil := now.Add(45 * time.Second)
	st := Status{
		Version:             "v1.2.3",
		PID:                 4242,
		Profile:             "work",
		Profiles:            []string{"main", "work"},
		ConfigPath:          "/home/u/.config/bloodthorn-presence/profiles/work.json",
		Connected:           true,
		DiscordPath:         "/run/user/1000/discord-ipc-0",
		Paused:              false,
		EffectiveIntervalMS: 3000,
		LastSendAt:          &last,
		NextSendAt:          &next,
		PauseUntil:          &pauseUntil,
		Sent:                12,
		LastError:           "last err",
		ConfigError:         "cfg err",
		Texts:               []string{"a", "b"},
		TextFields:          []string{"details", "state"},
		ShuffleBag:          true,
		LogFile:             "/tmp/bp.log",
		BackupAvailable:     true,
	}
	got := formatStatus(st)
	for _, want := range []string{
		"Bloodthorn Presence v1.2.3 (PID 4242)",
		"Профиль: work (доступны: main, work)",
		"Конфигурация: /home/u/.config/bloodthorn-presence/profiles/work.json",
		"Discord: подключён (/run/user/1000/discord-ipc-0)",
		"Состояние: работает",
		"Интервал: 3s",
		"Отправлено: 12",
		"Следующая отправка: через",
		"Пауза после ограничения Discord: ещё",
		"Последняя ошибка: last err",
		"Ошибка конфигурации: cfg err",
		"Лог-файл: /tmp/bp.log",
		"Shuffle bag: true; полей текста: details, state; текстов в пуле: 2",
		"Резервная копия: true",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("formatStatus не содержит %q:\n%s", want, got)
		}
	}

	st2 := Status{Version: "dev", Profile: "main", Paused: true, Connected: false}
	got2 := formatStatus(st2)
	for _, want := range []string{"Discord: не подключён", "Состояние: пауза", "Следующая отправка"} {
		if want == "Следующая отправка" {
			if strings.Contains(got2, want) {
				t.Errorf("на паузе не должно быть строки следующей отправки:\n%s", got2)
			}
			continue
		}
		if !strings.Contains(got2, want) {
			t.Errorf("formatStatus не содержит %q:\n%s", want, got2)
		}
	}
}
