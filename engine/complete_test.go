package engine

import (
	"context"
	"slices"
	"testing"
)

func TestComplete(t *testing.T) {
	s := newSim(t, Config{})
	ctx := context.Background()
	if _, ok := s.p.Reading(); ok {
		t.Errorf("a reading before typing one")
	}
	s.typ("Ka")
	r, ok := s.p.Reading()
	if !ok || r.PreEdit != "▽か" || r.Kana != "か" || r.Feed != "" || r.VimMode != "i" {
		t.Errorf("reading: %+v %v", r, ok)
	}
	words := func(cs []Completion) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.Candidate)
		}
		return out
	}
	got := words(s.p.Complete(ctx, r))
	want := []string{"漢字", "感じ", "幹事", "監事", "完治", "寛治", "莞爾", "冠辞", "環時"}
	if !slices.Equal(got, want) {
		t.Errorf("complete: %v", got)
	}
	// The kana the feed goes on with.
	s.typ("<c-g>Hen")
	r, _ = s.p.Reading()
	if r.Kana != "へ" || r.Feed != "n" {
		t.Errorf("reading: %+v", r)
	}
	if got := words(s.p.Complete(ctx, r)); !slices.Equal(got, []string{"変換", "返還"}) {
		t.Errorf("complete with a feed: %v", got)
	}
	// What was learned comes first.
	s.typ("<c-g>Kanji     a")
	s.typ("Ka")
	r, _ = s.p.Reading()
	if got := words(s.p.Complete(ctx, r)); got[0] != "完治" {
		t.Errorf("learned first: %v", got)
	}
	// Okurigana.
	s.typ("<c-g>Okuri")
	r, _ = s.p.Reading()
	oc := s.p.CompleteOkuri(ctx, r)
	if len(oc) != 1 || oc[0] != (OkuriCompletion{Reading: "おくr", Candidate: "送", Okuri: "り"}) {
		t.Errorf("okuri: %+v", oc)
	}
	// Choosing a candidate: no reading.
	s.typ("<c-g>Kanji ")
	if _, ok := s.p.Reading(); ok {
		t.Errorf("a reading while choosing")
	}
}

func TestCompleteDone(t *testing.T) {
	s := newSim(t, Config{Keymaps: map[string]map[string]string{"input": {"<c-z>": "kakuteiUndo"}}})
	ctx := context.Background()
	s.typ("Kan")
	// The completion replaces the pre-edit, and tells.
	s.line = "感じ"
	s.p.CompleteDone(ctx, s, OkuriNasi, "かんじ", "感じ", "感じ")
	if r, ok := s.p.Reading(); ok {
		t.Errorf("reading after the completion: %+v", r)
	}
	if got := s.p.lib.lookup(ctx, OkuriNasi, "かんじ", nil); got[0] != "感じ" {
		t.Errorf("learned: %v", got)
	}
	// kakuteiUndo takes it back.
	s.typ("<c-z>")
	if s.line != "▼感じ" {
		t.Errorf("undo: %q", s.line)
	}
	s.typ(" <c-j>")
	if s.line != "漢字" {
		t.Errorf("another: %q", s.line)
	}
	// With okurigana.
	s.typ("Oku")
	s.line = "漢字送り"
	s.p.CompleteDone(ctx, s, OkuriAri, "おくr", "送", "送り")
	s.typ("<c-z>")
	if s.line != "漢字▼送り" || s.res.HenkanFeed != "おく" {
		t.Errorf("okuri undo: %q %+v", s.line, s.res)
	}
}

func TestCompleteDoneAfterKey(t *testing.T) {
	s := newSim(t, Config{})
	ctx := context.Background()
	s.typ("Kan")
	// The completion is accepted by typing on: the key is handled before
	// the completion tells.
	s.line = "感じ"
	s.pum = true
	s.typ("d")
	s.pum = false
	s.p.CompleteDone(ctx, s, OkuriNasi, "かんじ", "感じ", "感じ")
	s.typ("esu")
	if s.line != "感じです" {
		t.Errorf("typing on: %q", s.line)
	}
	if got := s.p.lib.lookup(ctx, OkuriNasi, "かんじ", nil); got[0] != "感じ" {
		t.Errorf("learned: %v", got)
	}
	// Typing on with a new reading.
	s.typ("Kan")
	s.line = "感じです感じ"
	s.pum = true
	s.typ("O")
	s.pum = false
	s.p.CompleteDone(ctx, s, OkuriNasi, "かんじ", "感じ", "感じ")
	s.typ("ku")
	if s.line != "感じです感じ▽おく" {
		t.Errorf("a new reading: %q", s.line)
	}
}

