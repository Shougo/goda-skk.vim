package skkokuri

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Shougo/goda-cmp.vim/cmp"

	"github.com/Shougo/goda-skk.vim/cmp/source/internal/sourcetest"
)

func TestSource(t *testing.T) {
	e := sourcetest.New(t)
	s := New(e.P, Params{})
	if s.Name() != "skkokuri" {
		t.Errorf("name: %s", s.Name())
	}
	e.Type("Okuri")
	g := e.Gather(s)
	if got := sourcetest.Words(g); !slices.Equal(got, []string{"送り", "贈り"}) || g.Start != 0 {
		t.Errorf("gather: %v %+v", got, g)
	}
	// A romaji not yet kana: nothing.
	e.Key("cancel")
	e.Type("Okur")
	if got := sourcetest.Words(e.Gather(s)); len(got) != 0 {
		t.Errorf("with a feed: %v", got)
	}
	e.Type("i")
	e.Accept(s, e.Gather(s).Items[1], "贈り")
	if _, ok := e.P.Reading(); ok {
		t.Errorf("a reading after the completion")
	}
	e.Type("Okuri")
	if got := sourcetest.Words(e.Gather(s)); got[0] != "贈り" {
		t.Errorf("learned: %v", got)
	}
}

func TestShowReading(t *testing.T) {
	e := sourcetest.New(t)
	s := New(e.P, Params{})
	e.Type("Okuri")
	if got := sourcetest.Menus(e.Gather(s)); !slices.Equal(got, []string{"", ""}) {
		t.Errorf("menus by default: %q", got)
	}
	// The reading split as SKK writes it: the stem, "*" and the okurigana.
	r := e.WithParams(s, cmp.Params{"showReading": true})
	if got := sourcetest.Menus(e.Gather(r)); !slices.Equal(got, []string{"おく*り", "おく*り"}) {
		t.Errorf("menus: %q", got)
	}
}

// A candidate pinned is marked ★ before the word.
func TestOrderMark(t *testing.T) {
	e := sourcetest.New(t)
	line := `{"type":"okuriari","reading":"おくr","word":"贈","order":"pin"}` + "\n"
	if err := os.WriteFile(filepath.Join(e.Dir, "user.order"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	e.Type("Okuri")
	var got []string
	for _, it := range e.Gather(New(e.P, Params{})).Items {
		got = append(got, it.Word+"|"+it.Abbr)
	}
	if want := []string{"贈り|★贈り", "送り|"}; !slices.Equal(got, want) {
		t.Errorf("items: %q, want %q", got, want)
	}
}

// The key function pin acts on the item selected.
func TestSelect(t *testing.T) {
	e := sourcetest.NewWithKeymaps(t, map[string]map[string]string{"input": {"<c-p>": "pin"}})
	s := New(e.P, Params{})
	e.Type("Okuri")
	g := e.Gather(s)
	e.Select(s, g, slices.Index(sourcetest.Words(g), "贈り"))
	e.Key("handleKey", "<c-p>")
	b, err := os.ReadFile(filepath.Join(e.Dir, "user.order"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"type":"okuriari","reading":"おくr","word":"贈","order":"pin"}` + "\n"; string(b) != want {
		t.Errorf("order file: %s, want %s", b, want)
	}
}
