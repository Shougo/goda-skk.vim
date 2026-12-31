package engine

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Shougo/goda.vim/sdk"
)

// Func is a function a key or a kana rule runs, with the key that runs it.
type Func func(c *Context, key string)

// functions are the functions by name, for Config.Keymaps and the Func of
// kana rules.
var functions map[string]Func

func init() {
	functions = map[string]Func{
		// Confirming.
		"kakutei":        kakuteiKey,
		"newline":        newline,
		"backToReading":  backToReading,
		"cancel":         cancel,
		"purgeCandidate": purgeCandidate,
		"pin":            pin,
		"registerTab":    registerTab,
		"demote":         demote,
		// Leaving.
		"disable": disableFunc,
		"escape":  escape,
		// Converting.
		"henkanFirst":    henkanFirst,
		"autoHenkan":     autoHenkan,
		"henkanForward":  henkanForward,
		"kakuteiUndo":    kakuteiUndo,
		"henkanBackward": henkanBackward,
		"henkanInput":    henkanInput,
		"suffix":         suffix,
		// Typing.
		"kanaInput":   kanaInput,
		"kakuteiFeed": func(c *Context, _ string) { kakuteiFeed(c) },
		"henkanPoint": func(c *Context, _ string) { henkanPoint(c) },
		"deleteChar":  deleteChar,
		"prefix":      prefix,
		// Modes.
		"abbrev":   abbrev,
		"hirakana": hirakana,
		"katakana": katakana,
		"hankata":  hankatakana,
		"zenkaku":  zenkaku,
	}
}

// ---------------------------------------------------------------------------
// Typing

// kakuteiFeed confirms the feed when it is kana by itself ("n" is ん).
func kakuteiFeed(c *Context) {
	s := &c.state
	if s.kind != stateInput {
		return
	}
	if r, ok := s.table.find(s.feed); ok && r.Func == "" {
		kakuteiKana(c, r.Kana, "")
	}
}

// kakuteiKana puts kana where the input goes: the buffer, the reading or
// the okurigana. feed is what is left to type.
func kakuteiKana(c *Context, kana, feed string) {
	s := &c.state
	switch s.mode {
	case modeDirect:
		c.kakutei(s.converter.apply(kana))
	case modeOkuriNasi:
		s.henkanFeed += kana
	case modeOkuriAri:
		if feed != "" && s.previousFeed {
			s.henkanFeed += kana
		} else {
			s.okuriFeed += kana
		}
		s.previousFeed = false
	}
	s.feed = feed
}

// doKakutei is kakuteiKana, converting once the okurigana is complete.
func doKakutei(c *Context, kana, feed string) {
	s := &c.state
	if s.kind != stateInput {
		return
	}
	kakuteiKana(c, kana, feed)
	if s.mode == modeOkuriAri && feed == "" {
		// "つかっ": waiting for the rest of the okurigana, unless asked to
		// convert at once.
		if !strings.HasSuffix(s.okuriFeed, "っ") || *c.cfg.ImmediatelyOkuriConvert {
			henkanFirst(c, "")
		}
	}
}

// acceptResult applies a rule: its kana, or its function (with the keys
// typed for it).
func acceptResult(c *Context, r Rule, feed string) {
	if r.Func == "" {
		doKakutei(c, r.Kana, r.Feed)
		return
	}
	c.state.feed = ""
	// The keys of a rule are not typed through the table again (a rule
	// "z" of henkanFirst types "z" where there is nothing to convert).
	prev := c.inHenkanFirst
	c.inHenkanFirst = true
	functions[r.Func](c, feed)
	c.inHenkanFirst = prev
}

// kanaInput types the key through the kana table.
func kanaInput(c *Context, key string) {
	if c.inKanaInput {
		typeKana(c, key)
		return
	}
	// The key typed, not those typed again: for the correction of typos.
	c.inKanaInput = true
	typeKana(c, key)
	c.inKanaInput = false
	c.state.recordRaw(strings.ToLower(keyChar(key)))
}

