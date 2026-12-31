package engine

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

// The correction of typos (Config.TypoCorrection): the keys typed for a
// reading are edited by one key (a neighbor key on QWERTY, two keys
// swapped, a key too many, a key missed, or a long vowel spelled as it
// sounds), and the edits whose reading is in a dictionary file or the user
// dictionary are offered, the most plausible first. The edits and their
// costs follow the romaji typo corrector of Mozlumi
// (https://github.com/Curren-Lumi-Project/mozlumi,
// src/prediction/roman_typo_candidates.cc).

// typoEdit is the romaji of an edit of the keys typed and how implausible
// the edit is (smaller is more plausible).
type typoEdit struct {
	romaji string
	cost   float64
}

// The costs of the edits. A vowel to a neighbor vowel ("sunkai" for
// "sinkai") is the most common typo of romaji; dropping an "n" before a
// consonant drops a whole "ん".
const (
	typoSubstitution      = 1.0
	typoVowelSubstitution = 0.8
	typoTransposition     = 0.8
	typoDoubledDeletion   = 0.7
	typoMoraNDeletion     = 1.2
	typoDeletion          = 1.0
	typoInsertion         = 1.2
	typoRareInsertion     = 1.3
	// "oo" for "ou" (昇竜拳 typed "syooryuuken"), "ee" for "ei" (映画
	// typed "eega"), and the other way: not a slip of a key.
	typoLongVowel = 0.8
	// The first key is less likely to be wrong, and a fix of it more
	// confusing.
	typoFirstKey = 0.3
	// Each edit of two costs this more than the sum of their costs.
	typoTwoEditsCost = 0.3
)

// The limits of the search: the edits checked against the dictionaries,
// the length of the keys edited, and the edits of two keys (only for keys
// at least this long, when no edit of one key was found).
const (
	typoMaxChecked      = 400
	typoMaxKeys         = 32
	typoTwoEditsMinKeys = 8
	typoTwoEditsFirst   = 40
	typoTwoEditsChecked = 1000
)

// typoNeighbors are the keys around each key on QWERTY: on its row and the
// rows above and below.
var typoNeighbors = map[byte]string{
	'q': "wa", 'w': "qeas", 'e': "wrsd", 'r': "etdf", 't': "ryfg",
	'y': "tugh", 'u': "yihj", 'i': "uojk", 'o': "ipkl", 'p': "ol",
	'a': "qwsz", 's': "adwezx", 'd': "sferxc", 'f': "dgrtcv", 'g': "fhtyvb",
	'h': "gjyubn", 'j': "hkuinm", 'k': "jliom", 'l': "kop",
	'z': "asx", 'x': "zcsd", 'c': "xvdf", 'v': "cbfg", 'b': "vngh",
	'n': "bmhj", 'm': "njk",
}

func isTypoNeighbor(a, b byte) bool { return strings.IndexByte(typoNeighbors[a], b) >= 0 }

func isVowel(c byte) bool { return strings.IndexByte("aiueo", c) >= 0 }

func isLowerLetter(c byte) bool { return 'a' <= c && c <= 'z' }

// typoKeys reports whether raw can be edited: letters and "-".
func typoKeys(raw string) bool {
	if raw == "" || len(raw) > typoMaxKeys {
		return false
	}
	for i := 0; i < len(raw); i++ {
		if !isLowerLetter(raw[i]) && raw[i] != '-' {
			return false
		}
	}
	return true
}

// typoEdits returns the edits of one key of raw, the most plausible first.
// rare also inserts the keys that are seldom missed.
func typoEdits(raw string, rare bool) []typoEdit {
	if !typoKeys(raw) {
		return nil
	}
	e := typoEditor{raw: raw, best: map[string]float64{}}
	e.substitute()
	e.longVowels()
	e.transpose()
	e.remove()
	e.insert(rare)
	out := make([]typoEdit, 0, len(e.best))
	for r, c := range e.best {
		out = append(out, typoEdit{r, c})
	}
	sortTypoEdits(out)
	return out
}

// typoEditor makes the edits of raw: best is the lowest cost of each.
type typoEditor struct {
	raw  string
	best map[string]float64
}

// add is an edit at the key pos.
func (e *typoEditor) add(romaji string, cost float64, pos int) {
	if romaji == "" || romaji == e.raw {
		return
	}
	if pos == 0 {
		cost += typoFirstKey
	}
	if c, ok := e.best[romaji]; !ok || cost < c {
		e.best[romaji] = cost
	}
}

// replace is raw with the key c at i.
func (e *typoEditor) replace(i int, c byte) string {
	return e.raw[:i] + string(c) + e.raw[i+1:]
}

