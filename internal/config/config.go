// Package config loads, normalizes and validates the Bloodthorn Presence
// configuration file.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MinIntervalMS = 250
	MaxIntervalMS = 3600000 // 1 hour

	MaxTextRunes        = 128
	MaxButtonLabelRunes = 32
	MaxURLRunes         = 512
	MaxAssetRunes       = 512
	MaxPartySize        = 100000
	MaxMinutes          = 525600 // 1 year

	MinClientIDLen = 15
	MaxClientIDLen = 22

	// PlaceholderClientID is the value shipped in config.example.json. The
	// program refuses to connect with it and tells the user to replace it.
	PlaceholderClientID = "123456789012345678"
)

// Config is the root object of config.json.
type Config struct {
	Schema     string         `json:"$schema,omitempty"`
	ClientID   string         `json:"client_id"`
	IntervalMS int            `json:"interval_ms"`
	RateLimit  RateLimit      `json:"rate_limit"`
	IPCPath    string         `json:"ipc_path,omitempty"`
	Activity   ActivityConfig `json:"activity"`
}

// RateLimit controls how often updates are sent to Discord.
type RateLimit struct {
	Enabled       bool `json:"enabled"`
	MaxUpdates    int  `json:"max_updates"`
	WindowSeconds int  `json:"window_seconds"`
	PauseSeconds  int  `json:"pause_seconds"`
}

// ActivityConfig holds the pools from which every activity is generated.
type ActivityConfig struct {
	Type              []int            `json:"type"`
	StatusDisplayType []int            `json:"status_display_type,omitempty"`
	Instance          bool             `json:"instance,omitempty"`
	TextFields        []string         `json:"text_fields,omitempty"`
	ShuffleBag        bool             `json:"shuffle_bag,omitempty"`
	Texts             []string         `json:"texts,omitempty"`
	DetailsURL        []string         `json:"details_url,omitempty"`
	StateURL          []string         `json:"state_url,omitempty"`
	Timestamps        TimestampsConfig `json:"timestamps"`
	Assets            AssetsConfig     `json:"assets"`
	Party             PartyConfig      `json:"party"`
	Buttons           ButtonsConfig    `json:"buttons"`
}

// TimestampsConfig controls the randomly generated time values.
type TimestampsConfig struct {
	Mode             string `json:"mode"`
	ElapsedMinutes   [2]int `json:"elapsed_minutes"`
	RemainingMinutes [2]int `json:"remaining_minutes"`
}

// AssetsConfig holds the pools for the Rich Presence images and their links.
type AssetsConfig struct {
	LargeImage []string `json:"large_image,omitempty"`
	LargeURL   []string `json:"large_url,omitempty"`
	SmallImage []string `json:"small_image,omitempty"`
	SmallURL   []string `json:"small_url,omitempty"`
}

// PartyConfig controls the random party size.
type PartyConfig struct {
	Enabled bool   `json:"enabled"`
	Current [2]int `json:"current"`
	Max     [2]int `json:"max"`
	ID      string `json:"id"`
}

// ButtonsConfig holds the pool of clickable buttons.
type ButtonsConfig struct {
	Enabled  bool          `json:"enabled"`
	MinCount int           `json:"min_count"`
	MaxCount int           `json:"max_count"`
	Pool     []ButtonEntry `json:"pool,omitempty"`
}

// ButtonEntry is one button in the pool: label and URL always stay together.
type ButtonEntry struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// DefaultConfig returns the configuration with all defaults applied. Parsing a
// JSON document into this value keeps defaults for fields that are omitted.
func DefaultConfig() *Config {
	return &Config{
		IntervalMS: 2000,
		RateLimit: RateLimit{
			Enabled:       true,
			MaxUpdates:    5,
			WindowSeconds: 20,
			PauseSeconds:  20,
		},
		Activity: ActivityConfig{
			Type: []int{0},
			Timestamps: TimestampsConfig{
				Mode:             "off",
				ElapsedMinutes:   [2]int{1, 180},
				RemainingMinutes: [2]int{1, 180},
			},
			Party: PartyConfig{
				Enabled: false,
				Current: [2]int{1, 8},
				Max:     [2]int{8, 16},
				ID:      "random",
			},
			Buttons: ButtonsConfig{
				Enabled:  false,
				MinCount: 1,
				MaxCount: 2,
			},
		},
	}
}