// typeKana is kanaInput, with the key typed again.
func typeKana(c *Context, key string) {
	char := keyChar(key)
	c.state.kind = stateInput
	s := &c.state

	lower, ok := c.cfg.LowercaseMap[char]
	if !ok {
		lower = strings.ToLower(char)
	}
	if !s.directInput && char != lower {
		withShift := "<s-" + lower + ">"
		if s.table.hasPrefix(s.feed + withShift) {
			char = withShift
		} else {
			// An upper-case letter starts a reading (or the okurigana),
			// after a kana that it does not go on with ("kanKa": かん▽か).
			if s.mode == modeDirect && !s.table.hasPrefix(s.feed+lower) {
				kakuteiFeed(c)
			}
			henkanPoint(c)
			kanaInput(c, lower)
			return
		}
	}

	next := s.feed + char
	found := s.table.withPrefix(next)
	switch {
	case len(found) == 1 && found[0].From == next:
		acceptResult(c, found[0], next)
	case len(found) > 0:
		s.feed = next
	case s.feed != "":
		// The feed cannot go on: it is confirmed as it is, and the key
		// typed again.
		if r, ok := s.table.find(s.feed); ok {
			// Its own keys: the key is typed again below (a function
			// given it too would type it twice, #41 of skkeleton.nvim).
			acceptResult(c, r, s.feed)
		} else if c.cfg.AcceptIllegalResult {
			kakuteiKana(c, s.feed, "")
		} else {
			s.feed = ""
		}
		kanaInput(c, keyNotation(char))
	default:
		// Not in the table at all: as it is.
		kakuteiKana(c, char, "")
	}
}

// henkanPoint starts a reading (▽), or in a reading, the okurigana.
func henkanPoint(c *Context) {
	s := &c.state
	if s.kind != stateInput {
		return
	}
	// No okurigana for an empty reading.
	if s.mode == modeOkuriNasi && s.henkanFeed == "" {
		return
	}
	found := s.table.withPrefix(s.feed)
	switch s.mode {
	case modeDirect:
		if len(found) == 0 {
			c.kakutei(s.feed)
			s.feed = ""
		}
		c.kakuteiWithUndoPoint("")
		s.mode = modeOkuriNasi
	case modeOkuriNasi:
		switch {
		case s.feed == "" || len(found) == 0:
			s.feed = ""
		case found[0].From == s.feed:
			if found[0].Func == "" {
				s.henkanFeed += found[0].Kana
			}
			s.feed = ""
		default:
			s.previousFeed = true
		}
		s.mode = modeOkuriAri
	}
}

// deleteChar deletes the last character typed: of the feed, the
// okurigana or the reading, or in the buffer.
func deleteChar(c *Context, _ string) {
	s := &c.state
	if s.kind != stateInput {
		return
	}
	switch {
	case s.feed != "":
		s.feed = dropLastKey(s.feed)
	case s.mode == modeOkuriAri:
		if s.okuriFeed != "" {
			s.okuriFeed = dropLastRune(s.okuriFeed)
		} else {
			s.mode = modeOkuriNasi
		}
	case s.mode == modeOkuriNasi:
		if s.henkanFeed != "" {
			s.henkanFeed = dropLastRune(s.henkanFeed)
		} else {
			c.resetState(true, false)
		}
	default:
		c.kakutei("\b")
	}
}

// dropLastKey is feed without its last key: a character, or a letter with
// Shift ("<s-a>").
func dropLastKey(feed string) string {
	const shifted = len("<s-a>")
	if n := len(feed) - shifted; n >= 0 && strings.HasPrefix(feed[n:], "<s-") && feed[len(feed)-1] == '>' {
		return feed[:n]
	}
	return dropLastRune(feed)
}

func dropLastRune(s string) string {
	_, size := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-size]
}

// prefix: ">" after a reading converts it as a prefix ("ちょう>" for 超).
func prefix(c *Context, key string) {
	s := &c.state
	if s.kind != stateInput {
		return
	}
	if !s.directInput && s.henkanFeed != "" && s.mode != modeDirect {
		acceptResult(c, Rule{Kana: ">"}, "")
		c.state.affix = affixPrefix
		henkanFirst(c, key)
		return
	}
	if c.inHenkanFirst {
		// The keys of a rule of the kana table (";;" of prefix, as an
		// affix key): typed again, they would call it again. Without a
		// reading, they start that of a suffix (">" while choosing
		// confirms first).
		if s.mode == modeDirect && !s.directInput {
			henkanPoint(c)
		}
		acceptResult(c, Rule{Kana: ">"}, "")
		return
	}
	kanaInput(c, key)
}

// ---------------------------------------------------------------------------
// Converting

