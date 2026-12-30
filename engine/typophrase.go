package engine

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

// The correction of the typos of a phrase, a reading that no dictionary has
// as a whole even when typed right: "おねぎあしました" of おねがいしました.
// Only of two keys swapped, the slip of cold fingers: a phrase has too many
// edits of the other kinds that make sense. The reading typed and those of
// the edits are cut into words of the dictionaries, particles and
// auxiliaries. When one of the edits is made of far better known words than
// what was typed, it was meant.

const (
	// typoPhraseMin is the shortest reading, in kana, corrected so, and
	// unknownPhraseMin the shortest that unknownPhrase tells: less is too
	// little to go by (Config.TypoFirstLength decides).
	typoPhraseMin    = 4
	unknownPhraseMin = 6
	// unknownPhraseCost is the phraseCost of such a reading: 1 of 2,158
	// phrases typed right costs that much and is a key off a word of the
	// dictionaries, and 91% of such words with two keys swapped do.
	unknownPhraseCost = 5.0
	// typoPhraseGap is how much cheaper (phraseCost) than the reading
	// typed that of an edit has to be. From typoPhraseSure, it is hardly
	// ever wrong: of 2,158 phrases of the Tanaka corpus typed right, 51 have
	// an edit from the former, and 3 from the latter.
	typoPhraseGap  = 3.0
	typoPhraseSure = 6.0
	// typoDroppedKey is added when one of the keys typed made no kana (the
	// "h" of "denhsa"): there is a typo, only which one is not known.
	typoDroppedKey = 5.5
)

// The costs of the parts of a phrase: a kana that is in no word, a particle
// of one kana (any may be one), and a longer one of kanaWords.
const (
	phraseUnknownCost  = 5.0
	phraseParticleCost = 1.5
	phraseKanaWordCost = 1.0
)

// phraseWordCost is the cost of a word of the dictionaries of n kana: they
// have one for almost any two kana.
func phraseWordCost(n int) float64 { return float64(max(6-n, 2)) }

// phraseEntry is what the dictionaries have for a reading: a word (or a
// loanword of their candidates: ふどうだいあろぐ is 浮動ダイアログ typed right,
// no typo of ふどうだいらおぐ), and the conjugations of the stems
// (skk-verb-adjective-dictionary).
type phraseEntry struct {
	word bool
	tags []string
}

// phraseCoster tells the costs of phrases, and keeps what it looked up.
type phraseCoster struct {
	l       *library
	entries map[string]phraseEntry
}

// entry looks reading up in the dictionary files and the user dictionary.
func (p *phraseCoster) entry(ctx context.Context, reading string) phraseEntry {
	e, ok := p.entries[reading]
	if ok {
		return e
	}
	for _, d := range p.l.all() {
		inner, opt := unwrap(d)
		if _, ok := inner.(blockDictionary); !ok || skipped(inner, opt) {
			continue
		}
		cs, _ := inner.Lookup(ctx, OkuriNasi, reading) // the lookup reports the error
		for _, c := range cs {
			if tag, ok := stemTag(c); ok {
				e.tags = append(e.tags, tag)
			} else {
				e.word = true
			}
		}
	}
	e.word = e.word || p.l.hasLoanword(ctx, reading)
	p.entries[reading] = e
	return e
}

// cost is the lowest cost of the ways to cut reading into words: the lower,
// the more likely it is a phrase. The reading as a whole does not count: the
// user dictionary may have learned the typo.
func (p *phraseCoster) cost(ctx context.Context, reading string) float64 {
	runes := []rune(reading)
	costs := make([]float64, len(runes)+1)
	for i := range costs[1:] {
		costs[i+1] = math.Inf(1)
	}
	for i := range runes {
		to := func(end int, cost float64) { costs[end] = min(costs[end], costs[i]+cost) }
		to(i+1, phraseUnknownCost)
		for end := i + 1; end <= min(len(runes), i+maxPhraseWord); end++ {
			w, n := string(runes[i:end]), end-i
			if n == len(runes) {
				break
			}
			if kanaWords[w] {
				if n == 1 {
					to(end, phraseParticleCost)
				} else {
					to(end, phraseKanaWordCost)
				}
			}
			e := p.entry(ctx, w)
			if e.word {
				to(end, phraseWordCost(n))
			}
			rest := string(runes[end:])
			for _, tag := range e.tags {
				if rest != "" && takes(tag, rest) {
					to(end+1, phraseWordCost(n+1))
				}
				for _, ending := range wholeEndings[tag] {
					if strings.HasPrefix(rest, ending) {
						m := utf8.RuneCountInString(ending)
						to(end+m, phraseWordCost(n+m))
					}
				}
			}
		}
	}
	return costs[len(runes)]
}

// newPhraseCoster makes a phraseCoster, for one conversion.
func (l *library) newPhraseCoster() *phraseCoster {
	return &phraseCoster{l: l, entries: map[string]phraseEntry{}}
}

// unknownPhrase reports whether reading is far from a phrase of known words
// (おねぎあします): when a reading a key off is a word of the dictionaries,
// that was meant. けんきゅうに (研究 and a particle) is not, though
// けんきゅういん is one.
func (l *library) unknownPhrase(ctx context.Context, reading string) bool {
	return utf8.RuneCountInString(reading) >= unknownPhraseMin && l.newPhraseCoster().cost(ctx, reading) >= unknownPhraseCost
}

// typoPhrase returns the phrase that the keys raw (whose reading is typed)
// may have been meant for, two of them swapped.
func (l *library) typoPhrase(ctx context.Context, table *KanaTable, raw, typed string) (typoReading, bool) {
	if utf8.RuneCountInString(typed) < typoPhraseMin || l.hasLoanword(ctx, typed) {
		return typoReading{}, false
	}
	e := typoEditor{raw: raw, best: map[string]float64{}}
	e.transpose()
	p := l.newPhraseCoster()
	var found []typoReading
	for romaji := range e.best {
		if ctx.Err() != nil {
			return typoReading{}, false
		}
		if kana, ok := table.reading(romaji); ok && kana != typed && isKanaReading(kana) {
			found = append(found, typoReading{reading: kana, cost: p.cost(ctx, kana), phrase: true})
		}
	}
	if len(found) == 0 {
		return typoReading{}, false
	}
	best := slices.MinFunc(found, func(a, b typoReading) int {
		return cmp.Or(cmp.Compare(a.cost, b.cost), strings.Compare(a.reading, b.reading))
	})
	gap := p.cost(ctx, typed) - best.cost
	if _, ok := table.reading(raw); !ok {
		gap += typoDroppedKey
	}
	best.unsure = gap < typoPhraseSure
	return best, gap >= typoPhraseGap
}
