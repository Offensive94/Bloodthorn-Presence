package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseExampleConfig(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config.example.json"))
	if err != nil {
		t.Fatalf("не удалось прочитать config.example.json: %v", err)
	}
	cfg, err := Parse(data)
	if err != nil {
		t.Fatalf("config.example.json не прошёл проверку: %v", err)
	}
	if cfg.ClientID != PlaceholderClientID {
		t.Errorf("client_id = %q, ожидалось %q", cfg.ClientID, PlaceholderClientID)
	}
	if cfg.IntervalMS != 2000 {
		t.Errorf("interval_ms = %d, ожидалось 2000", cfg.IntervalMS)
	}
	if got, want := cfg.EffectiveInterval(), 4*time.Second; got != want {
		t.Errorf("EffectiveInterval() = %s, ожидалось %s", got, want)
	}
	fields := cfg.Activity.ActiveTextFields()
	if got, want := strings.Join(fields, ","), "details,state,large_text,small_text"; got != want {
		t.Errorf("ActiveTextFields() = %q, ожидалось %q", got, want)
	}
	if cfg.Activity.Timestamps.Mode != "random" {
		t.Errorf("timestamps.mode = %q, ожидалось random", cfg.Activity.Timestamps.Mode)
	}
	if cfg.Activity.Party.ID != "random" {
		t.Errorf("party.id = %q, ожидалось random", cfg.Activity.Party.ID)
	}
}