// substitute: a neighbor key for another.
func (e *typoEditor) substitute() {
	raw := e.raw
	for i := 0; i < len(raw); i++ {
		for _, n := range []byte(typoNeighbors[raw[i]]) {
			cost := typoSubstitution
			if isVowel(raw[i]) && isVowel(n) {
				cost = typoVowelSubstitution
			}
			e.add(e.replace(i, n), cost, i)
		}
	}
}

// longVowels: a long vowel spelled as it sounds, and the other way.
func (e *typoEditor) longVowels() {
	for i := 1; i < len(e.raw); i++ {
		var alt byte
		switch e.raw[i-1 : i+1] {
		case "oo":
			alt = 'u'
		case "ou":
			alt = 'o'
		case "ee":
			alt = 'i'
		case "ei":
			alt = 'e'
		default:
			continue
		}
		e.add(e.replace(i, alt), typoLongVowel, i)
	}
}

// transpose: two keys swapped.
func (e *typoEditor) transpose() {
	raw := e.raw
	for i := 0; i+1 < len(raw); i++ {
		if raw[i] != raw[i+1] {
			e.add(raw[:i]+string(raw[i+1])+string(raw[i])+raw[i+2:], typoTransposition, i)
		}
	}
}

// remove: a key too many.
func (e *typoEditor) remove() {
	raw := e.raw
	for i := 0; i < len(raw); i++ {
		// A doubled key ("kka" for "ka") is common, but "nn" is ん and
		// a doubled consonant っ: the dictionaries decide.
		doubled := i > 0 && raw[i] == raw[i-1]
		neighbor := i > 0 && isTypoNeighbor(raw[i-1], raw[i]) ||
			i+1 < len(raw) && isTypoNeighbor(raw[i+1], raw[i])
		moraN := !doubled && raw[i] == 'n' && i+1 < len(raw) && isLowerLetter(raw[i+1]) &&
			!isVowel(raw[i+1]) && raw[i+1] != 'y' && raw[i+1] != 'n'
		cost := typoDeletion
		switch {
		case doubled:
			cost = typoDoubledDeletion
		case moraN:
			cost = typoMoraNDeletion
		case neighbor:
			cost = typoTransposition
		}
		e.add(raw[:i]+raw[i+1:], cost, i)
	}
}

// insert: a key missed. rare: also those that are seldom missed.
func (e *typoEditor) insert(rare bool) {
	raw := e.raw
	for i := 0; i <= len(raw); i++ {
		for c := byte('a'); c <= 'z'; c++ {
			frequent := strings.IndexByte("aiueonhy", c) >= 0
			if !frequent && !rare {
				continue
			}
			cost := typoRareInsertion
			if frequent {
				cost = typoInsertion
			}
			e.add(raw[:i]+string(c)+raw[i:], cost, i)
		}
		// A doubled consonant missed ("kata" for "katta").
		if i < len(raw) && isLowerLetter(raw[i]) && !isVowel(raw[i]) && raw[i] != 'n' && (i == 0 || raw[i-1] != raw[i]) {
			e.add(raw[:i]+string(raw[i])+raw[i:], typoInsertion, i)
		}
	}
}

func sortTypoEdits(es []typoEdit) {
	slices.SortFunc(es, func(a, b typoEdit) int {
		return cmp.Or(cmp.Compare(a.cost, b.cost), strings.Compare(a.romaji, b.romaji))
	})
}

// typoTwoEdits returns the edits of two keys of raw that are not edits of
// one key, the most plausible first, at most limit.
func typoTwoEdits(raw string, limit int) []typoEdit {
	first := typoEdits(raw, true)
	one := map[string]bool{}
	for _, e := range first {
		one[e.romaji] = true
	}
	first = first[:min(len(first), typoTwoEditsFirst)]
	best := map[string]float64{}
	for _, e1 := range first {
		for _, e2 := range typoEdits(e1.romaji, false) {
			if e2.romaji == raw || one[e2.romaji] {
				continue
			}
			cost := e1.cost + e2.cost + typoTwoEditsCost
			if c, ok := best[e2.romaji]; !ok || cost < c {
				best[e2.romaji] = cost
			}
		}
	}
	out := make([]typoEdit, 0, len(best))
	for r, c := range best {
		out = append(out, typoEdit{r, c})
	}
	sortTypoEdits(out)
	return out[:min(len(out), limit)]
}

