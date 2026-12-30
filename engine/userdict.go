package engine

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"
)

// UserDictionary is the dictionary the confirmed conversions are learned in:
// a file in the SKK format, in UTF-8. It is read again when the file
// changed (another Vim learned something), and written after every change.
//
// As in other SKK implementations, the lines are in the order the readings
// were learned, the latest first: a reading learned goes up to the top of
// its section. The completion is in this order.
type UserDictionary struct {
	path string

	mu      sync.Mutex
	j       *jisyo
	modTime time.Time
	unread  bool // the file is there, and could not be read
	logf    func(format string, args ...any)
	// ari and nasi order the readings of each section.
	ari, nasi *readingOrder
	next      int64
	// size is about that of the file written last, to write the next
	// without growing the buffer.
	size int
}

// readingOrder orders the readings of a section of the user dictionary,
// the latest learned first. at gives each its place, the latest the
// largest: those of the file from its lines (the top is 0, the next -1,
// ...), those learned after from 1 (next). words are the readings in this
// order, which the file is written in: kept so, so that writing it sorts
// nothing (sorting a user dictionary of 20000 readings at each conversion
// took 10 ms).
type readingOrder struct {
	at    map[string]int64
	words []string
}

// newReadingOrder is the order of lines, the readings of a section in the
// order of their lines (each once).
func newReadingOrder(lines []string) *readingOrder {
	o := &readingOrder{at: make(map[string]int64, len(lines)), words: lines}
	for i, w := range lines {
		o.at[w] = -int64(i)
	}
	return o
}

// index is the place of word in words, or -1.
func (o *readingOrder) index(word string) int {
	at, ok := o.at[word]
	if !ok {
		return -1
	}
	i, found := slices.BinarySearchFunc(o.words, at, func(w string, at int64) int {
		return cmp.Compare(at, o.at[w])
	})
	if !found {
		return -1
	}
	return i
}

// toTop puts word first, at next.
func (o *readingOrder) toTop(word string, next int64) {
	if i := o.index(word); i >= 0 {
		copy(o.words[1:i+1], o.words[:i])
		o.words[0] = word
	} else {
		o.words = slices.Insert(o.words, 0, word)
	}
	o.at[word] = next
}

// remove takes word out.
func (o *readingOrder) remove(word string) {
	if i := o.index(word); i >= 0 {
		o.words = slices.Delete(o.words, i, i+1)
	}
	delete(o.at, word)
}

// NewUserDictionary returns the user dictionary at path ("~/" is the home
// directory; "" keeps it in memory only).
func NewUserDictionary(path string) *UserDictionary {
	u := &UserDictionary{path: expandHome(path)}
	u.setJisyo(newJisyo())
	u.reload()
	return u
}

// setJisyo takes the entries of j, ordered by its lines.
func (u *UserDictionary) setJisyo(j *jisyo) {
	u.j, u.ari, u.nasi, u.next = j, newReadingOrder(j.ariLines), newReadingOrder(j.nasiLines), 1
	j.ariLines, j.nasiLines = nil, nil
}

func (u *UserDictionary) order(typ HenkanType) *readingOrder {
	if typ == OkuriAri {
		return u.ari
	}
	return u.nasi
}

