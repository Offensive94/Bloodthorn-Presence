package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bloodthorn-presence/internal/config"
)

// ---------------------------------------------------------------------------
// Atomic file operations, backups and rollback

func backupPath(path string) string { return path + ".bak" }

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if fi, err := os.Stat(path); err == nil {
		perm = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".bloodthorn-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func writeBackup(path string, raw []byte) error {
	return atomicWriteFile(backupPath(path), raw, 0o600)
}

// withTexts returns a copy of the raw JSON document with activity.texts
// replaced by the result of mutate. All other fields are kept as they were
// (the document is re-indented with two spaces).
func withTexts(raw []byte, mutate func([]string) ([]string, error)) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("не удалось разобрать JSON: %w", err)
	}
	act, ok := doc["activity"].(map[string]any)
	if !ok {
		act = make(map[string]any)
		doc["activity"] = act
	}
	var current []string
	if arr, ok := act["texts"].([]any); ok {
		current = make([]string, 0, len(arr))
		for _, v := range arr {
			if s, ok := v.(string); ok {
				current = append(current, s)
			}
		}
	}
	updated, err := mutate(current)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		updated = []string{}
	}
	act["texts"] = updated
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ---------------------------------------------------------------------------
// Profiles

type appState struct {
	ActiveProfiles map[string]string `json:"active_profiles"`
}

func statePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "bloodthorn-presence", "state.json"), nil
}

func loadState() appState {
	st := appState{ActiveProfiles: map[string]string{}}
	path, err := statePath()
	if err != nil {
		return st
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, &st); err != nil || st.ActiveProfiles == nil {
		st.ActiveProfiles = map[string]string{}
	}
	return st
}

func saveActiveProfile(basePath, profile string) error {
	path, err := statePath()
	if err != nil {
		return err
	}
	st := loadState()
	if st.ActiveProfiles == nil {
		st.ActiveProfiles = map[string]string{}
	}
	abs, err := filepath.Abs(basePath)
	if err != nil {
		abs = basePath
	}
	if profile == "" || profile == "main" {
		delete(st.ActiveProfiles, abs)
	} else {
		st.ActiveProfiles[abs] = profile
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(path, data, 0o600)
}

func savedActiveProfile(basePath string) string {
	abs, err := filepath.Abs(basePath)
	if err != nil {
		abs = basePath
	}
	return loadState().ActiveProfiles[abs]
}

func profilesDir(basePath string) string {
	return filepath.Join(filepath.Dir(basePath), "profiles")
}

func validateProfileName(name string) error {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return fmt.Errorf("недопустимое имя профиля %q", name)
	}
	if strings.ContainsAny(name, `/\`+"\x00\r\n") {
		return fmt.Errorf("недопустимое имя профиля %q: нельзя использовать разделители пути и переносы строк", name)
	}
	return nil
}

func profilePath(basePath, name string) (string, error) {
	if name == "" || name == "main" {
		return basePath, nil
	}
	if err := validateProfileName(name); err != nil {
		return "", err
	}
	return filepath.Join(profilesDir(basePath), name+".json"), nil
}

// listProfiles returns "main" followed by the names of *.json files in the
// profiles directory next to the base configuration.
func listProfiles(basePath string) []string {
	names := []string{"main"}
	entries, err := os.ReadDir(profilesDir(basePath))
	if err != nil {
		return names
	}
	extra := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if !strings.HasSuffix(n, ".json") || strings.HasPrefix(n, ".") {
			continue
		}
		name := strings.TrimSuffix(n, ".json")
		if err := validateProfileName(name); err != nil || name == "main" {
			continue
		}
		extra = append(extra, name)
	}
	sort.Strings(extra)
	return append(names, extra...)
}

// resolvedConfig describes the configuration chosen at startup.
type resolvedConfig struct {
	BasePath string
	Path     string
	Profile  string
	Config   *config.Config
	Raw      []byte
	Warnings []string
}

// resolveInitialConfig finds the base config, applies a profile (from the
// --profile flag or the saved state) and loads the resulting file.
func resolveInitialConfig(flagConfig, profileFlag string) (*resolvedConfig, error) {
	base, err := findConfigPath(flagConfig)
	if err != nil {
		return nil, err
	}
	res := &resolvedConfig{BasePath: base, Profile: "main"}

	profile := ""
	if profileFlag != "" {
		profile = profileFlag
	} else {
		profile = savedActiveProfile(base)
	}
	if profile != "" && profile != "main" {
		p, err := profilePath(base, profile)
		if err != nil {
			if profileFlag != "" {
				return nil, err
			}
			res.Warnings = append(res.Warnings, fmt.Sprintf("сохранённый профиль %q пропущен: %v", profile, err))
		} else if _, statErr := os.Stat(p); statErr != nil {
			if profileFlag != "" {
				return nil, fmt.Errorf("файл профиля %q не найден: %s", profile, p)
			}
			res.Warnings = append(res.Warnings, fmt.Sprintf("сохранённый профиль %q не найден (%s) — используется main", profile, p))
		} else {
			cfg, raw, loadErr := config.Load(p)
			if loadErr != nil {
				if profileFlag != "" {
					return nil, loadErr
				}
				res.Warnings = append(res.Warnings, fmt.Sprintf("сохранённый профиль %q не загружен: %v — используется main", profile, loadErr))
			} else {
				res.Path = p
				res.Profile = profile
				res.Config = cfg
				res.Raw = raw
				return res, nil
			}
		}
	}

	cfg, raw, err := config.Load(base)
	if err != nil {
		return nil, err
	}
	res.Path = base
	res.Profile = "main"
	res.Config = cfg
	res.Raw = raw
	return res, nil
}

// ---------------------------------------------------------------------------
// Misc helpers

func nowPtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	v := t
	return &v
}

func absOrSelf(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

var errNoConfig = errors.New("config.json не найден")
