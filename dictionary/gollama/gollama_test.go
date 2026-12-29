package gollama

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	llama "github.com/goccy/go-llama"

	"github.com/Shougo/goda-skk.vim/dictionary/internal/model"
	"github.com/Shougo/goda-skk.vim/engine"
)

// fake is a model whose tokens are the characters, but for "</s>".
type fake struct {
	probs  map[string]float64 // by text, 0 for those not there
	result llama.Result

	prompts []string
	scored  [][]string
	closed  bool
}

func (f *fake) Tokenize(text string, _, _ bool) (tokens []int32, _ error) {
	text, end := strings.CutSuffix(text, "</s>")
	for _, r := range text {
		tokens = append(tokens, r)
	}
	if end {
		tokens = append(tokens, 3)
	}
	return tokens, nil
}

func (f *fake) TokenToPiece(token int32, _ bool) (string, error) {
	if token == 'ぬ' {
		return "\xe3", nil // a part of a character
	}
	return string(token), nil
}

func (f *fake) Generate(prompt string, _ llama.Params) (llama.Result, error) {
	f.prompts = append(f.prompts, prompt)
	return f.result, nil
}

func (f *fake) ScoreChoices(texts []string) ([]llama.ScoreResult, error) {
	f.scored = append(f.scored, texts)
	out := make([]llama.ScoreResult, len(texts))
	for i, t := range texts {
		out[i].NLL = -f.probs[t]
	}
	return out, nil
}

func (f *fake) Interrupt() error { return nil }

func (f *fake) Close() error { f.closed = true; return nil }

func newFake(p Params, f *fake) *Dictionary {
	d := New(p)
	d.loaded.Store(&loaded{engine: f, model: f, ctx: f, end: "</s>", ranks: true})
	return d
}

func TestRankCandidates(t *testing.T) {
	f := &fake{probs: map[string]float64{"書く</s>": -2, "描く</s>": -0.5}}
	d := newFake(Params{}, f)
	got, err := d.RankCandidates(t.Context(), engine.OkuriAri, "かk", "く", "a \uEE00漫画を", []string{"書", "a\nb", "描", ""})
	if want := []engine.Ranked{{Candidate: "描", Score: -0.5}, {Candidate: "書", Score: -2}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("ranked %v %v, want %v", got, err, want)
	}
	if want := []string{"\uEE02a\u3000漫画を\uEE00カク\uEE01"}; !slices.Equal(f.prompts, want) {
		t.Errorf("prompts %q, want %q", f.prompts, want)
	}
	// Not asked: the okurigana unknown, a number, no candidates.
	f.prompts = nil
	for _, tc := range []struct {
		typ  engine.HenkanType
		word string
		cs   []string
	}{
		{engine.OkuriAri, "かk", []string{"書", "描"}},
		{engine.OkuriNasi, "#かい", []string{"#1回"}},
		{engine.OkuriNasi, "かい", nil},
	} {
		if got, err := d.RankCandidates(t.Context(), tc.typ, tc.word, "", "", tc.cs); got != nil || err != nil || f.prompts != nil {
			t.Errorf("%s: %v %v, asked %q", tc.word, got, err, f.prompts)
		}
	}
}

func TestRankManyCandidates(t *testing.T) {
	// 0会 to 9会 are unlikely from the first character, as b会 is not, and
	// ぬ会, whose first token is not a text, is scored whole.
	f := &fake{probs: map[string]float64{"a会</s>": -1, "a回</s>": -2, "b": -3, "b会</s>": -3.5, "ぬ会</s>": -4}}
	cs := []string{"b会", "ぬ会"}
	for _, c := range "0123456789" {
		cs = append(cs, string(c)+"会")
		f.probs[string(c)] = -10 - float64(c-'0')
		f.probs[string(c)+"会</s>"] = -100
	}
	cs = append(cs, "a会", "a回")
	d := newFake(Params{}, f)
	got, err := d.RankCandidates(t.Context(), engine.OkuriNasi, "かい", "", "", cs)
	if err != nil || len(got) != len(cs) {
		t.Fatalf("ranked %v %v", got, err)
	}
	for i, want := range []engine.Ranked{{Candidate: "a会", Score: -1}, {Candidate: "a回", Score: -2}, {Candidate: "b会", Score: -3.5}, {Candidate: "ぬ会", Score: -4}} {
		if got[i] != want {
			t.Errorf("%d: %v, want %v", i, got[i], want)
		}
	}
	// The first tokens, then the most likely ones whole, and no others.
	if len(f.scored) != 2 || len(f.scored[0]) != len(cs) || len(f.scored[1]) != fewTexts {
		t.Errorf("scored %q", f.scored)
	}
}

func TestRankReadings(t *testing.T) {
	f := &fake{probs: map[string]float64{
		"イチバデ\uEE01": -3, "イチバデ\uEE01市場": -7,
		"シジョウデ\uEE01": -5, "シジョウデ\uEE01市場": -6,
	}}
	d := newFake(Params{}, f)
	got, err := d.RankReadings(t.Context(), "魚の", "市場", []string{"いちば", "しじょう"}, "で")
	if want := []float64{-3 - 4*model.TextWeight, -5 - 1*model.TextWeight}; err != nil || !slices.Equal(got, want) {
		t.Errorf("scores %v %v, want %v", got, err, want)
	}
	if want := []string{"\uEE02魚の\uEE00"}; !slices.Equal(f.prompts, want) {
		t.Errorf("prompts %q, want %q", f.prompts, want)
	}
}

