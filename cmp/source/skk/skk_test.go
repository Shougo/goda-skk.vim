package skk

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Shougo/goda-cmp.vim/cmp"

	"github.com/Shougo/goda-skk.vim/cmp/source/internal/sourcetest"
	"github.com/Shougo/goda-skk.vim/engine"
)

func TestSource(t *testing.T) {
	e := sourcetest.New(t)
	s := New(e.P, Params{})
	if s.Name() != "skk" {
		t.Errorf("name: %s", s.Name())
	}
	e.Line = "x"
	e.Type("Kan")
	g := e.Gather(s)
	if got := sourcetest.Words(g); !slices.Equal(got, []string{"考え", "漢字", "感じ"}) || g.Start != 1 || !g.Incomplete {
		t.Errorf("gather: %v %+v", got, g)
	}
	if it := g.Items[2]; it.Info != "feeling" || it.FilterText != "▽かn" {
		t.Errorf("item: %+v", it)
	}
	// Not the line the reading is in.
	line := e.Line
	e.Line = "y"
	if g := e.Gather(s); len(g.Items) > 0 {
		t.Errorf("another line: %+v", g)
	}
	e.Line = line

	// Accepted: learned, and the reading is gone.
	e.Accept(s, g.Items[1], "x漢字")
	if !slices.Contains(e.Calls, "goda_skk#_complete_done") {
		t.Errorf("calls: %v", e.Calls)
	}
	if _, ok := e.P.Reading(); ok {
		t.Errorf("a reading after the completion")
	}
	e.Type("Kan")
	if got := sourcetest.Words(e.Gather(s)); got[0] != "漢字" {
		t.Errorf("learned: %v", got)
	}
	// Nothing for a reading without candidates.
	e.Key("cancel")
	e.Type("Okuri")
	if got := sourcetest.Words(e.Gather(s)); len(got) != 0 {
		t.Errorf("おくり: %v", got)
	}
}

func TestShowReading(t *testing.T) {
	e := sourcetest.New(t)
	s := New(e.P, Params{})
	e.Type("Kan")
	// Not by default: the menu is the mark of the source.
	if got := sourcetest.Menus(e.Gather(s)); !slices.Equal(got, []string{"", "", ""}) {
		t.Errorf("menus by default: %q", got)
	}
	r := e.WithParams(s, cmp.Params{"showReading": true})
	g := e.Gather(r)
	if got := sourcetest.Menus(g); !slices.Equal(got, []string{"かんがえ", "かんじ", "かんじ"}) {
		t.Errorf("menus: %q (%v)", got, sourcetest.Words(g))
	}
	// The source it was made from does not change.
	if got := sourcetest.Menus(e.Gather(s)); !slices.Equal(got, []string{"", "", ""}) {
		t.Errorf("menus of the source: %q", got)
	}
	if _, err := s.(cmp.Configurable).WithParams(cmp.Params{"showReadings": true}); err == nil {
		t.Errorf("no error for an unknown parameter")
	}
}

func TestOkuri(t *testing.T) {
	e := sourcetest.New(t)
	s := e.WithParams(New(e.P, Params{}), cmp.Params{"okuri": true, "showReading": true})
	e.Type("Okuri")
	g := e.Gather(s)
	if got := sourcetest.Words(g); !slices.Equal(got, []string{"送り", "贈り"}) {
		t.Errorf("words: %v", got)
	}
	if got := sourcetest.Menus(g); !slices.Equal(got, []string{"おく*り", "おく*り"}) {
		t.Errorf("menus: %q", got)
	}
	// Learned with okurigana.
	e.Accept(s, g.Items[1], "贈り")
	e.Type("Okuri")
	if got := sourcetest.Words(e.Gather(s)); !slices.Equal(got, []string{"贈り", "送り"}) {
		t.Errorf("learned: %v", got)
	}
	// Those without okurigana as before.
	e.Key("cancel")
	e.Type("Kan")
	if got := sourcetest.Words(e.Gather(s)); !slices.Equal(got, []string{"考え", "漢字", "感じ"}) {
		t.Errorf("without okurigana: %v", got)
	}
}