// Parse decodes, normalizes and validates a configuration document.
func Parse(data []byte) (*Config, error) {
	cfg := DefaultConfig()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(cfg); err != nil {
		return nil, fmt.Errorf("не удалось разобрать JSON: %s", describeJSONError(data, err))
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("не удалось разобрать JSON: лишние данные после объекта конфигурации")
	}
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Load reads and parses a configuration file. The raw bytes are returned so
// the caller can detect later changes for hot reload.
func Load(path string) (*Config, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, data, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, data, nil
}

func (c *Config) normalize() {
	c.ClientID = strings.TrimSpace(c.ClientID)
	c.IPCPath = strings.TrimSpace(c.IPCPath)

	a := &c.Activity
	a.Timestamps.Mode = strings.ToLower(strings.TrimSpace(a.Timestamps.Mode))
	if a.Timestamps.Mode == "" {
		a.Timestamps.Mode = "off"
	}

	id := strings.TrimSpace(a.Party.ID)
	switch {
	case id == "":
		a.Party.ID = "none"
	case strings.EqualFold(id, "random"):
		a.Party.ID = "random"
	case strings.EqualFold(id, "stable"):
		a.Party.ID = "stable"
	case strings.EqualFold(id, "none"):
		a.Party.ID = "none"
	default:
		a.Party.ID = id
	}
}

// ActiveTextFields returns the text fields that are generated for this
// configuration. If text_fields is omitted (nil), details and state are used,
// plus large_text/small_text when the matching image pool is not empty.
func (a *ActivityConfig) ActiveTextFields() []string {
	if a.TextFields != nil {
		return a.TextFields
	}
	fields := []string{"details", "state"}
	if len(a.Assets.LargeImage) > 0 {
		fields = append(fields, "large_text")
	}
	if len(a.Assets.SmallImage) > 0 {
		fields = append(fields, "small_text")
	}
	return fields
}

// EffectiveInterval is the pause between two updates. With rate limiting
// enabled it is never shorter than window_seconds / max_updates, because
// Discord only allows a limited number of presence updates per time window
// (5 updates per 20 seconds by default, i.e. one update every 4 seconds).
func (c *Config) EffectiveInterval() time.Duration {
	d := time.Duration(c.IntervalMS) * time.Millisecond
	if c.RateLimit.Enabled && c.RateLimit.MaxUpdates > 0 && c.RateLimit.WindowSeconds > 0 {
		windowMS := c.RateLimit.WindowSeconds * 1000
		spacingMS := (windowMS + c.RateLimit.MaxUpdates - 1) / c.RateLimit.MaxUpdates
		if s := time.Duration(spacingMS) * time.Millisecond; s > d {
			d = s
		}
	}
	return d
}

// Validate checks the whole configuration and reports every problem at once.
func (c *Config) Validate() error {
	var issues []string
	add := func(format string, args ...any) {
		issues = append(issues, fmt.Sprintf(format, args...))
	}

	// Client and scheduling.
	if !isDigits(c.ClientID) || len(c.ClientID) < MinClientIDLen || len(c.ClientID) > MaxClientIDLen {
		add("client_id: должен состоять из %d–%d цифр (Application ID из Discord Developer Portal)", MinClientIDLen, MaxClientIDLen)
	}
	if c.IntervalMS < MinIntervalMS || c.IntervalMS > MaxIntervalMS {
		add("interval_ms: должно быть целым числом от %d до %d (сейчас %d)", MinIntervalMS, MaxIntervalMS, c.IntervalMS)
	}
	rl := c.RateLimit
	if rl.Enabled {
		if rl.MaxUpdates < 1 || rl.MaxUpdates > 1000 {
			add("rate_limit.max_updates: должно быть от 1 до 1000 (сейчас %d)", rl.MaxUpdates)
		}
		if rl.WindowSeconds < 1 || rl.WindowSeconds > 3600 {
			add("rate_limit.window_seconds: должно быть от 1 до 3600 (сейчас %d)", rl.WindowSeconds)
		}
	}
	if rl.PauseSeconds < 1 || rl.PauseSeconds > 3600 {
		add("rate_limit.pause_seconds: должно быть от 1 до 3600 (сейчас %d)", rl.PauseSeconds)
	}
	if utf8.RuneCountInString(c.IPCPath) > 1024 {
		add("ipc_path: слишком длинный путь (максимум 1024 символа)")
	}

	a := &c.Activity

	// Activity type and status display type pools.
	for _, t := range a.Type {
		switch t {
		case 0, 2, 3, 5:
		default:
			add("activity.type: недопустимое значение %d (разрешены 0 — Playing, 2 — Listening, 3 — Watching, 5 — Competing)", t)
		}
	}
	checkUniqueInts(a.Type, "activity.type", add)
	for _, s := range a.StatusDisplayType {
		if s < 0 || s > 2 {
			add("activity.status_display_type: недопустимое значение %d (разрешены 0, 1, 2)", s)
		}
	}
	checkUniqueInts(a.StatusDisplayType, "activity.status_display_type", add)

	// Shared text pool.
	textsSeen := make(map[string]bool, len(a.Texts))
	for i, t := range a.Texts {
		path := fmt.Sprintf("activity.texts[%d]", i)
		if strings.TrimSpace(t) == "" {
			add("%s: пустая строка недопустима", path)
			continue
		}
		if n := utf8.RuneCountInString(t); n > MaxTextRunes {
			add("%s: максимум %d символов (сейчас %d)", path, MaxTextRunes, n)
		}
		if strings.ContainsAny(t, "\r\n") {
			add("%s: текст должен быть в одну строку (без переносов строк)", path)
		}
		if textsSeen[t] {
			add("%s: дубликат значения %q", path, t)
		}
		textsSeen[t] = true
	}

	fields := a.ActiveTextFields()
	fieldSet := make(map[string]bool, len(fields))
	for _, f := range fields {
		switch f {
		case "details", "state", "large_text", "small_text":
		default:
			add("activity.text_fields: неизвестное поле %q (разрешены details, state, large_text, small_text)", f)
			continue
		}
		if fieldSet[f] {
			add("activity.text_fields: поле %q указано дважды", f)
		}
		fieldSet[f] = true
	}
	if len(fields) > 0 && len(a.Texts) == 0 {
		add("activity.texts: нужен хотя бы один текст, потому что включены поля: %s", strings.Join(fields, ", "))
	}
	if fieldSet["large_text"] && len(a.Assets.LargeImage) == 0 {
		add("activity.text_fields: поле \"large_text\" требует непустой пул activity.assets.large_image")
	}
	if fieldSet["small_text"] && len(a.Assets.SmallImage) == 0 {
		add("activity.text_fields: поле \"small_text\" требует непустой пул activity.assets.small_image")
	}

	// Links.
	checkURLPool := func(name string, pool []string) {
		seen := make(map[string]bool, len(pool))
		for i, s := range pool {
			path := fmt.Sprintf("%s[%d]", name, i)
			if err := validateHTTPURL(s); err != nil {
				add("%s: %s", path, err)
			}
			if seen[s] {
				add("%s: дубликат значения %q", path, s)
			}
			seen[s] = true
		}
	}
	checkURLPool("activity.details_url", a.DetailsURL)
	checkURLPool("activity.state_url", a.StateURL)
	if len(a.DetailsURL) > 0 && !fieldSet["details"] {
		add("activity.details_url: требует поле \"details\" в activity.text_fields")
	}
	if len(a.StateURL) > 0 && !fieldSet["state"] {
		add("activity.state_url: требует поле \"state\" в activity.text_fields")
	}

	// Images.
	checkAssetPool := func(name string, pool []string) {
		seen := make(map[string]bool, len(pool))
		for i, s := range pool {
			path := fmt.Sprintf("%s[%d]", name, i)
			if strings.TrimSpace(s) == "" {
				add("%s: пустое значение недопустимо", path)
				continue
			}
			if n := utf8.RuneCountInString(s); n > MaxAssetRunes {
				add("%s: максимум %d символов (сейчас %d)", path, MaxAssetRunes, n)
			}
			if strings.ContainsAny(s, "\r\n \t") {
				add("%s: значение не должно содержать пробелы и переносы строк", path)
			}
			lower := strings.ToLower(s)
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
				if err := validateHTTPURL(s); err != nil {
					add("%s: %s", path, err)
				}
			} else if strings.Contains(s, "://") {
				add("%s: поддерживаются только http(s)-ссылки или имена загруженных ассетов", path)
			}
			if seen[s] {
				add("%s: дубликат значения %q", path, s)
			}
			seen[s] = true
		}
	}
	checkAssetPool("activity.assets.large_image", a.Assets.LargeImage)
	checkAssetPool("activity.assets.small_image", a.Assets.SmallImage)
	checkURLPool("activity.assets.large_url", a.Assets.LargeURL)
	checkURLPool("activity.assets.small_url", a.Assets.SmallURL)
	if len(a.Assets.LargeURL) > 0 && len(a.Assets.LargeImage) == 0 {
		add("activity.assets.large_url: требует непустой пул activity.assets.large_image")
	}
	if len(a.Assets.SmallURL) > 0 && len(a.Assets.SmallImage) == 0 {
		add("activity.assets.small_url: требует непустой пул activity.assets.small_image")
	}

	// Timestamps.
	ts := a.Timestamps
	switch ts.Mode {
	case "off", "elapsed", "remaining", "both", "random":
	default:
		add("activity.timestamps.mode: недопустимое значение %q (разрешены off, elapsed, remaining, both, random)", ts.Mode)
	}
	checkMinutesRange := func(name string, r [2]int) {
		if r[0] < 0 || r[1] < r[0] || r[1] > MaxMinutes {
			add("%s: нужен диапазон [мин, макс] из двух целых чисел от 0 до %d, где мин ≤ макс (сейчас [%d, %d])", name, MaxMinutes, r[0], r[1])
		}
	}
	checkMinutesRange("activity.timestamps.elapsed_minutes", ts.ElapsedMinutes)
	checkMinutesRange("activity.timestamps.remaining_minutes", ts.RemainingMinutes)

	// Party.
	p := a.Party
	if p.Enabled {
		checkPartyRange := func(name string, r [2]int) {
			if r[0] < 1 || r[1] < r[0] || r[1] > MaxPartySize {
				add("%s: нужен диапазон [мин, макс] из двух целых чисел от 1 до %d, где мин ≤ макс (сейчас [%d, %d])", name, MaxPartySize, r[0], r[1])
			}
		}
		checkPartyRange("activity.party.current", p.Current)
		checkPartyRange("activity.party.max", p.Max)
		if p.Current[1] > p.Max[1] {
			add("activity.party.current: максимум (%d) не может быть больше максимума activity.party.max (%d)", p.Current[1], p.Max[1])
		}
	}
	if p.ID != "random" && p.ID != "stable" && p.ID != "none" {
		if strings.TrimSpace(p.ID) == "" {
			add("activity.party.id: используйте \"random\", \"stable\", \"none\" или непустую строку")
		} else if n := utf8.RuneCountInString(p.ID); n > 128 {
			add("activity.party.id: максимум 128 символов (сейчас %d)", n)
		} else if strings.ContainsAny(p.ID, "\r\n") {
			add("activity.party.id: не должен содержать переносы строк")
		}
	}

	// Buttons.
	b := a.Buttons
	buttonSeen := make(map[string]bool, len(b.Pool))
	for i, btn := range b.Pool {
		path := fmt.Sprintf("activity.buttons.pool[%d]", i)
		if strings.TrimSpace(btn.Label) == "" {
			add("%s.label: пустая метка недопустима", path)
		} else if n := utf8.RuneCountInString(btn.Label); n > MaxButtonLabelRunes {
			add("%s.label: максимум %d символа (сейчас %d)", path, MaxButtonLabelRunes, n)
		}
		if strings.ContainsAny(btn.Label, "\r\n") {
			add("%s.label: метка должна быть в одну строку", path)
		}
		if err := validateHTTPURL(btn.URL); err != nil {
			add("%s.url: %s", path, err)
		}
		key := btn.Label + "\x00" + btn.URL
		if buttonSeen[key] {
			add("%s: дубликат кнопки %q", path, btn.Label)
		}
		buttonSeen[key] = true
	}
	if b.Enabled {
		if len(b.Pool) == 0 {
			add("activity.buttons.pool: нужна хотя бы одна кнопка при enabled=true")
		}
		if b.MinCount < 0 || b.MaxCount > 2 || b.MinCount > b.MaxCount {
			add("activity.buttons: нужно 0 ≤ min_count ≤ max_count ≤ 2 (сейчас min_count=%d, max_count=%d)", b.MinCount, b.MaxCount)
		} else if len(b.Pool) > 0 && b.MaxCount > len(b.Pool) {
			add("activity.buttons.max_count: (%d) не может быть больше числа кнопок в pool (%d)", b.MaxCount, len(b.Pool))
		}
	}

	if len(issues) == 0 {
		return nil
	}
	return fmt.Errorf("ошибки конфигурации:\n  - %s", strings.Join(issues, "\n  - "))
}