// kana types romaji through the table as kanaInput does, without the
// functions: it returns the kana and the feed left. strict fails on a key
// that no rule goes on with (kanaInput drops the feed before it), and on a
// rule of a function.
func (t *KanaTable) kana(romaji string, strict bool) (kana, feed string, ok bool) {
	var b strings.Builder
	for i := 0; i < len(romaji); {
		next := feed + romaji[i:i+1]
		found := t.withPrefix(next)
		switch {
		case len(found) == 1 && found[0].From == next:
			if found[0].Func != "" {
				return "", "", false
			}
			b.WriteString(found[0].Kana)
			feed = found[0].Feed
			i++
		case len(found) > 0:
			feed = next
			i++
		case feed != "":
			// The key is typed again after the feed.
			if r, ok := t.find(feed); ok && r.Func == "" {
				b.WriteString(r.Kana)
			} else if strict {
				return "", "", false
			}
			feed = ""
		default:
			if strict {
				return "", "", false
			}
			b.WriteString(romaji[i : i+1])
			i++
		}
	}
	return b.String(), feed, true
}

// romajiOf is the romaji of each kana of the table (the shortest keys that
// type it alone), made once.
type romajiOf struct {
	once sync.Once
	m    map[string]string
	// longest is the length in bytes of the longest kana.
	longest int
}

func (t *KanaTable) romajiMap() *romajiOf {
	t.romajiCache.once.Do(func() {
		m := map[string]string{}
		for _, r := range t.rules {
			if r.Func != "" || r.Feed != "" || r.Kana == "" || !typoKeys(r.From) {
				continue
			}
			if old, ok := m[r.Kana]; !ok || len(r.From) < len(old) || len(r.From) == len(old) && r.From < old {
				m[r.Kana] = r.From
			}
			t.romajiCache.longest = max(t.romajiCache.longest, len(r.Kana))
		}
		t.romajiCache.m = m
	})
	return &t.romajiCache
}

// romaji is keys that type kana with the table, or false: for a reading
// whose keys are not known (a character deleted).
func (t *KanaTable) romaji(reading string) (string, bool) {
	rm := t.romajiMap()
	var parts []string
	for kana := reading; kana != ""; {
		n := min(len(kana), rm.longest)
		for ; n > 0; n-- {
			if _, ok := rm.m[kana[:n]]; ok && utf8.ValidString(kana[:n]) {
				break
			}
		}
		if n == 0 {
			return "", false
		}
		parts = append(parts, kana[:n])
		kana = kana[n:]
	}
	var b strings.Builder
	for i, p := range parts {
		r := rm.m[p]
		// っ before a consonant: the consonant doubled.
		if p == "っ" && i+1 < len(parts) {
			if next := rm.m[parts[i+1]]; next != "" && !isVowel(next[0]) && next[0] != 'n' {
				r = next[:1]
			}
		}
		// ん before a vowel, "y" or "n" needs "nn".
		if r == "n" {
			r = "nn"
		}
		b.WriteString(r)
	}
	out := b.String()
	if k, feed, ok := t.kana(out, true); !ok || k != reading || feed != "" {
		return "", false
	}
	return out, true
}

// typoReading is a reading the keys typed may have been meant for.
type typoReading struct {
	reading string
	cost    float64
	// unsure: an edit of two keys, or a phrase (typoPhrase) that may have
	// been typed right.
	unsure bool
	// phrase: no dictionary has the reading, its words only (typoPhrase).
	phrase bool
}

// reading is the kana that the keys romaji type ("n" at the end is ん, as
// the conversion confirms it), or false when some are left or dropped.
func (t *KanaTable) reading(romaji string) (string, bool) {
	kana, feed, ok := t.kana(romaji, true)
	if ok && feed != "" {
		if r, found := t.find(feed); found && r.Func == "" {
			kana, feed = kana+r.Kana, ""
		}
	}
	return kana, ok && feed == ""
}