func TestParseDefaults(t *testing.T) {
	cfg, err := Parse([]byte(`{"client_id":"123456789012345678","activity":{"texts":["один"]}}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.IntervalMS != 2000 {
		t.Errorf("interval_ms = %d, ожидалось 2000", cfg.IntervalMS)
	}
	rl := cfg.RateLimit
	if !rl.Enabled || rl.MaxUpdates != 5 || rl.WindowSeconds != 20 || rl.PauseSeconds != 20 {
		t.Errorf("rate_limit = %+v, ожидались значения по умолчанию {true 5 20 20}", rl)
	}
	if got, want := cfg.EffectiveInterval(), 4*time.Second; got != want {
		t.Errorf("EffectiveInterval() = %s, ожидалось %s", got, want)
	}
	a := cfg.Activity
	if len(a.Type) != 1 || a.Type[0] != 0 {
		t.Errorf("activity.type = %v, ожидалось [0]", a.Type)
	}
	if a.Timestamps.Mode != "off" || a.Timestamps.ElapsedMinutes != [2]int{1, 180} || a.Timestamps.RemainingMinutes != [2]int{1, 180} {
		t.Errorf("timestamps = %+v, ожидались значения по умолчанию", a.Timestamps)
	}
	if a.Party.Enabled || a.Party.ID != "random" || a.Party.Current != [2]int{1, 8} || a.Party.Max != [2]int{8, 16} {
		t.Errorf("party = %+v, ожидались значения по умолчанию", a.Party)
	}
	if a.Buttons.Enabled || a.Buttons.MinCount != 1 || a.Buttons.MaxCount != 2 {
		t.Errorf("buttons = %+v, ожидались значения по умолчанию", a.Buttons)
	}
	if got, want := strings.Join(a.ActiveTextFields(), ","), "details,state"; got != want {
		t.Errorf("ActiveTextFields() = %q, ожидалось %q", got, want)
	}
}

func TestActiveTextFieldsDefaultWithImages(t *testing.T) {
	cfg, err := Parse([]byte(`{
		"client_id":"123456789012345678",
		"activity":{
			"texts":["a"],
			"assets":{"large_image":["big"]}
		}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got, want := strings.Join(cfg.Activity.ActiveTextFields(), ","), "details,state,large_text"; got != want {
		t.Errorf("ActiveTextFields() = %q, ожидалось %q", got, want)
	}

	cfg, err = Parse([]byte(`{
		"client_id":"123456789012345678",
		"activity":{
			"texts":["a"],
			"assets":{"small_image":["small"]}
		}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got, want := strings.Join(cfg.Activity.ActiveTextFields(), ","), "details,state,small_text"; got != want {
		t.Errorf("ActiveTextFields() = %q, ожидалось %q", got, want)
	}
}

func TestEmptyTextFieldsIsValid(t *testing.T) {
	cfg, err := Parse([]byte(`{
		"client_id":"123456789012345678",
		"activity":{"type":[2],"text_fields":[],"timestamps":{"mode":"off"}}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := cfg.Activity.ActiveTextFields(); len(got) != 0 {
		t.Errorf("ActiveTextFields() = %v, ожидался пустой список", got)
	}
}

func TestNormalize(t *testing.T) {
	cfg, err := Parse([]byte(`{
		"client_id":" 123456789012345678 ",
		"ipc_path":"  /tmp/discord-ipc-0  ",
		"activity":{
			"texts":["a"],
			"timestamps":{"mode":"  RANDOM ","elapsed_minutes":[1,2],"remaining_minutes":[3,4]},
			"party":{"enabled":true,"current":[1,2],"max":[2,3],"id":"  StAbLe "}
		}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.ClientID != "123456789012345678" {
		t.Errorf("client_id = %q", cfg.ClientID)
	}
	if cfg.IPCPath != "/tmp/discord-ipc-0" {
		t.Errorf("ipc_path = %q", cfg.IPCPath)
	}
	if cfg.Activity.Timestamps.Mode != "random" {
		t.Errorf("timestamps.mode = %q, ожидалось random", cfg.Activity.Timestamps.Mode)
	}
	if cfg.Activity.Party.ID != "stable" {
		t.Errorf("party.id = %q, ожидалось stable", cfg.Activity.Party.ID)
	}

	cfg, err = Parse([]byte(`{
		"client_id":"123456789012345678",
		"activity":{"texts":["a"],"party":{"enabled":true,"current":[1,2],"max":[2,3],"id":""}}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Activity.Party.ID != "none" {
		t.Errorf("party.id = %q, ожидалось none", cfg.Activity.Party.ID)
	}

	cfg, err = Parse([]byte(`{
		"client_id":"123456789012345678",
		"activity":{"texts":["a"],"timestamps":{"mode":""}}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Activity.Timestamps.Mode != "off" {
		t.Errorf("timestamps.mode = %q, ожидалось off", cfg.Activity.Timestamps.Mode)
	}
}

func TestEffectiveInterval(t *testing.T) {
	tests := []struct {
		name     string
		interval int
		rl       RateLimit
		want     time.Duration
	}{
		{"по умолчанию 2 с при лимите 5/20 с", 2000, RateLimit{Enabled: true, MaxUpdates: 5, WindowSeconds: 20}, 4 * time.Second},
		{"интервал больше лимита", 5000, RateLimit{Enabled: true, MaxUpdates: 5, WindowSeconds: 20}, 5 * time.Second},
		{"интервал 3 с при лимите 5/20 с", 3000, RateLimit{Enabled: true, MaxUpdates: 5, WindowSeconds: 20}, 4 * time.Second},
		{"окно 10 с при 5 обновлениях", 2000, RateLimit{Enabled: true, MaxUpdates: 5, WindowSeconds: 10}, 2 * time.Second},
		{"округление вверх", 250, RateLimit{Enabled: true, MaxUpdates: 6, WindowSeconds: 20}, 3334 * time.Millisecond},
		{"лимит выключен", 2000, RateLimit{Enabled: false, MaxUpdates: 5, WindowSeconds: 20}, 2 * time.Second},
		{"лимит выключен, 250 мс", 250, RateLimit{Enabled: false, MaxUpdates: 5, WindowSeconds: 20}, 250 * time.Millisecond},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.IntervalMS = tc.interval
			cfg.RateLimit = tc.rl
			if got := cfg.EffectiveInterval(); got != tc.want {
				t.Errorf("EffectiveInterval() = %s, ожидалось %s", got, tc.want)
			}
		})
	}
}

func TestValidationErrors(t *testing.T) {
	longText := strings.Repeat("а", MaxTextRunes+1)
	longLabel := strings.Repeat("б", MaxButtonLabelRunes+1)
	longPartyID := strings.Repeat("p", 129)

	valid := `"client_id":"123456789012345678"`
	texts := `"texts":["a","b"]`

	tests := []struct {
		name string
		json string
		want string // подстрока сообщения об ошибке
	}{
		{"битый JSON", `{`, "не удалось разобрать JSON"},
		{"лишние данные после объекта", `{` + valid + `,"activity":{` + texts + `}} {}`, "лишние данные"},
		{"корень не объект", `[]`, "неверный тип"},
		{"неизвестное поле", `{` + valid + `,"foo":1,"activity":{` + texts + `}}`, `неизвестное поле "foo"`},
		{"client_id числом", `{"client_id":123456789012345678,"activity":{` + texts + `}}`, "неверный тип"},
		{"client_id слишком короткий", `{"client_id":"12345","activity":{` + texts + `}}`, "client_id"},
		{"client_id с буквами", `{"client_id":"12345678901234567a","activity":{` + texts + `}}`, "client_id"},
		{"interval_ms слишком маленький", `{` + valid + `,"interval_ms":100,"activity":{` + texts + `}}`, "interval_ms"},
		{"interval_ms слишком большой", `{` + valid + `,"interval_ms":3600001,"activity":{` + texts + `}}`, "interval_ms"},
		{"interval_ms строкой", `{` + valid + `,"interval_ms":"fast","activity":{` + texts + `}}`, "неверный тип"},
		{"max_updates = 0", `{` + valid + `,"rate_limit":{"enabled":true,"max_updates":0},"activity":{` + texts + `}}`, "rate_limit.max_updates"},
		{"window_seconds = 0", `{` + valid + `,"rate_limit":{"enabled":true,"window_seconds":0},"activity":{` + texts + `}}`, "rate_limit.window_seconds"},
		{"pause_seconds = 0", `{` + valid + `,"rate_limit":{"pause_seconds":0},"activity":{` + texts + `}}`, "rate_limit.pause_seconds"},
		{"тип активности 1", `{` + valid + `,"activity":{"type":[1],` + texts + `}}`, "activity.type"},
		{"тип активности 4", `{` + valid + `,"activity":{"type":[4],` + texts + `}}`, "activity.type"},
		{"повтор типа активности", `{` + valid + `,"activity":{"type":[0,0],` + texts + `}}`, "указано дважды"},
		{"status_display_type = 3", `{` + valid + `,"activity":{"status_display_type":[3],` + texts + `}}`, "status_display_type"},
		{"пустой текст", `{` + valid + `,"activity":{"texts":["a","  "]}}`, "пустая строка"},
		{"дубликат текста", `{` + valid + `,"activity":{"texts":["a","b","a"]}}`, "дубликат"},
		{"слишком длинный текст", `{` + valid + `,"activity":{"texts":["` + longText + `"]}}`, "максимум 128"},
		{"перенос строки в тексте", `{` + valid + `,"activity":{"texts":["a\nb"]}}`, "в одну строку"},
		{"нет текстов при включённых полях", `{` + valid + `,"activity":{}}`, "нужен хотя бы один текст"},
		{"неизвестное текстовое поле", `{` + valid + `,"activity":{"text_fields":["foo"],` + texts + `}}`, "неизвестное поле"},
		{"текстовое поле дважды", `{` + valid + `,"activity":{"text_fields":["details","details"],` + texts + `}}`, "указано дважды"},
		{"large_text без large_image", `{` + valid + `,"activity":{"text_fields":["large_text"],` + texts + `}}`, "large_text"},
		{"small_text без small_image", `{` + valid + `,"activity":{"text_fields":["small_text"],` + texts + `}}`, "small_text"},
		{"битая ссылка details_url", `{` + valid + `,"activity":{` + texts + `,"details_url":["ftp://example.com/x"]}}`, "details_url[0]"},
		{"details_url без details", `{` + valid + `,"activity":{` + texts + `,"text_fields":["state"],"details_url":["https://example.com"]}}`, "details_url: требует"},
		{"state_url без state", `{` + valid + `,"activity":{` + texts + `,"text_fields":["details"],"state_url":["https://example.com"]}}`, "state_url: требует"},
		{"large_url без large_image", `{` + valid + `,"activity":{` + texts + `,"assets":{"large_url":["https://example.com/x"]}}}`, "large_url: требует"},
		{"small_url без small_image", `{` + valid + `,"activity":{` + texts + `,"assets":{"small_url":["https://example.com/x"]}}}`, "small_url: требует"},
		{"пустое имя ассета", `{` + valid + `,"activity":{` + texts + `,"assets":{"large_image":[""]}}}`, "пустое значение"},
		{"пробел в имени ассета", `{` + valid + `,"activity":{` + texts + `,"assets":{"large_image":["my icon"]}}}`, "пробелы"},
		{"неподдерживаемая схема у ассета", `{` + valid + `,"activity":{` + texts + `,"assets":{"large_image":["ftp://example.com/x.png"]}}}`, "только http(s)"},
		{"битая ссылка в ассете", `{` + valid + `,"activity":{` + texts + `,"assets":{"large_image":["https://example.com/a b.png"]}}}`, "пробелы"},
		{"неизвестный режим timestamps", `{` + valid + `,"activity":{` + texts + `,"timestamps":{"mode":"weird"}}}`, "timestamps.mode"},
		{"перевёрнутый диапазон elapsed", `{` + valid + `,"activity":{` + texts + `,"timestamps":{"elapsed_minutes":[10,5]}}}`, "elapsed_minutes"},
		{"отрицательный remaining", `{` + valid + `,"activity":{` + texts + `,"timestamps":{"remaining_minutes":[-1,5]}}}`, "remaining_minutes"},
		{"слишком большой диапазон", `{` + valid + `,"activity":{` + texts + `,"timestamps":{"elapsed_minutes":[1,525601]}}}`, "elapsed_minutes"},
		{"party.current[1] > party.max[1]", `{` + valid + `,"activity":{` + texts + `,"party":{"enabled":true,"current":[1,20],"max":[8,16],"id":"none"}}}`, "party.current: максимум"},
		{"party.current с нулём", `{` + valid + `,"activity":{` + texts + `,"party":{"enabled":true,"current":[0,5],"max":[8,16],"id":"none"}}}`, "party.current"},
		{"слишком длинный party.id", `{` + valid + `,"activity":{` + texts + `,"party":{"enabled":true,"id":"` + longPartyID + `"}}}`, "party.id"},
		{"кнопки без пула", `{` + valid + `,"activity":{` + texts + `,"buttons":{"enabled":true,"min_count":1,"max_count":1}}}`, "нужна хотя бы одна кнопка"},
		{"min_count > max_count", `{` + valid + `,"activity":{` + texts + `,"buttons":{"enabled":true,"min_count":2,"max_count":1,"pool":[{"label":"a","url":"https://example.com"}]}}}`, "0 ≤ min_count ≤ max_count ≤ 2"},
		{"max_count > 2", `{` + valid + `,"activity":{` + texts + `,"buttons":{"enabled":true,"min_count":1,"max_count":3,"pool":[{"label":"a","url":"https://example.com"}]}}}`, "max_count"},
		{"max_count больше пула", `{` + valid + `,"activity":{` + texts + `,"buttons":{"enabled":true,"min_count":1,"max_count":2,"pool":[{"label":"a","url":"https://example.com"}]}}}`, "max_count"},
		{"пустая метка кнопки", `{` + valid + `,"activity":{` + texts + `,"buttons":{"enabled":false,"pool":[{"label":" ","url":"https://example.com"}]}}}`, "label: пустая"},
		{"длинная метка кнопки", `{` + valid + `,"activity":{` + texts + `,"buttons":{"enabled":false,"pool":[{"label":"` + longLabel + `","url":"https://example.com"}]}}}`, "максимум 32"},
		{"битая ссылка кнопки", `{` + valid + `,"activity":{` + texts + `,"buttons":{"enabled":false,"pool":[{"label":"a","url":"not a url"}]}}}`, "url"},
		{"дубликат кнопки", `{` + valid + `,"activity":{` + texts + `,"buttons":{"enabled":false,"pool":[{"label":"a","url":"https://example.com"},{"label":"a","url":"https://example.com"}]}}}`, "дубликат кнопки"},
		{"кнопка без url", `{` + valid + `,"activity":{` + texts + `,"buttons":{"enabled":false,"pool":[{"label":"a"}]}}}`, "url"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Parse([]byte(tc.json))
			if err == nil {
				t.Fatalf("ожидалась ошибка с текстом %q, но конфигурация прошла проверку: %+v", tc.want, cfg)
			}
			if cfg != nil {
				t.Errorf("при ошибке конфигурация должна быть nil")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ошибка %q не содержит %q", err.Error(), tc.want)
			}
		})
	}
}

func TestValidationReportsAllErrors(t *testing.T) {
	_, err := Parse([]byte(`{
		"client_id":"123",
		"interval_ms":1,
		"activity":{"type":[1],"texts":["a"]}
	}`))
	if err == nil {
		t.Fatal("ожидалась ошибка")
	}
	msg := err.Error()
	for _, want := range []string{"client_id", "interval_ms", "activity.type"} {
		if !strings.Contains(msg, want) {
			t.Errorf("в сообщении об ошибке нет %q:\n%s", want, msg)
		}
	}
}

func TestValidVariants(t *testing.T) {
	valid := []string{
		// rate_limit выключен: лимиты max_updates/window_seconds не проверяются.
		`{"client_id":"123456789012345678","rate_limit":{"enabled":false,"max_updates":0,"window_seconds":0,"pause_seconds":5},"activity":{"texts":["a"]}}`,
		// минимальный и максимальный допустимые интервалы.
		`{"client_id":"123456789012345678","interval_ms":250,"activity":{"texts":["a"]}}`,
		`{"client_id":"123456789012345678","interval_ms":3600000,"activity":{"texts":["a"]}}`,
		// все текстовые поля с картинками и ссылками.
		`{"client_id":"123456789012345678","activity":{
			"type":[0,2,3,5],
			"status_display_type":[0,1,2],
			"instance":true,
			"text_fields":["details","state","large_text","small_text"],
			"texts":["a","b","c","d"],
			"details_url":["https://example.com/d"],
			"state_url":["https://example.com/s"],
			"timestamps":{"mode":"both","elapsed_minutes":[0,0],"remaining_minutes":[0,525600]},
			"assets":{
				"large_image":["large_icon","https://cdn.example.com/big.png"],
				"large_url":["https://example.com/l"],
				"small_image":["small_icon"],
				"small_url":["https://example.com/sm"]
			},
			"party":{"enabled":true,"current":[1,8],"max":[8,16],"id":"random"},
			"buttons":{"enabled":true,"min_count":0,"max_count":2,"pool":[
				{"label":"a","url":"https://example.com/1"},
				{"label":"b","url":"http://example.com/2"}
			]}
		}}`,
		// кнопки выключены — пул может быть пустым.
		`{"client_id":"123456789012345678","activity":{"texts":["a"],"buttons":{"enabled":false}}}`,
		// party выключен — диапазоны не проверяются.
		`{"client_id":"123456789012345678","activity":{"texts":["a"],"party":{"enabled":false,"current":[0,0],"max":[0,0]}}}`,
		// 22 цифры в client_id.
		`{"client_id":"1234567890123456789012","activity":{"texts":["a"]}}`,
	}
	for i, js := range valid {
		if _, err := Parse([]byte(js)); err != nil {
			t.Errorf("случай %d должен быть валидным, но получена ошибка: %v", i, err)
		}
	}
}
