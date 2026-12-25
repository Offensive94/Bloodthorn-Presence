package generator

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"bloodthorn-presence/internal/activity"
	"bloodthorn-presence/internal/config"
)

const testClientID = `"client_id":"123456789012345678"`

// mustActivityConfig parses a full config with the given activity object so the
// tests exercise the same defaults and normalization as the real program.
func mustActivityConfig(t *testing.T, activityJSON string) config.ActivityConfig {
	t.Helper()
	cfg, err := config.Parse([]byte(`{` + testClientID + `,"activity":` + activityJSON + `}`))
	if err != nil {
		t.Fatalf("конфигурация не прошла проверку: %v", err)
	}
	return cfg.Activity
}

func buttonsSig(t *testing.T, buttons []activity.Button) string {
	t.Helper()
	if len(buttons) == 0 {
		return ""
	}
	raw, err := json.Marshal(buttons)
	if err != nil {
		t.Fatalf("json.Marshal(buttons): %v", err)
	}
	return string(raw)
}

func isHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func TestNoConsecutiveRepeatsAcrossAllPoolFields(t *testing.T) {
	cfg := mustActivityConfig(t, `{
		"type": [0, 2, 3, 5],
		"status_display_type": [0, 1, 2],
		"text_fields": ["details", "state", "large_text", "small_text"],
		"texts": ["A", "B", "C", "D", "E", "F"],
		"details_url": ["https://example.com/d1", "https://example.com/d2"],
		"state_url": ["https://example.com/s1", "https://example.com/s2"],
		"timestamps": {"mode": "both", "elapsed_minutes": [1, 10], "remaining_minutes": [5, 60]},
		"assets": {
			"large_image": ["l1", "l2"],
			"large_url": ["https://example.com/l1", "https://example.com/l2"],
			"small_image": ["s1", "s2"],
			"small_url": ["https://example.com/sm1", "https://example.com/sm2"]
		},
		"party": {"enabled": true, "current": [1, 8], "max": [8, 16], "id": "random"},
		"buttons": {"enabled": true, "min_count": 1, "max_count": 2, "pool": [
			{"label": "K1", "url": "https://example.com/b1"},
			{"label": "K2", "url": "https://example.com/b2"},
			{"label": "K3", "url": "https://example.com/b3"}
		]}
	}`)

	now := time.UnixMilli(1_700_000_000_000)
	g := New(cfg, 42)
	g.now = func() time.Time { return now }

	prev := make(map[string]string)
	const ticks = 400

	for tick := 0; tick < ticks; tick++ {
		res := g.Next()
		a := res.Activity
		if a.Assets == nil {
			t.Fatalf("тик %d: ожидался блок assets", tick)
		}
		if len(a.Buttons) < 1 || len(a.Buttons) > 2 {
			t.Fatalf("тик %d: число кнопок %d вне диапазона [1, 2]", tick, len(a.Buttons))
		}

		cur := map[string]string{
			"type":                fmt.Sprint(*a.Type),
			"status_display_type": fmt.Sprint(*a.StatusDisplayType),
			"details":             a.Details,
			"state":               a.State,
			"large_text":          a.Assets.LargeText,
			"small_text":          a.Assets.SmallText,
			"details_url":         a.DetailsURL,
			"state_url":           a.StateURL,
			"large_image":         a.Assets.LargeImage,
			"large_url":           a.Assets.LargeURL,
			"small_image":         a.Assets.SmallImage,
			"small_url":           a.Assets.SmallURL,
			"buttons":             buttonsSig(t, a.Buttons),
			"party_id":            a.Party.ID,
		}
		if prev != nil {
			for k, v := range cur {
				if p, ok := prev[k]; ok && p == v {
					t.Fatalf("тик %d: поле %s повторило предыдущее значение %q", tick, k, v)
				}
			}
		}

		// Четыре текстовых слота должны получить разные значения из пула.
		texts := map[string]bool{}
		for _, v := range []string{a.Details, a.State, a.Assets.LargeText, a.Assets.SmallText} {
			if texts[v] {
				t.Fatalf("тик %d: текст %q повторяется внутри одного тика", tick, v)
			}
			texts[v] = true
		}
		for _, v := range []string{a.Details, a.State, a.Assets.LargeText, a.Assets.SmallText} {
			if _, ok := map[string]int{"A": 0, "B": 1, "C": 2, "D": 3, "E": 4, "F": 5}[v]; !ok {
				t.Fatalf("тик %d: неизвестный текст %q", tick, v)
			}
		}

		if !isHex32(a.Party.ID) {
			t.Fatalf("тик %d: party.id = %q, ожидались 32 hex-символа", tick, a.Party.ID)
		}
		size := a.Party.Size
		if len(size) != 2 || size[0] < 1 || size[0] > 8 || size[1] < 8 || size[1] > 16 || size[0] > size[1] {
			t.Fatalf("тик %d: недопустимый размер пати %v", tick, size)
		}

		if a.Timestamps == nil || a.Timestamps.Start == nil || a.Timestamps.End == nil {
			t.Fatalf("тик %d: режим both должен задавать и start, и end", tick)
		}
		startOff := now.UnixMilli() - *a.Timestamps.Start
		endOff := *a.Timestamps.End - now.UnixMilli()
		if startOff < 1*60000 || startOff > 10*60000 {
			t.Fatalf("тик %d: start отстоит от сейчас на %d мс, ожидалось от 1 до 10 минут", tick, startOff)
		}
		if endOff < 5*60000 || endOff > 60*60000 {
			t.Fatalf("тик %d: end отстоит от сейчас на %d мс, ожидалось от 5 до 60 минут", tick, endOff)
		}

		g.Commit(res)
		prev = cur
	}
}

