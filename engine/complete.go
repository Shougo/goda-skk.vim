package engine

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Shougo/goda.vim/sdk"
)

// The completion of readings, for the completion sources (packages
// github.com/Shougo/goda-skk.vim/cmp/source/...): they run in the same
// binary as the plugin, and ask it.

// Reading is the reading being typed (▽): Kana, and Feed the romaji not yet
// kana. PreEdit is how it shows before the cursor; VimMode is "i" or "c".
type Reading struct {
	PreEdit string
	Kana    string
	Feed    string
	VimMode string
	// Before is the text of the line before the reading, for a
	// ContextCompleter: the completion source sets it (Plugin.Reading
	// does not).
	Before string
	// Raw is the keys typed for the reading, for CompleteTypo ("" when
	// they are not known).
	Raw string
}

// Completion is a candidate of a reading that starts with the one typed.
type Completion struct {
	Reading   string
	Candidate string
	// Order is OrderPin for a candidate pinned for its reading, OrderDemote
	// for one demoted, and "" for the others.
	Order string
	// keyOff: of CompleteTypo, one of a reading that the keys typed are a
	// slip of, not known only by the fix learned (Config.TypoFile).
	keyOff bool
}

// Reading returns the reading being typed, or false when none is (or the
// input method is choosing a candidate, or is not enabled).
func (p *Plugin) Reading() (Reading, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.c
	s := &c.state
	// Not in a registration: the completion would type into the buffer,
	// under the pre-edit of the registration.
	if s.kind != stateInput || s.mode != modeOkuriNasi || c.disable || c.registering() {
		return Reading{}, false
	}
	raw, _ := s.rawRomaji()
	return Reading{PreEdit: c.pre.current, Kana: s.henkanFeed, Feed: s.feed, VimMode: c.vimMode, Raw: raw}, true
}

// CompleteTypo returns, for a reading typed that no reading of a dictionary
// file starts with (the user dictionary may have learned a typo), the
// candidates of the
// readings its keys may have been meant for (those of
// Config.TypoCorrection, whatever it is), the most plausible reading
// first. Not with romaji not yet kana.
//
// The fix learned for the reading typed (Config.TypoFile) comes first, and
// whatever the dictionaries have: see TypoFirst for where it goes.
func (p *Plugin) CompleteTypo(ctx context.Context, r Reading) []Completion {
	if r.Feed != "" {
		return nil
	}
	order := p.lib.order.orders()
	var out []Completion
	fix, learned := p.lib.typoFixes.find(r.Kana)
	if learned {
		out = append(out, Completion{Reading: fix.Fix, Candidate: fix.Word, Order: order(OkuriNasi, fix.Fix, fix.Word)})
	}
	// A reading only the user dictionary has may be a typo learned
	// (converted to katakana, say): corrected too, after it.
	if r.Raw == "" || p.lib.hasLocalPrefix(ctx, r.Kana, false) {
		return out
	}
	for _, t := range p.lib.typoReadings(ctx, p.cfg.KanaTable, r.Raw, r.Kana, typoMaxReadings, false) {
		for _, c := range p.lib.lookup(ctx, OkuriNasi, t.reading, nil) {
			if learned && t.reading == fix.Fix && candidateWord(c) == fix.Word {
				out[0].keyOff = true
				continue
			}
			out = append(out, Completion{t.reading, c, order(OkuriNasi, t.reading, candidateWord(c)), true})
		}
	}
	return out
}

// TypoFirst reports whether typo, the candidates of CompleteTypo for the
// reading typed, go before the others, as in a conversion: the fix learned
// for it was chosen often enough, or the reading is short
// (Config.TypoFirstLength) or no phrase of known words, and they have the
// readings a key off (no dictionary file nor the user dictionary has a
// reading that starts with it). They go after the first otherwise, and when a candidate of the
// reading typed is pinned, or was confirmed before though it was corrected.
func (p *Plugin) TypoFirst(ctx context.Context, typed string, typo []Completion) bool {
	if p.lib.order.hasPin(OkuriNasi, typed) {
		return false
	}
	fix, learned := p.lib.typoFixes.find(typed)
	if learned && fix.Count >= typoFixFirst {
		return true
	}
	n := slices.IndexFunc(typo, func(c Completion) bool { return c.keyOff })
	// Not before what the user dictionary learned.
	// Nor before a verb or an adjective typed whole (あたらしい is no typo
	// of あたらし).
	if n < 0 || *p.cfg.TypoFirstLength == 0 {
		return false
	}
	// A phrase corrected (no dictionary has it) is given only when sure.
	first := p.cfg.typoFirst(typed) || !p.lib.hasLocalReading(ctx, typo[n].Reading) || p.lib.unknownPhrase(ctx, typed)
	return first && !p.lib.typoFixes.isMeant(typed) && !p.lib.hasLocalPrefix(ctx, typed, true) &&
		!p.lib.inflected(ctx, typed)
}

