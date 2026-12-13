package engine

import (
	"context"
	"slices"
	"testing"
)

// ctxCompleter is a ContextCompleter that converts any reading to "<reading>
// after <before>", and records what it was asked.
type ctxCompleter struct {
	memDict
	asked *[]string
}

func (d ctxCompleter) CompleteContext(_ context.Context, reading, before string) ([]Entry, error) {
	*d.asked = append(*d.asked, reading+"|"+before)
	return []Entry{{Word: reading, Candidates: []string{"変換" + reading}}}, nil
}

func TestContextCompleter(t *testing.T) {
	ctx := context.Background()
	candidates := func(cs []Completion) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.Reading+":"+c.Candidate)
		}
		return out
	}
	var asked []string
	d := ctxCompleter{memDict{}, &asked}
	s := newSim(t, Config{Dictionaries: []Dictionary{testDict, Fallback(NoLearn(d))}})
	s.line = "駅のホームに"
	// The dictionaries before complete it: Fallback is not asked.
	s.typ("Ka")
	r, _ := s.p.Reading()
	if got := candidates(s.p.Complete(ctx, r)); len(got) == 0 || slices.Contains(got, "か:変換か") || len(asked) != 0 {
		t.Errorf("completed by the others: %v, asked %q", got, asked)
	}
	s.typ("<c-g>")
	// They do not: it is asked, with the text of the line before.
	s.typ("Kisha")
	r, _ = s.p.Reading()
	r.Before = "駅のホームに"
	if got := candidates(s.p.Complete(ctx, r)); !slices.Equal(got, []string{"きしゃ:変換きしゃ"}) {
		t.Errorf("complete: %v", got)
	}
	// Romaji not yet kana: not asked.
	s.typ("k")
	r, _ = s.p.Reading()
	s.p.Complete(ctx, r)
	if want := []string{"きしゃ|駅のホームに"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
	s.typ("<c-g>")
}

func TestContextCompleterRerank(t *testing.T) {
	var asked []string
	d := ctxCompleter{memDict{}, &asked}
	s := newSim(t, Config{Dictionaries: []Dictionary{testDict, Rerank(d, 3)}})
	s.typ("Kisha")
	r, _ := s.p.Reading()
	s.p.Complete(context.Background(), r)
	if len(asked) != 0 {
		t.Errorf("Rerank completed: %q", asked)
	}
}