func TestTextsDistinctWithinTickWithExactPoolSize(t *testing.T) {
	cfg := mustActivityConfig(t, `{
		"text_fields": ["details", "state", "large_text", "small_text"],
		"texts": ["1", "2", "3", "4"],
		"assets": {"large_image": ["l"], "small_image": ["s"]}
	}`)
	g := New(cfg, 7)

	var prev [4]string
	for tick := 0; tick < 200; tick++ {
		res := g.Next()
		a := res.Activity
		cur := [4]string{a.Details, a.State, a.Assets.LargeText, a.Assets.SmallText}
		seen := map[string]bool{}
		for i, v := range cur {
			if seen[v] {
				t.Fatalf("тик %d: текст %q повторяется внутри тика: %v", tick, v, cur)
			}
			seen[v] = true
			if tick > 0 && v == prev[i] {
				t.Fatalf("тик %d: слот %d повторил свой предыдущий текст %q", tick, i, v)
			}
		}
		g.Commit(res)
		prev = cur
	}
}

func TestTextsSwapWithTwoElementPool(t *testing.T) {
	cfg := mustActivityConfig(t, `{"text_fields":["details","state"],"texts":["A","B"]}`)
	g := New(cfg, 3)

	var prevDetails, prevState string
	for tick := 0; tick < 50; tick++ {
		res := g.Next()
		a := res.Activity
		if a.Details == a.State {
			t.Fatalf("тик %d: details и state совпали (%q), хотя в пуле 2 текста и слотов 2", tick, a.Details)
		}
		if tick > 0 && (a.Details == prevDetails || a.State == prevState) {
			t.Fatalf("тик %d: повтор значения в слоте: было (%q, %q), стало (%q, %q)", tick, prevDetails, prevState, a.Details, a.State)
		}
		prevDetails, prevState = a.Details, a.State
		g.Commit(res)
	}
}

func TestTextsSingleValuePoolRepeatsAllowed(t *testing.T) {
	cfg := mustActivityConfig(t, `{"text_fields":["details","state"],"texts":["only"]}`)
	g := New(cfg, 1)

	r1 := g.Next()
	if r1.Activity.Details != "only" || r1.Activity.State != "only" {
		t.Fatalf("получено (%q, %q), ожидалось (only, only)", r1.Activity.Details, r1.Activity.State)
	}
	g.Commit(r1)
	for tick := 0; tick < 5; tick++ {
		r := g.Next()
		if r.Activity.Details != "only" || r.Activity.State != "only" {
			t.Fatalf("тик %d: получено (%q, %q), ожидалось (only, only)", tick, r.Activity.Details, r.Activity.State)
		}
		g.Commit(r)
	}
}

