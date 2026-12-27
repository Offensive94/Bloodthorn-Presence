package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const validConfigJSON = `{"client_id":"123456789012345678","activity":{"texts":["a"]}}`

func writeFileAt(t *testing.T, path, content string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("запись %s: %v", path, err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatalf("Chtimes %s: %v", path, err)
	}
}

func TestConfigWatcherHotReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	base := time.Now().Add(-time.Minute).Truncate(time.Second)
	writeFileAt(t, path, validConfigJSON, base)

	w := newConfigWatcher(path, []byte(validConfigJSON))

	// Без изменений — тишина.
	if res := w.check(); res.cfg != nil || res.changed || res.restored || res.logMsg != "" {
		t.Fatalf("без изменений: %+v", res)
	}

	// Некорректный файл: изменение не применяется, ошибка сообщается один раз.
	writeFileAt(t, path, `{"client_id":"плохо","activity":{"texts":["a"]}}`, base.Add(time.Second))
	res := w.check()
	if res.cfg != nil || res.changed {
		t.Fatalf("битый конфиг не должен применяться: %+v", res)
	}
	if !strings.Contains(res.logMsg, "не применена") || !strings.Contains(res.logMsg, "client_id") {
		t.Fatalf("неожиданное сообщение о битом конфиге: %q", res.logMsg)
	}
	if res := w.check(); res.changed || res.logMsg != "" {
		t.Fatalf("одна и та же ошибка не должна повторяться: %+v", res)
	}

	// Тот же битый конфиг, но с другим mtime: содержимое не изменилось — тишина.
	writeFileAt(t, path, `{"client_id":"плохо","activity":{"texts":["a"]}}`, base.Add(2*time.Second))
	if res := w.check(); res.changed || res.logMsg != "" {
		t.Fatalf("то же содержимое не должно считаться изменением: %+v", res)
	}

	// Исправленный конфиг применяется.
	fixed := `{"client_id":"123456789012345678","interval_ms":3000,"activity":{"texts":["b","c"]}}`
	writeFileAt(t, path, fixed, base.Add(3*time.Second))
	res = w.check()
	if !res.changed || res.logMsg != "" {
		t.Fatalf("исправленный конфиг должен примениться: %+v", res)
	}
	if res.cfg == nil || res.cfg.IntervalMS != 3000 || len(res.cfg.Activity.Texts) != 2 {
		t.Fatalf("получен неожиданный конфиг: %+v", res.cfg)
	}

	// Повторное касание файла без изменения содержимого ничего не меняет.
	writeFileAt(t, path, fixed, base.Add(4*time.Second))
	if res := w.check(); res.cfg != nil || res.changed || res.restored || res.logMsg != "" {
		t.Fatalf("касание без изменения содержимого: %+v", res)
	}

	// Удалённый файл: сообщение один раз, затем тишина.
	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if res := w.check(); res.changed || res.logMsg == "" || !strings.Contains(res.logMsg, "Не удалось проверить") {
		t.Fatalf("удалённый файл: %+v", res)
	}
	if res := w.check(); res.changed || res.logMsg != "" {
		t.Fatalf("повторное сообщение об удалённом файле: %+v", res)
	}

	// Файл вернулся с прежним содержимым — это не изменение конфигурации,
	// но ошибка должна быть снята.
	writeFileAt(t, path, fixed, base.Add(5*time.Second))
	if res := w.check(); res.cfg != nil || res.changed || !res.restored || res.logMsg != "" {
		t.Fatalf("возврат прежнего содержимого: %+v", res)
	}

	// Возврат к последней удачной версии после битого файла тоже помечается
	// как restored (нужно, чтобы GUI сбросил устаревший ConfigError).
	if err := os.WriteFile(path, []byte(validConfigJSON), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	w = newConfigWatcher(path, []byte(validConfigJSON))
	writeFileAt(t, path, `{"client_id":"плохо"}`, base.Add(6*time.Second))
	if res := w.check(); res.logMsg == "" {
		t.Fatalf("ожидалось сообщение о битом конфиге: %+v", res)
	}
	writeFileAt(t, path, validConfigJSON, base.Add(7*time.Second))
	if res := w.check(); res.cfg != nil || res.changed || !res.restored || res.logMsg != "" {
		t.Fatalf("ожидалось восстановление после битого файла: %+v", res)
	}
}