// The completion accepted by typing on is told after the keys wrote
// something: kakuteiUndo still takes it back.
func TestCompleteDoneAfterKeyUndo(t *testing.T) {
	ctx := context.Background()
	for _, keys := range []string{"a", "de", "."} {
		s := newSim(t, Config{Keymaps: map[string]map[string]string{"input": {"<c-z>": "kakuteiUndo"}}})
		s.typ("Kan")
		s.line = "感じ"
		s.pum = true
		s.typ(keys)
		s.pum = false
		s.p.CompleteDone(ctx, s, OkuriNasi, "かんじ", "感じ", "感じ")
		after := s.line[len("感じ"):]
		s.typ("<c-z>")
		if s.line != "▼感じ" || s.after != after {
			t.Errorf("%q: undo: %q|%q", keys, s.line, s.after)
		}
		// Another candidate, and the cursor back after what was typed on.
		s.typ(" <c-j>")
		if s.line != "漢字"+after || s.after != "" {
			t.Errorf("%q: another: %q|%q", keys, s.line, s.after)
		}
	}
}

// EggLikeNewline: <CR> with an item selected has Vim choose it, without
// a new line.
func TestEggLikeNewlineConfirm(t *testing.T) {
	s := newSim(t, Config{EggLikeNewline: true})
	s.typ("Kan")
	s.line = "感じ"
	s.pum, s.selected = true, 0
	s.typ("<cr>")
	s.pum, s.selected = false, -1
	if !s.res.CompletionConfirm || s.res.Keys != "" || s.line != "感じ" || s.preedit() != "" {
		t.Errorf("confirm: %+v %q %q", s.res, s.line, s.preedit())
	}
	// Nothing selected: <CR> as before.
	s.typ("Kan")
	s.pum = true
	s.typ("<cr>")
	s.pum = false
	if s.res.CompletionConfirm || s.line != "感じかん" {
		t.Errorf("not selected: %v %q", s.res.CompletionConfirm, s.line)
	}
}

func TestCompleteDoneAfterKeys(t *testing.T) {
	s := newSim(t, Config{})
	ctx := context.Background()
	s.typ("Kan")
	s.p.Reading()
	s.line = "感じ"
	// Two keys before the completion tells: a reading the completed one
	// starts with.
	s.pum = true
	s.typ("K")
	s.pum = false
	s.typ("a")
	s.p.CompleteDone(ctx, s, OkuriNasi, "かんじ", "感じ", "感じ")
	s.typ("ku")
	if s.line != "感じ▽かく" || s.preedit() != "▽かく" {
		t.Errorf("the reading is lost: %q %q", s.line, s.preedit())
	}
}

// The key typed on has the completion gather again before it tells it was
// done: what the key typed stays (jj after a completion was "jj").
func TestCompleteDoneAfterGather(t *testing.T) {
	s := newSim(t, Config{KanaTable: RomTable.With(Rule{From: "jj", Func: "escape"})})
	ctx := context.Background()
	s.typ("Ni")
	s.p.Reading()
	s.line = "日本"
	s.pum = true
	s.typ("j")
	s.pum = false
	if _, ok := s.p.Reading(); ok {
		t.Error("a reading")
	}
	s.p.CompleteDone(ctx, s, OkuriNasi, "にほん", "日本", "日本")
	s.typ("j")
	if s.line != "日本" || s.res.Phase != "escape" {
		t.Errorf("jj: %q %q", s.line, s.res.Phase)
	}
	// A completion accepted without typing on resets the reading.
	s = newSim(t, Config{})
	s.typ("Ni")
	s.p.Reading()
	s.line = "日本"
	s.p.CompleteDone(ctx, s, OkuriNasi, "にほん", "日本", "日本")
	if got := s.p.c.state.phase(); got != "input" {
		t.Errorf("accepted: %q", got)
	}
}