func TestTextsRelaxDistinctnessAfterReload(t *testing.T) {
	// Сначала в пуле один текст: оба слота получают "A".
	cfgA := mustActivityConfig(t, `{"text_fields":["details","state"],"texts":["A"]}`)
	g := New(cfgA, 11)
	r1 := g.Next()
	if r1.Activity.Details != "A" || r1.Activity.State != "A" {
		t.Fatalf("до перезагрузки: получено (%q, %q), ожидалось (A, A)", r1.Activity.Details, r1.Activity.State)
	}
	g.Commit(r1)

	// После перезагрузки в пуле "A" и "B": оба слота обязаны избежать "A",
	// поэтому различимость внутри тика уступает правилу "без повтора".
	cfgB := mustActivityConfig(t, `{"text_fields":["details","state"],"texts":["A","B"]}`)
	g.Update(cfgB)
	r2 := g.Next()
	if r2.Activity.Details != "B" || r2.Activity.State != "B" {
		t.Fatalf("после перезагрузки: получено (%q, %q), ожидалось (B, B)", r2.Activity.Details, r2.Activity.State)
	}
	g.Commit(r2)

	// Следующий тик снова не повторяет "B" ни в одном слоте.
	r3 := g.Next()
	if r3.Activity.Details != "A" || r3.Activity.State != "A" {
		t.Fatalf("тик после (B, B): получено (%q, %q), ожидалось (A, A)", r3.Activity.Details, r3.Activity.State)
	}
}

func TestStateCommittedOnlyByCommit(t *testing.T) {
	cfg := mustActivityConfig(t, `{"text_fields":["details"],"texts":["A","B"]}`)
	g := New(cfg, 5)

	r1 := g.Next()
	g.Commit(r1)
	shown := r1.Activity.Details

	// Без Commit предыдущее значение не меняется, поэтому все следующие
	// попытки обязаны избегать уже показанный текст.
	for i := 0; i < 20; i++ {
		r := g.Next()
		if r.Activity.Details == shown {
			t.Fatalf("попытка %d: сгенерирован уже показанный текст %q без Commit", i, shown)
		}
		if r.Activity.Details != "A" && r.Activity.Details != "B" {
			t.Fatalf("попытка %d: неизвестный текст %q", i, r.Activity.Details)
		}
	}

	r2 := g.Next()
	g.Commit(r2)
	shown = r2.Activity.Details
	for i := 0; i < 20; i++ {
		if got := g.Next().Activity.Details; got == shown {
			t.Fatalf("попытка %d: повтор после Commit значения %q", i, shown)
		}
	}
}

func TestPickIndexNoRepeatAndSingleElement(t *testing.T) {
	// Пул из двух элементов обязан чередоваться.
	g := New(config.ActivityConfig{}, 9)
	prev := -1
	for i := 0; i < 20; i++ {
		idx := g.pickIndex(2, prev)
		if idx != 0 && idx != 1 {
			t.Fatalf("pickIndex(2, %d) = %d", prev, idx)
		}
		if prev >= 0 && idx == prev {
			t.Fatalf("pickIndex(2, %d) вернул тот же индекс", prev)
		}
		prev = idx
	}
	// Пул из одного элемента: всегда 0.
	for i := 0; i < 5; i++ {
		if got := g.pickIndex(1, 0); got != 0 {
			t.Fatalf("pickIndex(1, 0) = %d, ожидалось 0", got)
		}
	}
	// Нет предыдущего значения — индекс в пределах пула.
	for i := 0; i < 50; i++ {
		got := g.pickIndex(3, -1)
		if got < 0 || got >= 3 {
			t.Fatalf("pickIndex(3, -1) = %d", got)
		}
	}
}

func TestTypePoolAlternatesAndZeroIsEmitted(t *testing.T) {
	cfg := mustActivityConfig(t, `{"type":[0,2],"texts":["a"]}`)
	g := New(cfg, 8)
	prev := -1
	for tick := 0; tick < 20; tick++ {
		res := g.Next()
		a := res.Activity
		if a.Type == nil {
			t.Fatalf("тик %d: type не задан", tick)
		}
		if prev >= 0 && *a.Type == prev {
			t.Fatalf("тик %d: type повторил %d", tick, prev)
		}
		if *a.Type != 0 && *a.Type != 2 {
			t.Fatalf("тик %d: неожиданный type %d", tick, *a.Type)
		}
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		if *a.Type == 0 && !containsKey(raw, "type") {
			t.Fatalf("тик %d: type=0 пропал при сериализации: %s", tick, raw)
		}
		prev = *a.Type
		g.Commit(res)
	}
}

