package generator

import (
	"fmt"
	"testing"
	"time"

	"bloodthorn-presence/internal/activity"
)

func fixedGenerator(t *testing.T, activityJSON string, seed int64) *Generator {
	t.Helper()
	cfg := mustActivityConfig(t, activityJSON)
	g := New(cfg, seed)
	now := time.UnixMilli(1_700_000_000_000)
	g.now = func() time.Time { return now }
	return g
}

func TestShuffleBagSingleValuePools(t *testing.T) {
	g := fixedGenerator(t, `{
		"shuffle_bag": true,
		"type": [0, 2, 3, 5],
		"status_display_type": [0, 1, 2],
		"text_fields": ["details"],
		"texts": ["t1", "t2", "t3", "t4", "t5"],
		"details_url": ["https://example.com/u1", "https://example.com/u2", "https://example.com/u3", "https://example.com/u4"],
		"timestamps": {"mode": "elapsed", "elapsed_minutes": [1, 10]},
		"assets": {
			"large_image": ["l1", "l2", "l3"],
			"large_url": ["https://example.com/l1", "https://example.com/l2"],
			"small_image": ["s1", "s2", "s3", "s4"],
			"small_url": ["https://example.com/s1", "https://example.com/s2", "https://example.com/s3"]
		}
	}`, 7)

	fields := []struct {
		name string
		pool []string
		get  func(act *activity.Activity) string
	}{
		{"type", []string{"0", "2", "3", "5"}, func(a *activity.Activity) string { return fmt.Sprint(*a.Type) }},
		{"status_display_type", []string{"0", "1", "2"}, func(a *activity.Activity) string { return fmt.Sprint(*a.StatusDisplayType) }},
		{"details", []string{"t1", "t2", "t3", "t4", "t5"}, func(a *activity.Activity) string { return a.Details }},
		{"details_url", []string{"https://example.com/u1", "https://example.com/u2", "https://example.com/u3", "https://example.com/u4"}, func(a *activity.Activity) string { return a.DetailsURL }},
		{"large_image", []string{"l1", "l2", "l3"}, func(a *activity.Activity) string { return a.Assets.LargeImage }},
		{"large_url", []string{"https://example.com/l1", "https://example.com/l2"}, func(a *activity.Activity) string { return a.Assets.LargeURL }},
		{"small_image", []string{"s1", "s2", "s3", "s4"}, func(a *activity.Activity) string { return a.Assets.SmallImage }},
		{"small_url", []string{"https://example.com/s1", "https://example.com/s2", "https://example.com/s3"}, func(a *activity.Activity) string { return a.Assets.SmallURL }},
	}

	const ticks = 60 // divisible by every pool length (2, 3, 4 and 5)
	values := make(map[string][]string)
	prev := make(map[string]string)

	for tick := 0; tick < ticks; tick++ {
		res := g.Next()
		g.Commit(res)
		a := res.Activity
		for _, f := range fields {
			v := f.get(a)
			if p, ok := prev[f.name]; ok && p == v {
				t.Fatalf("тик %d: поле %s повторило предыдущее значение %q", tick, f.name, v)
			}
			prev[f.name] = v
			values[f.name] = append(values[f.name], v)
		}
	}

	for _, f := range fields {
		want := make(map[string]bool, len(f.pool))
		for _, v := range f.pool {
			want[v] = true
		}
		got := values[f.name]
		// Each full bag cycle must contain every pool value exactly once.
		for start := 0; start < len(got); start += len(f.pool) {
			seen := make(map[string]int, len(f.pool))
			for _, v := range got[start : start+len(f.pool)] {
				if !want[v] {
					t.Fatalf("поле %s: значение %q отсутствует в пуле %v", f.name, v, f.pool)
				}
				seen[v]++
			}
			for v := range want {
				if seen[v] != 1 {
					t.Fatalf("поле %s: в цикле %d..%d значение %q встретилось %d раз (ожидалось 1): %v",
						f.name, start, start+len(f.pool)-1, v, seen[v], got[start:start+len(f.pool)])
				}
			}
		}
	}
}

