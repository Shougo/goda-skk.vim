package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// toldRank is a CandidateRanker: it scores the candidates told by scores
// (-9: another), and keeps what it was asked.
type toldRank struct {
	memDict
	scores map[string]float64
	mu     *sync.Mutex
	asked  *[]string
}

func newToldRank(scores map[string]float64) toldRank {
	return toldRank{scores: scores, mu: new(sync.Mutex), asked: new([]string)}
}

func (d toldRank) LookupRank(context.Context, HenkanType, string, string, string) ([]Ranked, error) {
	panic("LookupRank of a CandidateRanker")
}

func (d toldRank) RankCandidates(_ context.Context, _ HenkanType, word, okuri, before string, cands []string) ([]Ranked, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	*d.asked = append(*d.asked, word+"|"+okuri+"|"+before+"|"+strings.Join(cands, ","))
	var out []Ranked
	for _, c := range cands {
		s, ok := d.scores[c]
		if !ok {
			s = -9
		}
		out = append(out, Ranked{c, s})
	}
	slices.SortStableFunc(out, func(a, b Ranked) int {
		if a.Score > b.Score {
			return -1
		}
		return 1
	})
	return out, nil
}

func TestCandidateRanker(t *testing.T) {
	j := memDict{
		nasi: map[string][]string{"きしゃ": {"記者;reporter", "汽車", "帰社"}, "えき": {"駅"}},
		ari:  map[string][]string{"かk": {"書", "描"}},
	}
	for name, wrapped := range map[string]func(Dictionary) Dictionary{
		"Blend":  func(d Dictionary) Dictionary { return Blend(d, 1) },
		"Rerank": func(d Dictionary) Dictionary { return Rerank(d, 3) },
	} {
		d := newToldRank(map[string]float64{"汽車": -0.1, "描": -0.1})
		l := &library{dicts: []Dictionary{j, wrapped(d)}}
		before := func() string { return "駅に" }
		if got := l.lookup(t.Context(), OkuriNasi, "きしゃ", before); got[0] != "汽車" || len(got) != 3 {
			t.Errorf("%s: %q", name, got)
		}
		if got := l.lookupOkuri(t.Context(), OkuriAri, "かk", "く", before); got[0] != "描" {
			t.Errorf("%s: %q", name, got)
		}
		l.lookup(t.Context(), OkuriNasi, "えき", before)
		// The words without their annotations; not one alone.
		if want := []string{"きしゃ||駅に|記者,汽車,帰社", "かk|く|駅に|書,描"}; !slices.Equal(*d.asked, want) {
			t.Errorf("%s: asked %q, want %q", name, *d.asked, want)
		}
	}
}

func TestCandidateRankerPrefetch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO")
	if err := os.WriteFile(path, []byte(";; okuri-ari entries.\n;; okuri-nasi entries.\nえき /駅/\nきしゃ /記者;reporter/汽車/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lookup := func(l *library, word string) {
		t.Helper()
		l.prefetch(word, "駅に")
		l.lookup(t.Context(), OkuriNasi, word, func() string { return "駅に" })
	}
	d := newToldRank(nil)
	l := &library{dicts: []Dictionary{NewJisyo(path, "utf-8"), Blend(d, 1)}}
	lookup(l, "きしゃ")
	lookup(l, "えき")
	if want := []string{"きしゃ||駅に|記者,汽車"}; !slices.Equal(*d.asked, want) {
		t.Errorf("asked %q, want %q", *d.asked, want)
	}
	// Another dictionary gave more: asked again, with all.
	d = newToldRank(nil)
	l = &library{dicts: []Dictionary{NewJisyo(path, "utf-8"), memDict{nasi: map[string][]string{"きしゃ": {"帰社"}}}, Blend(d, 1)}}
	lookup(l, "きしゃ")
	d.mu.Lock()
	defer d.mu.Unlock()
	if want := "きしゃ||駅に|記者,汽車,帰社"; !slices.Contains(*d.asked, want) {
		t.Errorf("asked %q, want %q", *d.asked, want)
	}
}

func TestCandidateRankerTypo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(typoJisyo+"でんだ /伝田/\nでんわ /電話/伝話/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := newToldRank(map[string]float64{"電話": -0.1, "伝田": -3})
	s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), Blend(d, 1)}, TypoCorrection: true})
	s.line = "会社に"
	s.typ("Denea ")
	if got, want := s.p.c.state.candidates, []string{"電話", "伝話", "伝田"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	// Each reading once: the lookup of its candidates takes the same.
	if want := []string{"でんだ||会社に|伝田", "でんわ||会社に|電話,伝話"}; !slices.Equal(*d.asked, want) {
		t.Errorf("asked %q, want %q", *d.asked, want)
	}
}
