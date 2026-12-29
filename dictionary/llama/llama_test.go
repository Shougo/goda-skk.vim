package llama

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Shougo/goda-skk.vim/dictionary/internal/model"
	"github.com/Shougo/goda-skk.vim/engine"
)

// fake is a llama-server that gives response and keeps the last request.
func fake(t *testing.T, response any) (url string, got *map[string]any) {
	t.Helper()
	got = new(map[string]any)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/completion" {
			http.NotFound(w, r)
			return
		}
		*got = nil
		if err := json.NewDecoder(r.Body).Decode(got); err != nil {
			t.Error(err)
		}
		json.NewEncoder(w).Encode(response)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, got
}

// prob is a token of the responses, as llama-server writes it.
func prob(s string, p float64) map[string]any {
	b := []int{}
	for _, c := range []byte(s) {
		b = append(b, int(c))
	}
	return map[string]any{"token": s, "bytes": b, "logprob": p}
}

// at is a step: the first token is the one written.
func at(tokens ...map[string]any) map[string]any {
	s := map[string]any{"top_logprobs": tokens}
	for k, v := range tokens[0] {
		s[k] = v
	}
	return s
}

func TestRankCandidates(t *testing.T) {
	// 施行 written, "\xe8\x8a" being the first bytes of 芦.
	url, got := fake(t, map[string]any{"completion_probabilities": []any{
		at(prob("施", -0.1), prob("思", -3), prob("思考", -4), prob("\xe8\x8a", -6), prob("", -20)),
		at(prob("行", -0.2), prob("工", -5)),
		at(prob("", -0.3), prob("する", -2)),
	}})
	d := New(Params{URL: url})
	cands := []string{"思考", "施工", "施行", "芦", "嗜好", "施", `"\`, "a\nb", ""}
	ranked, err := d.RankCandidates(t.Context(), engine.OkuriNasi, "しこう", "", "a \uEE00法律を", cands)
	if err != nil {
		t.Fatal(err)
	}
	want := []engine.Ranked{
		{Candidate: "施行", Score: -0.6},
		{Candidate: "思考", Score: -4}, // the longest token
		{Candidate: "施工", Score: -5.1},
		{Candidate: "施", Score: -5.1}, // its end is not told: the lowest
		{Candidate: "芦", Score: -6},
		{Candidate: "嗜好", Score: -20},
		{Candidate: `"\`, Score: -20},
	}
	if !slices.EqualFunc(ranked, want, func(a, b engine.Ranked) bool {
		return a.Candidate == b.Candidate && math.Abs(a.Score-b.Score) < 1e-9
	}) {
		t.Errorf("ranked %v, want %v", ranked, want)
	}
	if p := (*got)["prompt"]; p != "\uEE02a\u3000法律を\uEE00シコウ\uEE01" {
		t.Errorf("prompt %q", p)
	}
	if g := (*got)["grammar"]; g != `root ::= "思考" | "施工" | "施行" | "芦" | "嗜好" | "施" | "\"\\"` {
		t.Errorf("grammar %s", g)
	}
}

func TestRankCandidatesOkuri(t *testing.T) {
	url, got := fake(t, map[string]any{"completion_probabilities": []any{
		at(prob("描", -0.1), prob("書", -2)), at(prob("く", 0)), at(prob("", 0)),
	}})
	d := New(Params{URL: url, ContextLength: new(0)})
	ranked, err := d.RankCandidates(t.Context(), engine.OkuriAri, "かk", "く", "漫画を", []string{"書", "描"})
	if err != nil || len(ranked) != 2 || ranked[0].Candidate != "描" || ranked[1].Score != -2 {
		t.Errorf("ranked %v %v", ranked, err)
	}
	if p, g := (*got)["prompt"], (*got)["grammar"]; p != "\uEE00カク\uEE01" || g != `root ::= "書く" | "描く"` {
		t.Errorf("prompt %q, grammar %s", p, g)
	}
	// Not asked: the okurigana unknown, a number, no candidates.
	*got = nil
	for _, tc := range []struct {
		typ         engine.HenkanType
		word, okuri string
		cands       []string
	}{
		{engine.OkuriAri, "かk", "", []string{"書", "描"}},
		{engine.OkuriNasi, "#かい", "", []string{"#1回", "#1階"}},
		{engine.OkuriNasi, "かい", "", nil},
	} {
		if ranked, err := d.RankCandidates(t.Context(), tc.typ, tc.word, tc.okuri, "", tc.cands); ranked != nil || err != nil || *got != nil {
			t.Errorf("%s: %v %v, asked %v", tc.word, ranked, err, *got)
		}
	}
}

