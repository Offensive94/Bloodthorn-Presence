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
	if cfg, changed, msg := w.check(); cfg != nil || changed || msg != "" {
		t.Fatalf("без изменений: cfg=%v changed=%v msg=%q", cfg, changed, msg)
	}

	// Некорректный файл: изменение не применяется, ошибка сообщается один раз.
	writeFileAt(t, path, `{"client_id":"плохо","activity":{"texts":["a"]}}`, base.Add(time.Second))
	cfg, changed, msg := w.check()
	if cfg != nil || changed {
		t.Fatalf("битый конфиг не должен применяться: cfg=%v changed=%v", cfg, changed)
	}
	if !strings.Contains(msg, "не применена") || !strings.Contains(msg, "client_id") {
		t.Fatalf("неожиданное сообщение о битом конфиге: %q", msg)
	}
	if _, changed, msg := w.check(); changed || msg != "" {
		t.Fatalf("одна и та же ошибка не должна повторяться: changed=%v msg=%q", changed, msg)
	}

	// Тот же битый конфиг, но с другим mtime: содержимое не изменилось — тишина.
	writeFileAt(t, path, `{"client_id":"плохо","activity":{"texts":["a"]}}`, base.Add(2*time.Second))
	if _, changed, msg := w.check(); changed || msg != "" {
		t.Fatalf("то же содержимое не должно считаться изменением: changed=%v msg=%q", changed, msg)
	}

	// Исправленный конфиг применяется.
	fixed := `{"client_id":"123456789012345678","interval_ms":3000,"activity":{"texts":["b","c"]}}`
	writeFileAt(t, path, fixed, base.Add(3*time.Second))
	cfg, changed, msg = w.check()
	if !changed || msg != "" {
		t.Fatalf("исправленный конфиг должен примениться: changed=%v msg=%q", changed, msg)
	}
	if cfg == nil || cfg.IntervalMS != 3000 || len(cfg.Activity.Texts) != 2 {
		t.Fatalf("получен неожиданный конфиг: %+v", cfg)
	}

	// Повторное касание файла без изменения содержимого ничего не меняет.
	writeFileAt(t, path, fixed, base.Add(4*time.Second))
	if cfg, changed, msg := w.check(); cfg != nil || changed || msg != "" {
		t.Fatalf("касание без изменения содержимого: cfg=%v changed=%v msg=%q", cfg, changed, msg)
	}

	// Удалённый файл: сообщение один раз, затем тишина.
	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, changed, msg := w.check(); changed || msg == "" || !strings.Contains(msg, "Не удалось проверить") {
		t.Fatalf("удалённый файл: changed=%v msg=%q", changed, msg)
	}
	if _, changed, msg := w.check(); changed || msg != "" {
		t.Fatalf("повторное сообщение об удалённом файле: changed=%v msg=%q", changed, msg)
	}

	// Файл вернулся с прежним содержимым — это не изменение конфигурации.
	writeFileAt(t, path, fixed, base.Add(5*time.Second))
	if cfg, changed, msg := w.check(); cfg != nil || changed || msg != "" {
		t.Fatalf("возврат прежнего содержимого: cfg=%v changed=%v msg=%q", cfg, changed, msg)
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
