package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// phraseJisyo are words for the correction of the typos of a phrase.
const phraseJisyo = `;; okuri-ari entries.
;; okuri-nasi entries.
おねがい /お願い/
おねがいします /お願いします/
かくにん /確認/
けんきゅう /研究/
けんきゅういん /研究員/
でんしゃ /電車/
の /乗;@verb-5-r/
ごかくにん /ご確認/
`

func newPhraseSim(t *testing.T, length int) *sim {
	t.Helper()
	path := filepath.Join(t.TempDir(), "SKK-JISYO.phrase")
	if err := os.WriteFile(path, []byte(phraseJisyo), 0o644); err != nil {
		t.Fatal(err)
	}
	return newSim(t, Config{
		Dictionaries:    []Dictionary{NewJisyo(path, "utf-8"), Fallback(convertAll{})},
		TypoCorrection:  true,
		TypoFirstLength: new(length),
	})
}

// Two keys swapped in a long reading: a word of the dictionaries, or a
// phrase that only the server (convertAll: "!") converts.
func TestTypoPhrase(t *testing.T) {
	for _, tc := range []struct {
		keys, first string
		length      int
	}{
		// The whole phrase is in the dictionary.
		{"Onegiasimasu ", "お願いします", 5},
		// Its words are: the reading corrected is converted by the server.
		{"Onegiasimasita ", "おねがいしました!", 5},
		{"Gokakuninnonegiasimasu ", "ごかくにんおねがいします!", 5},
		// A consonant and a vowel.
		{"Onegasiimasita ", "おねがいしました!", 5},
		// The "h" made no kana.
		{"Denhsaninoru ", "でんしゃにのる!", 5},
		// Typed right.
		{"Onegaisimasita ", "おねがいしました!", 5},
		{"Kakuninnsimasita ", "かくにんしました!", 5},
		// A key off けんきゅういん, but 研究 and a particle.
		{"Kenkyuuni ", "けんきゅうに!", 5},
		// Never first.
		{"Onegiasimasu ", "おねぎあします!", 0},
		{"Onegiasimasita ", "おねぎあしました!", 0},
	} {
		s := newPhraseSim(t, tc.length)
		s.typ(tc.keys)
		// The words of the dictionaries converted in the phrase
		// (library.convertPhrase) come after it.
		if got := s.p.c.state.candidates; len(got) == 0 || got[0] != tc.first {
			t.Errorf("%q %d: %q, want %q first", tc.keys, tc.length, got, tc.first)
		}
	}

	// The popup tells the reading, and the fix is learned for it.
	s := newPhraseSim(t, 5)
	s.typ("Onegiasimasita ")
	if !slices.Equal(s.res.Popup, []string{"→おねがいしました"}) {
		t.Errorf("popup %q", s.res.Popup)
	}
	s.typ("<c-j>")
	if s.line != "おねがいしました!" {
		t.Errorf("line %q", s.line)
	}
	if e, ok := s.p.c.lib.typoFixes.find("おねぎあしました"); !ok || e.Fix != "おねがいしました" {
		t.Errorf("not learned: %+v", e)
	}

	// The reading itself confirmed: meant, the correction after it.
	s = newPhraseSim(t, 5)
	s.typ("Onegiasimasita ")
	for s.p.c.state.candidateReading(s.p.c.state.index) != "おねぎあしました" {
		s.typ(" ")
	}
	s.typ("<c-j>Onegiasimasita ")
	if got := s.p.c.state.candidateReading(0); got != "おねぎあしました" {
		t.Errorf("meant, but %q first", got)
	}
}

// The completion corrects a phrase too, when it is sure.
func TestCompleteTypoPhrase(t *testing.T) {
	p := newPhraseSim(t, 5).p
	for _, tc := range []struct {
		raw, kana, want string
		first           bool
	}{
		{"onegiasimasu", "おねぎあします", "おねがいします", true},
		{"onegiasimasita", "おねぎあしました", "おねがいしました", true},
		{"kakuninnsimasita", "かくにんしました", "", false},
		{"kenkyuuni", "けんきゅうに", "けんきゅういん", false},
	} {
		typo := p.CompleteTypo(t.Context(), Reading{Kana: tc.kana, Raw: tc.raw})
		got := ""
		if len(typo) > 0 {
			got = typo[0].Reading
		}
		if first := p.TypoFirst(t.Context(), tc.kana, typo); got != tc.want || first != tc.first {
			t.Errorf("%s: %q %v, want %q %v", tc.raw, got, first, tc.want, tc.first)
		}
	}
}
