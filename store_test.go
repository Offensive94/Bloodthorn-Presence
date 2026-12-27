package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAtomicWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.json")
	if err := atomicWriteFile(path, []byte("first"), 0o640); err != nil {
		t.Fatalf("atomicWriteFile: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "first" {
		t.Fatalf("после записи получено %q (err=%v)", got, err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o640 {
		t.Errorf("права %o, ожидалось 640", fi.Mode().Perm())
	}

	// Existing file permissions are preserved on overwrite.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatalf("Chmod: %v", err)
		}
	}
	if err := atomicWriteFile(path, []byte("second"), 0o644); err != nil {
		t.Fatalf("atomicWriteFile overwrite: %v", err)
	}
	got, _ = os.ReadFile(path)
	if string(got) != "second" {
		t.Fatalf("после перезаписи получено %q", got)
	}
	if runtime.GOOS != "windows" {
		fi, _ = os.Stat(path)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("права после перезаписи %o, ожидалось 600", fi.Mode().Perm())
		}
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".bloodthorn-") {
			t.Errorf("остался временный файл %s", e.Name())
		}
	}
}

func TestWithTexts(t *testing.T) {
	raw := []byte(`{
  "client_id": "111111111111111111",
  "interval_ms": 3000,
  "custom": {"keep": [1, 2, 3]},
  "activity": {
    "text_fields": ["details", "state"],
    "texts": ["one", "two"],
    "timestamps": {"mode": "elapsed", "elapsed_minutes": [1, 10]}
  }
}`)
	out, err := withTexts(raw, func(texts []string) ([]string, error) {
		if len(texts) != 2 || texts[0] != "one" || texts[1] != "two" {
			t.Fatalf("неожиданный исходный пул: %v", texts)
		}
		return append(texts, "three"), nil
	})
	if err != nil {
		t.Fatalf("withTexts: %v", err)
	}
	var doc map[string]any
	dec := json.NewDecoder(strings.NewReader(string(out)))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("результат не является JSON: %v\n%s", err, out)
	}
	act := doc["activity"].(map[string]any)
	texts := act["texts"].([]any)
	if len(texts) != 3 || texts[0] != "one" || texts[1] != "two" || texts[2] != "three" {
		t.Fatalf("пул текстов не обновлён: %v", texts)
	}
	if fields := act["text_fields"].([]any); len(fields) != 2 || fields[0] != "details" || fields[1] != "state" {
		t.Fatalf("text_fields изменены: %v", fields)
	}
	if _, ok := doc["custom"].(map[string]any); !ok {
		t.Fatalf("постороннее поле custom потеряно: %v", doc["custom"])
	}
	if doc["interval_ms"].(json.Number).String() != "3000" {
		t.Fatalf("interval_ms изменён: %v", doc["interval_ms"])
	}
	if !strings.Contains(string(out), "\n  \"activity\": {") || !strings.HasSuffix(string(out), "}\n") {
		t.Errorf("неожиданное форматирование результата:\n%s", out)
	}

	// Removing every text leaves an empty array in the JSON (validation of the
	// resulting configuration is done by the caller).
	out, err = withTexts(out, func(texts []string) ([]string, error) { return nil, nil })
	if err != nil {
		t.Fatalf("withTexts remove all: %v", err)
	}
	var doc2 map[string]any
	if err := json.Unmarshal(out, &doc2); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	texts = doc2["activity"].(map[string]any)["texts"].([]any)
	if len(texts) != 0 {
		t.Fatalf("ожидался пустой пул текстов, получено %v", texts)
	}

	// Missing activity object is created; malformed JSON and mutation errors
	// are reported.
	out, err = withTexts([]byte(`{"client_id":"111111111111111111"}`), func(texts []string) ([]string, error) {
		if len(texts) != 0 {
			t.Fatalf("ожидался пустой список, получено %v", texts)
		}
		return []string{"new"}, nil
	})
	if err != nil {
		t.Fatalf("withTexts without activity: %v", err)
	}
	if !strings.Contains(string(out), `"new"`) {
		t.Fatalf("новый текст не записан: %s", out)
	}
	if _, err := withTexts([]byte("{not json"), func([]string) ([]string, error) { return nil, nil }); err == nil {
		t.Error("ожидалась ошибка для некорректного JSON")
	}
	boom := errors.New("boom")
	if _, err := withTexts(raw, func([]string) ([]string, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Errorf("ошибка мутации потеряна: %v", err)
	}
}

