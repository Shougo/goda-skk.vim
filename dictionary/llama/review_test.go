package llama

import (
	"math"
	"slices"
	"testing"

	"github.com/Shougo/goda-skk.vim/engine"
)

func TestReviewPhrase(t *testing.T) {
	url, got := fake(t, map[string]any{"completion_probabilities": []any{
		at(prob("現", -0.9), prob("原", -0.6), prob("\xe8\x8a", -1), prob("", -20)),
		at(prob("行", -0.1), prob("稿", -3)),
		at(prob("", -0.1), prob("を", -4)),
	}})
	d := New(Params{URL: url})
	doubts, err := d.ReviewPhrase(t.Context(), "げんこう", "記事の", "現行")
	if err != nil {
		t.Fatal(err)
	}
	want := []engine.Doubt{{Start: 0, Other: "原", Margin: -0.3}, {Start: 3, Other: "稿", Margin: 2.9}, {Start: 6, Other: "を", Margin: 3.9}}
	if !slices.EqualFunc(doubts, want, func(a, b engine.Doubt) bool {
		return a.Start == b.Start && a.Other == b.Other && math.Abs(a.Margin-b.Margin) < 1e-9
	}) {
		t.Errorf("doubts %v, want %v", doubts, want)
	}
	if p, g := (*got)["prompt"], (*got)["grammar"]; p != "\uEE02記事の\uEE00ゲンコウ\uEE01" || g != `root ::= "現行"` {
		t.Errorf("prompt %q, grammar %s", p, g)
	}
	// Not what was asked, and nothing to ask.
	if doubts, err := d.ReviewPhrase(t.Context(), "げんこう", "", "言行"); doubts == nil || len(doubts) != 0 || err != nil {
		t.Errorf("another phrase: %v %v", doubts, err)
	}
	*got = nil
	if doubts, err := d.ReviewPhrase(t.Context(), "げんこう", "", "現\n行"); doubts != nil || err != nil || *got != nil {
		t.Errorf("a control character: %v %v, asked %v", doubts, err, *got)
	}
}