func TestShuffleBagTextsSharedPool(t *testing.T) {
	t.Run("even_division", func(t *testing.T) {
		g := fixedGenerator(t, `{
			"shuffle_bag": true,
			"text_fields": ["details", "state"],
			"texts": ["A", "B", "C", "D", "E", "F"],
			"timestamps": {"mode": "elapsed", "elapsed_minutes": [1, 10]}
		}`, 11)

		prevDetails, prevState := "", ""
		for group := 0; group < 10; group++ {
			seen := map[string]int{}
			for tick := 0; tick < 3; tick++ { // 3 ticks * 2 slots = 6 texts = one full bag
				res := g.Next()
				g.Commit(res)
				a := res.Activity
				if a.Details == a.State {
					t.Fatalf("группа %d тик %d: details и state совпали: %q", group, tick, a.Details)
				}
				if tick > 0 || group > 0 {
					if a.Details == prevDetails {
						t.Fatalf("details повторило предыдущее значение %q", a.Details)
					}
					if a.State == prevState {
						t.Fatalf("state повторило предыдущее значение %q", a.State)
					}
				}
				prevDetails, prevState = a.Details, a.State
				seen[a.Details]++
				seen[a.State]++
			}
			for _, v := range []string{"A", "B", "C", "D", "E", "F"} {
				if seen[v] != 1 {
					t.Fatalf("группа %d: текст %q встретился %d раз: %v", group, v, seen[v], seen)
				}
			}
		}
	})

	t.Run("odd_pool_balanced", func(t *testing.T) {
		pool := []string{"A", "B", "C", "D", "E"}
		g := fixedGenerator(t, `{
			"shuffle_bag": true,
			"text_fields": ["details", "state"],
			"texts": ["A", "B", "C", "D", "E"],
			"timestamps": {"mode": "elapsed", "elapsed_minutes": [1, 10]}
		}`, 12)

		counts := map[string]int{}
		prevDetails, prevState := "", ""
		const ticks = 50 // 100 slots = 20 full bags of 5
		for tick := 0; tick < ticks; tick++ {
			res := g.Next()
			g.Commit(res)
			a := res.Activity
			if a.Details == a.State {
				t.Fatalf("тик %d: details и state совпали: %q", tick, a.Details)
			}
			if tick > 0 {
				if a.Details == prevDetails || a.State == prevState {
					t.Fatalf("тик %d: слот повторил предыдущее значение (details=%q, state=%q)", tick, a.Details, a.State)
				}
			}
			prevDetails, prevState = a.Details, a.State
			counts[a.Details]++
			counts[a.State]++
			// Strict shuffle-bag invariant: after any prefix of ticks, no text
			// may be more than one use ahead of another.
			minC, maxC := -1, 0
			for _, pv := range pool {
				c := counts[pv]
				if minC < 0 || c < minC {
					minC = c
				}
				if c > maxC {
					maxC = c
				}
			}
			if maxC-minC > 1 {
				t.Fatalf("тик %d: нарушена очередь мешка, счётчики различаются больше чем на 1: %v", tick, counts)
			}
		}
		for _, v := range pool {
			if counts[v] != ticks*2/len(pool) {
				t.Errorf("текст %q встречается %d раз, ожидалось %d (всего: %v)", v, counts[v], ticks*2/len(pool), counts)
			}
		}
	})

	t.Run("pool_smaller_than_slots_fallback", func(t *testing.T) {
		g := fixedGenerator(t, `{
			"shuffle_bag": true,
			"text_fields": ["details", "state", "large_text"],
			"texts": ["A", "B"],
			"timestamps": {"mode": "elapsed", "elapsed_minutes": [1, 10]},
			"assets": {"large_image": ["l1"]}
		}`, 13)
		prev := [3]string{}
		for tick := 0; tick < 30; tick++ {
			res := g.Next()
			g.Commit(res)
			a := res.Activity
			vals := [3]string{a.Details, a.State, a.Assets.LargeText}
			for i, v := range vals {
				if v != "A" && v != "B" {
					t.Fatalf("тик %d: неожиданный текст %q", tick, v)
				}
				if tick > 0 && prev[i] == v {
					t.Fatalf("тик %d: слот %d повторил %q", tick, i, v)
				}
			}
			prev = vals
		}
	})
}