func TestLookup(t *testing.T) {
	for _, tc := range []struct {
		text   string
		reason llama.StopReason
		want   []string
	}{
		{"補完候補", llama.StopEOS, []string{"補完候補"}},
		{"補完補完補完", llama.StopLength, nil},
		{"補完", llama.StopInterrupted, nil},
		{"ほかんこうほ", llama.StopEOS, nil}, // the reading
		{"ホカンコウホ", llama.StopEOS, nil},
		{"ホカンこうほ", llama.StopEOS, []string{"ホカンこうほ"}},
		{"補完\uEE08", llama.StopEOS, nil},
		{"", llama.StopEOS, nil},
	} {
		f := &fake{result: llama.Result{Text: tc.text, Reason: tc.reason}}
		d := newFake(Params{CompleteLength: 6, ContextLength: new(1)}, f)
		cs, err := d.LookupContext(t.Context(), engine.OkuriNasi, "ほかんこうほ", "次の")
		if err != nil || !slices.Equal(cs, tc.want) {
			t.Errorf("%q: %q %v", tc.text, cs, err)
		}
		if f.prompts[0] != "\uEE02の\uEE00ホカンコウホ\uEE01" {
			t.Errorf("prompt %q", f.prompts[0])
		}
		es, err := d.CompleteContext(t.Context(), "ほかんこうほ", "")
		if err != nil || len(es) != len(tc.want) {
			t.Errorf("%q: completed %v %v", tc.text, es, err)
		}
		f.prompts = nil
		if es, _ := d.CompleteContext(t.Context(), "ほかん", ""); es != nil || f.prompts != nil {
			t.Errorf("a short reading: %v", es)
		}
		if cs, _ := d.Lookup(t.Context(), engine.OkuriAri, "かk"); cs != nil || f.prompts != nil {
			t.Errorf("with okurigana: %v", cs)
		}
	}
}

func TestNotReady(t *testing.T) {
	ask := func(d *Dictionary) {
		t.Helper()
		if r, err := d.RankCandidates(t.Context(), engine.OkuriNasi, "かい", "", "", []string{"会", "回"}); r != nil || err != nil {
			t.Errorf("ranked %v %v", r, err)
		}
		if cs, err := d.Lookup(t.Context(), engine.OkuriNasi, "かい"); cs != nil || err != nil {
			t.Errorf("converted %v %v", cs, err)
		}
		if s, err := d.RankReadings(t.Context(), "", "市場", []string{"いちば", "しじょう"}, ""); s != nil || err != nil {
			t.Errorf("readings %v %v", s, err)
		}
	}
	ask(New(Params{})) // not read yet
	f := &fake{result: llama.Result{Text: "回", Reason: llama.StopEOS}}
	d := newFake(Params{Timeout: 10 * time.Millisecond}, f)
	d.busy <- struct{}{} // another request
	ask(d)
	<-d.busy
	if err := d.Close(); err != nil || !f.closed {
		t.Errorf("close: %v", err)
	}
	ask(d)
	if err := d.Close(); err != nil {
		t.Errorf("close again: %v", err)
	}
}

func TestInitError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "none.gguf")
	err := New(Params{Model: path}).Init(t.Context())
	want := "none.gguf"
	if !vectorized {
		want = "GOAMD64=v3"
	}
	if err == nil || !strings.HasPrefix(err.Error(), "gollama: ") || !strings.Contains(err.Error(), want) {
		t.Errorf("no file: %v", err)
	}
	if !vectorized {
		return
	}
	if err := os.WriteFile(path, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := New(Params{Model: path}).Init(t.Context()); err == nil || !strings.Contains(err.Error(), "not a GGUF file") {
		t.Errorf("another file: %v", err)
	}
}

// TestReal runs the model GODA_SKK_GGUF, zenz-v3.1-small.
func TestReal(t *testing.T) {
	path := os.Getenv("GODA_SKK_GGUF")
	if path == "" {
		t.Skip("GODA_SKK_GGUF is not set")
	}
	d := New(Params{Model: path, Timeout: time.Minute})
	if err := d.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, tc := range []struct {
		typ                 engine.HenkanType
		word, okuri, before string
		cands               []string
		want                string
	}{
		{engine.OkuriNasi, "しこう", "", "法律を", []string{"思考", "嗜好", "施行"}, "施行"},
		{engine.OkuriNasi, "きかん", "", "夏休みの", []string{"機関", "器官", "期間"}, "期間"},
		{engine.OkuriAri, "かk", "く", "漫画を", []string{"書", "描"}, "描"},
	} {
		got, err := d.RankCandidates(t.Context(), tc.typ, tc.word, tc.okuri, tc.before, tc.cands)
		if err != nil || len(got) != len(tc.cands) || got[0].Candidate != tc.want {
			t.Errorf("%s + %s: %v %v, want %s first", tc.before, tc.word, got, err, tc.want)
		}
		for _, r := range got {
			if r.Score >= 0 || math.IsNaN(r.Score) {
				t.Errorf("%s: %v", tc.word, r)
			}
		}
	}
	for before, want := range map[string]int{"魚の": 0, "株式": 1} {
		got, err := d.RankReadings(t.Context(), before, "市場", []string{"いちば", "しじょう"}, "")
		if err != nil || len(got) != 2 || got[want] < got[1-want] {
			t.Errorf("%s市場: %v %v", before, got, err)
		}
	}
	if cs, err := d.LookupContext(t.Context(), engine.OkuriNasi, "かなかんじへんかん", ""); err != nil || !slices.Equal(cs, []string{"かな漢字変換"}) {
		t.Errorf("converted %v %v", cs, err)
	}
}