// henkanFirst converts the reading; in direct input, it types the key.
func henkanFirst(c *Context, key string) {
	if c.state.kind != stateInput {
		return
	}
	kakuteiFeed(c)
	s := &c.state
	if s.mode == modeDirect {
		// A key mapped to henkanFirst alone types itself.
		if c.inHenkanFirst {
			c.kakutei(keyChar(key))
		} else {
			c.inHenkanFirst = true
			kanaInput(c, key)
			c.inHenkanFirst = false
		}
		return
	}
	if s.henkanFeed == "" {
		return
	}
	startHenkan(c)
	henkanForward(c, "")
}

// startHenkan starts the conversion of the reading, with its candidates
// looked up, before the first one is shown.
func startHenkan(c *Context) {
	s := &c.state
	s.kind = stateHenkan
	s.guessed = false
	s.candidates = nil
	s.readings = nil
	s.index = -1
	if s.mode == modeOkuriNasi {
		s.word = s.henkanFeed
	} else {
		s.word = okuriWord(s.henkanFeed, s.okuriFeed)
	}
	if s.affix == affixNone && !s.directInput {
		// A reading typed as "ちょう>" or ">てき" without prefix().
		switch {
		case strings.HasSuffix(s.henkanFeed, ">"):
			s.affix = affixPrefix
		case strings.HasPrefix(s.henkanFeed, ">"):
			s.affix = affixSuffix
		}
	}
	c.startTypoAttempt()
	c.lib.trace = nil
	var fellBack bool
	s.candidates, fellBack = c.lib.lookupAfter(c.ctx, s.mode.henkanType(), s.word, s.okuri(), c.before, s.after)
	s.trace, c.lib.trace = c.lib.trace, nil
	if c.cfg.TypoCorrection {
		// Corrected when no dictionary but a Fallback one has the
		// reading, whatever was learned for it, or only the user
		// dictionary: a typo learned (converted to katakana, say),
		// corrected after it.
		correct := len(s.candidates) == 0 || fellBack || c.onlyLearned()
		c.typoFixCandidate()
		if correct {
			typoCandidates(c, fellBack)
		}
	}
}

// autoHenkan converts the reading typed as henkanFirst does, when no key
// came for Config.AutoHenkanDelay (Vim's timer calls it): only when it
// has candidates, and the reading stays as it is otherwise.
func autoHenkan(c *Context, _ string) {
	if !c.canAutoHenkan() {
		return
	}
	s := &c.state
	saved := *s
	last, retry := c.typoLast, c.typoRetry
	kakuteiFeed(c)
	startHenkan(c)
	if len(s.candidates) == 0 {
		// No registration, and no typo to learn of a conversion never
		// shown.
		*s = saved
		c.typoLast, c.typoRetry = last, retry
		return
	}
	s.auto, s.autoReading, s.autoFeed = true, saved.henkanFeed, saved.feed
	henkanForward(c, "")
}

// canAutoHenkan is whether the reading may be converted by
// Config.AutoHenkanDelay now.
func (c *Context) canAutoHenkan() bool {
	s := &c.state
	return c.cfg.AutoHenkanDelay > 0 && c.pendingCandidate == "" &&
		s.kind == stateInput && s.mode == modeOkuriNasi && s.feedIsKana() &&
		s.henkanFeed != "" && s.autoKey() != s.autoDeclined &&
		s.affix == affixNone && !s.directInput &&
		!strings.ContainsAny(s.henkanFeed, ">") &&
		utf8.RuneCountInString(s.henkanFeed) >= max(c.cfg.AutoHenkanLength, 1)
}

// feedIsKana is whether the feed is none, or kana by itself ("n"), which
// the conversion confirms.
func (s *state) feedIsKana() bool {
	if s.feed == "" {
		return true
	}
	r, ok := s.table.find(s.feed)
	return ok && r.Func == ""
}

// backFromAutoHenkan goes back from a conversion of Config.AutoHenkanDelay
// to its reading for the keys of deleteChar (<BS>, <C-h>) and <Tab> (to
// choose an item of the completion of the reading, which shows again): done is
// whether it did, with nothing more to do with the key. Another key does
// what it does while converting: a letter confirms and is typed, as after
// <Space>. But the "i" of an adjective whose stem was converted ("あたらし"
// of 新しい, 新子) goes on with the reading.
func backFromAutoHenkan(c *Context, key string) (done bool) {
	s := &c.state
	if s.kind != stateHenkan || !s.auto {
		return false
	}
	s.auto = false
	if key == "i" && s.autoFeed == "" && c.lib.hasStem(c.ctx, s.autoReading, func(tag string) bool { return tag == "@adj" }) {
		// The timer came in the middle of an adjective (あたらし + い):
		// the reading goes on. Nothing given up, so no typo to learn.
		c.typoLast, c.typoRetry = nil, nil
		s.backToReading()
		return false
	}
	// <Tab>: Vim maps it only meanwhile (Result.AutoHenkan), for the
	// completion of the reading.
	fn, mapped := c.keymaps["henkan"].keys[key]
	back := key == "<tab>" || c.keymaps["input"].keys[key] == "deleteChar"
	if fn != "backToReading" && (mapped || !back) {
		return false
	}
	// Given up, as by "x": a reading typed again a key or two off learns
	// the fix (Config.TypoFile).
	c.giveUpTypoAttempt()
	s.backToReading()
	s.autoDeclined = s.autoKey()
	return true
}