func containsKey(raw []byte, key string) bool {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return false
	}
	_, ok := m[key]
	return ok
}

func TestOptionalBlocksOmitted(t *testing.T) {
	cfg := mustActivityConfig(t, `{"type":[],"texts":["a"],"text_fields":["details"],"timestamps":{"mode":"off"}}`)
	g := New(cfg, 2)
	a := g.Next().Activity
	if a.Type != nil || a.StatusDisplayType != nil {
		t.Errorf("пустые пулы не должны задавать type/status_display_type")
	}
	if a.Timestamps != nil || a.Assets != nil || a.Party != nil || a.Buttons != nil || a.Instance {
		t.Errorf("выключенные блоки не должны попадать в активность: %+v", a)
	}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for _, key := range []string{"timestamps", "assets", "party", "buttons", "type", "status_display_type", "instance", "details_url", "state", "state_url"} {
		if containsKey(raw, key) {
			t.Errorf("в JSON не должно быть поля %q: %s", key, raw)
		}
	}
	if !containsKey(raw, "details") {
		t.Errorf("в JSON должно быть поле details: %s", raw)
	}
}

func TestInstanceFlag(t *testing.T) {
	cfg := mustActivityConfig(t, `{"texts":["a"],"instance":true}`)
	g := New(cfg, 2)
	a := g.Next().Activity
	if !a.Instance {
		t.Fatalf("ожидалось instance=true")
	}
	raw, _ := json.Marshal(a)
	if !containsKey(raw, "instance") {
		t.Fatalf("instance=true должен попадать в JSON: %s", raw)
	}
}

func TestStatusDisplayTypeZeroIsEmitted(t *testing.T) {
	cfg := mustActivityConfig(t, `{"status_display_type":[0],"texts":["a"]}`)
	g := New(cfg, 2)
	a := g.Next().Activity
	if a.StatusDisplayType == nil || *a.StatusDisplayType != 0 {
		t.Fatalf("status_display_type = %v, ожидалось 0", a.StatusDisplayType)
	}
	raw, _ := json.Marshal(a)
	if !containsKey(raw, "status_display_type") {
		t.Fatalf("status_display_type=0 пропал при сериализации: %s", raw)
	}
}

