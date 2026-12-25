package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bloodthorn-presence/internal/config"
)

func TestTemplatesRenderAndValidate(t *testing.T) {
	names := templateNames()
	want := []string{"buttons", "full", "images", "minimal", "streamer"}
	if !sameStrings(names, want) {
		t.Fatalf("templateNames = %v, ожидалось %v", names, want)
	}
	const customID = "999888777666555444"
	for _, name := range names {
		raw, err := renderTemplate(name, customID)
		if err != nil {
			t.Errorf("renderTemplate(%q): %v", name, err)
			continue
		}
		if !strings.Contains(string(raw), customID) {
			t.Errorf("шаблон %q: client_id не подставлен", name)
		}
		if strings.Contains(string(raw), config.PlaceholderClientID) {
			t.Errorf("шаблон %q: остался placeholder %s", name, config.PlaceholderClientID)
		}
		cfg, err := config.Parse(raw)
		if err != nil {
			t.Errorf("шаблон %q не прошёл проверку: %v", name, err)
			continue
		}
		if cfg.ClientID != customID {
			t.Errorf("шаблон %q: client_id = %q", name, cfg.ClientID)
		}
	}
	// Empty name falls back to the full template.
	raw, err := renderTemplate("", customID)
	if err != nil || !strings.Contains(string(raw), `"buttons"`) {
		t.Errorf("renderTemplate пустого имени: err=%v", err)
	}
	if _, err := renderTemplate("nope", customID); err == nil || !strings.Contains(err.Error(), "buttons") {
		t.Errorf("неизвестный шаблон: %v", err)
	}
	if _, err := renderTemplate("../full", customID); err == nil {
		t.Error("имя шаблона с разделителем пути должно отклоняться")
	}
	desc := describeTemplates()
	for _, name := range names {
		if !strings.Contains(desc, name) {
			t.Errorf("describeTemplates не упоминает %q:\n%s", name, desc)
		}
	}
	lines := strings.Split(desc, "\n")
	if len(lines) != len(names) {
		t.Errorf("describeTemplates вернул %d строк, ожидалось %d", len(lines), len(names))
	}
}

func TestRenderTemplateKeepsPlaceholder(t *testing.T) {
	raw, err := renderTemplate("minimal", config.PlaceholderClientID)
	if err != nil {
		t.Fatalf("renderTemplate: %v", err)
	}
	cfg, err := config.Parse(raw)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if cfg.ClientID != config.PlaceholderClientID {
		t.Errorf("client_id = %q", cfg.ClientID)
	}
}

func TestRunInit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	opts := options{
		configPath:   path,
		initMode:     true,
		initTemplate: "buttons",
		initClientID: "111222333444555666",
	}
	if err := runInit(opts); err != nil {
		t.Fatalf("runInit: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	cfg, err := config.Parse(raw)
	if err != nil {
		t.Fatalf("созданный конфиг невалиден: %v", err)
	}
	if cfg.ClientID != opts.initClientID || !cfg.Activity.ShuffleBag {
		t.Errorf("неожиданный конфиг: client=%q shuffle=%v", cfg.ClientID, cfg.Activity.ShuffleBag)
	}

	// Refuses to overwrite without --force.
	if err := runInit(opts); err == nil || !strings.Contains(err.Error(), "уже существует") {
		t.Errorf("повторный --init без --force: %v", err)
	}
	// Unknown template: error, existing file stays untouched.
	bad := opts
	bad.initTemplate = "missing"
	bad.initForce = true
	if err := runInit(bad); err == nil {
		t.Error("ожидалась ошибка для неизвестного шаблона")
	}
	raw2, _ := os.ReadFile(path)
	if string(raw2) != string(raw) {
		t.Error("неудачный --init не должен менять существующий файл")
	}
	// Forced re-init with another template and default placeholder.
	forced := options{
		configPath:   path,
		initMode:     true,
		initTemplate: "minimal",
		initForce:    true,
	}
	if err := runInit(forced); err != nil {
		t.Fatalf("runInit --force: %v", err)
	}
	raw3, _ := os.ReadFile(path)
	cfg3, err := config.Parse(raw3)
	if err != nil {
		t.Fatalf("конфиг после --force невалиден: %v", err)
	}
	if cfg3.ClientID != config.PlaceholderClientID {
		t.Errorf("без --client-id ожидался placeholder, получено %q", cfg3.ClientID)
	}
}

func TestResolveInitPath(t *testing.T) {
	dir := t.TempDir()
	flagPath := filepath.Join(dir, "flag.json")
	got, err := resolveInitPath(flagPath)
	if err != nil {
		t.Fatalf("resolveInitPath: %v", err)
	}
	if want, _ := filepath.Abs(flagPath); got != want {
		t.Errorf("resolveInitPath = %q, ожидалось %q", got, want)
	}

	envPath := filepath.Join(dir, "env.json")
	t.Setenv(envConfigPath, envPath)
	got, err = resolveInitPath("")
	if err != nil {
		t.Fatalf("resolveInitPath env: %v", err)
	}
	if want, _ := filepath.Abs(envPath); got != want {
		t.Errorf("resolveInitPath env = %q, ожидалось %q", got, want)
	}
}
