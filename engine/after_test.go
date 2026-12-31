package engine

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// afterRank is an AfterRanker: it ranks first the candidates that scores has
// before the text after them, and keeps those texts.
type afterRank struct {
	toldRank
	afters *[]string
}

func (d afterRank) RankCandidatesAfter(ctx context.Context, typ HenkanType, word, okuri, before, after string, cands []string) ([]Ranked, error) {
	*d.afters = append(*d.afters, word+"|"+okuri+"|"+before+"|"+after)
	var out []Ranked
	for _, c := range cands {
		s := -9.0
		if v, ok := d.scores[c+okuri+after]; ok {
			s = v
		}
		out = append(out, Ranked{c, s})
	}
	return out, nil
}

func TestRankAfter(t *testing.T) {
	r := afterRank{newToldRank(map[string]float64{"言行が一致": 0, "欠いた字": 0, "原稿を": 0}), new([]string)}
	const reading, phrase = "きじのげんこうをかいた", "記事の現行を書いた"
	server := memDict{nasi: map[string][]string{reading: {phrase}}}
	s := newSim(t, Config{Dictionaries: []Dictionary{phraseDict(t), Blend(r, 1), Fallback(NoLearn(server))}})

	check := func(kind, want, asked string) {
		t.Helper()
		if s.preedit() != want {
			t.Errorf("%s: %q, want %q", kind, s.preedit(), want)
		}
		if !slices.Contains(*r.afters, asked) {
			t.Errorf("%s: asked %q, want %q", kind, *r.afters, asked)
		}
		*r.afters = nil
	}
	// Text written before.
	s.line = "その現行が一致"
	if kind := s.reselect("現行"); kind != "text" {
		t.Fatalf("text: %s", kind)
	}
	check("text", "▼言行", "げんこう||その|が一致")
	s.typ("<c-j>")

	// With okurigana: the text after begins after it.
	s.line, s.after = "書いた字", ""
	if kind := s.reselect("書"); kind != "text" {
		t.Fatalf("okuri: %s", kind)
	}
	check("okuri", "▼欠い", "かi|い||た字")
	s.typ("<c-j>")

	// Kana.
	s.line, s.after = "", "が一致"
	s.call("convertKana", "げんこう", "が一致")
	check("kana", "▼言行", "げんこう|||が一致")
	s.typ("<c-j>")

	// Typed: nothing is known to be after it.
	s.line, s.after = "", "が一致"
	s.typ("Genkou <c-j>")
	if len(*r.afters) > 0 {
		t.Errorf("typed: asked %q", *r.afters)
	}
}

// A word of a phrase converted whole.
func TestRankAfterPart(t *testing.T) {
	r := afterRank{newToldRank(map[string]float64{"原稿を書いた": 0}), new([]string)}
	const reading, phrase = "きじのげんこうをかいた", "記事の現行を書いた"
	server := memDict{nasi: map[string][]string{reading: {phrase}}}
	s := newSim(t, Config{Dictionaries: []Dictionary{phraseDict(t), Blend(r, 1), Fallback(NoLearn(server))}})
	s.call("convertKana", reading)
	s.typ("<c-j>")
	if s.line != phrase {
		t.Fatalf("phrase: %q", s.line)
	}
	if kind := s.reselect("現行"); kind != "part" || s.preedit() != "▼原稿" {
		t.Errorf("part: %s %q", kind, s.preedit())
	}
	if want := []string{"げんこう||記事の|を書いた"}; !slices.Equal(*r.afters, want) {
		t.Errorf("asked %q, want %q", *r.afters, want)
	}
}

func TestTextAfter(t *testing.T) {
	long := strings.Repeat("あ", maxTextAfter)
	for _, tc := range []struct{ line, want string }{
		{"字", ""}, {"字を\t書く", "を"}, {"字" + long, long}, {"字" + long + "い", long},
	} {
		if got := textAfter(tc.line, len("字")); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.line, got, tc.want)
		}
	}
}