func TestShuffleBagButtons(t *testing.T) {
	pool := []struct {
		label string
		url   string
	}{
		{"K1", "https://example.com/b1"},
		{"K2", "https://example.com/b2"},
		{"K3", "https://example.com/b3"},
		{"K4", "https://example.com/b4"},
	}
	valid := make(map[string]bool, len(pool))
	for _, b := range pool {
		valid[b.label+"|"+b.url] = true
	}

	t.Run("one_button_cycles", func(t *testing.T) {
		g := fixedGenerator(t, `{
			"shuffle_bag": true,
			"text_fields": [],
			"timestamps": {"mode": "elapsed", "elapsed_minutes": [1, 10]},
			"buttons": {"enabled": true, "min_count": 1, "max_count": 1, "pool": [
				{"label": "K1", "url": "https://example.com/b1"},
				{"label": "K2", "url": "https://example.com/b2"},
				{"label": "K3", "url": "https://example.com/b3"},
				{"label": "K4", "url": "https://example.com/b4"}
			]}
		}`, 21)

		var seq []string
		for tick := 0; tick < 40; tick++ {
			res := g.Next()
			g.Commit(res)
			btns := res.Activity.Buttons
			if len(btns) != 1 {
				t.Fatalf("тик %d: кнопок %d, ожидалась 1", tick, len(btns))
			}
			key := btns[0].Label + "|" + btns[0].URL
			if !valid[key] {
				t.Fatalf("тик %d: неизвестная кнопка %q", tick, key)
			}
			if len(seq) > 0 && seq[len(seq)-1] == key {
				t.Fatalf("тик %d: кнопка повторилась подряд: %q", tick, key)
			}
			seq = append(seq, key)
		}
		for start := 0; start < len(seq); start += len(pool) {
			seen := map[string]int{}
			for _, key := range seq[start : start+len(pool)] {
				seen[key]++
			}
			for _, b := range pool {
				key := b.label + "|" + b.url
				if seen[key] != 1 {
					t.Fatalf("цикл %d..%d: кнопка %q встретилась %d раз", start, start+len(pool)-1, key, seen[key])
				}
			}
		}
	})

	t.Run("two_buttons_full_pool", func(t *testing.T) {
		g := fixedGenerator(t, `{
			"shuffle_bag": true,
			"text_fields": [],
			"timestamps": {"mode": "elapsed", "elapsed_minutes": [1, 10]},
			"buttons": {"enabled": true, "min_count": 2, "max_count": 2, "pool": [
				{"label": "K1", "url": "https://example.com/b1"},
				{"label": "K2", "url": "https://example.com/b2"}
			]}
		}`, 22)
		prev := ""
		for tick := 0; tick < 20; tick++ {
			res := g.Next()
			g.Commit(res)
			sig := buttonsSig(t, res.Activity.Buttons)
			if len(res.Activity.Buttons) != 2 {
				t.Fatalf("тик %d: кнопок %d, ожидалось 2", tick, len(res.Activity.Buttons))
			}
			if sig == prev {
				t.Fatalf("тик %d: набор кнопок повторился подряд: %s", tick, sig)
			}
			prev = sig
		}
	})

	t.Run("variable_count_strict_bag", func(t *testing.T) {
		g := fixedGenerator(t, `{
			"shuffle_bag": true,
			"text_fields": [],
			"timestamps": {"mode": "elapsed", "elapsed_minutes": [1, 10]},
			"buttons": {"enabled": true, "min_count": 1, "max_count": 2, "pool": [
				{"label": "K1", "url": "https://example.com/b1"},
				{"label": "K2", "url": "https://example.com/b2"},
				{"label": "K3", "url": "https://example.com/b3"},
				{"label": "K4", "url": "https://example.com/b4"}
			]}
		}`, 24)
		counts := map[string]int{}
		prevSig := ""
		for tick := 0; tick < 80; tick++ {
			res := g.Next()
			g.Commit(res)
			btns := res.Activity.Buttons
			if len(btns) < 1 || len(btns) > 2 {
				t.Fatalf("тик %d: кнопок %d вне диапазона [1, 2]", tick, len(btns))
			}
			sig := buttonsSig(t, btns)
			if sig == prevSig {
				t.Fatalf("тик %d: набор кнопок повторился подряд: %s", tick, sig)
			}
			prevSig = sig
			seenTick := map[string]bool{}
			for _, b := range btns {
				key := b.Label + "|" + b.URL
				if !valid[key] {
					t.Fatalf("тик %d: неизвестная кнопка %q", tick, key)
				}
				if seenTick[key] {
					t.Fatalf("тик %d: кнопка %q повторяется внутри тика", tick, key)
				}
				seenTick[key] = true
				counts[key]++
			}
			minC, maxC := -1, 0
			for _, b := range pool {
				c := counts[b.label+"|"+b.url]
				if minC < 0 || c < minC {
					minC = c
				}
				if c > maxC {
					maxC = c
				}
			}
			if maxC-minC > 1 {
				t.Fatalf("тик %d: нарушена очередь мешка кнопок: %v", tick, counts)
			}
		}
	})

	t.Run("two_buttons_cycles", func(t *testing.T) {
		g := fixedGenerator(t, `{
			"shuffle_bag": true,
			"text_fields": [],
			"timestamps": {"mode": "elapsed", "elapsed_minutes": [1, 10]},
			"buttons": {"enabled": true, "min_count": 2, "max_count": 2, "pool": [
				{"label": "K1", "url": "https://example.com/b1"},
				{"label": "K2", "url": "https://example.com/b2"},
				{"label": "K3", "url": "https://example.com/b3"},
				{"label": "K4", "url": "https://example.com/b4"}
			]}
		}`, 23)
		prevSig := ""
		for group := 0; group < 10; group++ {
			seen := map[string]int{}
			for tick := 0; tick < 2; tick++ { // 2 ticks * 2 buttons = one full bag of 4
				res := g.Next()
				g.Commit(res)
				btns := res.Activity.Buttons
				if len(btns) != 2 {
					t.Fatalf("тик %d: кнопок %d, ожидалось 2", tick, len(btns))
				}
				sig := buttonsSig(t, btns)
				if sig == prevSig {
					t.Fatalf("группа %d тик %d: набор кнопок повторился подряд: %s", group, tick, sig)
				}
				prevSig = sig
				for _, b := range btns {
					key := b.Label + "|" + b.URL
					if !valid[key] {
						t.Fatalf("неизвестная кнопка %q", key)
					}
					seen[key]++
				}
			}
			for _, b := range pool {
				key := b.label + "|" + b.url
				if seen[key] != 1 {
					t.Fatalf("группа %d: кнопка %q встретилась %d раз", group, key, seen[key])
				}
			}
		}
	})
}

