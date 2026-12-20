package engine

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"go.ymotongpoo.com/pbt"
)

// hiragana is the hiragana of a reading: ぁ to ゖ, ゝ, ゞ and ー.
var hiragana = &unicode.RangeTable{R16: []unicode.Range16{
	{Lo: 0x3041, Hi: 0x3096, Stride: 1},
	{Lo: 0x309d, Hi: 0x309e, Stride: 1},
	{Lo: 0x30fc, Hi: 0x30fc, Stride: 1},
}}

// dictRunes is the characters of a dictionary: those a dictionary escapes
// ("/", ";", "\", "\"", the newline and the tab), the digits that may
// follow an octal escape, the brackets of an okuri block, the parentheses
// of (concat), and Japanese and the rest of Unicode.
func dictRunes() pbt.Gen[rune] {
	return pbt.Frequency(
		pbt.W(4, pbt.SampledFrom([]rune(`/;\"`+"\n\t"+`0123789[]() `))),
		pbt.W(2, pbt.RuneIn(unicode.Hiragana, unicode.Katakana, unicode.Han)),
		pbt.W(1, pbt.Rune()),
	)
}

// dictText is a word or an annotation of a dictionary, up to 12
// characters, sometimes starting like (concat "...").
func dictText() pbt.Gen[string] {
	s := pbt.StringOfN(dictRunes(), 0, 12)
	return pbt.Frequency(
		pbt.W(4, s),
		pbt.W(1, pbt.Map(s, func(s string) string { return concatPrefix + s })),
		pbt.W(1, pbt.Map(s, func(s string) string { return concatPrefix + s + `")` })),
	)
}

// A text written as (concat "...") reads as it was.
func TestPBTConcatRoundTrip(t *testing.T) {
	pbt.Check(t, func(t *pbt.T) {
		s := dictText().Draw(t, "s")
		enc := encodeConcat(s)
		if got := decodeConcat(enc); got != s {
			t.Fatalf("decodeConcat(encodeConcat(%q)) = %q (encoded %q)", s, got, enc)
		}
	}, pbt.Checks(3000))
}

// An okuri block reads as it was written: the okurigana without "/", and
// the candidates as a dictionary writes them (normalizeCandidate), the
// empty ones left out.
func TestPBTBlockRoundTrip(t *testing.T) {
	okuri := pbt.StringOfN(pbt.Frequency(
		pbt.W(3, pbt.RuneIn(hiragana)),
		pbt.W(1, pbt.Filter(dictRunes(), func(r rune) bool { return r != '/' })),
	), 1, 3)
	pbt.Check(t, func(t *pbt.T) {
		o := okuri.Draw(t, "okuri")
		raw := pbt.SliceOfN(dictText(), 1, 4).Draw(t, "candidates")
		var cs []string
		for _, c := range raw {
			// An okuri block is no candidate of another.
			if n := normalizeCandidate(c); n != "" && !isBlock(n) {
				cs = append(cs, n)
			}
		}
		if len(cs) == 0 {
			return
		}
		block := formatBlock(o, cs)
		gotO, gotCs, ok := parseBlock(block)
		if !ok || gotO != o || !slices.Equal(gotCs, cs) {
			t.Fatalf("parseBlock(%q) = %q, %q, %v; want %q, %q, true", block, gotO, gotCs, ok, o, cs)
		}
	}, pbt.Checks(3000))
}

// A candidate as a dictionary writes it has no "/" or newline (which
// would cut its entry), and means what it did.
func TestPBTNormalizeCandidate(t *testing.T) {
	pbt.Check(t, func(t *pbt.T) {
		c := dictText().Draw(t, "c")
		if pbt.Bool().Draw(t, "annotated") {
			c += ";" + dictText().Draw(t, "note")
		}
		n := normalizeCandidate(c)
		if isBlock(n) {
			return
		}
		if strings.ContainsAny(n, "/\n\r") {
			t.Fatalf("normalizeCandidate(%q) = %q", c, n)
		}
		w, note := CandidateWord(c)
		if gw, gnote := CandidateWord(n); gw != w || gnote != note {
			t.Fatalf("CandidateWord(normalizeCandidate(%q)) = %q, %q; want %q, %q (normalized %q)", c, gw, gnote, w, note, n)
		}
	}, pbt.Checks(3000))
}

// Hiragana goes to katakana and back.
func TestPBTKanaRoundTrip(t *testing.T) {
	pbt.Check(t, func(t *pbt.T) {
		s := pbt.StringOfN(pbt.RuneIn(hiragana), 1, 12).Draw(t, "s")
		k := toKatakana(s)
		if got, ok := toHiragana(k); !ok || got != s {
			t.Fatalf("toHiragana(toKatakana(%q)) = %q, %v (katakana %q)", s, got, ok, k)
		}
	}, pbt.Checks(3000))
}

// orderStep is a toggle of the order file.
type orderStep struct {
	typ   HenkanType
	word  string
	order string
}

// genOrderStep draws toggles of the words of a reading (with annotations,
// which an order ignores).
func genOrderStep(words []string) pbt.Gen[orderStep] {
	return pbt.Map(pbt.SliceOfN(pbt.IntRange(0, 2), 3, 3), func(n []int) orderStep {
		typ := OkuriNasi
		if n[0] == 1 {
			typ = OkuriAri
		}
		order := orderPin
		if n[2] == 1 {
			order = orderDemote
		}
		return orderStep{typ, words[n[1]%len(words)], order}
	})
}

