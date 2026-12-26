// Package stats scores the candidates of a reading by statistics of
// Wikipedia, without a server: which word follows a word and a particle
// (法律を + しこう: 施行), which verb begins after a few characters (喉が +
// かわk: 渇), and how common each word is. It reads the tables of
// fcitx5-dll (https://github.com/ikegam/dll-models), which
// tools/stats-tables.sh downloads.
//
// It gives no candidates of its own: see engine.Blend.
package stats

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/Shougo/goda-skk.vim/engine"
)

var (
	_ engine.Scorer      = (*Dictionary)(nil)
	_ engine.Initializer = (*Dictionary)(nil)
)

// Params are the settings of the statistics.
type Params struct {
	// Directory of the tables, words.bin, starts.bin and links.bin
	// (default goda-skk/stats in $XDG_DATA_HOME, or ~/.local/share:
	// where tools/stats-tables.sh puts them).
	Directory string
}

// Dictionary is the statistics, an engine.Scorer.
type Dictionary struct {
	dir  string
	once sync.Once
	err  error
	// words has the cost of the words + 1 ("reading\tword"): that of
	// Mozc, lower for a more common one.
	words *table
	// starts counts the verbs and adjectives that begin after up to
	// startHistory characters ("を\t充て"; "を\t" all of them, "を\t*"
	// how many different ones).
	starts *table
	// links counts the words that follow a word and a particle
	// ("法律\tを\t施行"; "法律\tを" all of them, "法律\tを\t*" how many
	// different ones), and a particle alone ("\tを\t施行", "\tを").
	links *table
}

// New returns the statistics. The tables are read when the plugin starts.
func New(p Params) *Dictionary {
	return &Dictionary{dir: p.Directory}
}

func directory(dir string) (string, error) {
	if dir == "" {
		if data := os.Getenv("XDG_DATA_HOME"); data != "" {
			return filepath.Join(data, "goda-skk", "stats"), nil
		}
		dir = "~/.local/share/goda-skk/stats"
	}
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, rest)
	}
	return dir, nil
}

// Init reads the tables, once.
func (d *Dictionary) Init(context.Context) error {
	d.once.Do(func() {
		dir, err := directory(d.dir)
		if err != nil {
			d.err = err
			return
		}
		for _, f := range []struct {
			name string
			t    **table
		}{{"words.bin", &d.words}, {"starts.bin", &d.starts}, {"links.bin", &d.links}} {
			if *f.t, d.err = readTable(filepath.Join(dir, f.name)); d.err != nil {
				return
			}
		}
	})
	return d.err
}

// Lookup gives no candidates.
func (d *Dictionary) Lookup(context.Context, engine.HenkanType, string) ([]string, error) {
	return nil, nil
}

// Complete gives no entries.
func (d *Dictionary) Complete(context.Context, string) ([]engine.Entry, error) {
	return nil, nil
}

const (
	// startHistory: the characters before a verb that starts knows.
	startHistory = 3
	// linkWord: the longest first word of links looked up.
	linkWord = 8
	// startWeight is that of starts beside links, minStart the least it
	// says before the weight: a verb never seen after a text is not
	// impossible.
	startWeight = 0.5
	minStart    = -3
	// costScale: the cost of a word is divided by it.
	costScale = 2000
	// noCost is the cost of a word that words does not have: a rare one.
	noCost = 8000
)

// particles link two words in links, the longest first; "" is that of an
// adjective before a noun.
var particles = []string{"から", "まで", "より", "の", "を", "が", "に", "で", "と", "へ", "は", "も", ""}

// Score returns the score of each of candidates, higher for a more likely
// one, in nats: how much more likely the text before makes it, and how
// common it is. Without the tables, it returns none: Init told the error.
func (d *Dictionary) Score(ctx context.Context, typ engine.HenkanType, word, okuri, before string, candidates []string) ([]float64, error) {
	if d.Init(ctx) != nil {
		return nil, nil
	}
	stem := word
	if typ == engine.OkuriAri {
		stem = strings.TrimRight(word, "abcdefghijklmnopqrstuvwxyz")
		// The tables have the words up to one kana after the kanji: っ of
		// って.
		_, n := utf8.DecodeRuneInString(okuri)
		okuri = okuri[:n]
	} else {
		okuri = ""
	}
	if i := strings.LastIndexAny(before, "\r\n"); i >= 0 {
		before = before[i+1:]
	}
	link, linked := d.link(before)
	out := make([]float64, len(candidates))
	for i, c := range candidates {
		keys := []string{c}
		if okuri != "" {
			keys = baseForms(c, okuri)
			out[i] = startWeight * max(d.start(before, keys), minStart)
		}
		if linked {
			out[i] += d.follow(link, keys)
		}
		out[i] -= d.cost(stem, c, okuri) / costScale
	}
	return out, nil
}