// backToReading goes back from a conversion of Config.AutoHenkanDelay to
// the reading as it was typed.
func (s *state) backToReading() {
	s.kind = stateInput
	s.candidates, s.readings, s.index, s.word, s.trace = nil, nil, 0, "", nil
	s.henkanFeed, s.feed = s.autoReading, s.autoFeed
}

// typoCandidates are, for a reading without okurigana that has no
// candidates, those of the readings its keys may have been meant for
// (Config.TypoCorrection): they come before the registration. A reading
// that only a Fallback dictionary converts (dictionary/karukan, which
// converts any reading) gets them after its first candidate, or before it
// when they are more likely (typoComesFirst), unless it is a verb or an
// adjective typed without its okurigana (library.inflected), a reading
// confirmed as it is before (typoFixes.isMeant), or one with a candidate
// pinned, which stays first.
func typoCandidates(c *Context, fellBack bool) {
	s := &c.state
	if s.mode != modeOkuriNasi || s.affix != affixNone || s.directInput {
		return
	}
	raw, ok := s.rawRomaji()
	if !ok {
		return
	}
	pinned := c.pinnedFirst()
	pos := max(min(1, len(s.candidates)), pinned)
	readings := c.lib.typoReadings(c.ctx, s.table, raw, s.word, typoMaxRanked, true)
	if fellBack && len(readings) > 0 && c.typoComesFirst(readings[0], s.word) &&
		pinned == 0 && !c.lib.typoFixes.isMeant(s.word) && !c.lib.inflected(c.ctx, s.word) {
		// More likely a typo than what only the Fallback dictionary
		// knows. The fix learned (typoFixCandidate) stays first of them.
		pos = 0
		if r, ok := s.readings[1]; ok && len(s.candidates) > 1 {
			fix := s.candidates[1]
			s.candidates = slices.Delete(s.candidates, 1, 2)
			delete(s.readings, 1)
			s.insertCandidates(0, r, []string{fix})
		}
		if _, ok := s.readings[0]; ok {
			pos = 1
		}
	} else if _, ok := s.readings[pos]; ok {
		// The fix learned (typoFixCandidate) is there: after it.
		pos++
	}
	for _, r := range c.lib.lookupTypos(c.ctx, readings, c.before, typoMaxReadings) {
		var cands []string
		for _, cand := range r.cands {
			// Not again what the Fallback dictionary gave.
			if !slices.ContainsFunc(s.candidates, func(c string) bool { return candidateWord(c) == candidateWord(cand) }) {
				cands = append(cands, cand)
			}
		}
		s.insertCandidates(pos, r.reading, cands)
		pos += len(cands)
	}
}

// typoComesFirst reports whether r, the most plausible reading that typed
// may have been meant for, comes before typed itself: for a short reading a
// key off one of the dictionaries, and for a longer one that is no phrase of
// known words either.
func (c *Context) typoComesFirst(r typoReading, typed string) bool {
	return !r.unsure && *c.cfg.TypoFirstLength > 0 &&
		(r.phrase || c.cfg.typoFirst(typed) || c.lib.unknownPhrase(c.ctx, typed))
}

// pinnedFirst is how many of the first candidates are pinned: the
// corrections of a typo come after them.
func (c *Context) pinnedFirst() int {
	s := &c.state
	order := c.lib.order.orders()
	n := 0
	for n < len(s.candidates) && order(s.mode.henkanType(), s.word, candidateWord(s.candidates[n])) == OrderPin {
		n++
	}
	return n
}

// onlyLearned reports whether the candidates of the reading converted are
// only those of the user dictionary: no dictionary file has it, and no
// other dictionary gave more.
func (c *Context) onlyLearned() bool {
	s := &c.state
	u := c.lib.user
	if u == nil || s.mode != modeOkuriNasi || c.lib.hasReadingIn(c.ctx, s.word, false) {
		return false
	}
	cs, err := u.Lookup(c.ctx, OkuriNasi, s.word)
	return err == nil && len(cs) > 0 && len(cs) == len(s.candidates)
}

