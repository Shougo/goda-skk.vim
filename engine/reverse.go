package engine

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// maxReverseText is the longest text, in characters, whose reading is
	// looked for, and maxReverseWord that of a word of it.
	maxReverseText = 40
	maxReverseWord = 12
	// maxReadings is how many readings of a text are converted.
	maxReadings = 4
)

// textReadings is a text with the readings it may have, the likeliest
// first: the bytes from start to end of the line. With okuri, the text ends
// with it, and the readings are those of an entry with okurigana, without
// the consonant.
type textReadings struct {
	start, end int
	okuri      string
	readings   []string
}

// textParticles are what follows a noun, not a verb written with its first
// kana: "話は" is はなし, "話す" はなs.
var textParticles = func() map[string]bool {
	m := map[string]bool{}
	for w := range strings.FieldsSeq(`は が を に で と も の へ や か な だ
から まで より など だけ しか では には とは への での との からの までの にも でも とも へは です`) {
		m[w] = true
	}
	return m
}()

// wordReading is a reading of a word in a dictionary: the word is the
// candidate rank of it (0 for the first), or learned.
type wordReading struct {
	typ     HenkanType
	reading string
	rank    int
}

// reverseDictionary finds the readings of words: found is called for each
// candidate that words has, with its entry. A dictionary file and the user
// dictionary read all their entries for it: that takes milliseconds, and a
// table of them would take as much memory as the dictionary.
type reverseDictionary interface {
	reverse(ctx context.Context, words map[string]bool, found func(word string, r wordReading))
}

func (d *Jisyo) reverse(ctx context.Context, words map[string]bool, found func(string, wordReading)) {
	if j, err := d.contents(ctx); err == nil {
		j.reverse(words, found)
	}
}

func (u *UserDictionary) reverse(_ context.Context, words map[string]bool, found func(string, wordReading)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.j.reverse(words, found)
}

func (j *jisyo) reverse(words map[string]bool, found func(string, wordReading)) {
	longest := 0
	for w := range words {
		longest = max(longest, len(w))
	}
	for _, typ := range []HenkanType{OkuriNasi, OkuriAri} {
		for reading, entry := range j.table(typ) {
			rank := 0
			for item := range strings.SplitSeq(strings.Trim(entry, "/"), "/") {
				if strings.HasPrefix(item, "[") {
					break // the okuri blocks, of the candidates before
				}
				w, note, _ := strings.Cut(item, ";")
				if len(w) <= longest && words[w] && !strings.HasPrefix(note, "@") {
					found(w, wordReading{typ, reading, rank})
				}
				rank++
			}
		}
	}
}

// readingsOf finds the readings of the bytes from start to end of line, by
// the entries of the dictionary files and the user dictionary that have its
// words. Kana around are left out, and the okurigana after goes with it. It
// reports false when they do not have them.
func (l *library) readingsOf(ctx context.Context, line string, start, end int) (textReadings, bool) {
	selected := line[start:end]
	trimmed := strings.TrimLeftFunc(selected, isHiragana)
	start += len(selected) - len(trimmed)
	text := strings.TrimRightFunc(trimmed, isHiragana)
	end = start + len(text)
	runes := []rune(text)
	if len(runes) == 0 || len(runes) > maxReverseText || !strings.ContainsFunc(text, isKanji) {
		return textReadings{}, false
	}
	entries := l.reverseWords(ctx, runes)
	next := []rune(line[end:])
	var okuri []string
	okuriCost := 0
	if len(next) > 0 {
		okuri, okuriCost = readText(runes, next[0], entries)
	}
	nasi, nasiCost := readText(runes, 0, entries)
	// As few words as can be: 感心 of 感心した is one, though 感 and 心 have
	// entries. With as many, a kana that may be of a verb is.
	if len(okuri) > 0 && (len(nasi) == 0 || okuriCost < nasiCost ||
		(okuriCost == nasiCost && !textParticles[hiraganaRun(next)] && !isSahen(runes, next[0], okuri, nasi))) {
		n := 1
		if next[0] == 'っ' && len(next) > 1 && okuriConsonant[next[1]] != "" {
			n = 2
		}
		o := string(next[:n])
		return textReadings{start, end + len(o), o, okuri}, true
	}
	return textReadings{start, end, "", nasi}, len(nasi) > 0
}