func TestFindConfigPath(t *testing.T) {
	dir := t.TempDir()
	wdDir := filepath.Join(dir, "work")
	xdgDir := filepath.Join(dir, "config-home")
	if err := os.MkdirAll(wdDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.MkdirAll(xdgDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	t.Setenv(envConfigPath, "")
	if runtime.GOOS == "windows" {
		t.Setenv("AppData", xdgDir)
	} else {
		t.Setenv("XDG_CONFIG_HOME", xdgDir)
	}
	t.Chdir(wdDir)

	userConfig := filepath.Join(xdgDir, "bloodthorn-presence", "config.json")
	wantUserConfig, err := filepath.Abs(userConfig)
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(userConfig), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	writeFileAt(t, userConfig, validConfigJSON, time.Now())

	// 1. Только пользовательский конфиг.
	got, err := findConfigPath("")
	if err != nil {
		t.Fatalf("findConfigPath без файлов в cwd: %v", err)
	}
	if got != wantUserConfig {
		t.Errorf("найден %q, ожидалось %q", got, wantUserConfig)
	}

	// 2. config.json в текущей папке важнее пользовательского.
	wdConfig := filepath.Join(wdDir, "config.json")
	writeFileAt(t, wdConfig, validConfigJSON, time.Now())
	got, err = findConfigPath("")
	if err != nil {
		t.Fatalf("findConfigPath с файлом в cwd: %v", err)
	}
	if want, _ := filepath.Abs(wdConfig); got != want {
		t.Errorf("найден %q, ожидалось %q", got, want)
	}

	// 3. Переменная окружения важнее поиска по папкам.
	envDir := filepath.Join(dir, "env")
	if err := os.MkdirAll(envDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	envConfig := filepath.Join(envDir, "custom.json")
	writeFileAt(t, envConfig, validConfigJSON, time.Now())
	t.Setenv(envConfigPath, envConfig)
	got, err = findConfigPath("")
	if err != nil {
		t.Fatalf("findConfigPath с env: %v", err)
	}
	if want, _ := filepath.Abs(envConfig); got != want {
		t.Errorf("найден %q, ожидалось %q", got, want)
	}

	// 4. Флаг --config важнее переменной окружения.
	flagConfig := filepath.Join(envDir, "flag.json")
	writeFileAt(t, flagConfig, validConfigJSON, time.Now())
	got, err = findConfigPath(flagConfig)
	if err != nil {
		t.Fatalf("findConfigPath с флагом: %v", err)
	}
	if want, _ := filepath.Abs(flagConfig); got != want {
		t.Errorf("найден %q, ожидалось %q", got, want)
	}

	// 5. Несуществующий файл из флага — понятная ошибка.
	if _, err := findConfigPath(filepath.Join(envDir, "nope.json")); err == nil || !strings.Contains(err.Error(), "не найден") {
		t.Errorf("для несуществующего файла получена ошибка %v", err)
	}

	// 6. Несуществующий файл из переменной окружения — ошибка с именем переменной.
	t.Setenv(envConfigPath, filepath.Join(envDir, "nope.json"))
	if _, err := findConfigPath(""); err == nil || !strings.Contains(err.Error(), envConfigPath) {
		t.Errorf("для несуществующего файла из env получена ошибка %v", err)
	}

	// 7. Каталог вместо файла не принимается.
	t.Setenv(envConfigPath, "")
	if _, err := findConfigPath(envDir); err == nil {
		t.Error("каталог не должен приниматься за файл конфигурации")
	}
}

func TestFindConfigPathNotFound(t *testing.T) {
	dir := t.TempDir()
	wdDir := filepath.Join(dir, "empty-work")
	xdgDir := filepath.Join(dir, "empty-config-home")
	if err := os.MkdirAll(wdDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.MkdirAll(xdgDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	t.Setenv(envConfigPath, "")
	if runtime.GOOS == "windows" {
		t.Setenv("AppData", xdgDir)
	} else {
		t.Setenv("XDG_CONFIG_HOME", xdgDir)
	}
	t.Chdir(wdDir)

	_, err := findConfigPath("")
	if err == nil {
		t.Fatal("ожидалась ошибка: config.json нигде нет")
	}
	msg := err.Error()
	for _, want := range []string{"config.json не найден", wdDir, filepath.Join(xdgDir, "bloodthorn-presence", "config.json")} {
		if !strings.Contains(msg, want) && !strings.Contains(strings.ToLower(msg), strings.ToLower(want)) {
			t.Errorf("ошибка %q не содержит %q", msg, want)
		}
	}
}
