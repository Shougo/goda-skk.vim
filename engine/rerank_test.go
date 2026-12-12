package engine

import (
	"context"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// rankDict ranks by the text before: a model that knows a few words. It
// gives words the dictionaries do not have ("貴社"), which Rerank leaves out.
type rankDict struct {
	memDict
	asked *[]string
}

func (d rankDict) LookupRank(_ context.Context, typ HenkanType, word, okuri, before string) ([]Ranked, error) {
	*d.asked = append(*d.asked, string(typ)+"|"+word+"|"+okuri+"|"+before)
	switch {
	case typ == OkuriAri && strings.Contains(before, "恥"):
		return []Ranked{{"掻", -0.1}, {"書", -3}}, nil
	case typ == OkuriAri:
		return []Ranked{{"書", -0.1}, {"掻", -3}}, nil
	case strings.Contains(before, "駅"):
		// Sure of 汽車: by 4.9 before 記者.
		return []Ranked{{"汽車", -0.1}, {"貴社", -2}, {"記者", -5}}, nil
	case strings.Contains(before, "会社"):
		// Not sure: by 0.5 only.
		return []Ranked{{"帰社", -1}, {"記者", -1.5}}, nil
	case strings.Contains(before, "謎"):
		// No scores.
		return []Ranked{{"帰社", math.NaN()}, {"記者", math.NaN()}}, nil
	}
	return []Ranked{{"記者", -0.1}, {"汽車", -2}}, nil
}

func TestRerank(t *testing.T) {
	jisyo := memDict{
		nasi: map[string][]string{"きしゃ": {"記者", "汽車", "帰社"}, "えき": {"駅"}},
		ari:  map[string][]string{"かk": {"書", "描", "掻"}},
	}
	for _, c := range []struct {
		name, line string
		typ        HenkanType
		word       string
		learned    string
		want       []string
	}{
		// Not learned: in the order of the model, then the others.
		{"nasi", "駅のホームに", OkuriNasi, "きしゃ", "", []string{"汽車", "記者", "帰社"}},
		{"ari", "恥を", OkuriAri, "かk", "", []string{"掻", "書", "描"}},
		{"no text", "", OkuriNasi, "きしゃ", "", []string{"記者", "汽車", "帰社"}},
		{"no scores", "謎の", OkuriNasi, "きしゃ", "", []string{"帰社", "記者", "汽車"}},
		// Learned: first only when sure by the margin (2), the others
		// in the order learned.
		{"learned sure", "駅のホームに", OkuriNasi, "きしゃ", "記者", []string{"汽車", "記者", "帰社"}},
		{"learned not sure", "会社に", OkuriNasi, "きしゃ", "記者", []string{"記者", "汽車", "帰社"}},
		{"learned no scores", "謎の", OkuriNasi, "きしゃ", "記者", []string{"記者", "汽車", "帰社"}},
		{"learned not ranked", "駅のホームに", OkuriNasi, "きしゃ", "帰社", []string{"帰社", "記者", "汽車"}},
		{"learned first already", "", OkuriNasi, "きしゃ", "記者", []string{"記者", "汽車", "帰社"}},
		{"ari learned sure", "恥を", OkuriAri, "かk", "書", []string{"掻", "書", "描"}},
	} {
		var asked []string
		s := newSim(t, Config{Dictionaries: []Dictionary{jisyo, Rerank(NoLearn(rankDict{asked: &asked}), 2)}})
		if c.learned != "" {
			s.p.lib.user.Register(c.typ, c.word, c.learned)
		}
		okuri := ""
		if c.typ == OkuriAri {
			okuri = "く"
		}
		got := s.p.lib.lookupOkuri(context.Background(), c.typ, c.word, okuri, func() string { return c.line })
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if want := []string{string(c.typ) + "|" + c.word + "|" + okuri + "|" + c.line}; !slices.Equal(asked, want) {
			t.Errorf("%s: asked %q, want %q", c.name, asked, want)
		}
	}
}

func TestRerankAsked(t *testing.T) {
	jisyo := memDict{nasi: map[string][]string{"きしゃ": {"記者", "汽車"}, "えき": {"駅"}, "#ねん": {"#1年"}}}
	var asked []string
	s := newSim(t, Config{Dictionaries: []Dictionary{jisyo, Rerank(rankDict{asked: &asked}, 2)}})
	before := func() string { return "駅の" }
	// One candidate or none, a number: not asked, and it gives none.
	for _, w := range []string{"えき", "なし", "2ねん"} {
		if got := s.p.lib.lookup(context.Background(), OkuriNasi, w, before); slices.Contains(got, "貴社") {
			t.Errorf("%s: %q", w, got)
		}
	}
	// The completions: not asked.
	s.p.lib.complete(context.Background(), []string{"き"})
	s.p.lib.lookupBlocks(context.Background(), "かk", "く")
	if len(asked) != 0 {
		t.Errorf("asked: %q", asked)
	}
	// Through a conversion: it orders, and the one confirmed is learned.
	s.line = "駅のホームに"
	s.typ("Kisha <c-j>")
	if s.line != "駅のホームに汽車" {
		t.Errorf("line: %q", s.line)
	}
	if got, _ := s.p.lib.user.Lookup(context.Background(), OkuriNasi, "きしゃ"); len(got) == 0 || got[0] != "汽車" {
		t.Errorf("learned: %q", got)
	}
}

func TestRerankConvertLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	jisyo := memDict{nasi: map[string][]string{"きしゃ": {"記者", "汽車"}}}
	var asked []string
	s := newSim(t, Config{Dictionaries: []Dictionary{jisyo, Rerank(rankDict{asked: &asked}, 2)}, ConvertLog: path})
	s.line = "駅のホームに"
	s.typ("Kisha <c-j>")
	b := strings.Join(readLines(t, path), "\n")
	if !strings.Contains(b, `"first":"記者"`) || !strings.Contains(b, `"preferred":"汽車"`) || !strings.Contains(b, `"2:engine.rankDict":`) {
		t.Errorf("log: %s", b)
	}
}