func TestLookup(t *testing.T) {
	for _, tc := range []struct {
		content, stop string
		want          []string
	}{
		{"補完候補", "eos", []string{"補完候補"}},
		{"補完補完補完", "limit", nil},
		{"ほかんこうほ", "eos", nil}, // the reading
		{"ホカンコウホ", "eos", nil},
		{"ホカンこうほ", "eos", []string{"ホカンこうほ"}},
		{"補完\uEE08", "eos", nil},
		{"", "eos", nil},
	} {
		url, got := fake(t, map[string]any{"content": tc.content, "stop_type": tc.stop})
		d := New(Params{URL: url, CompleteLength: 6})
		cs, err := d.LookupContext(t.Context(), engine.OkuriNasi, "ほかんこうほ", "次の")
		if err != nil || !slices.Equal(cs, tc.want) {
			t.Errorf("%q: %q %v", tc.content, cs, err)
		}
		if p := (*got)["prompt"]; p != "\uEE02次の\uEE00ホカンコウホ\uEE01" {
			t.Errorf("prompt %q", p)
		}
		es, err := d.CompleteContext(t.Context(), "ほかんこうほ", "")
		if err != nil || len(es) != len(tc.want) || (len(es) == 1 && !slices.Equal(es[0].Candidates, tc.want)) {
			t.Errorf("%q: completed %v %v", tc.content, es, err)
		}
		*got = nil
		if es, _ := d.CompleteContext(t.Context(), "ほかん", ""); es != nil || *got != nil {
			t.Errorf("a short reading: %v", es)
		}
		if cs, _ := d.Lookup(t.Context(), engine.OkuriAri, "かk"); cs != nil || *got != nil {
			t.Errorf("with okurigana: %v", cs)
		}
	}
}

func TestPrompt(t *testing.T) {
	url, got := fake(t, map[string]any{"content": "漢字", "stop_type": "eos"})
	d := New(Params{URL: url, Prompt: func(reading, before string) string { return before + "|" + reading }})
	if cs, err := d.LookupContext(t.Context(), engine.OkuriNasi, "かんじ", "前の"); err != nil || len(cs) != 1 {
		t.Errorf("lookup: %q %v", cs, err)
	}
	if p := (*got)["prompt"]; p != "前の|かんじ" {
		t.Errorf("prompt %q", p)
	}
	if got := Zenz("ゔぁーゞ", ""); got != "\uEE00ヴァーゞ\uEE01" {
		t.Errorf("Zenz: %q", got)
	}
}

func TestError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	d := New(Params{URL: srv.URL})
	if _, err := d.RankCandidates(t.Context(), engine.OkuriNasi, "しこう", "", "", []string{"思考", "施行"}); err == nil || !strings.HasPrefix(err.Error(), "llama ") {
		t.Errorf("rank: %v", err)
	}
	if _, err := d.Lookup(t.Context(), engine.OkuriNasi, "しこう"); err == nil {
		t.Error("lookup: no error")
	}
}

func TestRankReadings(t *testing.T) {
	var asked []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		asked = append(asked, got)
		// The reading, with what comes after it, and the text.
		json.NewEncoder(w).Encode(map[string]any{"completion_probabilities": []any{
			at(prob("イチ", -1)), at(prob("バデ", -float64(len(asked)))), at(prob("\uEE01", -0.5)),
			at(prob("市", -4)), at(prob("場", -8)), at(prob("", -100)),
		}})
	}))
	t.Cleanup(srv.Close)
	d := New(Params{URL: srv.URL})
	scores, err := d.RankReadings(t.Context(), "魚の", "市場", []string{"いちば", "しじょ"}, "で")
	if err != nil || !slices.Equal(scores, []float64{-2.5 - 12*model.TextWeight, -3.5 - 12*model.TextWeight}) {
		t.Errorf("scores %v %v", scores, err)
	}
	if len(asked) != 2 {
		t.Fatalf("asked %d times", len(asked))
	}
	if p, g := asked[0]["prompt"], asked[0]["grammar"]; p != "\uEE02魚の\uEE00" || g != "root ::= \"イチバデ\uEE01市場\"" {
		t.Errorf("prompt %q, grammar %q", p, g)
	}
	// Down: an error, for the order of the dictionaries.
	srv.Close()
	if scores, err := d.RankReadings(t.Context(), "", "市場", []string{"いちば", "しじょう"}, ""); scores != nil || err == nil {
		t.Errorf("down: %v %v", scores, err)
	}
}
