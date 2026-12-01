package engine

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/text/encoding/japanese"
)

// The markers of the two parts of an SKK dictionary.
const (
	okuriAriMarker  = ";; okuri-ari entries."
	okuriNasiMarker = ";; okuri-nasi entries."
)

// jisyo is the contents of a dictionary in the SKK format.
type jisyo struct {
	okuriAri  map[string][]string
	okuriNasi map[string][]string
	// words are the okuri-nasi readings, sorted, for completion.
	words []string
	// ariLines and nasiLines are the readings in the order of their lines
	// in the file (the user dictionary keeps it).
	ariLines, nasiLines []string
}

func newJisyo() *jisyo {
	return &jisyo{okuriAri: map[string][]string{}, okuriNasi: map[string][]string{}}
}

func (j *jisyo) table(typ HenkanType) map[string][]string {
	if typ == OkuriAri {
		return j.okuriAri
	}
	return j.okuriNasi
}

// parseJisyo reads a dictionary in the SKK format: "reading /c1/c2;note/",
// the okuri-ari entries after their marker, then the okuri-nasi ones. With
// lines, it keeps the order of the readings (ariLines and nasiLines): the
// user dictionary orders the completion with it, a dictionary file needs
// it not (SKK-JISYO.L has hundreds of thousands of lines).
func parseJisyo(text string, lines bool) *jisyo {
	j := newJisyo()
	var cur map[string][]string
	ari := false
	// words: the okuri-nasi readings in the order of their lines, sorted
	// already in a dictionary file (index sorts the readings of the map).
	var words []string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch line {
		case okuriAriMarker:
			cur, ari = j.okuriAri, true
			continue
		case okuriNasiMarker:
			cur, ari = j.okuriNasi, false
			continue
		}
		if cur == nil || strings.HasPrefix(line, ";") {
			continue
		}
		word, rest, ok := strings.Cut(line, " ")
		if !ok || !strings.HasPrefix(rest, "/") {
			continue
		}
		cands := splitCandidates(rest, ari)
		if prev, ok := cur[word]; ok {
			// A reading on two lines (がいひ of SKK-JISYO.L): the
			// candidates of both, the first line's first (#48 of
			// skkeleton.nvim).
			for _, c := range cands {
				if !slices.Contains(prev, c) {
					prev = append(prev, c)
				}
			}
			cands = prev
		} else if ari {
			if lines {
				j.ariLines = append(j.ariLines, word)
			}
		} else {
			words = append(words, word)
			if lines {
				j.nasiLines = append(j.nasiLines, word)
			}
		}
		cur[word] = cands
	}
	if !slices.IsSorted(words) {
		slices.Sort(words)
	}
	j.words = words
	return j
}

// splitCandidates splits "/c1/c2/" into its candidates. In an okuri-ari
// entry, a block of candidates for an okurigana ("[る/走/]", an okuri
// block: see lookupOkuri) is one item.
func splitCandidates(s string, okuriAri bool) []string {
	s = strings.TrimPrefix(s, "/")
	var out []string
	for s != "" {
		if okuriAri && s[0] == '[' && okuriBlock.MatchString(s) {
			if i := strings.Index(s, "]"); i >= 0 {
				out = append(out, s[:i+1])
				s = strings.TrimPrefix(s[i+1:], "/")
				continue
			}
		}
		c, rest, _ := strings.Cut(s, "/")
		if c != "" {
			out = append(out, c)
		}
		s = rest
	}
	return out
}

var okuriBlock = regexp.MustCompile(`^\[[^/\]]+/`)

func (j *jisyo) index() {
	j.words = j.words[:0]
	for w := range j.okuriNasi {
		j.words = append(j.words, w)
	}
	slices.Sort(j.words)
}

func (j *jisyo) lookup(typ HenkanType, word string) []string {
	return candidates(j.table(typ)[word])
}

// lookupOkuri is lookup of a reading with okurigana typed with okuri: the
// candidates of its okuri block (those confirmed with this okurigana, "行"
// of "[く/行/]" for "IKu") come first.
func (j *jisyo) lookupOkuri(word, okuri string) []string {
	items := j.okuriAri[word]
	key := okuriKey(okuri)
	for _, it := range items {
		if o, block, ok := parseBlock(it); ok && o == key {
			return blockFirst(candidates(items), block)
		}
	}
	return candidates(items)
}

// blockFirst is cs with the words of block first, in its order, each once
// (with an annotation of either).
func blockFirst(cs, block []string) []string {
	byWord := map[string]string{}
	for _, c := range cs {
		if w := candidateWord(c); byWord[w] == "" {
			byWord[w] = c
		}
	}
	out := make([]string, 0, len(cs)+len(block))
	seen := map[string]bool{}
	for _, c := range append(slices.Clone(block), cs...) {
		w := candidateWord(c)
		if seen[w] {
			continue
		}
		seen[w] = true
		if other, ok := byWord[w]; ok {
			c = annotated(c, other)
		}
		out = append(out, c)
	}
	return out
}