// typoReadings returns the readings without okurigana, at most limit, that
// the keys raw (whose reading typed is typed) may have been meant for: the
// edits of raw whose reading is in a dictionary file or the user dictionary,
// the most plausible first. When there are none, that of a phrase
// (typoPhrase). twoEdits also tries the edits of two keys, when one key is not
// enough, and gives a phrase that is unsure.
func (l *library) typoReadings(ctx context.Context, table *KanaTable, raw, typed string, limit int, twoEdits bool) []typoReading {
	if !typoKeys(raw) || utf8.RuneCountInString(typed) < 2 {
		return nil
	}
	seen := map[string]bool{typed: true}
	var out []typoReading
	check := func(edits []typoEdit, max int, twoKeys bool) {
		for i, e := range edits {
			if i >= max || ctx.Err() != nil {
				return
			}
			kana, ok := table.reading(e.romaji)
			if !ok || utf8.RuneCountInString(kana) < 2 || seen[kana] || !isKanaReading(kana) {
				continue
			}
			seen[kana] = true
			if l.hasLocalReading(ctx, kana) {
				out = append(out, typoReading{reading: kana, cost: e.cost, unsure: twoKeys})
			}
		}
	}
	check(typoEdits(raw, true), typoMaxChecked, false)
	if len(out) == 0 {
		if r, ok := l.typoPhrase(ctx, table, raw, typed); ok && (twoEdits || !r.unsure) {
			return []typoReading{r}
		}
	}
	if len(out) == 0 && twoEdits && len(raw) >= typoTwoEditsMinKeys {
		check(typoTwoEdits(raw, typoTwoEditsChecked), typoTwoEditsChecked, true)
	}
	// The readings learned first among those as plausible.
	learned := map[string]bool{}
	if u := l.user; u != nil {
		for _, r := range out {
			if _, ok := u.recency(r.reading); ok {
				learned[r.reading] = true
			}
		}
	}
	slices.SortStableFunc(out, func(a, b typoReading) int {
		ca, cb := a.cost, b.cost
		if learned[a.reading] {
			ca -= typoLearnedBonus
		}
		if learned[b.reading] {
			cb -= typoLearnedBonus
		}
		return cmp.Compare(ca, cb)
	})
	return out[:min(len(out), limit)]
}

// typoFound is a reading a typo is corrected to, with its candidates and the
// score of the best of them (bestScore).
type typoFound struct {
	reading string
	cands   []string
	score   float64
}

// lookupTypos looks readings (typoReadings) up, and returns limit of them at
// most. A dictionary that ranks by the text before them (Blend) tells
// which was meant as well: the readings whose best candidate it scores
// highest come first, of all those given ("denna" after 会社に: 電話, whose
// edit is the least plausible of 7). The scores are log probabilities of a
// word given its reading, so those of different readings compare. Those it
// gives no score stay after, in their order. Without such a dictionary, or
// once it does not answer, they are the first of readings.
func (l *library) lookupTypos(ctx context.Context, readings []typoReading, before func() string, limit int) []typoFound {
	var rd RankDictionary
	index, text := -1, ""
	if len(readings) > 1 {
		index = slices.IndexFunc(l.all(), func(d Dictionary) bool { _, ok := ranker(d); return ok })
	}
	if index >= 0 {
		rd, _ = ranker(l.all()[index])
		if before != nil {
			text = before()
			before = func() string { return text }
		}
	}
	var out []typoFound
	silent := 0
	for i, r := range readings {
		if rd == nil && i >= limit {
			break
		}
		var ranked []Ranked
		if rd != nil {
			// One after another: sweet-server takes twice as long
			// for three at once.
			var err error
			var local []string
			if _, ok := rd.(CandidateRanker); ok {
				local = l.localCandidates(ctx, r.reading)
			}
			ranked, err = lookupRank(ctx, rd, OkuriNasi, r.reading, "", text, "", local)
			l.keep(prefetchKey{index: index, rank: true, typ: OkuriNasi, word: r.reading, before: text}, local, ranked, err)
			if len(ranked) == 0 {
				silent++
			}
			if err != nil || silent > 1 {
				// Down or too slow (one may have no candidates):
				// not waited for again and again.
				rd = nil
			}
		}
		cands := l.lookup(ctx, OkuriNasi, r.reading, before)
		out = append(out, typoFound{r.reading, cands, bestScore(ranked, cands)})
	}
	slices.SortStableFunc(out, func(a, b typoFound) int { return cmp.Compare(b.score, a.score) })
	return out[:min(len(out), limit)]
}

// bestScore is the highest score that ranked gives to one of cands (-Inf:
// none). When ranked has no scores at all, it is 0, that of a certain word,
// if its first is one of cands: sweet-server does not ask its model where its
// dictionary leaves no doubt.
func bestScore(ranked []Ranked, cands []string) float64 {
	has := func(r Ranked) bool {
		w := candidateWord(normalizeCandidate(r.Candidate))
		return slices.ContainsFunc(cands, func(c string) bool { return candidateWord(c) == w })
	}
	best, scored := math.Inf(-1), false
	for _, r := range ranked {
		if math.IsNaN(r.Score) {
			continue
		}
		scored = true
		if r.Score > best && has(r) {
			best = r.Score
		}
	}
	if !scored && len(ranked) > 0 && has(ranked[0]) {
		return 0
	}
	return best
}