func TestTimestampsModes(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	const minute = int64(60000)

	t.Run("off", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"timestamps":{"mode":"off"}}`)
		g := New(cfg, 1)
		g.now = func() time.Time { return now }
		if ts := g.Next().Activity.Timestamps; ts != nil {
			t.Fatalf("timestamps = %+v, ожидалось nil", ts)
		}
	})

	t.Run("elapsed", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"timestamps":{"mode":"elapsed","elapsed_minutes":[10,10],"remaining_minutes":[7,7]}}`)
		g := New(cfg, 1)
		g.now = func() time.Time { return now }
		ts := g.Next().Activity.Timestamps
		if ts == nil || ts.Start == nil || ts.End != nil {
			t.Fatalf("timestamps = %+v, ожидались только start", ts)
		}
		if want := now.UnixMilli() - 10*minute; *ts.Start != want {
			t.Errorf("start = %d, ожидалось %d", *ts.Start, want)
		}
	})

	t.Run("remaining", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"timestamps":{"mode":"remaining","elapsed_minutes":[10,10],"remaining_minutes":[7,7]}}`)
		g := New(cfg, 1)
		g.now = func() time.Time { return now }
		ts := g.Next().Activity.Timestamps
		if ts == nil || ts.Start != nil || ts.End == nil {
			t.Fatalf("timestamps = %+v, ожидались только end", ts)
		}
		if want := now.UnixMilli() + 7*minute; *ts.End != want {
			t.Errorf("end = %d, ожидалось %d", *ts.End, want)
		}
	})

	t.Run("both с диапазонами", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"timestamps":{"mode":"both","elapsed_minutes":[1,5],"remaining_minutes":[10,20]}}`)
		g := New(cfg, 17)
		g.now = func() time.Time { return now }
		for tick := 0; tick < 300; tick++ {
			ts := g.Next().Activity.Timestamps
			if ts == nil || ts.Start == nil || ts.End == nil {
				t.Fatalf("тик %d: ожидались start и end", tick)
			}
			elapsed := now.UnixMilli() - *ts.Start
			remaining := *ts.End - now.UnixMilli()
			if elapsed < 1*minute || elapsed > 5*minute {
				t.Fatalf("тик %d: elapsed = %d мс вне [1, 5] минут", tick, elapsed)
			}
			if remaining < 10*minute || remaining > 20*minute {
				t.Fatalf("тик %d: remaining = %d мс вне [10, 20] минут", tick, remaining)
			}
		}
	})

	t.Run("random выбирает только допустимые комбинации", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"timestamps":{"mode":"random","elapsed_minutes":[2,2],"remaining_minutes":[7,7]}}`)
		g := New(cfg, 23)
		g.now = func() time.Time { return now }
		sawStart, sawEnd, sawBoth := false, false, false
		for tick := 0; tick < 300; tick++ {
			ts := g.Next().Activity.Timestamps
			if ts == nil {
				t.Fatalf("тик %d: режим random не должен возвращать nil", tick)
			}
			hasStart, hasEnd := ts.Start != nil, ts.End != nil
			switch {
			case hasStart && !hasEnd:
				sawStart = true
				if want := now.UnixMilli() - 2*minute; *ts.Start != want {
					t.Fatalf("тик %d: start = %d, ожидалось %d", tick, *ts.Start, want)
				}
			case !hasStart && hasEnd:
				sawEnd = true
				if want := now.UnixMilli() + 7*minute; *ts.End != want {
					t.Fatalf("тик %d: end = %d, ожидалось %d", tick, *ts.End, want)
				}
			case hasStart && hasEnd:
				sawBoth = true
				if want := now.UnixMilli() - 2*minute; *ts.Start != want {
					t.Fatalf("тик %d: start = %d, ожидалось %d", tick, *ts.Start, want)
				}
				if want := now.UnixMilli() + 7*minute; *ts.End != want {
					t.Fatalf("тик %d: end = %d, ожидалось %d", tick, *ts.End, want)
				}
			default:
				t.Fatalf("тик %d: timestamps без start и end", tick)
			}
		}
		if !sawStart || !sawEnd || !sawBoth {
			t.Errorf("за 300 тиков random должен был встретить elapsed, remaining и both (start=%v, end=%v, both=%v)", sawStart, sawEnd, sawBoth)
		}
	})
}

func TestPartyModes(t *testing.T) {
	base := `{"texts":["a"],"party":{"enabled":true,"current":[3,3],"max":[10,10],"id":%s}}`

	t.Run("random", func(t *testing.T) {
		g := New(mustActivityConfig(t, fmt.Sprintf(base, `"random"`)), 31)
		prevID := ""
		for tick := 0; tick < 10; tick++ {
			p := g.Next().Activity.Party
			if p == nil || len(p.Size) != 2 || p.Size[0] != 3 || p.Size[1] != 10 {
				t.Fatalf("тик %d: неожиданный party %+v", tick, p)
			}
			if !isHex32(p.ID) {
				t.Fatalf("тик %d: id = %q, ожидались 32 hex-символа", tick, p.ID)
			}
			if p.ID == prevID {
				t.Fatalf("тик %d: случайный id повторился (%q)", tick, p.ID)
			}
			prevID = p.ID
		}
	})

	t.Run("stable", func(t *testing.T) {
		g := New(mustActivityConfig(t, fmt.Sprintf(base, `"stable"`)), 31)
		first := g.Next().Activity.Party.ID
		if !isHex32(first) {
			t.Fatalf("id = %q, ожидались 32 hex-символа", first)
		}
		for tick := 0; tick < 10; tick++ {
			if id := g.Next().Activity.Party.ID; id != first {
				t.Fatalf("тик %d: stable id изменился с %q на %q", tick, first, id)
			}
		}
	})

	t.Run("none", func(t *testing.T) {
		g := New(mustActivityConfig(t, fmt.Sprintf(base, `"none"`)), 31)
		p := g.Next().Activity.Party
		if p == nil || p.ID != "" || len(p.Size) != 2 {
			t.Fatalf("party = %+v, ожидались только size без id", p)
		}
	})

	t.Run("литеральный id", func(t *testing.T) {
		g := New(mustActivityConfig(t, fmt.Sprintf(base, `"my-party-42"`)), 31)
		p := g.Next().Activity.Party
		if p == nil || p.ID != "my-party-42" {
			t.Fatalf("party = %+v, ожидался id my-party-42", p)
		}
	})

	t.Run("disabled", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"party":{"enabled":false,"current":[3,3],"max":[10,10],"id":"random"}}`)
		g := New(cfg, 31)
		if p := g.Next().Activity.Party; p != nil {
			t.Fatalf("party = %+v, ожидалось nil", p)
		}
	})
}