// cost returns the cost of the candidate c of stem with okuri.
func (d *Dictionary) cost(stem, c, okuri string) float64 {
	cost := uint32(noCost)
	n := d.words.count(stem, okuri, "\t", c, okuri)
	if n > 0 {
		cost = n - 1
	}
	// 見て is 見 and a particle for Mozc.
	if r, _ := utf8.DecodeRuneInString(okuri); okuri != "" && strings.ContainsRune("てでただ", r) {
		if m := d.words.count(stem, "\t", c); m > 0 && (n == 0 || m < n) {
			cost = m - 1
		}
	}
	return float64(cost)
}

// link is the word and the particle that a text ends with.
type link struct{ word, particle string }

// link returns those of before: the longest word that links knows.
func (d *Dictionary) link(before string) (link, bool) {
	for _, p := range particles {
		rest, ok := strings.CutSuffix(before, p)
		if !ok {
			continue
		}
		for w := lastRunes(rest, linkWord); w != ""; {
			if d.links.count(w, "\t", p) > 0 {
				return link{w, p}, true
			}
			_, n := utf8.DecodeRuneInString(w)
			w = w[n:]
		}
	}
	return link{}, false
}

// follow returns how much more likely l makes one of the words keys than
// its particle alone does.
func (d *Dictionary) follow(l link, keys []string) float64 {
	var after, any float64
	for _, k := range keys {
		after += float64(d.links.count(l.word, "\t", l.particle, "\t", k))
		any += float64(d.links.count("\t", l.particle, "\t", k))
	}
	p := (any + 1) / (float64(d.links.count("\t", l.particle)) + 1)
	total := float64(d.links.count(l.word, "\t", l.particle))
	kinds := float64(d.links.count(l.word, "\t", l.particle, "\t*"))
	return math.Log(smooth(after, total, kinds, p) / p)
}

// start returns how much more likely the end of before makes a verb of
// keys begin than any text does: 0 when no verb was seen after it.
func (d *Dictionary) start(before string, keys []string) float64 {
	count := func(history string) float64 {
		n := 0.0
		for _, k := range keys {
			n += float64(d.starts.count(history, "\t", k))
		}
		return n
	}
	any := (count("") + 1) / (float64(d.starts.count("\t")) + 1)
	p := any
	for n := 1; n <= startHistory; n++ {
		h := lastRunes(before, n)
		if utf8.RuneCountInString(h) < n {
			break
		}
		total := float64(d.starts.count(h, "\t"))
		if total == 0 {
			break
		}
		p = smooth(count(h), total, float64(d.starts.count(h, "\t*")), p)
	}
	return math.Log(p / any)
}

// smooth returns the probability of what was seen n times of total, in a
// place where kinds different ones were seen, and that has the
// probability p elsewhere (Witten-Bell smoothing).
func smooth(n, total, kinds, p float64) float64 {
	kinds = max(kinds, 1)
	return (n + kinds*p) / (total + kinds)
}

// endings: the last kana of the dictionary form of a verb or an
// adjective, and what its forms take after the stem.
var endings = []struct{ last, forms string }{
	{"く", "かきくけこいっ"},
	{"ぐ", "がぎぐげごい"},
	{"す", "さしすせそ"},
	{"つ", "たちつてとっ"},
	{"ぬ", "なにぬねのん"},
	{"ぶ", "ばびぶべぼん"},
	{"む", "まみむめもん"},
	{"う", "わいうえおっ"},
	{"る", "らりるれろっよなまたてずぬんさ"},
	{"い", "いかくけさ"},
}

// baseForms returns the verbs and adjectives that stem with okuri can be
// a form of, as the tables have them: the kanji and one kana (渇 + い:
// 渇く, 渇ぐ, 渇う, 渇い), the first of okuri itself for those that keep
// it (入れ of 入れる).
func baseForms(stem, okuri string) []string {
	if stem == "" || strings.ContainsFunc(stem, func(r rune) bool { return !unicode.Is(unicode.Han, r) }) {
		return nil
	}
	r, n := utf8.DecodeRuneInString(okuri)
	first := okuri[:n]
	out := []string{stem + first}
	for _, e := range endings {
		if e.last != first && strings.ContainsRune(e.forms, r) {
			out = append(out, stem+e.last)
		}
	}
	return out
}

// lastRunes returns the last n characters of s, or s.
func lastRunes(s string, n int) string {
	i := len(s)
	for ; n > 0 && i > 0; n-- {
		_, size := utf8.DecodeLastRuneInString(s[:i])
		i -= size
	}
	return s[i:]
}
