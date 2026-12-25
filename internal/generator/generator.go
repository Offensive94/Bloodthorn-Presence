// Package generator builds a new random Discord activity for every tick.
//
// Rules implemented here:
//   - Every pool-based field (texts, images, URLs, type, status_display_type,
//     buttons) picks a random value and avoids the value it had on the
//     previous *committed* tick whenever the pool has more than one element.
//   - All text fields (details, state, large_text, small_text) share one pool
//     (activity.texts). Within a tick the slots get different texts when the
//     pool is large enough, and no slot repeats its own previous text.
//   - Party size and timestamps are freshly randomized on every tick (they are
//     numbers, not pool values, so they are allowed to coincide by chance).
//   - A generated Result only becomes the "previous" state after Commit. If
//     Discord rejects an update (for example due to rate limiting), the next
//     update still avoids repeating what the user actually saw last.
package generator

import (
	cryptorand "crypto/rand"
	"encoding/hex"
	"fmt"
	"math/rand"
	"strconv"
	"time"

	"bloodthorn-presence/internal/activity"
	"bloodthorn-presence/internal/config"
	"bloodthorn-presence/internal/jsonx"
)

// Generator is not safe for concurrent use; the program drives it from a
// single event loop.
type Generator struct {
	cfg           config.ActivityConfig
	rng           *rand.Rand
	now           func() time.Time
	prev          map[string]string
	bags          map[string][]string
	stablePartyID string
}

// Result is one generated activity plus the generator state that is committed
// once the activity has been accepted (or printed in --dry-run mode).
type Result struct {
	Activity *activity.Activity
	nextPrev map[string]string
	nextBags map[string][]string
}

// New creates a generator with the given seed.
func New(cfg config.ActivityConfig, seed int64) *Generator {
	return &Generator{
		cfg:  cfg,
		rng:  rand.New(rand.NewSource(seed)),
		now:  time.Now,
		prev: make(map[string]string),
		bags: make(map[string][]string),
	}
}

// Update replaces the activity configuration (hot reload) while keeping the
// random generator and the previous values, so the "no repeat" rule still
// holds across a reload.
func (g *Generator) Update(cfg config.ActivityConfig) {
	if g.cfg.Party.ID != cfg.Party.ID {
		g.stablePartyID = ""
	}
	g.cfg = cfg
}

// Commit remembers the values of res as the last shown activity.
func (g *Generator) Commit(res *Result) {
	if res == nil || res.nextPrev == nil {
		return
	}
	g.prev = res.nextPrev
	if res.nextBags != nil {
		g.bags = res.nextBags
	}
}

// Next generates the next activity without changing the committed state.
func (g *Generator) Next() *Result {
	next := make(map[string]string, len(g.prev)+16)
	for k, v := range g.prev {
		next[k] = v
	}
	nextBags := cloneBags(g.bags)

	act := &activity.Activity{Instance: g.cfg.Instance}

	if v, ok := g.pickInt("type", g.cfg.Type, next, nextBags); ok {
		act.Type = &v
	}
	if v, ok := g.pickInt("status_display_type", g.cfg.StatusDisplayType, next, nextBags); ok {
		act.StatusDisplayType = &v
	}

	slots := make([]string, 0, 4)
	for _, f := range g.cfg.ActiveTextFields() {
		switch f {
		case "details", "state":
			slots = append(slots, f)
		case "large_text":
			if len(g.cfg.Assets.LargeImage) > 0 {
				slots = append(slots, f)
			}
		case "small_text":
			if len(g.cfg.Assets.SmallImage) > 0 {
				slots = append(slots, f)
			}
		}
	}
	texts := g.assignTexts(slots, next, nextBags)

	if v, ok := texts["details"]; ok {
		act.Details = v
		if u := g.pickString("details_url", g.cfg.DetailsURL, next, nextBags); u != "" {
			act.DetailsURL = u
		}
	}
	if v, ok := texts["state"]; ok {
		act.State = v
		if u := g.pickString("state_url", g.cfg.StateURL, next, nextBags); u != "" {
			act.StateURL = u
		}
	}

	var assets activity.Assets
	assetsUsed := false
	if img := g.pickString("assets.large_image", g.cfg.Assets.LargeImage, next, nextBags); img != "" {
		assets.LargeImage = img
		assetsUsed = true
		if txt, ok := texts["large_text"]; ok {
			assets.LargeText = txt
		}
		if u := g.pickString("assets.large_url", g.cfg.Assets.LargeURL, next, nextBags); u != "" {
			assets.LargeURL = u
		}
	}
	if img := g.pickString("assets.small_image", g.cfg.Assets.SmallImage, next, nextBags); img != "" {
		assets.SmallImage = img
		assetsUsed = true
		if txt, ok := texts["small_text"]; ok {
			assets.SmallText = txt
		}
		if u := g.pickString("assets.small_url", g.cfg.Assets.SmallURL, next, nextBags); u != "" {
			assets.SmallURL = u
		}
	}
	if assetsUsed {
		act.Assets = &assets
	}

	act.Timestamps = g.makeTimestamps()
	act.Party = g.makeParty()
	act.Buttons = g.pickButtons(next, nextBags)

	return &Result{Activity: act, nextPrev: next, nextBags: nextBags}
}