func TestPartyClampAndRandomness(t *testing.T) {
	// current=[10,10], max=[1,10]: случайное max всегда ≤ 10, поэтому оно
	// обязано подниматься до current=10.
	cfg := mustActivityConfig(t, `{"texts":["a"],"party":{"enabled":true,"current":[10,10],"max":[1,10],"id":"none"}}`)
	g := New(cfg, 77)
	for tick := 0; tick < 50; tick++ {
		p := g.Next().Activity.Party
		if p.Size[0] != 10 || p.Size[1] != 10 {
			t.Fatalf("тик %d: size = %v, ожидалось [10, 10]", tick, p.Size)
		}
	}

	// Значения размера пати случайны и меняются от тика к тику.
	cfg = mustActivityConfig(t, `{"texts":["a"],"party":{"enabled":true,"current":[1,50],"max":[50,100],"id":"none"}}`)
	g = New(cfg, 78)
	prev := [2]int{-1, -1}
	changes := 0
	for tick := 0; tick < 100; tick++ {
		p := g.Next().Activity.Party
		if p.Size[0] < 1 || p.Size[0] > 50 || p.Size[1] < 50 || p.Size[1] > 100 || p.Size[0] > p.Size[1] {
			t.Fatalf("тик %d: недопустимый size = %v", tick, p.Size)
		}
		if p.Size[0] != prev[0] || p.Size[1] != prev[1] {
			changes++
		}
		prev = [2]int{p.Size[0], p.Size[1]}
	}
	if changes < 90 {
		t.Errorf("размер пати менялся только %d раз из 100 — похоже, значения не случайны", changes)
	}

	// Если случайное max меньше случайного current, оно поднимается до current.
	cfg = mustActivityConfig(t, `{"texts":["a"],"party":{"enabled":true,"current":[1,10],"max":[1,10],"id":"none"}}`)
	g = New(cfg, 79)
	clamped := 0
	for tick := 0; tick < 300; tick++ {
		p := g.Next().Activity.Party
		if p.Size[0] < 1 || p.Size[0] > 10 || p.Size[1] < p.Size[0] || p.Size[1] > 10 {
			t.Fatalf("тик %d: недопустимый size = %v", tick, p.Size)
		}
		if p.Size[0] > 1 && p.Size[1] == p.Size[0] {
			clamped++
		}
	}
	if clamped == 0 {
		t.Errorf("не встретилось ни одного тика с поднятым max — проверка ограничения неинформативна")
	}
}

