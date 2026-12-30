package engine

import (
	"context"
	"strings"
	"unicode/utf8"
)

// The completion splits a reading at every kana, and takes what follows for
// okurigana: こんご gives 込んご and 混んご (こ*んご), きかい 着かい and 切かい,
// which are no words. With a conjugation dictionary (see conjugation.go),
// okuriCheck keeps only the candidates that a conjugation takes the
// okurigana of, by its first 2 kana: what follows them may be anything
// (込んで + やりたい).
//
// Not all words with okurigana are verbs and adjectives (静かに, 少しも), and
// most of the wrong candidates are of kanji that the conjugation
// dictionary does not have. So a word that no conjugation takes is kept
// once the user dictionary learned it with the first kana of its okurigana.

// The kana after the stem of a 五段 verb, by their row.
const (
	godanA = "かがさただなばまらわ"
	godanO = "こごそとどのぼもろお"
)

// The kana after each form, as the second of what follows a stem. Those of
// the other forms (連用形, 終止形, 仮定形) are many: a 連用形 is a noun too,
// with any particle after it (考えを, 動きが).
const (
	// 未然形: 書か + ない, ねば, れる, せる, ぬ, ず, ざる, さない, しめる, す,
	// ば, ん, で, へん.
	afterA = "なねれせぬずざさしすばんでへ"
	// 書こ + う, おう, っか, ー, か, や, ぜ, よ, な.
	afterO = "うおっーかやぜよな"
	// 音便: 書い + て, た, ちゃう, とく, and 込ん + で, だ, じゃう, どく.
	afterT = "てたちと"
	afterD = "でだじど"
	// 分かん + ない, ねえ.
	afterNegative = "なね"
	// 食べん + で, と, か, な, ば, ...: ない of the dialects.
	afterIchidanN = "でとかなばのぞわよやじ"
)

// adjEndings: what follows the stem of an adjective, the second kana by the
// first ("": any).
var adjEndings = map[rune]string{
	'い': "", 'く': "", 'さ': "", 'み': "", 'き': "", 'げ': "", 'う': "",
	'め': "", 'な': "", 'っ': "", 'ゅ': "",
	'か': "っろられ", 'け': "れりん", 'そ': "う", 'す': "ぎ", 'が': "らりるれろっ",
}

// follows reports whether ending can follow the stem of the conjugation tag
// (or be the beginning of what does), by its first 2 kana.
func follows(tag, ending string) bool {
	first, n := utf8.DecodeRuneInString(ending)
	second, m := utf8.DecodeRuneInString(ending[n:])
	in := func(kana string) bool { return m == 0 || strings.ContainsRune(kana, second) }
	switch {
	case ending == "":
		return true
	case tag == "@adj":
		kana, ok := adjEndings[first]
		return ok && (kana == "" || in(kana))
	case strings.HasPrefix(tag, "@verb-1"):
		return first != 'ん' || in(afterIchidanN)
	case !strings.HasPrefix(tag, "@verb-5"):
		return takes(tag, ending)
	case first == 'ん' && strings.HasPrefix(tag, "@verb-5-r"):
		return in(afterNegative)
	case !takes(tag, ending):
		return false
	case first == 'ん':
		return in(afterD)
	case first == 'っ':
		return in(afterT)
	case first == 'い' && strings.HasPrefix(tag, "@verb-5-k"):
		return in(afterT)
	case first == 'い' && tag == "@verb-5-g":
		return in(afterD)
	case strings.ContainsRune(godanA, first):
		return in(afterA)
	case strings.ContainsRune(godanO, first):
		return in(afterO)
	}
	return true
}

// kuru: 来, whose stem the dictionary only has for くる.
var kuru = map[string]string{"こ": "ないらよさずぬん", "き": ichidan}

// conjugated reports whether a dictionary file is a conjugation dictionary:
// not the user dictionary, which may have a stem registered.
func (l *library) conjugated(ctx context.Context) bool {
	for _, d := range l.all() {
		d, opt := unwrap(d)
		if j, ok := d.(*Jisyo); ok && !skipped(d, opt) {
			if c, err := j.contents(ctx); err == nil && c.conjugated {
				return true
			}
		}
	}
	return false
}

// okuriCheck checks the candidates of word, the reading base with okuri
// ("こn", "こ", "んご").
type okuriCheck struct {
	l          *library
	word, base string
	okuri      string
	// stems: the conjugations of the words of each reading looked up.
	stems map[string]map[string][]string
}

// tags returns the conjugations of word, a stem of reading.
func (k *okuriCheck) tags(ctx context.Context, reading, word string) []string {
	words, ok := k.stems[reading]
	if !ok {
		words = map[string][]string{}
		for _, d := range k.l.all() {
			d, opt := unwrap(d)
			if _, file := d.(blockDictionary); !file || skipped(d, opt) {
				continue
			}
			cs, err := d.Lookup(ctx, OkuriNasi, reading)
			k.l.report(err)
			for _, c := range cs {
				if tag, ok := stemTag(c); ok {
					w := candidateWord(c)
					words[w] = append(words[w], tag)
				}
			}
		}
		if k.stems == nil {
			k.stems = map[string]map[string][]string{}
		}
		k.stems[reading] = words
	}
	return words[word]
}

// wrong reports whether candidate, a word, is none with the okurigana. One
// kana of it is not judged: the entry of the dictionary has its consonant.
func (k *okuriCheck) wrong(ctx context.Context, candidate string) bool {
	first, n := utf8.DecodeRuneInString(k.okuri)
	if n == len(k.okuri) {
		return false
	}
	// second: a conjugation takes the first kana, not the second. The
	// user dictionary keeps the first only: it tells nothing more.
	second := false
	for _, tag := range k.tags(ctx, k.base, candidate) {
		if follows(tag, k.okuri) {
			return false
		}
		second = second || follows(tag, string(first))
	}
	if candidate == "来" && strings.ContainsRune(kuru[k.base], first) {
		if follows("@verb-1", k.okuri) {
			return false
		}
		second = true
	}
	// The stem goes on into the okurigana (恐 + ろし of 恐ろしい).
	for i, r := range k.okuri {
		end := i + utf8.RuneLen(r)
		for _, tag := range k.tags(ctx, k.base+k.okuri[:end], candidate+k.okuri[:end]) {
			if follows(tag, k.okuri[end:]) {
				return false
			}
		}
	}
	return second || k.l.user == nil || !k.l.user.learnedOkuri(k.word, k.okuri, candidate)
}