// pickString returns a random value from pool and stores it in next. The value
// stored in prev under key is avoided when the pool has more than one element.
// In shuffle-bag mode values are drawn from a per-field bag without
// replacement until the whole pool has been used.
func (g *Generator) pickString(key string, pool []string, next map[string]string, nextBags map[string][]string) string {
	if len(pool) == 0 {
		return ""
	}
	if g.cfg.ShuffleBag {
		v := g.drawBag(key, pool, g.prev[key], nextBags)
		next[key] = v
		return v
	}
	prevIdx := -1
	if p, ok := g.prev[key]; ok {
		for i, v := range pool {
			if v == p {
				prevIdx = i
				break
			}
		}
	}
	idx := g.pickIndex(len(pool), prevIdx)
	v := pool[idx]
	next[key] = v
	return v
}

func (g *Generator) pickInt(key string, pool []int, next map[string]string, nextBags map[string][]string) (int, bool) {
	if len(pool) == 0 {
		return 0, false
	}
	if g.cfg.ShuffleBag {
		asStrings := make([]string, len(pool))
		for i, v := range pool {
			asStrings[i] = strconv.Itoa(v)
		}
		v, _ := strconv.Atoi(g.drawBag(key, asStrings, g.prev[key], nextBags))
		next[key] = strconv.Itoa(v)
		return v, true
	}
	prevIdx := -1
	if p, ok := g.prev[key]; ok {
		for i, v := range pool {
			if strconv.Itoa(v) == p {
				prevIdx = i
				break
			}
		}
	}
	idx := g.pickIndex(len(pool), prevIdx)
	v := pool[idx]
	next[key] = strconv.Itoa(v)
	return v, true
}

// pickIndex returns a random index in [0, n) that differs from prevIdx when
// possible. prevIdx < 0 means there is no usable previous value.
func (g *Generator) pickIndex(n, prevIdx int) int {
	if n <= 0 {
		return -1
	}
	if n == 1 || prevIdx < 0 || prevIdx >= n {
		return g.rng.Intn(n)
	}
	r := g.rng.Intn(n - 1)
	if r >= prevIdx {
		r++
	}
	return r
}

// assignTexts distributes values from the shared text pool over the active
// text slots. It returns slot -> text and writes the chosen values into next.
func (g *Generator) assignTexts(slots []string, next map[string]string, nextBags map[string][]string) map[string]string {
	if g.cfg.ShuffleBag && len(slots) > 0 && len(g.cfg.Texts) >= len(slots) && len(g.cfg.Texts) > 0 {
		if res, ok := g.assignTextsBag(slots, next, nextBags); ok {
			return res
		}
		delete(nextBags, "texts")
	}
	return g.assignTextsRegular(slots, next)
}

func (g *Generator) assignTextsRegular(slots []string, next map[string]string) map[string]string {
	res := make(map[string]string, len(slots))
	n := len(slots)
	pool := g.cfg.Texts
	m := len(pool)
	if n == 0 {
		return res
	}
	if m == 0 {
		// Validation rejects this, but never panic on a bad config.
		for _, s := range slots {
			res[s] = ""
		}
		return res
	}

	prevVals := make([]string, n)
	for i, s := range slots {
		prevVals[i] = g.prev["text:"+s]
	}

	avoidPrev := m >= 2
	distinct := m >= n

	assign, ok := g.solveText(pool, prevVals, distinct, avoidPrev)
	if !ok && distinct {
		// Previous values from an older, differently configured pool can make
		// "distinct within a tick" impossible together with "no repeat".
		// Per-slot no-repeat is the stronger rule, so keep it and allow the
		// same text in two slots of one tick.
		assign, ok = g.solveText(pool, prevVals, false, avoidPrev)
	}
	if !ok {
		// Only possible when the pool has a single value.
		assign = make([]int, n)
		for i := range assign {
			assign[i] = g.rng.Intn(m)
		}
	}

	for i, s := range slots {
		v := pool[assign[i]]
		res[s] = v
		next["text:"+s] = v
	}
	return res
}