// <C-g> with an item inserted over the reading cancels the completion: the
// reading stays, to be typed on (#6).
func TestCancelCompletion(t *testing.T) {
	s := newSim(t, Config{})
	s.typ("Kan")
	s.uninserted, s.line = s.line, "感じ"
	s.pum, s.selected = true, 0
	s.typ("<c-g>")
	if !s.res.CompletionCancel || s.res.Keys != "" || s.line != "▽かn" || s.preedit() != "▽かn" {
		t.Errorf("cancel: %+v %q %q", s.res, s.line, s.preedit())
	}
	s.typ("ji ")
	if got := s.preedit(); got != "▼漢字" {
		t.Errorf("on: %q", got)
	}
	s.typ("<c-g><c-g>")

	// Nothing selected: <C-g> cancels the reading, as before.
	s.typ("Kan")
	s.pum = true
	s.typ("<c-g>")
	s.pum = false
	if s.res.CompletionCancel || s.preedit() != "" {
		t.Errorf("not selected: %v %q", s.res.CompletionCancel, s.preedit())
	}
}

func TestCompleteMixed(t *testing.T) {
	s := newSim(t, Config{Dictionaries: []Dictionary{memDict{
		ari: map[string][]string{
			"あたr": {"中", "当"},
			"あt":  {"会"},
		},
		nasi: map[string][]string{
			"あたり":   {"辺り", "当たり"},
			"あたりまえ": {"当たり前"},
		},
	}}})
	ctx := context.Background()
	mixed := func() []string {
		t.Helper()
		r, ok := s.p.Reading()
		if !ok {
			t.Fatal("no reading")
		}
		var out []string
		for _, c := range s.p.CompleteMixed(ctx, r) {
			out = append(out, c.Candidate+c.Okuri)
		}
		return out
	}
	s.typ("Atari")
	// The reading typed, the longest stem, the longer readings, the other
	// stems.
	if got, want := mixed(), []string{"辺り", "当たり", "中り", "当り", "当たり前", "会たり"}; !slices.Equal(got, want) {
		t.Errorf("mixed: %v, want %v", got, want)
	}
	// Those learned first, the latest first, whatever they are; those with
	// more than one kana of okurigana after the reading typed.
	s.line = "会たり"
	s.p.CompleteDone(ctx, s, OkuriAri, "あt", "会", "会たり")
	s.typ("Atari")
	s.line = "当たり前"
	s.p.CompleteDone(ctx, s, OkuriNasi, "あたりまえ", "当たり前", "当たり前")
	s.typ("Atari")
	if got, want := mixed(), []string{"当たり前", "辺り", "当たり", "会たり", "中り", "当り"}; !slices.Equal(got, want) {
		t.Errorf("mixed after learning: %v, want %v", got, want)
	}
	// Romaji not yet kana: none with okurigana.
	s.typ("<c-g>At")
	if got, want := mixed(), []string{"当たり前", "辺り", "当たり"}; !slices.Equal(got, want) {
		t.Errorf("mixed with a feed: %v, want %v", got, want)
	}
}

// Of those learned, those with more than one kana of okurigana come after
// the others, whichever was learned last.
func TestCompleteMixedLearnedLongOkuri(t *testing.T) {
	s := newSim(t, Config{Dictionaries: []Dictionary{memDict{
		ari: map[string][]string{
			"きk":  {"聞"},
			"きくs": {"掬"},
		},
		nasi: map[string][]string{
			"きくすいどう":  {"菊水堂"},
			"きくすいどおり": {"菊水通"},
		},
	}}})
	ctx := context.Background()
	mixed := func() []string {
		t.Helper()
		r, ok := s.p.Reading()
		if !ok {
			t.Fatal("no reading")
		}
		var out []string
		for _, c := range s.p.CompleteMixed(ctx, r) {
			out = append(out, c.Candidate+c.Okuri)
		}
		return out
	}
	s.typ("Kikusuidou")
	s.line = "菊水堂"
	s.p.CompleteDone(ctx, s, OkuriNasi, "きくすいどう", "菊水堂", "菊水堂")
	s.typ("Kiku")
	s.line = "聞く"
	s.p.CompleteDone(ctx, s, OkuriAri, "きk", "聞", "聞く")
	s.typ("Kikusuido")
	if got, want := mixed(), []string{"菊水堂", "聞くすいど", "菊水通", "掬すいど"}; !slices.Equal(got, want) {
		t.Errorf("mixed: %v, want %v", got, want)
	}
	// With one kana of okurigana, the latest first as before.
	s.typ("<c-g>Kiku")
	if got := mixed(); len(got) == 0 || got[0] != "聞く" {
		t.Errorf("mixed of きく: %v, want 聞く first", got)
	}
}