// typoLearnedBonus makes a reading learned in the user dictionary as
// plausible as an edit that costs this less.
const typoLearnedBonus = 0.3

// isKanaReading: hiragana, "ー" and "ゔ" only (not a reading of a number,
// of an affix or with romaji left in it).
func isKanaReading(s string) bool {
	for _, r := range s {
		if !('ぁ' <= r && r <= 'ゖ') && r != 'ー' {
			return false
		}
	}
	return true
}

// hasLocalReading reports whether a dictionary file or the user dictionary
// has the reading without okurigana (the servers are not asked: hundreds of
// readings are checked).
func (l *library) hasLocalReading(ctx context.Context, reading string) bool {
	return l.hasReadingIn(ctx, reading, true)
}

// hasReadingIn is hasLocalReading, of the dictionary files only without
// user.
func (l *library) hasReadingIn(ctx context.Context, reading string, user bool) bool {
	for _, d := range l.all() {
		inner, opt := unwrap(d)
		if _, ok := inner.(blockDictionary); !ok || skipped(inner, opt) {
			continue
		}
		if !user && l.user != nil && inner == Dictionary(l.user) {
			continue
		}
		if cs, err := inner.Lookup(ctx, OkuriNasi, reading); err == nil && len(cs) > 0 {
			return true
		}
	}
	return false
}

// localCandidates are the words that the dictionary files and the user
// dictionary have for a reading without okurigana, each once, as a lookup
// finds them.
func (l *library) localCandidates(ctx context.Context, reading string) []string {
	var out []string
	for _, d := range l.all() {
		inner, opt := unwrap(d)
		if _, ok := inner.(blockDictionary); !ok || skipped(inner, opt) || (opt.fallback && len(out) > 0) {
			continue
		}
		cs, _ := inner.Lookup(ctx, OkuriNasi, reading) // the lookup reports the error
		for _, c := range cs {
			c = normalizeCandidate(c)
			if _, ok := stemTag(c); ok {
				continue
			}
			if w := candidateWord(c); !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	return out
}

// prefixDictionary is a dictionary that tells whether a reading without
// okurigana starts with a prefix (the dictionary files and the user
// dictionary).
type prefixDictionary interface {
	hasPrefix(ctx context.Context, prefix string) bool
}

func (d *Jisyo) hasPrefix(ctx context.Context, prefix string) bool {
	j, err := d.contents(ctx)
	return err == nil && j.hasPrefix(prefix)
}

func (u *UserDictionary) hasPrefix(_ context.Context, prefix string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.j.hasPrefix(prefix)
}

func (j *jisyo) hasPrefix(prefix string) bool {
	i, _ := slices.BinarySearch(j.words, prefix)
	return i < len(j.words) && strings.HasPrefix(j.words[i], prefix)
}

// hasLocalPrefix reports whether a reading without okurigana of a
// dictionary file, or of the user dictionary with user, starts with
// prefix.
func (l *library) hasLocalPrefix(ctx context.Context, prefix string, user bool) bool {
	for _, d := range l.all() {
		inner, opt := unwrap(d)
		if !user && l.user != nil && inner == Dictionary(l.user) {
			continue
		}
		if pd, ok := inner.(prefixDictionary); ok && !skipped(inner, opt) && pd.hasPrefix(ctx, prefix) {
			return true
		}
	}
	return false
}

// rawRomaji is the keys typed for the reading of s without okurigana: those
// recorded, or, when they do not type it (a character deleted, a feed
// dropped before the reading started), keys that type it.
func (s *state) rawRomaji() (string, bool) {
	if s.table == nil {
		return "", false
	}
	if s.raw != "" && !s.rawBad {
		kana, feed, ok := s.table.kana(s.raw, false)
		if r, found := s.table.find(feed); ok && feed != "" && s.feed == "" && found && r.Func == "" {
			// "n" at the end, confirmed as ん by the conversion.
			kana, feed = kana+r.Kana, ""
		}
		if ok && kana == s.henkanFeed && feed == s.feed {
			return s.raw, true
		}
	}
	r, ok := s.table.romaji(s.henkanFeed)
	if !ok {
		return "", false
	}
	return r + s.feed, typoKeys(r + s.feed)
}

// recordRaw records key, typed for the reading without okurigana.
func (s *state) recordRaw(key string) {
	if s.mode != modeOkuriNasi || s.kind != stateInput {
		return
	}
	if len(key) != 1 || !isLowerLetter(key[0]) && key[0] != '-' {
		s.rawBad = true
		return
	}
	s.raw += key
}