// isSahen reports whether text before okuri is the noun of a suru-verb
// (投稿 of 投稿する), which some have with okurigana too: it is converted as
// a noun.
func isSahen(text []rune, okuri rune, readings, nouns []string) bool {
	return len(text) > 1 && okuriConsonant[okuri] == "s" && slices.Contains(nouns, readings[0])
}

// wordAt is the word of line at the byte col, on a kanji: the longest one
// that the dictionary files or the user dictionary have there, or the kanji
// around when they have none.
func (l *library) wordAt(ctx context.Context, line string, col int) (start, end int, ok bool) {
	if col < 0 || col >= len(line) {
		return 0, 0, false
	}
	notKanji := func(r rune) bool { return !isKanji(r) }
	end = strings.IndexFunc(line[col:], notKanji)
	if end < 0 {
		end = len(line) - col
	}
	if end == 0 {
		return 0, 0, false
	}
	end += col
	if i := strings.LastIndexFunc(line[:col], notKanji); i >= 0 {
		_, size := utf8.DecodeRuneInString(line[i:])
		start = i + size
	}
	// The characters around that a word at col can have.
	text := []rune(line[start:end])
	at := utf8.RuneCountInString(line[start:col])
	entries := l.reverseWords(ctx, text[max(0, at-maxReverseWord+1):min(len(text), at+maxReverseWord)])
	for n := min(len(text), maxReverseWord); n > 0; n-- {
		for i := max(0, at-n+1); i <= at && i+n <= len(text); i++ {
			if w := string(text[i : i+n]); len(entries[w]) > 0 {
				start += len(string(text[:i]))
				return start, start + len(w), true
			}
		}
	}
	return start, end, true
}

// reconvertText converts text, which Vim deleted, as if one of readings had
// been typed, with okuri: the candidates of each in turn, each with its
// reading. text itself is not first.
func reconvertText(c *Context, text, okuri string, readings []string) {
	s := &c.state
	if len(readings) == 0 || s.typed() {
		return
	}
	s.mode, s.henkanFeed = modeOkuriNasi, readings[0]
	if okuri != "" {
		s.mode, s.okuriFeed = modeOkuriAri, okuri
	}
	c.typoLast, c.typoRetry = nil, nil
	s.kind, s.index, s.guessed = stateHenkan, -1, true
	s.word = okuriWord(readings[0], okuri)
	s.candidates, s.readings = nil, nil
	typ := s.mode.henkanType()
	found := make([][]string, len(readings))
	longest := 0
	for i, r := range readings {
		found[i] = c.lib.lookupOkuri(c.ctx, typ, okuriWord(r, okuri), okuri, c.before)
		longest = max(longest, len(found[i]))
	}
	seen := map[string]bool{}
	for n := range longest {
		for i, cs := range found {
			if n >= len(cs) || seen[candidateWord(cs[n])] {
				continue
			}
			seen[candidateWord(cs[n])] = true
			reading := okuriWord(readings[i], okuri)
			if len(readings) == 1 {
				s.candidates = append(s.candidates, cs[n])
			} else {
				s.insertCandidates(len(s.candidates), reading, []string{cs[n]})
			}
		}
	}
	if cs := s.candidates; len(cs) > 1 && candidateText(cs[0], affixNone)+okuri == text {
		cs[0], cs[1] = cs[1], cs[0]
		if s.readings != nil {
			s.readings[0], s.readings[1] = s.readings[1], s.readings[0]
		}
	}
	henkanForward(c, "")
}

func isKanji(r rune) bool { return isHan(r) || r == '々' || r == 'ヶ' }

// hiraganaRun is the hiragana that r starts with.
func hiraganaRun(r []rune) string {
	i := slices.IndexFunc(r, func(r rune) bool { return !unicode.Is(unicode.Hiragana, r) })
	if i < 0 {
		i = len(r)
	}
	return string(r[:i])
}