// insertCandidates puts cands of reading at pos of the candidates.
func (s *state) insertCandidates(pos int, reading string, cands []string) {
	if len(cands) == 0 {
		return
	}
	readings := map[int]string{}
	for i, r := range s.readings {
		if i >= pos {
			i += len(cands)
		}
		readings[i] = r
	}
	for i := range cands {
		readings[pos+i] = reading
	}
	s.readings = readings
	s.candidates = slices.Insert(s.candidates, pos, cands...)
}

// typoMaxReadings is how many readings a typo is corrected to.
const typoMaxReadings = 3

// typoMaxRanked is how many readings a dictionary that ranks chooses those
// from (library.lookupTypos).
const typoMaxRanked = 8

// candidateReading is the reading of the candidate i: the one typed, or
// that of a typo corrected.
func (s *state) candidateReading(i int) string {
	if r, ok := s.readings[i]; ok {
		return r
	}
	return s.word
}

// henkanForward shows the next candidate, or the next page of the list.
func henkanForward(c *Context, _ string) {
	s := &c.state
	if s.kind != stateHenkan {
		return
	}
	old := s.index
	if s.index >= *c.cfg.ShowCandidatesCount {
		s.index += len(c.cfg.SelectCandidateKeys)
	} else {
		s.index++
	}
	if s.index >= len(s.candidates) {
		// Cancelled, the registration is back to the last candidate, or
		// to the reading.
		s.index = old
		if s.index == -1 {
			s.kind = stateInput
		}
		registerWord(c)
		return
	}
	if s.index >= *c.cfg.ShowCandidatesCount {
		showCandidates(c)
	}
}

// henkanBackward shows the previous candidate, or goes back to the reading.
func henkanBackward(c *Context, _ string) {
	s := &c.state
	if s.kind != stateHenkan {
		return
	}
	if s.index >= *c.cfg.ShowCandidatesCount {
		s.index = max(s.index-len(c.cfg.SelectCandidateKeys), *c.cfg.ShowCandidatesCount-1)
	} else {
		s.index--
	}
	if s.index < 0 {
		backToReading(c, "")
		return
	}
	if s.index >= *c.cfg.ShowCandidatesCount {
		showCandidates(c)
	}
}

// backToReading goes back from the conversion to its reading, whichever
// candidate is shown (<C-h>): to fix a typo noticed once converted. So do
// "x" on the first candidate, and <C-g> without Config.ImmediatelyCancel.
func backToReading(c *Context, _ string) {
	s := &c.state
	if s.kind != stateHenkan {
		return
	}
	c.giveUpTypoAttempt()
	s.kind = stateInput
	if s.guessed {
		// The reading of the candidate shown.
		s.henkanFeed = s.candidateReading(s.index)
		if s.mode == modeOkuriAri {
			s.henkanFeed = strings.TrimSuffix(s.henkanFeed, okuriWord("", s.okuriFeed))
		}
	}
	// Not converted again by Config.AutoHenkanDelay until it changes.
	s.autoDeclined = s.autoKey()
}

// showCandidates lists the page of candidates from the current one, with
// the keys that choose them.
func showCandidates(c *Context) {
	s := &c.state
	keys := []rune(c.cfg.SelectCandidateKeys)
	c.popup = c.popup[:0]
	for i := 0; i < len(keys) && s.index+i < len(s.candidates); i++ {
		cand := s.candidates[s.index+i]
		// Pinned ★ and demoted ↓.
		mark := OrderMark(c.lib.order.orderOf(s.mode.henkanType(), s.candidateReading(s.index+i), candidateWord(cand)))
		line := fmt.Sprintf("%c: %s%s", keys[i], mark, candidateText(cand, s.affix))
		if note := candidateNote(c, s.index+i); note != "" {
			line += ";" + note
		}
		c.popup = append(c.popup, line)
	}
}

// showAnnotation shows the annotation of the candidate shown one by one,
// if it has one.
func showAnnotation(c *Context) {
	s := &c.state
	if s.index < 0 || s.index >= len(s.candidates) {
		return
	}
	if note := candidateNote(c, s.index); note != "" {
		c.popup = []string{note}
	}
}