func checkUniqueInts(values []int, name string, add func(string, ...any)) {
	seen := make(map[int]bool, len(values))
	for _, v := range values {
		if seen[v] {
			add("%s: значение %d указано дважды", name, v)
		}
		seen[v] = true
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func validateHTTPURL(s string) error {
	if s == "" {
		return errors.New("пустая ссылка недопустима")
	}
	if n := utf8.RuneCountInString(s); n > MaxURLRunes {
		return fmt.Errorf("ссылка длиннее %d символов (сейчас %d)", MaxURLRunes, n)
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return errors.New("ссылка не должна содержать пробелы и переносы строк")
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("нужна корректная http(s)-ссылка")
	}
	return nil
}

func describeJSONError(data []byte, err error) string {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		line, col := lineCol(data, typeErr.Offset)
		field := typeErr.Field
		if field == "" {
			field = "(корень)"
		}
		return fmt.Sprintf("строка %d, колонка %d: поле %q — неверный тип (ожидается %s)", line, col, field, typeErr.Type)
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		line, col := lineCol(data, syntaxErr.Offset)
		return fmt.Sprintf("строка %d, колонка %d: %s", line, col, syntaxErr.Error())
	}
	msg := err.Error()
	if strings.HasPrefix(msg, "json: unknown field ") {
		name := strings.TrimPrefix(msg, "json: unknown field ")
		return fmt.Sprintf("неизвестное поле %s", name)
	}
	return msg
}

func lineCol(data []byte, offset int64) (int, int) {
	if offset < 1 {
		offset = 1
	}
	if offset > int64(len(data)) {
		offset = int64(len(data))
	}
	prefix := data[:offset-1]
	line := 1 + bytes.Count(prefix, []byte("\n"))
	col := int(offset)
	if idx := bytes.LastIndexByte(prefix, '\n'); idx >= 0 {
		col = int(offset) - idx - 1
	}
	if col < 1 {
		col = 1
	}
	return line, col
}