func TestProfiles(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "config.json")
	if err := os.MkdirAll(filepath.Join(dir, "profiles", "sub.json"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	for _, name := range []string{"b.json", "a.json", "main.json", "заг.json", ".hidden.json", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, "profiles", name), []byte("{}"), 0o600); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
	}
	got := listProfiles(base)
	want := []string{"main", "a", "b", "заг"}
	if !sameStrings(got, want) {
		t.Errorf("listProfiles = %v, ожидалось %v", got, want)
	}

	// No profiles directory: only "main".
	if got := listProfiles(filepath.Join(dir, "missing", "config.json")); !sameStrings(got, []string{"main"}) {
		t.Errorf("listProfiles без каталога = %v", got)
	}

	if p, err := profilePath(base, ""); err != nil || p != base {
		t.Errorf("profilePath(main empty) = %q, %v", p, err)
	}
	if p, err := profilePath(base, "main"); err != nil || p != base {
		t.Errorf("profilePath(main) = %q, %v", p, err)
	}
	if p, err := profilePath(base, "work"); err != nil || p != filepath.Join(dir, "profiles", "work.json") {
		t.Errorf("profilePath(work) = %q, %v", p, err)
	}
	for _, bad := range []string{"../evil", "a/b", `a\b`, "..", ".", ".hidden", "a\nb"} {
		if _, err := profilePath(base, bad); err == nil {
			t.Errorf("profilePath(%q) должен вернуть ошибку", bad)
		}
	}
}

func setupTestConfigHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "config-home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if runtime.GOOS == "windows" {
		t.Setenv("AppData", home)
	} else {
		t.Setenv("XDG_CONFIG_HOME", home)
	}
	t.Setenv(envConfigPath, "")
	return home
}