// candidateNote is what is shown with the candidate i: the reading of a
// typo corrected ("→でんしゃ"), and its annotation.
func candidateNote(c *Context, i int) string {
	s := &c.state
	note := annotation(c, s.candidates[i])
	if r, ok := s.readings[i]; ok {
		if note != "" {
			return "→" + r + " " + note
		}
		return "→" + r
	}
	return note
}

// annotation is the annotation of cand to show ("" with ShowAnnotation
// false).
func annotation(c *Context, cand string) string {
	if !*c.cfg.ShowAnnotation {
		return ""
	}
	_, note := CandidateWord(cand)
	return note
}

// henkanInput is a key typed while choosing: a key of the list chooses,
// another confirms the candidate and is typed.
func henkanInput(c *Context, key string) {
	s := &c.state
	if s.index >= *c.cfg.ShowCandidatesCount {
		if i := strings.Index(c.cfg.SelectCandidateKeys, key); i >= 0 && utf8.RuneCountInString(key) == 1 {
			i = utf8.RuneCountInString(c.cfg.SelectCandidateKeys[:i])
			if s.index+i < len(s.candidates) {
				s.index += i
				kakutei(c)
			}
			return
		}
	}
	kakutei(c)
	handleKey(c, key)
}

// suffix: ">" while choosing confirms, and starts a reading of a suffix
// (">てき" for 的).
func suffix(c *Context, _ string) {
	if c.state.kind != stateHenkan {
		return
	}
	kakutei(c)
	henkanPoint(c)
	acceptResult(c, Rule{Kana: ">"}, "")
	c.state.affix = affixSuffix
}

// ---------------------------------------------------------------------------
// Confirming

// kakutei confirms the candidate, or the reading as it is, and learns it.
func kakutei(c *Context) {
	s := &c.state
	switch s.kind {
	case stateHenkan:
		cand := ""
		if s.index >= 0 && s.index < len(s.candidates) {
			cand = s.candidates[s.index]
		}
		if cand != "" {
			c.logConversion("confirm", s)
			word := s.candidateReading(s.index)
			if s.mode == modeOkuriNasi && !s.guessed {
				c.confirmTypoFix(word, cand)
			}
			c.lib.learn(s.mode.henkanType(), word, s.okuri(), cand)
			c.lib.learnStudy(c.before, s.mode.henkanType(), word, cand)
			c.lastCandidate = candidateRef{s.mode.henkanType(), word, cand}
		}
		ret := candidateText(cand, s.affix) + s.converter.apply(s.okuriFeed)
		snapshot := s.clone()
		c.kakuteiWithUndoPoint(ret)
		if cand != "" {
			c.confirmTypoAttempt(ret)
		}
		// What kakuteiUndo needs to take it back; and a conversion that
		// kakuteiUndo took back puts the cursor back where it was.
		c.recordKakutei(ret, snapshot)
		c.replacePart(ret)
		c.undo.restore = c.usePointRestore(ret)
	case stateInput:
		kakuteiFeed(c)
		ret := s.converter.apply(s.henkanFeed + s.okuriFeed + s.feed)
		c.kakutei(ret)
		c.replacePart(ret)
	}
	c.resetState(true, true)
}

// kakuteiKey is the key that confirms (<C-j>); with nothing to confirm, it
// goes back to hiragana (as ddskk does).
func kakuteiKey(c *Context, key string) {
	s := &c.state
	if s.kind == stateInput && s.mode == modeDirect && s.feed == "" {
		hirakana(c, key)
		return
	}
	kakutei(c)
}

// newline confirms and starts a new line (only confirms with
// EggLikeNewline while converting).
func newline(c *Context, _ string) {
	s := &c.state
	converting := s.kind == stateHenkan || (s.kind == stateInput && s.mode != modeDirect)
	kakutei(c)
	if !(c.cfg.EggLikeNewline && converting) {
		c.kakutei("\n")
	}
}

// cancel drops the reading or the conversion (<C-g>); on the command line
// with nothing to drop, it leaves the command line.
func cancel(c *Context, _ string) {
	s := &c.state
	if s.kind == stateHenkan {
		c.logConversion("cancel", s)
		c.giveUpTypoAttempt()
	}
	if s.kind == stateInput && s.mode == modeDirect && c.vimMode == "c" {
		c.kakutei("\x03")
	}
	// The mode stays, and so does its converter: katakana after <C-g> in
	// the katakana mode (#87 of skkeleton.nvim).
	if *c.cfg.ImmediatelyCancel {
		c.resetState(true, false)
		return
	}
	switch s.kind {
	case stateInput:
		c.resetState(true, false)
	case stateHenkan:
		backToReading(c, "")
	}
}