// okuriKey is the okurigana of the okuri block of a conversion typed with
// okuri: its first kana ("っ" of "ITta"), as other SKK implementations
// write it.
func okuriKey(okuri string) string {
	_, n := utf8.DecodeRuneInString(okuri)
	return okuri[:n]
}

// parseBlock splits an okuri block, "[る/走/奔/]", into its okurigana and
// candidates.
func parseBlock(item string) (okuri string, cands []string, ok bool) {
	if !strings.HasPrefix(item, "[") || !strings.HasSuffix(item, "]") {
		return "", nil, false
	}
	okuri, rest, ok := strings.Cut(item[1:len(item)-1], "/")
	if !ok || okuri == "" {
		return "", nil, false
	}
	for c := range strings.SplitSeq(rest, "/") {
		if c != "" {
			cands = append(cands, c)
		}
	}
	return okuri, cands, true
}

// formatBlock is the okuri block of okuri with cands.
func formatBlock(okuri string, cands []string) string {
	return "[" + okuri + "/" + strings.Join(cands, "/") + "/]"
}

// withBlock is the items of an entry with candidate first in the okuri
// block of okuri (a new one last). A candidate with "[" or "]" goes in no
// block: it would end it.
func withBlock(items []string, okuri, candidate string) []string {
	if okuri == "" || strings.ContainsAny(candidate, "[]") {
		return items
	}
	w := candidateWord(candidate)
	for i, it := range items {
		if o, block, ok := parseBlock(it); ok && o == okuri {
			block = slices.DeleteFunc(block, func(c string) bool { return candidateWord(c) == w })
			items[i] = formatBlock(okuri, append([]string{candidate}, block...))
			return items
		}
	}
	return append(items, formatBlock(okuri, []string{candidate}))
}

// withoutInBlocks is the items of an entry without the candidates whose
// word is w in their okuri blocks, and without the blocks left empty.
func withoutInBlocks(items []string, w string) []string {
	out := items[:0]
	for _, it := range items {
		if o, block, ok := parseBlock(it); ok {
			block = slices.DeleteFunc(block, func(c string) bool { return candidateWord(c) == w })
			if len(block) == 0 {
				continue
			}
			it = formatBlock(o, block)
		}
		out = append(out, it)
	}
	return out
}

// candidates are the items of an entry without its okuri blocks (those of
// a user dictionary), which are not candidates.
func candidates(items []string) []string {
	var out []string
	for _, c := range items {
		if !(strings.HasPrefix(c, "[") && strings.Contains(c, "/")) {
			out = append(out, c)
		}
	}
	return out
}

// Candidates are the candidates of an entry of a dictionary in the SKK
// format: "/c1/c2/" (the line without its reading), of a reading of typ. For
// dictionaries that get entries elsewhere (an SKK server).
func Candidates(entry string, typ HenkanType) []string {
	return candidates(splitCandidates(entry, typ == OkuriAri))
}

func (j *jisyo) complete(prefix string) []Entry {
	if prefix == "" {
		return nil
	}
	i, _ := slices.BinarySearch(j.words, prefix)
	var out []Entry
	for ; i < len(j.words) && strings.HasPrefix(j.words[i], prefix); i++ {
		w := j.words[i]
		out = append(out, Entry{Word: w, Candidates: j.lookup(OkuriNasi, w)})
	}
	return out
}

// decode converts the bytes of a dictionary to text: from EUC-JP or UTF-8
// as encoding says, or, without one, UTF-8 when they are valid UTF-8 and
// EUC-JP otherwise.
func decode(b []byte, encoding string) (string, error) {
	switch strings.ToLower(strings.ReplaceAll(encoding, "_", "-")) {
	case "utf-8", "utf8":
		return bytesString(b), nil
	case "euc-jp", "eucjp":
	case "":
		if utf8.Valid(b) {
			return bytesString(b), nil
		}
	default:
		return "", fmt.Errorf("unsupported encoding %q (euc-jp or utf-8)", encoding)
	}
	out, err := japanese.EUCJP.NewDecoder().Bytes(b)
	if err != nil {
		return "", err
	}
	// The wave dash of JIS X 0208 is decoded as the full-width tilde
	// (U+FF5E); SKK means the wave dash (U+301C), which is what is typed
	// ("z-").
	return string(bytes.ReplaceAll(out, []byte("～"), []byte("〜"))), nil
}

// bytesString is b as a string, without a copy (a dictionary file is tens
// of MB): b must not change after it.
func bytesString(b []byte) string {
	return unsafe.String(unsafe.SliceData(b), len(b))
}

// Jisyo is a dictionary file in the SKK format (SKK-JISYO.L, say), read
// once, in the background when the plugin starts.
type Jisyo struct {
	path     string
	encoding string

	once sync.Once
	j    *jisyo
	err  error
	// read: Init is done (NoWait).
	read atomic.Bool
}

// NewJisyo returns the dictionary file at path ("~/" is the home directory).
// encoding is "euc-jp", "utf-8" or "" (detected).
func NewJisyo(path, encoding string) *Jisyo {
	return &Jisyo{path: path, encoding: encoding}
}