// reverseWords are the readings of all the words that text may have, the
// likeliest first: those learned, then those that have the word first.
func (l *library) reverseWords(ctx context.Context, text []rune) map[string][]wordReading {
	words := map[string]bool{}
	for i := range text {
		for end := i + 1; end <= min(len(text), i+maxReverseWord); end++ {
			if w := string(text[i:end]); isKanji(text[i]) || strings.ContainsFunc(w, isKanji) {
				words[w] = true
			}
		}
	}
	out := map[string][]wordReading{}
	for _, d := range l.all() {
		d, opt := unwrap(d)
		rd, ok := d.(reverseDictionary)
		if !ok || skipped(d, opt) {
			continue
		}
		user := l.user != nil && d == Dictionary(l.user)
		rd.reverse(ctx, words, func(w string, r wordReading) {
			if user {
				r.rank = -1
			}
			stem := strings.TrimRight(r.reading, "abcdefghijklmnopqrstuvwxyz")
			if kana, ok := toHiragana(stem); !ok || kana != stem || (r.typ == OkuriAri) != (stem != r.reading) {
				return // an abbreviation, a number, an affix
			}
			rs := out[w]
			if i := slices.IndexFunc(rs, func(o wordReading) bool { return o.typ == r.typ && o.reading == r.reading }); i >= 0 {
				rs[i].rank = min(rs[i].rank, r.rank)
				return
			}
			out[w] = append(rs, r)
		})
	}
	for _, rs := range out {
		slices.SortFunc(rs, func(a, b wordReading) int {
			return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(len(b.reading), len(a.reading)), cmp.Compare(a.reading, b.reading))
		})
	}
	return out
}

// readText are the readings of text (maxReadings at most), made of as few
// words of entries as can be. With okuri, the kana after text, the last word
// is one with okurigana, whose reading is without the consonant. words is how
// many they are made of.
func readText(text []rune, okuri rune, entries map[string][]wordReading) (readings []string, words int) {
	type path struct {
		words, rank int
		reading     string
	}
	// The fewest words first, then those highest in their entries.
	compare := func(a, b path) int { return cmp.Or(cmp.Compare(a.words, b.words), cmp.Compare(a.rank, b.rank)) }
	paths := make([][]path, len(text)+1)
	paths[0] = []path{{}}
	add := func(at int, p path) {
		ps := paths[at]
		if i := slices.IndexFunc(ps, func(o path) bool { return o.reading == p.reading }); i >= 0 {
			if compare(p, ps[i]) < 0 {
				ps[i] = p
			}
			return
		}
		paths[at] = append(ps, p)
	}
	for i, r := range text {
		slices.SortStableFunc(paths[i], compare)
		paths[i] = paths[i][:min(len(paths[i]), 2*maxReadings)]
		for _, p := range paths[i] {
			// Kana, and punctuation and digits, are typed as they are.
			if h := hiraganaOf(r); isHiragana(h) || (!isKanji(h) && !unicode.IsLetter(h) && !unicode.IsSpace(h)) {
				add(i+1, path{p.words, p.rank, p.reading + string(h)})
			}
			for end := i + 1; end <= min(len(text), i+maxReverseWord); end++ {
				after := okuri
				if end < len(text) {
					after = text[end]
				}
				for _, w := range entries[string(text[i:end])] {
					stem := w.reading
					if w.typ == OkuriAri {
						n := len(stem) - 1
						if after == 0 || (stem[n:] != okuriConsonant[after] && after != 'っ') {
							continue
						}
						stem = stem[:n]
					} else if end == len(text) && okuri != 0 {
						continue
					}
					add(end, path{p.words + 1, p.rank + w.rank, p.reading + stem})
				}
			}
		}
	}
	last := paths[len(text)]
	slices.SortStableFunc(last, compare)
	for _, p := range last {
		// Not those of more words than the first.
		if len(readings) < maxReadings && p.words == last[0].words {
			readings = append(readings, p.reading)
		}
	}
	if len(last) > 0 {
		words = last[0].words
	}
	return readings, words
}
