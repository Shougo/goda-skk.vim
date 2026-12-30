package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// The typos fixed by typing again (Config.TypoCorrection): a conversion
// given up (<C-g>, back to the reading, or confirmed and deleted at once by
// backspaces) and the next reading, a key or
// two off, converted and confirmed, learn the fix: the word confirmed for
// the reading typed first. So does a candidate of a typo corrected
// confirmed. The reading typed again later gets the word,
// second, and first once it was chosen typoFixFirst times; a candidate of
// the reading itself confirmed instead halves its count, and a count of 0
// forgets it (as the typos fixed by the user in Mozlumi,
// src/prediction/typo_self_fix_store.h).
//
// A reading that no dictionary has, confirmed as it is though it was
// corrected, is kept too, as its own fix: it was meant (a name that only a
// server knows), and the corrections do not come before it again
// (Config.TypoFirstLength). NoLearn keeps it out of the user dictionary.

// typoFixFirst is how many times a fix is chosen before it comes first.
const typoFixFirst = 3

// typoFixMinKeys: the keys of both readings, at least.
const typoFixMinKeys = 4

// typoFixes keeps the fixes in a file of JSON Lines (Config.TypoFile).
type typoFixes struct {
	path string
	logf func(string, ...any)

	mu      sync.Mutex
	entries map[string]typoFix
	modTime time.Time
	unread  bool // the file is there, and could not be read
}

// typoFix is a line of the file: Word of the reading Fix, for the reading
// Typed.
type typoFix struct {
	Typed string `json:"typed"`
	Fix   string `json:"fix"`
	Word  string `json:"word"`
	Count int    `json:"count"`
}

func newTypoFixes(path string) *typoFixes {
	return &typoFixes{path: path, entries: map[string]typoFix{}}
}

// load reads the file again when it changed (another Vim).
func (f *typoFixes) load() {
	path := expandHome(f.path)
	fi, unread, err := statFile(path)
	f.unread = unread
	if err != nil {
		if unread {
			f.report(err)
		}
		return
	}
	if fi.ModTime().Equal(f.modTime) {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		f.unread = true
		f.report(err)
		return
	}
	entries := map[string]typoFix{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var e typoFix
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil || e.Typed == "" || e.Fix == "" || e.Word == "" || e.Count <= 0 {
			continue
		}
		entries[e.Typed] = e
	}
	f.entries, f.modTime = entries, fi.ModTime()
}

