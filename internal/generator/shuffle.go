package generator

import (
	"bloodthorn-presence/internal/activity"
	"bloodthorn-presence/internal/config"
	"bloodthorn-presence/internal/jsonx"
)

// Shuffle-bag ("мешок") support. Every pool keeps a bag of values that have
// not been shown yet in the current cycle. Values are drawn from the bag in
// random order; when it is empty it is refilled with the whole pool (minus
// values that are somehow still waiting). Consecutive repeats are still
// avoided at the boundary between two bags.

func cloneBags(in map[string][]string) map[string][]string {
	out := make(map[string][]string, len(in)+8)
	for k, v := range in {
		if len(v) > 0 {
			out[k] = append([]string(nil), v...)
		}
	}
	return out
}

// filterBag drops values that are no longer part of the pool and duplicates.
func (g *Generator) filterBag(bag, pool []string) []string {
	if len(bag) == 0 {
		return nil
	}
	inPool := make(map[string]bool, len(pool))
	for _, v := range pool {
		inPool[v] = true
	}
	seen := make(map[string]bool, len(bag))
	out := make([]string, 0, len(bag))
	for _, v := range bag {
		if inPool[v] && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func (g *Generator) shuffled(values []string) []string {
	out := append([]string(nil), values...)
	g.rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

// drawBag returns one value for a single-value pool field.
func (g *Generator) drawBag(key string, pool []string, prev string, nextBags map[string][]string) string {
	if len(pool) == 0 {
		return ""
	}
	if len(pool) == 1 {
		nextBags[key] = nil
		return pool[0]
	}
	bag := g.filterBag(nextBags[key], pool)
	if len(bag) == 0 {
		bag = g.shuffled(pool)
		if bag[0] == prev {
			j := 1 + g.rng.Intn(len(bag)-1)
			bag[0], bag[j] = bag[j], bag[0]
		}
	}
	idx := g.rng.Intn(len(bag))
	if bag[idx] == prev && len(bag) > 1 {
		// The only way this happens is a pool edited between ticks; pick
		// another value from the bag when one exists.
		idx = (idx + 1 + g.rng.Intn(len(bag)-1)) % len(bag)
	}
	v := bag[idx]
	bag = append(bag[:idx], bag[idx+1:]...)
	nextBags[key] = bag
	return v
}

// assignTextsBag draws distinct texts for all active slots and advances the
// shared text bag. A bag is always drained completely before a new shuffled
// bag is opened: if fewer than n values remain, all of them are used in this
// tick and the remaining slots are filled from the new bag. This guarantees
// that no text repeats until every text of the pool has been shown, even when
// the pool size is not a multiple of the number of slots. Returns false when
// the previous values make the requirements impossible; the caller then falls
// back to the regular logic.
func (g *Generator) assignTextsBag(slots []string, next map[string]string, nextBags map[string][]string) (map[string]string, bool) {
	pool := g.cfg.Texts
	n, m := len(slots), len(pool)
	if n == 0 || m < n || m == 0 {
		return nil, false
	}
	prevVals := make([]string, n)
	for i, s := range slots {
		prevVals[i] = g.prev["text:"+s]
	}

	bag := g.filterBag(nextBags["texts"], pool)
	var chosen, leftover []string
	var ok bool

	if len(bag) >= n {
		// Draw n values from the current bag, leaving the rest for later
		// ticks of the same cycle.
		try := func(avoidPrev bool) ([]string, []string, bool) {
			used := make([]bool, len(bag))
			out := make([]string, n)
			var dfs func(i int) bool
			dfs = func(i int) bool {
				if i == n {
					return true
				}
				for _, j := range g.rng.Perm(len(bag)) {
					if used[j] {
						continue
					}
					v := bag[j]
					if avoidPrev && prevVals[i] != "" && v == prevVals[i] {
						continue
					}
					used[j] = true
					out[i] = v
					if dfs(i + 1) {
						return true
					}
					used[j] = false
				}
				return false
			}
			if !dfs(0) {
				return nil, nil, false
			}
			rest := make([]string, 0, len(bag)-n)
			for j, v := range bag {
				if !used[j] {
					rest = append(rest, v)
				}
			}
			return out, rest, true
		}
		chosen, leftover, ok = try(true)
		if !ok {
			chosen, leftover, ok = try(false)
		}
		if !ok {
			return nil, false
		}
	} else {
		// The current bag is shorter than the number of slots: drain all its
		// values in this tick, then open a fresh shuffled bag for the rest.
		oldVals := append([]string(nil), bag...)
		fresh := g.shuffled(pool)
		oldSet := make(map[string]bool, len(oldVals))
		for _, v := range oldVals {
			oldSet[v] = true
		}
		needFresh := n - len(oldVals)

		try := func(avoidPrev bool) ([]string, []string, bool) {
			oldUsed := make([]bool, len(oldVals))
			freshUsed := make([]bool, len(fresh))
			freshCount := 0
			out := make([]string, n)
			type option struct {
				old bool
				idx int
			}
			var dfs func(i int) bool
			dfs = func(i int) bool {
				if i == n {
					for _, u := range oldUsed {
						if !u {
							return false
						}
					}
					return freshCount == needFresh
				}
				options := make([]option, 0, len(oldVals)+len(fresh))
				for j := range oldVals {
					if !oldUsed[j] {
						options = append(options, option{old: true, idx: j})
					}
				}
				if freshCount < needFresh {
					for j, v := range fresh {
						if freshUsed[j] || oldSet[v] {
							continue
						}
						options = append(options, option{idx: j})
					}
				}
				for _, k := range g.rng.Perm(len(options)) {
					o := options[k]
					var v string
					if o.old {
						v = oldVals[o.idx]
					} else {
						v = fresh[o.idx]
					}
					if avoidPrev && prevVals[i] != "" && v == prevVals[i] {
						continue
					}
					if o.old {
						oldUsed[o.idx] = true
					} else {
						freshUsed[o.idx] = true
						freshCount++
					}
					out[i] = v
					if dfs(i + 1) {
						return true
					}
					if o.old {
						oldUsed[o.idx] = false
					} else {
						freshUsed[o.idx] = false
						freshCount--
					}
				}
				return false
			}
			if !dfs(0) {
				return nil, nil, false
			}
			rest := make([]string, 0, len(fresh)-freshCount)
			for j, v := range fresh {
				if !freshUsed[j] {
					rest = append(rest, v)
				}
			}
			return out, rest, true
		}
		chosen, leftover, ok = try(true)
		if !ok {
			chosen, leftover, ok = try(false)
		}
		if !ok {
			return nil, false
		}
	}

	res := make(map[string]string, n)
	for i, s := range slots {
		v := chosen[i]
		res[s] = v
		next["text:"+s] = v
	}
	nextBags["texts"] = leftover
	return res, true
}

func buttonBagKey(b activity.Button) string {
	return b.Label + "\x00" + b.URL
}

// pickButtonsBag selects count distinct buttons for one tick from the button
// bag. Like the text bag, a bag is drained completely before the next shuffled
// bag is opened. The label+URL pair stays intact and the resulting sequence
// never equals the previous sequence when an alternative exists.
func (g *Generator) pickButtonsBag(b config.ButtonsConfig, count int, next map[string]string, nextBags map[string][]string) []activity.Button {
	keys := make([]string, len(b.Pool))
	lookup := make(map[string]activity.Button, len(b.Pool))
	for i, e := range b.Pool {
		ab := activity.Button{Label: e.Label, URL: e.URL}
		k := buttonBagKey(ab)
		keys[i] = k
		lookup[k] = ab
	}
	if count > len(keys) {
		count = len(keys)
	}
	if count <= 0 {
		nextBags["buttons"] = g.filterBag(nextBags["buttons"], keys)
		next["buttons"] = ""
		return nil
	}

	bag := g.filterBag(nextBags["buttons"], keys)
	var chosen, leftover []string
	if len(bag) >= count {
		picked := g.rng.Perm(len(bag))[:count]
		used := make([]bool, len(bag))
		chosen = make([]string, 0, count)
		for _, j := range picked {
			used[j] = true
			chosen = append(chosen, bag[j])
		}
		leftover = make([]string, 0, len(bag)-count)
		for j, v := range bag {
			if !used[j] {
				leftover = append(leftover, v)
			}
		}
	} else {
		oldVals := append([]string(nil), bag...)
		oldSet := make(map[string]bool, len(oldVals))
		for _, v := range oldVals {
			oldSet[v] = true
		}
		fresh := g.shuffled(keys)
		needFresh := count - len(oldVals)
		candidates := make([]int, 0, len(fresh))
		for j, v := range fresh {
			if !oldSet[v] {
				candidates = append(candidates, j)
			}
		}
		if len(candidates) < needFresh {
			// Defensive fallback; validation prevents this.
			return nil
		}
		freshUsed := make([]bool, len(fresh))
		chosen = append([]string(nil), oldVals...)
		for _, p := range g.rng.Perm(len(candidates))[:needFresh] {
			j := candidates[p]
			freshUsed[j] = true
			chosen = append(chosen, fresh[j])
		}
		leftover = make([]string, 0, len(fresh)-needFresh)
		for j, v := range fresh {
			if !freshUsed[j] {
				leftover = append(leftover, v)
			}
		}
	}
	chosen = g.shuffled(chosen)

	prevSig := g.prev["buttons"]
	sigOf := func(keys []string) string {
		btns := make([]activity.Button, len(keys))
		for i, k := range keys {
			btns[i] = lookup[k]
		}
		raw, err := jsonx.Marshal(btns)
		if err != nil {
			return ""
		}
		return string(raw)
	}

	if count == 1 && sigOf(chosen) == prevSig && len(leftover) > 0 {
		// Put the repeated button back into the bag and take another one.
		// Any remaining key differs from chosen[0] because keys are unique.
		chosen[0], leftover[0] = leftover[0], chosen[0]
	} else if count == 2 && sigOf(chosen) == prevSig {
		chosen[0], chosen[1] = chosen[1], chosen[0]
	}

	sig := sigOf(chosen)
	ordered := make([]activity.Button, len(chosen))
	for i, k := range chosen {
		ordered[i] = lookup[k]
	}
	nextBags["buttons"] = leftover
	next["buttons"] = sig
	return ordered
}
