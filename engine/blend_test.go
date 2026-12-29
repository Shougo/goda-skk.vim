package engine

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fixedRank ranks as told, whatever the text.
type fixedRank struct {
	memDict
	ranked []Ranked
	err    error
	asked  *int
}

func (d fixedRank) LookupRank(context.Context, HenkanType, string, string, string) ([]Ranked, error) {
	if d.asked != nil {
		*d.asked++
	}
	return d.ranked, d.err
}

var blendJisyo = memDict{nasi: map[string][]string{
	"きしゃ": {"記者;press", "汽車", "帰社"}, "えき": {"駅"}, "#ねん": {"#1年", "#3年"},
}}

func TestBlend(t *testing.T) {
	nan := math.NaN()
	for _, c := range []struct {
		name    string
		ranked  []Ranked
		learned []string // the latest last
		want    []string
	}{
		{"by the model", []Ranked{{"汽車", -1}, {"貴社", -2}, {"帰社", -4}}, nil, []string{"汽車", "帰社", "記者;press"}},
		{"no scores", []Ranked{{"帰社", nan}, {"汽車", nan}}, nil, []string{"帰社", "汽車", "記者;press"}},
		{"no order against the scores alone", []Ranked{{"帰社", -2}, {"汽車", -1.9}}, nil, []string{"帰社", "汽車", "記者;press"}},
		// One learned wins over a better one never confirmed.
		{"learned", []Ranked{{"汽車", -1}, {"帰社", -5}}, []string{"帰社"}, []string{"帰社", "汽車", "記者;press"}},
		{"learned, far worse", []Ranked{{"汽車", -1}, {"帰社", -21}}, []string{"帰社"}, []string{"汽車", "帰社", "記者;press"}},
		// Of two learned, the better, not the latest.
		{"both learned", []Ranked{{"汽車", -1}, {"帰社", -2}}, []string{"汽車", "帰社"}, []string{"汽車", "帰社", "記者;press"}},
		// It ranks none: as without it.
		{"none ranked", []Ranked{{"貴社", -1}}, []string{"帰社"}, []string{"帰社", "記者;press", "汽車"}},
	} {
		s := newSim(t, Config{Dictionaries: []Dictionary{blendJisyo, Blend(fixedRank{ranked: c.ranked}, 1)}})
		for _, w := range c.learned {
			s.p.lib.user.Register(OkuriNasi, "きしゃ", w)
		}
		got := s.p.lib.lookup(context.Background(), OkuriNasi, "きしゃ", func() string { return "駅の" })
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestBlendSum(t *testing.T) {
	press := fixedRank{ranked: []Ranked{{"記者", -1}, {"汽車", -3}}}
	train := fixedRank{ranked: []Ranked{{"汽車", -1}, {"記者", -9}}}
	for _, c := range []struct {
		name  string
		dicts []Dictionary
		want  string
	}{
		{"both", []Dictionary{Blend(press, 1), Blend(train, 1)}, "汽車"},
		{"by the weights", []Dictionary{Blend(press, 5), Blend(train, 1)}, "記者"},
		{"weight 0", []Dictionary{Blend(train, 0)}, "記者"},
	} {
		s := newSim(t, Config{Dictionaries: append([]Dictionary{blendJisyo}, c.dicts...)})
		got := s.p.lib.lookup(context.Background(), OkuriNasi, "きしゃ", nil)
		if len(got) != 3 || candidateWord(got[0]) != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// The words before, learned in StudyFile, are in the sum; without an answer
// of the dictionary, they order as they do without Blend.
func TestBlendStudy(t *testing.T) {
	even := []Ranked{{"記者", -1}, {"汽車", -1}}
	for _, c := range []struct {
		name string
		d    fixedRank
	}{
		{"ranked", fixedRank{ranked: even}},
		{"down", fixedRank{err: errors.New("down")}},
	} {
		dir := t.TempDir()
		s := newSim(t, Config{
			UserDictionary: filepath.Join(dir, "jisyo"), StudyFile: filepath.Join(dir, "study"),
			Dictionaries: []Dictionary{blendJisyo, Blend(c.d, 1)},
		})
		for range 3 {
			for _, e := range [][2]string{{"夜の", "汽車"}, {"新聞", "記者"}} {
				s.p.lib.learn(OkuriNasi, "きしゃ", "", e[1])
				s.p.lib.learnStudy(func() string { return e[0] }, OkuriNasi, "きしゃ", e[1])
			}
		}
		for before, want := range map[string]string{"夜の": "汽車", "新聞": "記者"} {
			got := s.p.lib.lookup(context.Background(), OkuriNasi, "きしゃ", func() string { return before })
			if candidateWord(got[0]) != want {
				t.Errorf("%s: after %s: %q, want %s", c.name, before, got, want)
			}
		}
	}
}

// textRank ranks by the text before, and records what it is asked.
type textRank struct {
	memDict
	asked *[]string
}

func (d textRank) LookupRank(_ context.Context, typ HenkanType, word, okuri, before string) ([]Ranked, error) {
	*d.asked = append(*d.asked, string(typ)+"|"+word+"|"+okuri+"|"+before)
	switch {
	case strings.Contains(before, "恥"):
		return []Ranked{{"掻", -0.1}, {"書", -9}}, nil
	case strings.Contains(before, "駅"):
		return []Ranked{{"汽車", -0.1}, {"貴社", -2}, {"記者", -9}}, nil
	}
	return nil, nil
}

func TestBlendText(t *testing.T) {
	jisyo := memDict{
		nasi: map[string][]string{"きしゃ": {"記者", "汽車", "帰社"}},
		ari:  map[string][]string{"かk": {"書", "描", "掻"}},
	}
	for _, c := range []struct {
		line              string
		typ               HenkanType
		word, okuri, want string
	}{
		{"駅のホームに", OkuriNasi, "きしゃ", "", "汽車"},
		{"", OkuriNasi, "きしゃ", "", "記者"},
		{"恥を", OkuriAri, "かk", "く", "掻"},
		{"字を", OkuriAri, "かk", "く", "書"},
	} {
		var asked []string
		s := newSim(t, Config{Dictionaries: []Dictionary{jisyo, Blend(NoLearn(textRank{asked: &asked}), 1)}})
		s.p.lib.complete(context.Background(), []string{"き"})
		s.p.lib.lookupBlocks(context.Background(), "かk", "く")
		if len(asked) != 0 {
			t.Errorf("a completion asked %q", asked)
		}
		got := s.p.lib.lookupOkuri(context.Background(), c.typ, c.word, c.okuri, func() string { return c.line })
		if len(got) != 3 || got[0] != c.want {
			t.Errorf("%s%s: %q, want %q first", c.line, c.word, got, c.want)
		}
		if want := []string{string(c.typ) + "|" + c.word + "|" + c.okuri + "|" + c.line}; !slices.Equal(asked, want) {
			t.Errorf("asked %q, want %q", asked, want)
		}
	}
}

func TestBlendAsked(t *testing.T) {
	asked := 0
	path := filepath.Join(t.TempDir(), "log")
	d := Blend(fixedRank{ranked: []Ranked{{"汽車", -1}, {"記者", -9}}, asked: &asked}, 1)
	s := newSim(t, Config{Dictionaries: []Dictionary{blendJisyo, d}, ConvertLog: path})
	before := func() string { return "駅の" }
	// One candidate or none, a number, a completion: not asked.
	for _, w := range []string{"えき", "なし", "2ねん"} {
		s.p.lib.lookup(context.Background(), OkuriNasi, w, before)
	}
	s.p.lib.complete(context.Background(), []string{"き"})
	if asked != 0 {
		t.Errorf("asked %d times", asked)
	}
	// Through a conversion, with its log.
	s.typ("Kisha <c-j>")
	if s.line != "汽車" || asked != 1 {
		t.Errorf("line: %q, asked %d times", s.line, asked)
	}
	b := strings.Join(readLines(t, path), "\n")
	if !strings.Contains(b, `"first":"記者"`) || !strings.Contains(b, `"preferred":"汽車"`) {
		t.Errorf("log: %s", b)
	}
}

// fixedScorer scores the words as told (0: the others), or none (nil).
type fixedScorer struct {
	memDict
	scores map[string]float64
	err    error
	got    *[]string // what it was asked, the last time
}

func (d fixedScorer) Score(_ context.Context, typ HenkanType, word, okuri, before string, cands []string) ([]float64, error) {
	if d.got != nil {
		*d.got = append([]string{string(typ), word, okuri, before}, cands...)
	}
	if d.scores == nil {
		return nil, d.err
	}
	out := make([]float64, len(cands))
	for i, c := range cands {
		out[i] = d.scores[c]
	}
	return out, d.err
}

func TestBlendScorer(t *testing.T) {
	var asked []string
	train := fixedScorer{scores: map[string]float64{"汽車": 4}, got: &asked}
	unsure := fixedScorer{scores: map[string]float64{"汽車": blendSureBy - 0.5}}
	press := fixedRank{ranked: []Ranked{{"記者", -1}, {"汽車", -9}}}
	down := fixedRank{err: errors.New("down")}
	for _, c := range []struct {
		name    string
		dicts   []Dictionary
		learned string
		want    string
	}{
		{"alone", []Dictionary{Blend(train, 1)}, "", "汽車"},
		{"by the weight", []Dictionary{Blend(train, 0)}, "", "記者"},
		{"with a server", []Dictionary{Blend(press, 1), Blend(train, 1)}, "", "記者"},
		{"with a server, more", []Dictionary{Blend(press, 1), Blend(train, 3)}, "", "汽車"},
		{"with a server down", []Dictionary{Blend(down, 1), Blend(train, 1)}, "", "汽車"},
		{"before a server", []Dictionary{Blend(train, 1), Blend(press, 1)}, "", "記者"},
		{"learned the one it is sure of", []Dictionary{Blend(train, 1)}, "汽車", "汽車"},
		{"learned, and not sure", []Dictionary{Blend(unsure, 1)}, "帰社", "帰社"},
		{"learned, and sure", []Dictionary{Blend(train, 1)}, "帰社", "汽車"},
		{"learned, sure, with a server", []Dictionary{Blend(press, 0.5), Blend(train, 0.5)}, "帰社", "汽車"},
		{"learned, sure, with no weight", []Dictionary{Blend(train, 0)}, "帰社", "帰社"},
		{"none", []Dictionary{Blend(fixedScorer{}, 1)}, "", "記者"},
		{"an error", []Dictionary{Blend(fixedScorer{scores: train.scores, err: errors.New("no")}, 1)}, "", "記者"},
		{"not with Blend", []Dictionary{train}, "", "記者"},
	} {
		s := newSim(t, Config{Dictionaries: append([]Dictionary{blendJisyo}, c.dicts...)})
		if c.learned != "" {
			s.p.lib.user.Register(OkuriNasi, "きしゃ", c.learned)
		}
		got := s.p.lib.lookup(context.Background(), OkuriNasi, "きしゃ", func() string { return "駅の" })
		if len(got) != 3 || candidateWord(got[0]) != c.want {
			t.Errorf("%s: %q, want %q first", c.name, got, c.want)
		}
	}
	// The words without their annotations.
	if want := []string{string(OkuriNasi), "きしゃ", "", "駅の", "帰社", "記者", "汽車"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
}

// One choice against a Scorer that is sure is kept after the same text.
func TestBlendScorerChosen(t *testing.T) {
	train := fixedScorer{scores: map[string]float64{"汽車": blendSureBy}}
	s := newSim(t, Config{
		Dictionaries: []Dictionary{blendJisyo, Blend(train, 0.5)},
		StudyFile:    filepath.Join(t.TempDir(), "study"),
	})
	lib := s.p.lib
	before := func() string { return "駅の" }
	first := func() string {
		return candidateWord(lib.lookup(context.Background(), OkuriNasi, "きしゃ", before)[0])
	}
	choose := func(before string) {
		lib.learn(OkuriNasi, "きしゃ", "", "記者")
		lib.learnStudy(func() string { return before }, OkuriNasi, "きしゃ", "記者")
	}
	choose("新聞の")
	if got := first(); got != "汽車" {
		t.Errorf("learned after another text: %q", got)
	}
	choose("駅の")
	choose("駅の")
	if got := first(); got != "記者" {
		t.Errorf("chosen after the text: %q", got)
	}
}