func TestButtons(t *testing.T) {
	pool := `[
		{"label":"K1","url":"https://example.com/b1"},
		{"label":"K2","url":"https://example.com/b2"},
		{"label":"K3","url":"https://example.com/b3"}
	]`

	t.Run("количество, пары и отсутствие повтора", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"buttons":{"enabled":true,"min_count":1,"max_count":2,"pool":`+pool+`}}`)
		g := New(cfg, 41)
		prevSig := ""
		counts := map[int]int{}
		seen := map[string]bool{
			"K1|https://example.com/b1": true,
			"K2|https://example.com/b2": true,
			"K3|https://example.com/b3": true,
		}
		for tick := 0; tick < 300; tick++ {
			res := g.Next()
			btns := res.Activity.Buttons
			if len(btns) < 1 || len(btns) > 2 {
				t.Fatalf("тик %d: число кнопок %d вне [1, 2]", tick, len(btns))
			}
			counts[len(btns)]++
			withinTick := map[string]bool{}
			for _, b := range btns {
				key := b.Label + "|" + b.URL
				if !seen[key] {
					t.Fatalf("тик %d: кнопка %q не из пула или метка не совпадает со ссылкой", tick, key)
				}
				if withinTick[key] {
					t.Fatalf("тик %d: кнопка %q повторяется внутри тика", tick, key)
				}
				withinTick[key] = true
			}
			sig := buttonsSig(t, btns)
			if sig == prevSig {
				t.Fatalf("тик %d: набор кнопок совпал с предыдущим тиком: %s", tick, sig)
			}
			prevSig = sig
			g.Commit(res)
		}
		if counts[1] == 0 || counts[2] == 0 {
			t.Errorf("за 300 тиков должны встретиться и 1, и 2 кнопки, получено: %v", counts)
		}
	})

	t.Run("одна кнопка из двух чередуется", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"buttons":{"enabled":true,"min_count":1,"max_count":1,"pool":[{"label":"A","url":"https://example.com/a"},{"label":"B","url":"https://example.com/b"}]}}`)
		g := New(cfg, 43)
		prevLabel := ""
		for tick := 0; tick < 30; tick++ {
			res := g.Next()
			btns := res.Activity.Buttons
			if len(btns) != 1 {
				t.Fatalf("тик %d: кнопок %d, ожидалась 1", tick, len(btns))
			}
			if btns[0].Label == prevLabel {
				t.Fatalf("тик %d: кнопка %q повторилась", tick, btns[0].Label)
			}
			prevLabel = btns[0].Label
			g.Commit(res)
		}
	})

	t.Run("две кнопки из двух меняют порядок", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"buttons":{"enabled":true,"min_count":2,"max_count":2,"pool":[{"label":"A","url":"https://example.com/a"},{"label":"B","url":"https://example.com/b"}]}}`)
		g := New(cfg, 47)
		prevSig := ""
		for tick := 0; tick < 30; tick++ {
			res := g.Next()
			sig := buttonsSig(t, res.Activity.Buttons)
			if sig == prevSig {
				t.Fatalf("тик %d: последовательность кнопок повторилась: %s", tick, sig)
			}
			prevSig = sig
			g.Commit(res)
		}
	})

	t.Run("ноль кнопок", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"buttons":{"enabled":true,"min_count":0,"max_count":0,"pool":`+pool+`}}`)
		g := New(cfg, 49)
		for tick := 0; tick < 10; tick++ {
			if btns := g.Next().Activity.Buttons; len(btns) != 0 {
				t.Fatalf("тик %d: ожидалось 0 кнопок, получено %d", tick, len(btns))
			}
		}
	})

	t.Run("выключенные кнопки", func(t *testing.T) {
		cfg := mustActivityConfig(t, `{"texts":["a"],"buttons":{"enabled":false,"pool":`+pool+`}}`)
		g := New(cfg, 49)
		if btns := g.Next().Activity.Buttons; btns != nil {
			t.Fatalf("кнопки = %v, ожидалось nil", btns)
		}
	})
}

func TestDifferentSeedsGiveDifferentSequences(t *testing.T) {
	cfg := mustActivityConfig(t, `{"texts":["A","B","C","D","E","F","G","H"],"text_fields":["details","state","large_text","small_text"],"assets":{"large_image":["l"],"small_image":["s"]}}`)
	seq := func(seed int64) []string {
		g := New(cfg, seed)
		out := make([]string, 20)
		for i := range out {
			r := g.Next()
			a := r.Activity
			out[i] = a.Details + "|" + a.State + "|" + a.Assets.LargeText + "|" + a.Assets.SmallText
			g.Commit(r)
		}
		return out
	}
	a, b := seq(1), seq(2)
	same := 0
	for i := range a {
		if a[i] == b[i] {
			same++
		}
	}
	if same == len(a) {
		t.Fatalf("разные seed дали одинаковые последовательности: %v", a)
	}
}

func TestStablePartyIDResetsWhenIDModeChanges(t *testing.T) {
	cfgStable := mustActivityConfig(t, `{"texts":["a"],"party":{"enabled":true,"current":[1,2],"max":[2,4],"id":"stable"}}`)
	g := New(cfgStable, 51)
	id1 := g.Next().Activity.Party.ID

	cfgRandom := mustActivityConfig(t, `{"texts":["a"],"party":{"enabled":true,"current":[1,2],"max":[2,4],"id":"random"}}`)
	g.Update(cfgRandom)
	idRandom := g.Next().Activity.Party.ID
	if idRandom == id1 {
		t.Fatalf("после смены режима id на random id не должен совпадать со старым stable id")
	}

	g.Update(cfgStable)
	id2 := g.Next().Activity.Party.ID
	if !isHex32(id2) {
		t.Fatalf("id = %q, ожидались 32 hex-символа", id2)
	}
	g.Update(cfgStable)
	if id3 := g.Next().Activity.Party.ID; id3 != id2 {
		t.Fatalf("stable id должен сохраняться при перезагрузке без смены режима: %q → %q", id2, id3)
	}
}
