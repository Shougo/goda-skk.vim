package engine

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

// phraseRanker scores the phrases given, and those it is not given not at
// all. What it is asked goes to asked.
type phraseRanker struct {
	memDict
	scores map[string]float64
	asked  *[]string
}

func (d phraseRanker) LookupRank(context.Context, HenkanType, string, string, string) ([]Ranked, error) {
	return nil, nil
}

func (d phraseRanker) RankCandidates(_ context.Context, _ HenkanType, word, _, before string, cands []string) ([]Ranked, error) {
	*d.asked = append(*d.asked, fmt.Sprint(before, "|", word, cands))
	var out []Ranked
	for _, c := range cands {
		if s, ok := d.scores[c]; ok {
			out = append(out, Ranked{c, s})
		}
	}
	return out, nil
}

// A dictionary that ranks candidates reviews a phrase too, by the phrases
// with one other word.
func TestRankReviewer(t *testing.T) {
	const reading, phrase = "きじのげんこうをかいた", "記事の現行を欠いた"
	var asked []string
	d := phraseRanker{scores: map[string]float64{
		phrase: -10, "生地の現行を欠いた": -14, "記事の原稿を欠いた": -9.5, "記事の現行を書いた": -12,
	}, asked: &asked}
	s := newSim(t, Config{DoubtMargin: 1, Dictionaries: []Dictionary{phraseDict(t), Blend(d, 1)}})
	r := s.p.phraseReviewer()
	if r == nil {
		t.Fatal("no reviewer")
	}
	doubts, err := r.ReviewPhrase(t.Context(), reading, "あ", phrase)
	if err != nil {
		t.Fatal(err)
	}
	if got := marked(phrase, s.p.lib.doubtedWords(t.Context(), reading, phrase, doubts, 1)); got != "記事の[現行]を欠いた" {
		t.Errorf("%s: %v", got, doubts)
	}
	if len(asked) != 3 || !slices.ContainsFunc(doubts, func(d Doubt) bool { return d.Other == "書" && d.Margin == 2 }) {
		t.Errorf("asked %q: %v", asked, doubts)
	}
	// Without a score of the phrase itself, nothing is known.
	delete(d.scores, phrase)
	if doubts, err := r.ReviewPhrase(t.Context(), reading, "", phrase); err != nil || len(doubts) != 0 {
		t.Errorf("not scored: %v %v", doubts, err)
	}
	// One that reviews comes first, wherever it is.
	rd := reviewDict{memDict{}, make(chan string, 1), make(chan []Doubt)}
	s = newSim(t, Config{DoubtMargin: 1, Dictionaries: []Dictionary{Blend(d, 1), Fallback(NoLearn(rd))}})
	if _, ok := s.p.phraseReviewer().(reviewDict); !ok {
		t.Errorf("reviewer %T", s.p.phraseReviewer())
	}
}