// Complete returns the candidates of the readings that start with r (and go
// on with the kana of its feed). The readings of the user dictionary come
// first, the latest learned first (see UserDictionary), the others after,
// by reading. The first candidate of each of the user dictionary (the last
// learned of the reading) comes before the others, so that a reading
// learned does not bring up all its candidates (#27 of skkeleton).
func (p *Plugin) Complete(ctx context.Context, r Reading) []Completion {
	// Made here, not returned by functions, they stay on the stack.
	prefixes := []string{r.Kana}
	if r.Feed != "" {
		prefixes = p.feedPrefixes(r)
	}
	if len(prefixes) == 0 || r.Kana == "" && r.Feed == "" {
		return nil
	}
	// A ContextCompleter converts the reading typed: not one that the
	// feed goes on with.
	reading := ""
	if r.Feed == "" {
		reading = r.Kana
	}
	entries := p.lib.completeContext(ctx, prefixes, reading, r.Before)
	// learned: how recently each reading of the user dictionary was.
	learned := map[string]int64{}
	p.lib.recency(learned, entries)
	sortByRecency(entries, learned)
	order := p.lib.order.orders()
	completion := func(reading, c string) Completion {
		return Completion{Reading: reading, Candidate: c, Order: order(OkuriNasi, reading, candidateWord(c))}
	}
	n := 0
	for _, e := range entries {
		n += len(e.Candidates)
	}
	if n == 0 {
		return nil
	}
	out := make([]Completion, 0, n)
	for _, e := range entries {
		if _, ok := learned[e.Word]; ok && len(e.Candidates) > 0 {
			out = append(out, completion(e.Word, e.Candidates[0]))
		}
	}
	for _, e := range entries {
		cs := e.Candidates
		if _, ok := learned[e.Word]; ok && len(cs) > 0 {
			cs = cs[1:]
		}
		for _, c := range cs {
			out = append(out, completion(e.Word, c))
		}
	}
	return out
}

// feedPrefixes is the beginnings of the readings that r completes, with a
// feed: its kana, with that of each rule its feed can still become.
func (p *Plugin) feedPrefixes(r Reading) []string {
	var prefixes []string
	seen := map[string]bool{}
	for _, rule := range p.cfg.KanaTable.withPrefix(r.Feed) {
		if rule.Kana != "" && !seen[rule.Kana] {
			seen[rule.Kana] = true
			prefixes = append(prefixes, r.Kana+rule.Kana)
		}
	}
	return prefixes
}

// recency puts in learned how recently each reading of entries was
// learned in the user dictionary (none for a reading not learned).
func (l *library) recency(learned map[string]int64, entries []Entry) {
	if u := l.user; u != nil {
		for _, e := range entries {
			if at, ok := u.recency(e.Word); ok {
				learned[e.Word] = at
			}
		}
	}
}

// sortByRecency sorts entries: those learned first, the latest first, the
// others after, by reading.
func sortByRecency(entries []Entry, learned map[string]int64) {
	slices.SortStableFunc(entries, func(a, b Entry) int {
		aa, aok := learned[a.Word]
		ba, bok := learned[b.Word]
		switch {
		case aok != bok:
			if aok {
				return -1
			}
			return 1
		case aok:
			return cmp.Compare(ba, aa)
		}
		return strings.Compare(a.Word, b.Word)
	})
}

// OkuriCompletion is a candidate with okurigana for the reading typed: the
// reading split into a stem and Okuri ("たべる": "たべr" with "る").
type OkuriCompletion struct {
	Reading   string
	Candidate string
	Okuri     string
	// Order: that of Completion. The order of a candidate with okurigana is
	// that of its stem ("たべr": "食").
	Order string
}

// SplitReading is the reading of oc split as SKK writes it, its stem and
// its okurigana ("おく*り" for 送り); the reading without okurigana.
func (oc OkuriCompletion) SplitReading() string {
	if oc.Okuri == "" {
		return oc.Reading
	}
	// The stem ends with the romaji of the okurigana ("おくr").
	return strings.TrimRightFunc(oc.Reading, func(r rune) bool { return r < utf8.RuneSelf }) + "*" + oc.Okuri
}