// reload reads the file again when it changed.
func (u *UserDictionary) reload() {
	if u.path == "" {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	st, unread, err := statFile(u.path)
	u.unread = unread
	if err != nil || st.ModTime().Equal(u.modTime) {
		return
	}
	b, err := os.ReadFile(u.path)
	if err != nil {
		u.unread = true
		return
	}
	u.setJisyo(parseJisyo(string(b), true))
	u.modTime = st.ModTime()
}

func (u *UserDictionary) Lookup(_ context.Context, typ HenkanType, word string) ([]string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.j.lookup(typ, word), nil
}

func (u *UserDictionary) lookupOkuri(_ context.Context, word, okuri string) ([]string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.j.lookupOkuri(word, okuri), nil
}

func (u *UserDictionary) Complete(_ context.Context, prefix string) ([]Entry, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.j.complete(prefix), nil
}

// Register puts candidate first among the candidates of word, in place of
// those of the same word whatever their annotations (see candidateWord),
// moves word to the top, and writes the file.
func (u *UserDictionary) Register(typ HenkanType, word, candidate string) {
	u.register(typ, word, "", candidate)
}

// register is Register of a conversion typed with okuri (a reading with
// okurigana): candidate also goes first in its okuri block.
func (u *UserDictionary) register(typ HenkanType, word, okuri, candidate string) {
	u.reload()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.order(typ).toTop(word, u.next)
	u.next++
	t := u.j.table(typ)
	_, had := t[word]
	old := u.j.items(typ, word)
	w := candidateWord(normalizeCandidate(candidate))
	cs := append([]string{candidate}, slices.DeleteFunc(old, func(c string) bool { return candidateWord(c) == w })...)
	if typ == OkuriAri {
		cs = withBlock(cs, okuriKey(okuri), candidate)
	}
	t[word] = joinItems(cs)
	if typ == OkuriNasi && !had {
		u.j.addWord(word)
	}
	u.save()
}

// recency orders the okuri-nasi readings, the latest learned the largest
// (false: not in the dictionary).
func (u *UserDictionary) recency(word string) (int64, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, ok := u.j.okuriNasi[word]; !ok {
		return 0, false
	}
	at, ok := u.nasi.at[word]
	return at, ok
}

// recencyOkuri is recency of a reading with okurigana typed with okuri:
// false when it has no candidate for it (in its okuri block, or of the
// reading without one).
func (u *UserDictionary) recencyOkuri(word, okuri string) (int64, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	at, ok := u.ari.at[word]
	if !ok || len(u.j.lookupOkuri(word, okuri)) == 0 {
		return 0, false
	}
	return at, true
}

// learnedOkuri reports whether the user dictionary has candidate for word, a
// reading with okurigana, typed with okuri: in its okuri block, or in none
// (another SKK wrote it).
func (u *UserDictionary) learnedOkuri(word, okuri, candidate string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	has := func(cs []string) bool {
		return slices.ContainsFunc(cs, func(c string) bool { return candidateWord(c) == candidate })
	}
	other := false
	items := u.j.items(OkuriAri, word)
	for _, it := range items {
		if o, block, ok := parseBlock(it); ok && has(block) {
			if o == okuriKey(okuri) {
				return true
			}
			other = true
		}
	}
	return !other && has(candidates(items))
}

// Purge removes candidate from the candidates of word, with those of the
// same word whatever their annotations (see candidateWord), its okuri
// blocks included, and writes the file.
func (u *UserDictionary) Purge(typ HenkanType, word, candidate string) {
	u.reload()
	u.mu.Lock()
	defer u.mu.Unlock()
	t := u.j.table(typ)
	w := candidateWord(normalizeCandidate(candidate))
	cs := slices.DeleteFunc(u.j.items(typ, word), func(c string) bool { return candidateWord(c) == w })
	cs = withoutInBlocks(cs, w)
	if len(cs) == 0 {
		delete(t, word)
		u.order(typ).remove(word)
		if typ == OkuriNasi {
			u.j.removeWord(word)
		}
	} else {
		t[word] = joinItems(cs)
	}
	u.save()
}

// writeEntries writes the lines of the entries of m in the order o, then
// those not in it (none but in a test) by reading.
func writeEntries(b *bytes.Buffer, m map[string]string, o *readingOrder) {
	line := func(w, entry string) {
		b.WriteString(w)
		b.WriteByte(' ')
		b.WriteString(entry)
		b.WriteByte('\n')
	}
	n := 0
	for _, w := range o.words {
		if entry, ok := m[w]; ok {
			line(w, entry)
			n++
		}
	}
	if n == len(m) {
		return
	}
	var rest []string
	for w := range m {
		if _, ok := o.at[w]; !ok {
			rest = append(rest, w)
		}
	}
	slices.Sort(rest)
	for _, w := range rest {
		line(w, m[w])
	}
}

// save writes the file (through a temporary file, so that a crash leaves
// the old one), the latest learned first in each section.
func (u *UserDictionary) save() {
	if u.path == "" {
		return
	}
	if u.unread {
		u.log(fmt.Errorf("%s: %w", u.path, errUnread))
		return
	}
	var b bytes.Buffer
	b.Grow(u.size)
	b.WriteString(okuriAriMarker + "\n")
	writeEntries(&b, u.j.okuriAri, u.ari)
	b.WriteString(okuriNasiMarker + "\n")
	writeEntries(&b, u.j.okuriNasi, u.nasi)
	u.size = b.Len() + b.Len()/16
	if err := writeFile(u.path, b.Bytes()); err != nil {
		u.log(err)
		return
	}
	if st, err := os.Stat(u.path); err == nil {
		u.modTime = st.ModTime()
	}
}

func (u *UserDictionary) log(err error) {
	if u.logf != nil {
		u.logf("goda-skk: user dictionary: %v", err)
	}
}

var (
	_ Dictionary      = (*UserDictionary)(nil)
	_ blockDictionary = (*UserDictionary)(nil)
)
