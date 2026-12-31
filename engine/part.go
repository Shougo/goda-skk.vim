package engine

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// phrasePart is a word of a phrase converted whole: where it is in the text
// of the phrase, in bytes, and its reading, with its okurigana.
type phrasePart struct {
	start, end     int
	reading, okuri string
}

const (
	// The costs of the ways to read a part of a phrase: a word of the
	// dictionaries, one written with its okurigana in the dictionary (as
	// an entry with okurigana is better), and a character that they do
	// not explain.
	wordCost     = 2
	wordKanaCost = 3
	unknownCost  = 8
	// maxUnknown is how many kana such a character is read as, at most.
	maxUnknown = 5
)

// partOf finds the word of the bytes from start to end of text, what the
// phrase reading was converted to: which kana of reading are its own. The
// text is read from its start by the words of the dictionary files and of
// the user dictionary, and what they do not have is what is left between
// them. Kana around the word are left out; its okurigana is not, even when
// it comes after end. It reports false when text cannot be read as reading.
func (l *library) partOf(ctx context.Context, reading, text string, start, end int) (phrasePart, bool) {
	runes := []rune(text)
	from, to := utf8.RuneCountInString(text[:start]), utf8.RuneCountInString(text[:end])
	if kana, ok := toHiragana(text[start:end]); ok {
		// Left in kana.
		return phrasePart{start, end, kana, ""}, true
	}
	for from < to && isHiragana(runes[from]) {
		from++
	}
	for from < to && isHiragana(runes[to-1]) {
		to--
	}
	if from == to {
		return phrasePart{}, false
	}
	steps := l.readPhrase(ctx, []rune(reading), runes, from, to)
	if steps == nil {
		return phrasePart{}, false
	}
	kana := []rune(reading)
	p := phrasePart{start: len(string(runes[:from])), end: len(string(runes[:to]))}
	begin := 0
	for _, s := range steps {
		if s.text == from {
			begin = s.kana
		}
		if s.textEnd != to {
			continue
		}
		p.reading = string(kana[begin:s.kanaEnd])
		if s.okuri {
			n := 1
			if kana[s.kanaEnd] == 'っ' && s.kanaEnd+1 < len(kana) && to+1 < len(runes) && hiraganaOf(runes[to+1]) == kana[s.kanaEnd+1] {
				n = 2
			}
			p.okuri = string(kana[s.kanaEnd : s.kanaEnd+n])
			p.end = len(string(runes[:to+n]))
		}
		break
	}
	return p, p.reading != ""
}

func isHiragana(r rune) bool { return r == 'ー' || unicode.Is(unicode.Hiragana, r) }

// hiraganaOf is r, katakana as hiragana.
func hiraganaOf(r rune) rune {
	if h := kataHira[r]; h != 0 {
		return h
	}
	return r
}

// partOfConversion is partOf for the bytes from start to end of the
// conversion r, when it is a phrase and they are not all of it. A reading of
// the dictionary files (変換機) is no phrase, nor is a word learned: they are
// converted again whole. But a server that is not NoLearn has its phrases
// learned: they have kanji after hiragana.
func (l *library) partOfConversion(ctx context.Context, r *kakuteiRecord, start, end int) (phrasePart, bool) {
	s := &r.state
	if s.mode != modeOkuriNasi || s.affix != affixNone || s.directInput || end-start == len(r.kakutei) ||
		s.index < 0 || s.index >= len(s.candidates) {
		return phrasePart{}, false
	}
	reading := s.candidateReading(s.index)
	if l.hasReadingIn(ctx, reading, false) ||
		(!hasKanjiAfterKana(r.kakutei) && slices.Contains(l.localCandidates(ctx, reading), r.kakutei)) {
		return phrasePart{}, false
	}
	return l.partOf(ctx, reading, r.kakutei, start, end)
}

func hasKanjiAfterKana(s string) bool {
	i := strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Hiragana, r) })
	return i >= 0 && strings.ContainsFunc(s[i:], isHan)
}

// partFix is a word of the conversion of being converted again: text is
// what is there now, at the byte start of the conversion.
type partFix struct {
	of    *kakuteiRecord
	start int
	text  string
}

// reconvertPart converts the word w of the conversion i, before after, as if
// typed alone.
// Vim deleted it, and the cursor is where it was. The candidate replaced
// comes second: it is known to be wrong.
func reconvertPart(c *Context, i int, w phrasePart, after string) {
	s := &c.state
	if i < 0 || i >= len(c.lib.conversions) || w.reading == "" || s.typed() {
		return
	}
	r := c.lib.conversions[i]
	if w.start < 0 || w.end > len(r.kakutei) || w.start >= w.end {
		return
	}
	text := r.kakutei[w.start:w.end]
	s.mode, s.henkanFeed = modeOkuriNasi, w.reading
	if w.okuri != "" {
		s.mode, s.okuriFeed = modeOkuriAri, w.okuri
	}
	s.part, s.after = &partFix{r, w.start, text}, after
	startHenkan(c)
	if cs := s.candidates; len(cs) > 1 && candidateText(cs[0], affixNone)+w.okuri == text {
		cs[0], cs[1] = cs[1], cs[0]
	}
	henkanForward(c, "")
}

// replacePart tells the conversions remembered that text, just confirmed,
// is now the word of one of them converted again (state.part), so that
// another of its words can be too.
func (c *Context) replacePart(text string) {
	p := c.state.part
	if p == nil || c.registering() {
		return
	}
	if end := p.start + len(p.text); end > len(p.of.kakutei) || p.of.kakutei[p.start:end] != p.text {
		return // it changed since
	}
	head := p.of.bufferText[:p.of.start()+p.start]
	c.lib.replaceConverted(p.of.bufnr, p.of.lnum, head, p.text, text)
	p.text = text
}