// CompleteOkuri returns the candidates with okurigana of r, for each way
// to split it, the longest stem first; those of the okuri block of the
// okurigana (see lookupOkuri of jisyo) first. Not those with more okurigana
// than Config.MaxCompleteOkuriLength, nor, with a conjugation
// dictionary, those that are no words (see okuriCheck).
func (p *Plugin) CompleteOkuri(ctx context.Context, r Reading) []OkuriCompletion {
	kana := []rune(r.Kana)
	order := p.lib.order.orders()
	shortest := 1
	if n := *p.cfg.MaxCompleteOkuriLength; n > 0 {
		shortest = max(1, len(kana)-n)
	}
	conjugated := p.lib.conjugated(ctx)
	var out []OkuriCompletion
	for i := len(kana) - 1; i >= shortest; i-- {
		okuri := string(kana[i:])
		stem := string(kana[:i])
		word := okuriWord(stem, okuri)
		if word == stem {
			continue
		}
		check := okuriCheck{l: p.lib, word: word, base: stem, okuri: okuri}
		for _, c := range p.lib.lookupBlocks(ctx, word, okuri) {
			if conjugated && check.wrong(ctx, candidateWord(c)) {
				continue
			}
			out = append(out, OkuriCompletion{word, c, okuri, order(OkuriAri, word, candidateWord(c))})
		}
	}
	return out
}

// CompleteMixed returns the candidates of Complete and those of
// CompleteOkuri (with Okuri; "" for the former) together, so that those
// with okurigana do not all come after the long readings (▽あたり: 当たり前,
// 当たり籤, ..., and then 中り). They are in this order, each group in that
// of Complete or CompleteOkuri:
//
//  1. Those learned (see Complete), the latest first, whatever they are:
//     of each reading learned, its first candidate (the one pinned if any).
//  2. Those of the reading typed (あたり: 当たり).
//  3. Those learned with more than one kana of okurigana, the latest
//     first (つか*って: 使って, of つかt learned). The reading typed may go
//     on after the okurigana, or not (か*いとう: 書いとう, of かi learned
//     with 書いた), which the dictionaries do not tell: only the first kana
//     of the okurigana was learned. So they come after the reading typed
//     (かいとう: 回答), and after those learned that are words
//     (き*くすいど: 聞くすいど, after きくすいどう: 菊水堂).
//  4. Those with okurigana of the longest stem (あた*り: 中り).
//  5. The others without okurigana, of longer readings (あたりまえ: 当たり前).
//  6. The others with okurigana (あ*たり: 会たり).
//
// The readings learned in the user dictionary file have no order between
// those with okurigana and those without: of the same line, those
// without come first.
func (p *Plugin) CompleteMixed(ctx context.Context, r Reading) []OkuriCompletion {
	type item struct {
		OkuriCompletion
		group int
		// at: when it was learned, for groups 1 and 3.
		at int64
	}
	const (
		groupLearned = iota + 1
		groupTyped
		groupLearnedLong
		groupLongestStem
		groupLonger
		groupOkuri
	)
	typed := []string{r.Kana}
	if r.Feed != "" {
		typed = p.feedPrefixes(r)
	}
	u := p.lib.user
	var items []item
	// learned: Complete puts first the first candidate of each reading
	// learned, once.
	learned, head := map[string]bool{}, true
	for _, c := range p.Complete(ctx, r) {
		it := item{OkuriCompletion: OkuriCompletion{Reading: c.Reading, Candidate: c.Candidate, Order: c.Order}, group: groupLonger}
		if head && u != nil && !learned[c.Reading] {
			if at, ok := u.recency(c.Reading); ok {
				learned[c.Reading] = true
				it.group, it.at = groupLearned, at
			}
		}
		if it.group != groupLearned {
			head = false
			if slices.Contains(typed, c.Reading) {
				it.group = groupTyped
			}
		}
		items = append(items, it)
	}
	// Romaji not yet kana: the okurigana is not known.
	if r.Feed == "" {
		// seen: the readings and okurigana of which the first candidate was
		// put. That of a reading learned comes first, as the first
		// candidate of Complete: the one pinned if any (CompleteOkuri
		// orders them), else the last learned.
		seen := map[[2]string]bool{}
		for _, oc := range p.CompleteOkuri(ctx, r) {
			long := utf8.RuneCountInString(oc.Okuri) > 1
			it := item{OkuriCompletion: oc, group: groupOkuri}
			if !long {
				it.group = groupLongestStem
			}
			k := [2]string{oc.Reading, oc.Okuri}
			if u != nil && !seen[k] {
				if at, ok := u.recencyOkuri(oc.Reading, oc.Okuri); ok {
					it.group, it.at = groupLearned, at
					if long {
						it.group = groupLearnedLong
					}
				}
			}
			seen[k] = true
			items = append(items, it)
		}
	}
	slices.SortStableFunc(items, func(a, b item) int {
		if a.group != b.group {
			return cmp.Compare(a.group, b.group)
		}
		if a.group == groupLearned || a.group == groupLearnedLong {
			return cmp.Compare(b.at, a.at)
		}
		return 0
	})
	out := make([]OkuriCompletion, len(items))
	for i, it := range items {
		out[i] = it.OkuriCompletion
	}
	return out
}