// purgeCandidate removes the candidate (the one chosen, or the last one
// confirmed) from the user dictionary, after asking.
// pin puts the candidate chosen (or the one confirmed last) first for its
// reading from now on, whatever is learned; again, it takes that back.
func pin(c *Context, _ string) {
	if askCandidate(c, "pin") {
		return
	}
	if ref, ok := chosenCandidate(c); ok {
		setOrder(c, ref, orderPin)
	}
}

// demote puts the candidate chosen (or the one confirmed last) last for its
// reading from now on; again, it takes that back.
func demote(c *Context, _ string) {
	if askCandidate(c, "demote") {
		return
	}
	if ref, ok := chosenCandidate(c); ok {
		setOrder(c, ref, orderDemote)
	}
}

// candidateFunctions are the key functions on a candidate, which act on
// the item of the completion selected too (Plugin.SelectCompletion).
var candidateFunctions = map[string]func(*Context, candidateRef){
	"pin":            func(c *Context, ref candidateRef) { setOrder(c, ref, orderPin) },
	"demote":         func(c *Context, ref candidateRef) { setOrder(c, ref, orderDemote) },
	"purgeCandidate": func(c *Context, ref candidateRef) { purge(c, ref) },
}

// askCandidate starts waiting for a key of the list of candidates, when
// it is shown, to say which candidate fn acts on (candidateFunctions): the
// list has a page of them. It reports whether it did.
func askCandidate(c *Context, fn string) bool {
	s := &c.state
	if s.kind != stateHenkan || s.index < *c.cfg.ShowCandidatesCount {
		return false
	}
	c.pendingCandidate = fn
	showCandidates(c)
	c.popup = slices.Insert(c.popup, 0, fn+"?")
	return true
}

// answerCandidate handles the key after askCandidate: a key of the list
// gives the candidate to the function waiting, another one only cancels
// it. It reports whether it handled the key.
func answerCandidate(c *Context, key string) bool {
	fn := c.pendingCandidate
	if fn == "" {
		return false
	}
	c.pendingCandidate = ""
	s := &c.state
	if s.kind != stateHenkan || s.index < *c.cfg.ShowCandidatesCount {
		// Out of the list since (the conversion ended another way).
		return false
	}
	i := strings.Index(c.cfg.SelectCandidateKeys, key)
	if i < 0 || utf8.RuneCountInString(key) != 1 {
		showCandidates(c)
		return true
	}
	i = s.index + utf8.RuneCountInString(c.cfg.SelectCandidateKeys[:i])
	if i >= len(s.candidates) {
		showCandidates(c)
		return true
	}
	ref := candidateRef{s.mode.henkanType(), s.candidateReading(i), s.candidates[i]}
	if fn == "purgeCandidate" {
		if purge(c, ref) {
			c.resetState(true, false)
		}
		return true
	}
	candidateFunctions[fn](c, ref)
	// The message, and the list with its marks.
	msg := slices.Clone(c.popup)
	showCandidates(c)
	c.popup = append(msg, c.popup...)
	return true
}

// chosenCandidate is the candidate chosen, or the one confirmed last
// while typing.
func chosenCandidate(c *Context) (candidateRef, bool) {
	s := &c.state
	var ref candidateRef
	switch s.kind {
	case stateInput:
		ref = c.lastCandidate
	case stateHenkan:
		if s.index < 0 || s.index >= len(s.candidates) {
			return candidateRef{}, false
		}
		ref = candidateRef{s.mode.henkanType(), s.candidateReading(s.index), s.candidates[s.index]}
	}
	return ref, ref.word != ""
}

func setOrder(c *Context, ref candidateRef, order string) {
	if c.lib.order == nil {
		return
	}
	w := candidateWord(ref.candidate)
	if c.lib.order.toggle(ref.typ, ref.word, w, order) {
		c.popup = []string{order + ": " + candidateText(ref.candidate, affixNone)}
	} else {
		c.popup = []string{"un" + order + ": " + candidateText(ref.candidate, affixNone)}
	}
}

func purgeCandidate(c *Context, _ string) {
	if askCandidate(c, "purgeCandidate") {
		return
	}
	if ref, ok := chosenCandidate(c); ok && purge(c, ref) {
		c.resetState(true, false)
	}
}