// replaceConverted changes the conversions of the line lnum of bufnr, where
// text replaced old after head: those old is in, and those after it. One of
// old itself, or of part of it, is forgotten.
func (l *library) replaceConverted(bufnr, lnum int, head, old, text string) {
	l.conversions = slices.DeleteFunc(l.conversions, func(r *kakuteiRecord) bool {
		tail, ok := strings.CutPrefix(r.bufferText, head+old)
		if !ok || r.bufnr != bufnr || r.lnum != lnum {
			return false
		}
		start := r.start()
		switch {
		case start >= len(head)+len(old):
			// After it.
		case start > len(head) || (start == len(head) && tail == ""):
			return true
		default:
			s := &r.state
			was := r.kakutei
			r.kakutei = was[:len(head)-start] + text + tail
			if s.index >= 0 && s.index < len(s.candidates) && s.candidates[s.index] == was {
				// Choosing among the phrases again starts with it.
				typ, word := s.mode.henkanType(), s.candidateReading(s.index)
				if l.isUnlearned(typ, word, candidateWord(was)) {
					l.remember(typ, word, map[string]bool{candidateWord(r.kakutei): true}, false)
				}
				s.candidates = slices.Clone(s.candidates)
				s.candidates[s.index] = r.kakutei
			}
		}
		r.bufferText = head + text + tail
		return false
	})
}

// phraseStep is a step of readPhrase: the characters of the text from text
// to textEnd are read as the kana from kana to kanaEnd. With okuri, its
// okurigana comes next.
type phraseStep struct {
	kana, kanaEnd, text, textEnd int
	okuri                        bool
}

// readPhrase reads text as kana, in as few words as can be, none of them
// across from or to (nil: it cannot be).
func (l *library) readPhrase(ctx context.Context, kana, text []rune, from, to int) []phraseStep {
	type node struct {
		cost int
		step phraseStep
	}
	// nodes are the best steps to each place of text, by those of kana.
	nodes := make([]map[int]node, len(kana)+1)
	reach := func(cost int, s phraseStep) {
		if (s.text < from && s.textEnd > from) || (s.text < to && s.textEnd > to) {
			return
		}
		if nodes[s.kanaEnd] == nil {
			nodes[s.kanaEnd] = map[int]node{}
		}
		if n, ok := nodes[s.kanaEnd][s.textEnd]; !ok || cost < n.cost {
			nodes[s.kanaEnd][s.textEnd] = node{cost, s}
		}
	}
	nodes[0] = map[int]node{0: {}}
	for i := range kana {
		places := nodes[i]
		var kanji []int // the places of text not kana
		for at, n := range places {
			if at == len(text) {
				continue
			}
			if hiraganaOf(text[at]) == kana[i] {
				reach(n.cost, phraseStep{i, i + 1, at, at + 1, false})
			}
			if isHiragana(hiraganaOf(text[at])) {
				continue
			}
			kanji = append(kanji, at)
			for k := 1; k <= maxUnknown && i+k <= len(kana); k++ {
				reach(n.cost+unknownCost+max(k-2, 2-k), phraseStep{i, i + k, at, at + 1, false})
			}
		}
		if len(kanji) == 0 {
			continue
		}
		for end := i + 1; end <= min(len(kana), i+maxPhraseWord); end++ {
			word := string(kana[i:end])
			for _, w := range l.localCandidates(ctx, word) {
				cost := wordCost
				r := []rune(w)
				if len(r) > 0 && isHiragana(r[len(r)-1]) {
					cost = wordKanaCost
				}
				for _, at := range kanji {
					if hasRunes(text[at:], r) {
						reach(places[at].cost+cost, phraseStep{i, end, at, at + len(r), false})
					}
				}
			}
			if end == len(kana) || okuriConsonant[kana[end]] == "" && kana[end] != 'っ' {
				continue
			}
			for _, w := range l.localOkuri(ctx, okuriWord(word, string(kana[end:min(len(kana), end+2)]))) {
				r := []rune(w)
				for _, at := range kanji {
					if next := at + len(r); next < len(text) && text[next] == kana[end] && hasRunes(text[at:], r) {
						reach(places[at].cost+wordCost, phraseStep{i, end, at, next, true})
					}
				}
			}
		}
	}
	at := len(text)
	if _, ok := nodes[len(kana)][at]; !ok {
		return nil
	}
	var steps []phraseStep
	for i := len(kana); i > 0; {
		s := nodes[i][at].step
		steps = append(steps, s)
		i, at = s.kana, s.text
	}
	slices.Reverse(steps)
	return steps
}

// hasRunes reports whether text starts with word, not empty.
func hasRunes(text, word []rune) bool {
	return len(word) > 0 && len(word) <= len(text) && slices.Equal(text[:len(word)], word)
}

// localOkuri is localCandidates of a reading with okurigana ("かk").
func (l *library) localOkuri(ctx context.Context, word string) []string {
	var out []string
	for _, d := range l.all() {
		d, opt := unwrap(d)
		if _, ok := d.(blockDictionary); !ok || skipped(d, opt) {
			continue
		}
		cs, _ := d.Lookup(ctx, OkuriAri, word) // the lookup reports the error
		for _, c := range cs {
			out = append(out, candidateWord(c))
		}
	}
	return out
}