func TestSavedProfileAndResolveInitialConfig(t *testing.T) {
	home := setupTestConfigHome(t)
	dir := t.TempDir()
	base := filepath.Join(dir, "config.json")
	mainRaw := `{"client_id":"111111111111111111","interval_ms":3000,"activity":{"texts":["main"]}}`
	if err := os.WriteFile(base, []byte(mainRaw), 0o600); err != nil {
		t.Fatalf("WriteFile base: %v", err)
	}
	profilesDir := filepath.Join(dir, "profiles")
	if err := os.MkdirAll(profilesDir, 0o755); err != nil {
		t.Fatalf("MkdirAll profiles: %v", err)
	}
	workPath := filepath.Join(profilesDir, "work.json")
	workRaw := `{"client_id":"222222222222222222","interval_ms":5000,"activity":{"texts":["work"]}}`
	if err := os.WriteFile(workPath, []byte(workRaw), 0o600); err != nil {
		t.Fatalf("WriteFile work: %v", err)
	}

	res, err := resolveInitialConfig(base, "")
	if err != nil {
		t.Fatalf("resolveInitialConfig main: %v", err)
	}
	if res.Profile != "main" || res.Path != base || res.Config.ClientID != "111111111111111111" || len(res.Warnings) != 0 {
		t.Fatalf("неожиданный основной профиль: %+v", res)
	}

	// Explicit profile flag selects it without touching state.
	res, err = resolveInitialConfig(base, "work")
	if err != nil {
		t.Fatalf("resolveInitialConfig work: %v", err)
	}
	if res.Profile != "work" || res.Path != workPath || res.Config.ClientID != "222222222222222222" {
		t.Fatalf("неожиданный профиль work: %+v", res)
	}
	if got := savedActiveProfile(base); got != "" {
		t.Errorf("resolveInitialConfig не должен сохранять профиль, сохранено %q", got)
	}

	// Saved profile is used on the next start.
	if err := saveActiveProfile(base, "work"); err != nil {
		t.Fatalf("saveActiveProfile: %v", err)
	}
	stateFile := filepath.Join(home, "bloodthorn-presence", "state.json")
	if _, err := os.Stat(stateFile); err != nil {
		t.Fatalf("state.json не создан: %v", err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(stateFile); err == nil && fi.Mode().Perm() != 0o600 {
			t.Errorf("права state.json %o, ожидалось 600", fi.Mode().Perm())
		}
	}
	if got := savedActiveProfile(base); got != "work" {
		t.Errorf("savedActiveProfile = %q, ожидалось work", got)
	}
	res, err = resolveInitialConfig(base, "")
	if err != nil {
		t.Fatalf("resolveInitialConfig saved work: %v", err)
	}
	if res.Profile != "work" || res.Path != workPath {
		t.Fatalf("сохранённый профиль не применён: %+v", res)
	}
	// Explicit "main" overrides the saved profile.
	res, err = resolveInitialConfig(base, "main")
	if err != nil || res.Profile != "main" || res.Path != base {
		t.Fatalf("явный main не переопределил сохранённый профиль: %+v, %v", res, err)
	}

	// Saving "main" clears the saved profile.
	if err := saveActiveProfile(base, "main"); err != nil {
		t.Fatalf("saveActiveProfile main: %v", err)
	}
	if got := savedActiveProfile(base); got != "" {
		t.Errorf("после выбора main сохранён профиль %q", got)
	}
	data, _ := os.ReadFile(stateFile)
	if !strings.Contains(string(data), `"active_profiles": {}`) {
		t.Errorf("state.json не очищен: %s", data)
	}

	// Missing saved profile falls back to main with a warning.
	if err := saveActiveProfile(base, "gone"); err != nil {
		t.Fatalf("saveActiveProfile gone: %v", err)
	}
	res, err = resolveInitialConfig(base, "")
	if err != nil {
		t.Fatalf("resolveInitialConfig missing saved profile: %v", err)
	}
	if res.Profile != "main" || res.Path != base || len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "gone") {
		t.Fatalf("ожидался откат к main с предупреждением: %+v", res)
	}
	if _, err := resolveInitialConfig(base, "gone"); err == nil {
		t.Error("явно указанный отсутствующий профиль должен давать ошибку")
	}

	// Broken saved profile file also falls back to main.
	brokenPath := filepath.Join(profilesDir, "broken.json")
	if err := os.WriteFile(brokenPath, []byte(`{"client_id":"bad"}`), 0o600); err != nil {
		t.Fatalf("WriteFile broken: %v", err)
	}
	if err := saveActiveProfile(base, "broken"); err != nil {
		t.Fatalf("saveActiveProfile broken: %v", err)
	}
	res, err = resolveInitialConfig(base, "")
	if err != nil {
		t.Fatalf("resolveInitialConfig broken saved profile: %v", err)
	}
	if res.Profile != "main" || len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "broken") {
		t.Fatalf("ожидался откат к main для битого профиля: %+v", res)
	}
	if _, err := resolveInitialConfig(base, "broken"); err == nil {
		t.Error("явно указанный битый профиль должен давать ошибку")
	}

	// Hand-edited state with an invalid name is ignored with a warning.
	if err := os.WriteFile(stateFile, []byte(`{"active_profiles":{"`+base+`":"../evil"}}`), 0o600); err != nil {
		t.Fatalf("WriteFile state: %v", err)
	}
	res, err = resolveInitialConfig(base, "")
	if err != nil || res.Profile != "main" || len(res.Warnings) == 0 {
		t.Fatalf("недопустимое имя из state.json не проигнорировано: %+v, %v", res, err)
	}
}

func TestBackupPathHelpers(t *testing.T) {
	if got := backupPath("/tmp/x/config.json"); got != "/tmp/x/config.json.bak" {
		t.Errorf("backupPath = %q", got)
	}
	if nowPtr(time.Time{}) != nil {
		t.Error("nowPtr(zero) должен быть nil")
	}
	ts := time.Unix(123, 0)
	p := nowPtr(ts)
	if p == nil || !p.Equal(ts) {
		t.Errorf("nowPtr = %v", p)
	}
	*p = time.Unix(456, 0)
	if !ts.Equal(time.Unix(123, 0)) {
		t.Error("nowPtr вернул указатель на исходную переменную")
	}
	if got := absOrSelf("relative/file"); got == "relative/file" {
		t.Errorf("absOrSelf не сделал путь абсолютным: %q", got)
	}
	if !errors.Is(errNoConfig, errNoConfig) {
		t.Fatal("unreachable")
	}
}