func (f *typoFixes) save() {
	path := expandHome(f.path)
	if f.unread {
		f.report(fmt.Errorf("%s: %w", path, errUnread))
		return
	}
	keys := slices.Sorted(func(yield func(string) bool) {
		for k := range f.entries {
			if !yield(k) {
				return
			}
		}
	})
	var buf bytes.Buffer
	for _, k := range keys {
		b, err := json.Marshal(f.entries[k])
		if err != nil {
			f.report(err)
			return
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	if err := writeFile(path, buf.Bytes()); err != nil {
		f.report(err)
		return
	}
	if fi, err := os.Stat(path); err == nil {
		f.modTime = fi.ModTime()
	}
}

func (f *typoFixes) report(err error) {
	if f.logf != nil {
		f.logf("goda-skk: %v", err)
	}
}

// find is the fix of the reading typed (none for one meant).
func (f *typoFixes) find(typed string) (typoFix, bool) {
	e, ok := f.entry(typed)
	if !ok || e.Fix == typed {
		return typoFix{}, false
	}
	return e, true
}

// isMeant reports whether the reading typed was confirmed as it is, and no
// fix of it chosen since.
func (f *typoFixes) isMeant(typed string) bool {
	e, ok := f.entry(typed)
	return ok && e.Fix == typed
}

func (f *typoFixes) entry(typed string) (typoFix, bool) {
	if f == nil {
		return typoFix{}, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.load()
	e, ok := f.entries[typed]
	return e, ok
}

// meant keeps that word was confirmed for the reading typed as it is,
// unless a fix of it is still learned.
func (f *typoFixes) meant(typed, word string) {
	if _, ok := f.entry(typed); f == nil || ok {
		return
	}
	f.learn(typed, typed, word)
}

// learn counts the word of the reading fix chosen for typed (a fix learned
// for typed before is replaced).
func (f *typoFixes) learn(typed, fix, word string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.load()
	e := f.entries[typed]
	if e.Fix != fix || e.Word != word {
		e = typoFix{Typed: typed, Fix: fix, Word: word}
	}
	e.Count++
	f.entries[typed] = e
	f.save()
}

// weaken halves the count of the fix of typed: a candidate of the reading
// typed was confirmed instead.
func (f *typoFixes) weaken(typed string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.load()
	e, ok := f.entries[typed]
	if !ok {
		return
	}
	if e.Count /= 2; e.Count == 0 {
		delete(f.entries, typed)
	} else {
		f.entries[typed] = e
	}
	f.save()
}

// typoAttempt is a conversion of a reading without okurigana, for the
// fixes typed again: its reading, its keys, and whether it was given up.
type typoAttempt struct {
	reading, raw string
	givenUp      bool
	// confirmed is the text confirmed of the conversion, while only
	// backspaces and a few characters (typoFixAfter) were written after
	// it; deleted is how many of its characters the backspaces deleted,
	// after is how many of those after it are left.
	confirmed      string
	deleted, after int
}

// typoFixAfter is how many characters typed after a conversion confirmed
// (a particle, "、") may be deleted with it: the letter that typed them
// confirmed it (Config.AutoHenkanDelay).
const typoFixAfter = 3

// typoRetry is a fix being typed: the reading typed first and the reading
// typed again.
type typoRetry struct {
	typed, fix string
}

// startTypoAttempt is called at the conversion of the reading of s: after
// one given up, a reading a key or two off is a fix typed again, learned
// when one of its candidates is confirmed.
func (c *Context) startTypoAttempt() {
	s := &c.state
	c.typoRetry = nil
	prev := c.typoLast
	c.typoLast = nil
	if c.lib.typoFixes == nil || s.mode != modeOkuriNasi || s.affix != affixNone || s.directInput {
		return
	}
	raw, ok := s.rawRomaji()
	if !ok {
		return
	}
	c.typoLast = &typoAttempt{reading: s.word, raw: raw}
	if prev != nil && prev.givenUp && prev.reading != s.word &&
		len(prev.raw) >= typoFixMinKeys && len(raw) >= typoFixMinKeys && keyDistance(prev.raw, raw) <= 2 {
		c.typoRetry = &typoRetry{typed: prev.reading, fix: s.word}
	}
}

// giveUpTypoAttempt: the conversion was given up (<C-g>, or back to the
// reading).
func (c *Context) giveUpTypoAttempt() {
	if c.typoLast != nil && c.state.word == c.typoLast.reading {
		c.typoLast.givenUp = true
	}
}

// confirmTypoAttempt: text was confirmed of the conversion. Deleted by
// backspaces right after, the conversion is given up as with <C-g>.
func (c *Context) confirmTypoAttempt(text string) {
	if c.typoLast != nil && c.state.word == c.typoLast.reading {
		c.typoLast.confirmed, c.typoLast.deleted, c.typoLast.after = text, 0, 0
	}
}

// typoWritten is told that s was written to the buffer: a backspace after
// the text of the conversion confirmed counts, after deleting what was
// typed after it (typoFixAfter characters at most; more ends it).
func (c *Context) typoWritten(s string) {
	a := c.typoLast
	if a == nil || a.confirmed == "" || s == "" {
		return
	}
	if s != "\b" {
		if a.deleted > 0 {
			// Typed again over a part deleted.
			a.confirmed = ""
		} else if a.after += graphemes(s); a.after > typoFixAfter {
			a.confirmed = ""
		}
		return
	}
	if a.after > 0 {
		a.after--
		return
	}
	if a.deleted++; a.deleted >= graphemes(a.confirmed) {
		a.givenUp, a.confirmed = true, ""
	}
}

// typoFixCandidate puts the word learned for the reading typed second, or
// first once it was chosen typoFixFirst times; after those pinned.
func (c *Context) typoFixCandidate() {
	s := &c.state
	if s.mode != modeOkuriNasi || s.affix != affixNone {
		return
	}
	e, ok := c.lib.typoFixes.find(s.word)
	if !ok || slices.ContainsFunc(s.candidates, func(cand string) bool { return candidateWord(cand) == e.Word }) {
		return
	}
	pinned := c.pinnedFirst()
	pos := max(min(1, len(s.candidates)), pinned)
	if e.Count >= typoFixFirst {
		pos = pinned
	}
	s.insertCandidates(pos, e.Fix, []string{e.Word})
}

// confirmTypoFix learns the fix of a candidate of reading confirmed, or
// weakens the fix not chosen.
func (c *Context) confirmTypoFix(reading, cand string) {
	s := &c.state
	switch {
	case c.typoRetry != nil && reading == c.typoRetry.fix:
		c.lib.typoFixes.learn(c.typoRetry.typed, reading, candidateWord(cand))
	case reading != s.word:
		// A typo corrected, or the fix learned, chosen.
		c.lib.typoFixes.learn(s.word, reading, candidateWord(cand))
	default:
		if _, ok := c.lib.typoFixes.find(s.word); ok {
			c.lib.typoFixes.weaken(s.word)
		}
	}
	if reading == s.word && len(s.readings) > 0 {
		c.lib.typoMeant(c.ctx, c.cfg, reading, candidateWord(cand))
	}
	c.typoRetry = nil
}

// typoMeant is told that word was confirmed for reading as typed, though it
// was corrected: kept where the corrections could come before it.
func (l *library) typoMeant(ctx context.Context, cfg *Config, reading, word string) {
	if (cfg.typoFirst(reading) || l.unknownPhrase(ctx, reading)) && !l.hasLocalReading(ctx, reading) && !l.inflected(ctx, reading) {
		l.typoFixes.meant(reading, word)
	}
}

// keyDistance is the edits of keys (a key changed, added, removed, or two
// keys swapped) from a to b.
func keyDistance(a, b string) int {
	if strings.EqualFold(a, b) {
		return 0
	}
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

// TypoDone is told that a candidate of reading was chosen for the reading
// typed, among candidates of a typo corrected (Plugin.CompleteTypo): as
// in a conversion, a typo corrected chosen is learned in Config.TypoFile,
// and a candidate of the reading itself weakens the fix learned for it, or
// tells that it was meant.
func (p *Plugin) TypoDone(typed, reading, candidate string) {
	f := p.lib.typoFixes
	if f == nil || typed == "" {
		return
	}
	if reading != typed {
		f.learn(typed, reading, candidateWord(candidate))
		return
	}
	if _, ok := f.find(typed); ok {
		f.weaken(typed)
	}
	p.lib.typoMeant(context.Background(), &p.cfg, typed, candidateWord(candidate))
}