// The candidates ordered are those given, in another order. A toggle of a
// word with no order, done twice, leaves them as they were; one of a word
// with the same order takes it back; and one of a word with the other
// order gives it this one, the latest (first if pinned, last if demoted).
func TestPBTOrderApply(tt *testing.T) {
	words := []string{"愛", "藍", "相", "合"}
	cand := pbt.Map(pbt.SliceOfN(pbt.IntRange(0, len(words)-1), 2, 2), func(n []int) string {
		if n[1] == 0 {
			return words[n[0]] + ";note"
		}
		return words[n[0]]
	})
	pbt.Check(tt, func(t *pbt.T) {
		// A file of its own for each case (pbt.T has no TempDir).
		o := newCandidateOrder(filepath.Join(tt.TempDir(), "order.jsonl"))
		const reading = "あい"
		for _, s := range pbt.SliceOfN(genOrderStep(words), 0, 6).Draw(t, "before") {
			o.toggle(s.typ, reading, s.word, s.order)
		}
		cands := pbt.SliceOfN(cand, 0, 6).Draw(t, "cands")
		got := o.apply(OkuriNasi, reading, cands)
		a, b := slices.Clone(got), slices.Clone(cands)
		slices.Sort(a)
		slices.Sort(b)
		if !slices.Equal(a, b) {
			t.Fatalf("apply(%q) = %q, not a permutation", cands, got)
		}
		s := genOrderStep(words).Draw(t, "toggle")
		was := o.orderOf(s.typ, reading, s.word)
		now := o.toggle(s.typ, reading, s.word, s.order)
		switch is := o.orderOf(s.typ, reading, s.word); {
		case was == s.order:
			if now || is != "" {
				t.Fatalf("toggle %v of a word %s = %v, now %q; want false, \"\"", s, was, now, is)
			}
		case !now || is != s.order:
			t.Fatalf("toggle %v of a word %q = %v, now %q; want true, %q", s, was, now, is, s.order)
		case was == "":
			o.toggle(s.typ, reading, s.word, s.order)
			if again := o.apply(OkuriNasi, reading, cands); !slices.Equal(again, got) {
				t.Fatalf("apply(%q) = %q after toggling %v twice, was %q", cands, again, s, got)
			}
		case s.typ == OkuriNasi:
			ordered := o.apply(OkuriNasi, reading, cands)
			k := 0
			for _, c := range cands {
				if candidateWord(c) == s.word {
					k++
				}
			}
			edge := ordered[:k]
			if s.order == orderDemote {
				edge = ordered[len(ordered)-k:]
			}
			if slices.ContainsFunc(edge, func(c string) bool { return candidateWord(c) != s.word }) {
				t.Fatalf("apply(%q) = %q after toggling %v of a word %q", cands, ordered, s, was)
			}
		}
	}, pbt.Checks(3000))
}

// The user dictionary writes the readings of each section in the order
// they were learned, the latest first, after registers and purges, and
// reads them so again: those of a model, a list of the readings moved to
// the top by a register and taken out by a purge of their last candidate.
func TestPBTUserDictionaryOrder(t *testing.T) {
	words := []string{"あ", "い", "う", "え", "お", "か"}
	cands := []string{"亜", "井"}
	dir := t.TempDir()
	n := 0
	pbt.Check(t, func(t *pbt.T) {
		n++
		path := filepath.Join(dir, fmt.Sprint("jisyo", n))
		u := NewUserDictionary(path)
		model := map[HenkanType][]string{}
		has := map[HenkanType]map[string][]string{OkuriAri: {}, OkuriNasi: {}}
		steps := pbt.SliceOfN(pbt.SliceOfN(pbt.IntRange(0, 5), 4, 4), 1, 30).Draw(t, "steps")
		for i, s := range steps {
			typ := []HenkanType{OkuriAri, OkuriNasi}[s[0]%2]
			w, c, purge := words[s[1]], cands[s[2]%2], s[3] == 0
			if i == len(steps)/2 {
				// Read again, as another Vim does.
				u = NewUserDictionary(path)
			}
			ws := slices.DeleteFunc(slices.Clone(model[typ]), func(x string) bool { return x == w })
			if purge {
				u.Purge(typ, w, c)
				cs := slices.DeleteFunc(slices.Clone(has[typ][w]), func(x string) bool { return x == c })
				if len(cs) == 0 {
					delete(has[typ], w)
					model[typ] = ws
				} else {
					has[typ][w] = cs
				}
				continue
			}
			u.Register(typ, w, c)
			has[typ][w] = append([]string{c}, slices.DeleteFunc(slices.Clone(has[typ][w]), func(x string) bool { return x == c })...)
			model[typ] = append([]string{w}, ws...)
		}
		var want []string
		for _, typ := range []HenkanType{OkuriAri, OkuriNasi} {
			if typ == OkuriAri {
				want = append(want, okuriAriMarker)
			} else {
				want = append(want, okuriNasiMarker)
			}
			for _, w := range model[typ] {
				want = append(want, w+" /"+strings.Join(has[typ][w], "/")+"/")
			}
		}
		// The completion finds the okuri-nasi readings, and only them.
		if want := slices.Sorted(maps.Keys(u.j.okuriNasi)); !slices.Equal(u.j.words, want) {
			t.Fatalf("words = %q, want %q", u.j.words, want)
		}
		b, _ := os.ReadFile(path)
		if got := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"); !slices.Equal(got, want) {
			t.Fatalf("lines = %q, want %q", got, want)
		}
	}, pbt.Checks(500))
}