// SelectCompletion is told that the item of the completion selected is
// candidate of word (the sources resolve the item the user moves to): while
// an item is selected, of the same reading typed, the key functions pin,
// demote and purgeCandidate act on it. Not forgotten when the items are
// gathered again: the item inserted may gather them after it is resolved.
//
// Not when ctx is done: the user moved to another item since (goda-cmp.vim
// cancels the resolving of the item before, which may come after that of
// the next one). Checked under the lock, which the next one waits for.
func (p *Plugin) SelectCompletion(ctx context.Context, typ HenkanType, word, candidate string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	p.c.selectedCompletion = candidateRef{typ, word, candidate}
	p.c.selectedPreEdit = p.c.pre.current
}

// Lookup returns the candidates of word, from every dictionary.
func (p *Plugin) Lookup(ctx context.Context, typ HenkanType, word string) []string {
	return p.lib.lookup(ctx, typ, word, nil)
}

// CompleteDone is told that the completion inserted inserted, candidate of
// word: it is learned (with the okurigana inserted after it, for a reading
// with okurigana), the reading typed is gone, and kakuteiUndo can take it
// back.
func (p *Plugin) CompleteDone(ctx context.Context, h sdk.Host, typ HenkanType, word, candidate, inserted string) {
	okuri := ""
	if typ == OkuriAri {
		okuri = strings.TrimPrefix(inserted, candidateText(candidate, affixNone))
	}
	// The reading itself is not learned.
	if candidate != word {
		p.lib.learn(typ, word, okuri, candidate)
	}
	p.mu.Lock()
	c := p.c
	c.selectedCompletion = candidateRef{}
	c.lastCandidate = candidateRef{typ, word, candidate}
	c.invalidateKakutei()
	if c.state.kind == stateInput && inserted != "" &&
		strings.HasPrefix(inserted, candidateText(candidate, affixNone)) {
		cands := p.lib.lookup(ctx, typ, word, nil)
		if i := slices.Index(cands, candidate); i >= 0 {
			st := state{
				kind: stateHenkan, mode: modeOkuriNasi, table: c.state.table,
				converter: c.state.converter, word: word, henkanFeed: word,
				candidates: cands, index: i,
				okuriFeed: inserted[len(candidateText(candidate, affixNone)):],
			}
			if typ == OkuriAri {
				st.mode = modeOkuriAri
				_, size := utf8.DecodeLastRuneInString(word)
				st.henkanFeed = word[:len(word)-size]
			}
			c.recordKakutei(inserted, st)
			if typ == OkuriNasi && i == 0 && p.reviews(word, inserted) {
				// Not Context.before, which may ask Vim: it waits for a
				// key handled with the lock maybe.
				p.reviewPhrase(word, inserted, strings.TrimSuffix(c.prevInput, c.pre.current))
			}
			// Keys typed on since wrote after it (no record in a
			// registration they started).
			if r := c.undo.pending; r != nil && p.startedOver && c.undo.typedOn != nil {
				r.tail = c.undo.typedOn.String()
			}
		}
	}
	c.undo.typedOn = nil
	// The pre-edit was replaced, unless a key typed on since replaced it
	// already: the state is that of the key, maybe a new reading.
	if !p.startedOver {
		c.resetState(true, false)
		c.pre.output("")
	}
	p.startedOver = false
	phase := c.state.phase()
	p.mu.Unlock()
	if h != nil {
		_, _ = h.Call(ctx, "goda_skk#_complete_done", phase)
	}
}