// Pinned ★ and demoted ↓ before the word, which is inserted as it is.
func TestOrderMark(t *testing.T) {
	e := sourcetest.New(t)
	if err := os.WriteFile(filepath.Join(e.Dir, "user.order"), []byte(
		`{"type":"okurinasi","reading":"かんじ","word":"感じ","order":"pin"}`+"\n"+
			`{"type":"okurinasi","reading":"かんじ","word":"漢字","order":"demote"}`+"\n"+
			`{"type":"okuriari","reading":"おくr","word":"贈","order":"pin"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := e.WithParams(New(e.P, Params{}), cmp.Params{"okuri": true})
	e.Type("Kan")
	g := e.Gather(s)
	var got []string
	for _, it := range g.Items {
		got = append(got, it.Word+"|"+it.Abbr)
	}
	if want := []string{"考え|", "感じ|★感じ", "漢字|↓漢字"}; !slices.Equal(got, want) {
		t.Errorf("items: %q, want %q", got, want)
	}
	e.Key("cancel")
	e.Type("Okuri")
	got = got[:0]
	for _, it := range e.Gather(s).Items {
		got = append(got, it.Word+"|"+it.Abbr)
	}
	if want := []string{"贈り|★贈り", "送り|"}; !slices.Equal(got, want) {
		t.Errorf("items with okurigana: %q, want %q", got, want)
	}
}

// The key functions pin and demote act on the item selected, of a reading
// with okurigana or not; not on one selected for another reading.
func TestSelect(t *testing.T) {
	e := sourcetest.NewWithKeymaps(t, map[string]map[string]string{
		"input": {"<c-p>": "pin", "<c-d>": "demote"},
	})
	s := New(e.P, Params{Okuri: true})
	e.Type("Kan")
	g := e.Gather(s)
	e.Select(s, g, slices.Index(sourcetest.Words(g), "感じ"))
	e.Key("handleKey", "<c-p>")
	e.Selected = -1
	e.Key("cancel")
	e.Type("Okuri")
	g = e.Gather(s)
	e.Select(s, g, slices.Index(sourcetest.Words(g), "送り"))
	e.Key("handleKey", "<c-d>")
	g = e.Gather(s)
	// Another reading: 送り is not selected.
	e.Selected = -1
	e.Key("cancel")
	e.Type("Kan")
	e.Selected = 0
	e.Key("handleKey", "<c-p>")
	b, err := os.ReadFile(filepath.Join(e.Dir, "user.order"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"okuriari","reading":"おくr","word":"送","order":"demote"}` + "\n" +
		`{"type":"okurinasi","reading":"かんじ","word":"感じ","order":"pin"}` + "\n"
	if string(b) != want {
		t.Errorf("order file:\n%s\nwant\n%s", b, want)
	}
	if got := sourcetest.Words(g); len(got) == 0 || got[len(got)-1] != "送り" {
		t.Errorf("items after demote: %q", got)
	}
}

// The params of New, under the source params.
func TestNewParams(t *testing.T) {
	v, err := New(nil, Params{ShowReading: true}).(source).WithParams(cmp.Params{"okuri": true})
	if err != nil {
		t.Fatal(err)
	}
	if p := v.(source).params; !p.ShowReading || !p.Okuri {
		t.Errorf("params %+v", p)
	}
}

func TestTypo(t *testing.T) {
	e := sourcetest.New(t)
	s := e.WithParams(New(e.P, Params{}), cmp.Params{"typo": true})
	// "kanji" with a neighbor key: no reading starts with かんき.
	e.Line = "x"
	e.Type("Kanki")
	g := e.Gather(s)
	if got, menus := sourcetest.Words(g), sourcetest.Menus(g); !slices.Equal(got, []string{"漢字", "感じ", "かんじ"}) ||
		!slices.Equal(menus, []string{"→かんじ", "→かんじ", "→かんじ"}) {
		t.Errorf("gather: %v %q", got, menus)
	}
	// The reading in hiragana is not learned; a candidate is, for the
	// reading corrected.
	e.Accept(s, g.Items[2], "xかんじ")
	e.Type("Kan")
	if got := sourcetest.Words(e.Gather(s)); !slices.Equal(got, []string{"考え", "漢字", "感じ"}) {
		t.Errorf("after the reading: %v", got)
	}
	e.Key("cancel")
	e.Line = "x"
	e.Type("Kanki")
	e.Accept(s, e.Gather(s).Items[1], "x感じ")
	e.Type("Kan")
	if got := sourcetest.Words(e.Gather(s)); got[0] != "感じ" {
		t.Errorf("learned: %v", got)
	}
	e.Key("cancel")

	// Not while a reading starts with it, nor with romaji not yet kana,
	// nor without the parameter.
	for _, keys := range []string{"Kanga", "Kank"} {
		e.Line = "x"
		e.Type(keys)
		for _, it := range e.Gather(s).Items {
			if it.Menu != "" {
				t.Errorf("%s: %+v", keys, it)
			}
		}
		e.Key("cancel")
	}
	e.Line = "x"
	e.Type("Kanki")
	if got := sourcetest.Words(e.Gather(New(e.P, Params{}))); len(got) != 0 {
		t.Errorf("without typo: %v", got)
	}
}

// server completes any reading, as dictionary/karukan does.
type server struct{}

func (server) Lookup(context.Context, engine.HenkanType, string) ([]string, error) { return nil, nil }
func (server) Complete(context.Context, string) ([]engine.Entry, error)            { return nil, nil }
func (server) CompleteContext(_ context.Context, reading, _ string) ([]engine.Entry, error) {
	return []engine.Entry{{Word: reading, Candidates: []string{reading + "!", reading + "?"}}}, nil
}

func TestTypoServer(t *testing.T) {
	for _, tc := range []struct {
		length int
		want   []string
	}{
		// A short reading a key off: the corrections first.
		{5, []string{"漢字", "感じ", "かんじ", "かんき!", "かんき?"}},
		{3, []string{"漢字", "感じ", "かんじ", "かんき!", "かんき?"}},
		// A longer one: after the first item of the server.
		{2, []string{"かんき!", "漢字", "感じ", "かんじ", "かんき?"}},
		{0, []string{"かんき!", "漢字", "感じ", "かんじ", "かんき?"}},
	} {
		e := sourcetest.NewWithConfig(t, engine.Config{Dictionaries: []engine.Dictionary{server{}}, TypoFirstLength: new(tc.length)})
		s := New(e.P, Params{Typo: true})
		e.Line = "x"
		e.Type("Kanki")
		g := e.Gather(s)
		if got := sourcetest.Words(g); !slices.Equal(got, tc.want) {
			t.Errorf("TypoFirstLength %d: %v %q", tc.length, got, sourcetest.Menus(g))
		}
	}
}

// A candidate of a typo corrected chosen is learned as one confirmed in a
// conversion: chosen 3 times, it comes first when converted.
func TestTypoDone(t *testing.T) {
	e := sourcetest.NewWithConfig(t, engine.Config{TypoCorrection: true})
	s := New(e.P, Params{Typo: true})
	for range 3 {
		e.Line = "x"
		e.Type("Kanki")
		g := e.Gather(s)
		i := slices.Index(sourcetest.Words(g), "感じ")
		e.Accept(s, g.Items[i], "x感じ")
	}
	e.Type("Kanki ")
	if !strings.HasSuffix(e.Line, "感じ") {
		t.Errorf("converted: %q", e.Line)
	}
	b, err := os.ReadFile(filepath.Join(e.Dir, "user.typo"))
	if err != nil || !strings.Contains(string(b), `"count":3`) {
		t.Errorf("file %q %v", b, err)
	}
}

// The fix learned comes first among the corrections, and first of all once
// chosen 3 times.
func TestTypoOrder(t *testing.T) {
	e := sourcetest.NewWithConfig(t, engine.Config{TypoCorrection: true, Dictionaries: []engine.Dictionary{server{}}, TypoFirstLength: new(0)})
	s := New(e.P, Params{Typo: true})
	gather := func() []string {
		e.Line = "x"
		e.Type("Kanki")
		return sourcetest.Words(e.Gather(s))
	}
	want := [][]string{
		{"かんき!", "漢字", "感じ", "かんじ", "かんき?"},
		{"かんき!", "感じ", "漢字", "かんじ", "かんき?"},
		{"かんき!", "感じ", "漢字", "かんじ", "かんき?"},
		{"感じ", "漢字", "かんじ", "かんき!", "かんき?"},
	}
	for n, w := range want {
		got := gather()
		if !slices.Equal(got, w) {
			t.Errorf("chosen %d times: %v", n, got)
		}
		g := e.Gather(s)
		e.Accept(s, g.Items[slices.Index(got, "感じ")], "x感じ")
	}
	// The reading itself chosen: after the first again.
	got := gather()
	e.Accept(s, e.Gather(s).Items[slices.Index(got, "かんき!")], "xかんき!")
	if got := gather(); got[0] != "かんき!" || got[1] != "感じ" {
		t.Errorf("weakened: %v", got)
	}
}

// A reading only the user dictionary has (a typo converted to katakana,
// learned with RegisterConvertResult) gets the corrections too, after what
// it learned.
func TestTypoLearnedReading(t *testing.T) {
	e := sourcetest.NewWithConfig(t, engine.Config{RegisterConvertResult: true, Dictionaries: []engine.Dictionary{engine.Fallback(engine.NoLearn(server{}))}})
	s := New(e.P, Params{Typo: true, Okuri: true})
	e.Line = "x"
	e.Type("Kanki")
	e.Type("q")
	if e.Line != "xカンキ" {
		t.Fatalf("katakana: %q", e.Line)
	}
	e.Line = "x"
	e.Type("Kanki")
	g := e.Gather(s)
	if got := sourcetest.Words(g); !slices.Equal(got, []string{"カンキ", "漢字", "感じ", "かんじ"}) {
		t.Errorf("gather: %v %q", got, sourcetest.Menus(g))
	}
}