// Init reads the file.
func (d *Jisyo) Init(context.Context) error {
	d.once.Do(func() {
		b, err := os.ReadFile(expandHome(d.path))
		if err != nil {
			d.err = err
			return
		}
		text, err := decode(b, d.encoding)
		if err != nil {
			d.err = fmt.Errorf("%s: %w", d.path, err)
			return
		}
		d.j = parseJisyo(text, false)
	})
	d.read.Store(true)
	return d.err
}

func (d *Jisyo) ready() bool {
	return d.read.Load()
}

func (d *Jisyo) Lookup(ctx context.Context, typ HenkanType, word string) ([]string, error) {
	if err := d.Init(ctx); err != nil {
		return nil, err
	}
	return d.j.lookup(typ, word), nil
}

func (d *Jisyo) lookupOkuri(ctx context.Context, word, okuri string) ([]string, error) {
	if err := d.Init(ctx); err != nil {
		return nil, err
	}
	return d.j.lookupOkuri(word, okuri), nil
}

func (d *Jisyo) Complete(ctx context.Context, prefix string) ([]Entry, error) {
	if err := d.Init(ctx); err != nil {
		return nil, err
	}
	return d.j.complete(prefix), nil
}

// expandHome expands "~" at the head of path.
func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return home + path[1:]
		}
	}
	return path
}

var (
	_ Dictionary      = (*Jisyo)(nil)
	_ Initializer     = (*Jisyo)(nil)
	_ blockDictionary = (*Jisyo)(nil)
	_ readier         = (*Jisyo)(nil)
)

// A candidate with "/" (which separates the candidates) is written
// (concat "a\057b") in a dictionary: Emacs Lisp, of which SKK knows only
// this (#37 of skkeleton.nvim).
const concatPrefix = `(concat "`

// CandidateWord is the word of a candidate of a dictionary and its
// annotation (after ";"), each without (concat "...").
func CandidateWord(c string) (word, note string) {
	word, note, _ = strings.Cut(c, ";")
	return decodeConcat(word), decodeConcat(note)
}

// decodeConcat is s, or the string of (concat "..." ...) with its escapes
// ("\057", "\"", "\\").
func decodeConcat(s string) string {
	if !strings.HasPrefix(s, concatPrefix) || !strings.HasSuffix(s, ")") {
		return s
	}
	rest := strings.TrimSpace(s[len("(concat") : len(s)-1])
	var b strings.Builder
	for rest != "" {
		if rest[0] != '"' {
			return s
		}
		i := 1
		for ; i < len(rest) && rest[i] != '"'; i++ {
			if rest[i] != '\\' || i+1 >= len(rest) {
				b.WriteByte(rest[i])
				continue
			}
			i++
			if n := octal(rest[i:]); n > 0 {
				v, _ := strconv.ParseUint(rest[i:i+n], 8, 8)
				b.WriteByte(byte(v))
				i += n - 1
				continue
			}
			switch rest[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(rest[i])
			}
		}
		if i >= len(rest) {
			return s
		}
		rest = strings.TrimSpace(rest[i+1:])
	}
	return b.String()
}

// octal is the number of octal digits (3 at most) s starts with.
func octal(s string) int {
	n := 0
	for n < len(s) && n < 3 && s[n] >= '0' && s[n] <= '7' {
		n++
	}
	return n
}

// encodeConcat is s written as (concat "...") when it has to be: with "/",
// or looking like one.
func encodeConcat(s string) string {
	if !strings.Contains(s, "/") && !strings.HasPrefix(s, concatPrefix) {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "/", `\057`, ";", `\073`)
	return concatPrefix + r.Replace(s) + `")`
}

// normalizeCandidate is a candidate as a dictionary writes it: its word and
// annotation with "/" in (concat "..."). (An okuri block of a user
// dictionary, "[る/走/]", is as it is.)
func normalizeCandidate(c string) string {
	if strings.HasPrefix(c, "[") && strings.HasSuffix(c, "]") {
		return c
	}
	word, note, ok := strings.Cut(c, ";")
	if !ok {
		return encodeField(word)
	}
	return encodeField(word) + ";" + encodeField(note)
}

// candidateWord is the word of c, as normalizeCandidate gives it, without
// its annotation: the candidates of a reading are the same if their words
// are, for an annotation only explains the word it follows.
func candidateWord(c string) string {
	if strings.HasPrefix(c, "[") && strings.HasSuffix(c, "]") {
		return c
	}
	word, _, _ := strings.Cut(c, ";")
	return word
}

// annotated is kept, a candidate, with the annotation of other, one of the
// same word, when kept has none: a word learned from a dictionary without
// annotations (Google, say) does not hide those of the others.
func annotated(kept, other string) string {
	if candidateWord(kept) == kept && candidateWord(other) != other {
		return other
	}
	return kept
}

// encodeField is a word or an annotation as a dictionary writes it.
func encodeField(s string) string {
	if strings.HasPrefix(s, concatPrefix) && decodeConcat(s) != s {
		// Written so already.
		return s
	}
	return encodeConcat(s)
}