// solveText finds an assignment of pool indices to slots using a randomized
// backtracking search. n is at most 4, so this is effectively instant.
func (g *Generator) solveText(pool, prev []string, distinct, avoidPrev bool) ([]int, bool) {
	n, m := len(prev), len(pool)
	assign := make([]int, n)
	used := make([]bool, m)

	var dfs func(i int) bool
	dfs = func(i int) bool {
		if i == n {
			return true
		}
		cand := g.rng.Perm(m)
		for _, idx := range cand {
			if distinct && used[idx] {
				continue
			}
			if avoidPrev && prev[i] != "" && pool[idx] == prev[i] {
				continue
			}
			used[idx] = true
			assign[i] = idx
			if dfs(i + 1) {
				return true
			}
			used[idx] = false
		}
		return false
	}
	if !dfs(0) {
		return nil, false
	}
	return assign, true
}

func (g *Generator) makeTimestamps() *activity.Timestamps {
	mode := g.cfg.Timestamps.Mode
	if mode == "random" {
		modes := []string{"elapsed", "remaining", "both"}
		mode = modes[g.rng.Intn(len(modes))]
	}
	ts := &activity.Timestamps{}
	hasValue := false
	nowMS := g.now().UnixMilli()

	if mode == "elapsed" || mode == "both" {
		minutes := g.randInRange(g.cfg.Timestamps.ElapsedMinutes)
		start := nowMS - int64(minutes)*60000
		ts.Start = &start
		hasValue = true
	}
	if mode == "remaining" || mode == "both" {
		minutes := g.randInRange(g.cfg.Timestamps.RemainingMinutes)
		end := nowMS + int64(minutes)*60000
		ts.End = &end
		hasValue = true
	}
	if !hasValue {
		return nil
	}
	return ts
}

func (g *Generator) makeParty() *activity.Party {
	p := g.cfg.Party
	if !p.Enabled {
		return nil
	}
	cur := g.randInRange(p.Current)
	mx := g.randInRange(p.Max)
	if mx < cur {
		mx = cur
	}
	party := &activity.Party{Size: []int{cur, mx}}
	switch p.ID {
	case "none":
		// No party id: only the size is shown.
	case "random":
		party.ID = g.randomID()
	case "stable":
		if g.stablePartyID == "" {
			g.stablePartyID = g.randomID()
		}
		party.ID = g.stablePartyID
	default:
		party.ID = p.ID
	}
	return party
}

func (g *Generator) pickButtons(next map[string]string, nextBags map[string][]string) []activity.Button {
	b := g.cfg.Buttons
	if !b.Enabled || len(b.Pool) == 0 {
		next["buttons"] = ""
		return nil
	}

	lo, hi := b.MinCount, b.MaxCount
	if hi > 2 {
		hi = 2
	}
	if hi > len(b.Pool) {
		hi = len(b.Pool)
	}
	if lo < 0 {
		lo = 0
	}
	if lo > hi {
		lo = hi
	}
	count := lo
	if hi > lo {
		count = lo + g.rng.Intn(hi-lo+1)
	}
	if count == 0 {
		next["buttons"] = ""
		return nil
	}
	if g.cfg.ShuffleBag {
		return g.pickButtonsBag(b, count, next, nextBags)
	}

	prevSig := g.prev["buttons"]
	attempts := 1
	if len(b.Pool) > 1 {
		attempts = 64
	}
	var chosen []activity.Button
	var sig string
	for attempt := 0; attempt < attempts; attempt++ {
		perm := g.rng.Perm(len(b.Pool))
		chosen = make([]activity.Button, count)
		for i := 0; i < count; i++ {
			e := b.Pool[perm[i]]
			chosen[i] = activity.Button{Label: e.Label, URL: e.URL}
		}
		raw, err := jsonx.Marshal(chosen)
		if err != nil {
			sig = fmt.Sprintf("%v", chosen)
		} else {
			sig = string(raw)
		}
		if sig != prevSig {
			break
		}
	}
	next["buttons"] = sig
	return chosen
}

func (g *Generator) randInRange(r [2]int) int {
	if r[1] <= r[0] {
		return r[0]
	}
	return r[0] + g.rng.Intn(r[1]-r[0]+1)
}

func (g *Generator) randomID() string {
	var b [16]byte
	if _, err := cryptorand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("%016x%016x", g.rng.Uint64(), g.rng.Uint64())
}