// The rest of a phrase is no okurigana: those with more than
// MaxCompleteOkuriLength kana of it are left out, learned or not.
func TestMaxCompleteOkuriLength(t *testing.T) {
	dict := memDict{ari: map[string][]string{
		"こn":  {"込", "混"},
		"かi":  {"書"},
		"たべr": {"食"},
	}}
	for _, tc := range []struct {
		max  *int
		kana string
		want []string
	}{
		{nil, "こんごやりたいことがあれば", nil},
		{nil, "かいてみた", []string{"書いてみた"}},
		{nil, "かいてみたい", nil},
		{nil, "たべられた", []string{"食られた"}},
		{new(1), "かい", []string{"書い"}},
		{new(1), "かいた", nil},
		{new(0), "こんごやりたいことがあれば", []string{"混んごやりたいことがあれば", "込んごやりたいことがあれば"}},
	} {
		s := newSim(t, Config{Dictionaries: []Dictionary{dict}, MaxCompleteOkuriLength: tc.max})
		s.p.lib.learn(OkuriAri, "こn", "ん", "混")
		r := Reading{Kana: tc.kana}
		var okuri, mixed []string
		for _, c := range s.p.CompleteOkuri(t.Context(), r) {
			okuri = append(okuri, c.Candidate+c.Okuri)
		}
		for _, c := range s.p.CompleteMixed(t.Context(), r) {
			mixed = append(mixed, c.Candidate+c.Okuri)
		}
		if !slices.Equal(okuri, tc.want) || !slices.Equal(mixed, tc.want) {
			t.Errorf("%s: %v, mixed %v, want %v", tc.kana, okuri, mixed, tc.want)
		}
	}
}

func TestSplitReading(t *testing.T) {
	for _, tc := range []struct {
		oc   OkuriCompletion
		want string
	}{
		{OkuriCompletion{Reading: "おくr", Okuri: "り"}, "おく*り"},
		{OkuriCompletion{Reading: "あt", Okuri: "たり"}, "あ*たり"},
		{OkuriCompletion{Reading: "かんじ"}, "かんじ"},
	} {
		if got := tc.oc.SplitReading(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.oc, got, tc.want)
		}
	}
}

// Those learned with more than one kana of okurigana come after the
// candidates of the reading typed: of かいとう, 書いとう (か*いとう, of かi
// learned with 書いた) is no word.
func TestCompleteMixedLearnedLongOkuriAfterTyped(t *testing.T) {
	s := newSim(t, Config{Dictionaries: []Dictionary{memDict{
		ari: map[string][]string{
			"かi": {"書"},
		},
		nasi: map[string][]string{
			"かいとう":   {"回答", "解答", "解凍", "怪盗"},
			"かいとうしゃ": {"回答者"},
		},
	}}})
	ctx := context.Background()
	mixed := func() []string {
		t.Helper()
		r, ok := s.p.Reading()
		if !ok {
			t.Fatal("no reading")
		}
		var out []string
		for _, c := range s.p.CompleteMixed(ctx, r) {
			out = append(out, c.Candidate+c.Okuri)
		}
		return out
	}
	s.typ("Ka")
	s.line = "書いた"
	s.p.CompleteDone(ctx, s, OkuriAri, "かi", "書", "書いた")
	s.typ("Kaitou")
	s.line = "回答"
	s.p.CompleteDone(ctx, s, OkuriNasi, "かいとう", "回答", "回答")
	s.typ("Kaitou")
	if got, want := mixed(), []string{"回答", "解答", "解凍", "怪盗", "書いとう", "回答者"}; !slices.Equal(got, want) {
		t.Errorf("mixed: %v, want %v", got, want)
	}
}

// The completion accepted by typing on tells it was done late, when the
// keys typed on already started a registration.
func TestCompleteDoneRegistering(t *testing.T) {
	s := newSim(t, Config{})
	s.inline = true
	s.pum, s.selected = true, 0
	s.typ("Kan")
	s.line = "漢字"
	s.typ("k")
	s.pum = false
	s.typ("Nai ")
	if s.line != "漢字▼[登録:ない]" {
		t.Fatalf("line %q", s.line)
	}
	s.p.CompleteDone(t.Context(), s, OkuriNasi, "かんじ", "漢字", "漢字")
	if got := s.preedit(); got != "▼[登録:ない]" {
		t.Errorf("pre-edit %q", got)
	}
}