func TestShuffleBagPoolUpdateAndToggle(t *testing.T) {
	cfg := mustActivityConfig(t, `{
		"shuffle_bag": true,
		"text_fields": ["details"],
		"texts": ["A", "B", "C"],
		"timestamps": {"mode": "elapsed", "elapsed_minutes": [1, 10]}
	}`)
	g := New(cfg, 31)
	now := time.UnixMilli(1_700_000_000_000)
	g.now = func() time.Time { return now }

	for tick := 0; tick < 2; tick++ {
		res := g.Next()
		g.Commit(res)
	}

	updated := cfg
	updated.Texts = []string{"B", "C", "D"}
	g.Update(updated)

	for tick := 0; tick < 30; tick++ {
		res := g.Next()
		g.Commit(res)
		v := res.Activity.Details
		if v != "B" && v != "C" && v != "D" {
			t.Fatalf("тик %d: после обновления пула получено устаревшее значение %q", tick, v)
		}
	}

	// Turning the mode off must restore regular random selection without errors.
	off := updated
	off.ShuffleBag = false
	g.Update(off)
	for tick := 0; tick < 10; tick++ {
		res := g.Next()
		g.Commit(res)
		v := res.Activity.Details
		if v != "B" && v != "C" && v != "D" {
			t.Fatalf("тик %d: неожиданное значение %q", tick, v)
		}
	}
}