// purge removes ref from the user dictionary, after asking; it reports
// whether it did. The reading typed stays: that of a completion is typed
// on.
func purge(c *Context, ref candidateRef) bool {
	if c.host == nil {
		return false
	}
	v, err := c.host.Call(c.ctx, "confirm", fmt.Sprintf("Really purge? %s /%s/", ref.word, ref.candidate), "&Yes\n&No\n", 2)
	if err != nil || toInt(v) != 1 {
		return false
	}
	c.lib.purge(ref.typ, ref.word, ref.candidate)
	// Taking the kakutei back would choose the purged candidate again.
	c.invalidateKakutei()
	c.lastCandidate.word = ""
	c.selectedCompletion.word = ""
	return true
}

// ---------------------------------------------------------------------------
// Modes

// abbrev starts a reading of ASCII ("/" then "file" for ファイル).
func abbrev(c *Context, _ string) {
	s := &c.state
	if s.kind != stateInput || s.mode != modeDirect {
		return
	}
	henkanPoint(c)
	s.table = s.table.onlyFunc("henkanFirst")
	s.directInput = true
	c.modeChange(ModeAbbrev)
}

// hirakana goes back to hiragana.
func hirakana(c *Context, _ string) {
	s := &c.state
	if s.kind != stateInput {
		return
	}
	if s.mode != modeDirect {
		kakutei(c)
	}
	c.table = c.cfg.KanaTable
	s.converter = convNone
	s.reset(c.table, true, false)
	c.modeChange(ModeHira)
}

// katakana switches between hiragana and katakana; in a reading, it
// confirms the reading in katakana.
func katakana(c *Context, _ string) { toKana(c, convKatakana, ModeKata) }

// hankatakana is katakana for half-width katakana.
func hankatakana(c *Context, _ string) { toKana(c, convHankata, ModeHankata) }

func toKana(c *Context, conv converter, mode string) {
	s := &c.state
	if s.kind != stateInput {
		return
	}
	if s.mode == modeDirect {
		// From full-width ASCII: kana again, with the kana table (#40 of
		// skkeleton.nvim).
		if c.table == c.cfg.ZenkakuTable {
			c.table = c.cfg.KanaTable
			s.table = c.table
			s.converter = convNone
		}
		if s.converter == conv {
			s.converter = convNone
			c.modeChange(ModeHira)
			return
		}
		s.converter = conv
		c.modeChange(mode)
		return
	}
	kakuteiFeed(c)
	kana := s.henkanFeed + s.okuriFeed
	result := kana
	if s.converter != conv {
		result = conv.apply(kana)
		if c.cfg.RegisterConvertResult {
			c.lib.learn(OkuriNasi, kana, "", result)
			c.lastCandidate = candidateRef{OkuriNasi, kana, result}
		}
	}
	c.kakuteiWithUndoPoint(result)
	c.resetState(true, false)
}

// zenkaku types full-width ASCII.
func zenkaku(c *Context, _ string) {
	s := &c.state
	if s.kind != stateInput {
		return
	}
	if s.mode != modeDirect {
		kakutei(c)
	}
	c.table = c.cfg.ZenkakuTable
	s.table = c.table
	s.converter = convNone
	c.modeChange(ModeZenkaku)
}

// ---------------------------------------------------------------------------
// Leaving

// disableFunc confirms and turns the input method off.
func disableFunc(c *Context, _ string) {
	// In a registration: its ascii mode ("l" is a rule of the kana table),
	// after what is typed is confirmed in it.
	if c.registering() {
		if c.state.typed() {
			kakutei(c)
			c.state.reset(c.table, false, false)
		}
		c.regs[len(c.regs)-1].ascii = true
		return
	}
	kakutei(c)
	c.state.reset(c.table, false, false)
	c.disable = true
}

// escape confirms, turns the input method off, and leaves insert mode.
func escape(c *Context, key string) {
	// Leaving a registration: the conversions are as they were before it,
	// what is typed in it given up, and what leaving does is done to the
	// outermost. Its conversion had no candidate wanted (the registration
	// came after the last): it is cancelled, as <C-g> does, and its reading
	// confirmed, not the candidate shown.
	if c.registering() {
		for c.registering() {
			registerDone(c, "")
		}
		if c.state.kind == stateHenkan {
			c.logConversion("cancel", &c.state)
			c.state.kind = stateInput
		}
	}
	disableFunc(c, key)
	c.state.kind = stateEscape
	c.reenable = c.cfg.KeepState
}

// toInt is the integer of a number from the editor, 0 for another value.
func toInt(v any) int {
	n, _ := sdk.Int(v)
	return n
}
