package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// reverseDict is a dictionary file with words of several readings.
func reverseDict(t *testing.T) *Jisyo {
	t.Helper()
	path := filepath.Join(t.TempDir(), "jisyo")
	if err := os.WriteFile(path, []byte(`;; okuri-ari entries.
おこなt /行/
いt /言/行/
かk /書/描/
はなs /話/離/放/
とうこうs /投稿/
うt /打/撃/[っ/撃/]/
;; okuri-nasi entries.
# /#0番/
いちば /市場;note/一場/
かい /貝/会/
さつえい /撮影/
しじょう /史上/市場/試乗/
とう /東/投/
とうこう /投稿/投降/
はなし /話/噺/
ばん /番/板/
>ばん /板/
かくさん /拡散/
`), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewJisyo(path, "")
}

func TestReadingsOf(t *testing.T) {
	l := &library{dicts: []Dictionary{reverseDict(t)}}
	for _, tc := range []struct {
		before, selected, after string
		// The text converted, its okurigana and its readings.
		want string
	}{
		// The one that has it first is first.
		{"この", "市場", "は", "市場  いちば しじょう"},
		{"この", "の市場は", "", "市場  いちば しじょう"},
		// Okurigana, selected or not, and "っ" with the kana after.
		{"字を", "書", "く", "書く く か"},
		{"字を", "書く", "人", "書く く か"},
		{"", "行", "った", "行った った おこな い"},
		// A noun before a particle, or suru.
		{"", "話", "は", "話  はなし"},
		{"", "話", "した", "話し し はな"},
		{"", "投稿", "した", "投稿  とうこう"},
		// Words together, and with kana between.
		{"", "拡散板", "を", "拡散板  かくさんばん"},
		{"", "市場の話", "", "市場の話  いちばのはなし しじょうのはなし"},
		// No reading is known.
		{"", "鵺", "", ""},
		{"", "abc", "", ""},
		{"", "の", "", ""},
		{"", strings.Repeat("話", maxReverseText+1), "", ""},
	} {
		line := tc.before + tc.selected + tc.after
		r, ok := l.readingsOf(t.Context(), line, len(tc.before), len(tc.before+tc.selected))
		got := ""
		if ok {
			got = line[r.start:r.end] + " " + r.okuri + " " + strings.Join(r.readings, " ")
		}
		if got != tc.want {
			t.Errorf("%s[%s]%s: %q, want %q", tc.before, tc.selected, tc.after, got, tc.want)
		}
	}
}

func TestWordAt(t *testing.T) {
	l := &library{dicts: []Dictionary{reverseDict(t)}}
	for _, tc := range []struct{ before, line, want string }{
		{"この", "この市場投稿は", "市場"},
		{"この市場投", "この市場投稿は", "投稿"},
		{"この", "この鵺は", "鵺"},
		{"", "この市場", ""},
		{"この市場", "この市場", ""},
	} {
		start, end, ok := l.wordAt(t.Context(), tc.line, len(tc.before))
		if got := tc.line[start:end]; got != tc.want || ok != (tc.want != "") {
			t.Errorf("%q at %d: %q %v, want %q", tc.line, len(tc.before), got, ok, tc.want)
		}
	}
}

func TestReconvertText(t *testing.T) {
	s := newSim(t, Config{Dictionaries: []Dictionary{reverseDict(t)}, TypoCorrection: true})
	s.line = "この市場は"
	if kind := s.reselect("市場"); kind != "text" || s.preedit() != "▼一場" {
		t.Fatalf("text: %s %q", kind, s.preedit())
	}
	if !slices.Equal(s.res.Popup, []string{"→いちば"}) {
		t.Errorf("reading: %q", s.res.Popup)
	}
	// Of the other reading, learned for it, and no typo fixed.
	s.typ("  ")
	if s.preedit() != "▼史上" || !slices.Equal(s.res.Popup, []string{"→しじょう"}) {
		t.Errorf("another: %q %q", s.preedit(), s.res.Popup)
	}
	s.typ("<c-j>")
	if got := s.line + s.after; got != "この史上は" {
		t.Errorf("confirmed: %q", got)
	}
	if cs, _ := s.p.lib.user.Lookup(t.Context(), OkuriNasi, "しじょう"); len(cs) != 1 || cs[0] != "史上" {
		t.Errorf("learned: %q", cs)
	}
	if _, ok := s.p.lib.typoFixes.find("いちば"); ok {
		t.Error("a typo was learned")
	}

	// Okurigana; back to the reading of the candidate shown.
	s = newSim(t, Config{Dictionaries: []Dictionary{reverseDict(t)}})
	s.line = "会に行った"
	if kind := s.reselect("行"); kind != "text" || s.preedit() != "▼言った" {
		t.Fatalf("okuri: %s %q", kind, s.preedit())
	}
	s.typ("<c-h>")
	if s.preedit() != "▽い*った" {
		t.Errorf("back to the reading: %q", s.preedit())
	}

	// Without candidates, registered.
	s = newSim(t, Config{Dictionaries: []Dictionary{reverseDict(t)}})
	s.register = func(string) string { return "拡散盤" }
	s.line = "拡散板を"
	s.reselect("拡散板")
	if got := s.line + s.after; got != "拡散盤を" {
		t.Errorf("registered: %q", got)
	}
	if cs, _ := s.p.lib.user.Lookup(t.Context(), OkuriNasi, "かくさんばん"); len(cs) != 1 {
		t.Errorf("registered: %q", cs)
	}
}

// readingRanker scores readings by scores, and keeps what it was asked.
type readingRanker struct {
	memDict
	scores map[string]float64
	asked  *string
}

func (r readingRanker) RankReadings(_ context.Context, before, text string, readings []string, after string) ([]float64, error) {
	*r.asked = fmt.Sprintf("%s[%s]%s %v", before, text, after, readings)
	if r.scores == nil {
		return nil, errors.New("down")
	}
	var out []float64
	for _, reading := range readings {
		out = append(out, r.scores[reading])
	}
	return out, nil
}

func TestReconvertTextByContext(t *testing.T) {
	for _, tc := range []struct {
		name, line, text string
		scores           map[string]float64
		want, asked      string
	}{
		{"another reading", "株の市場は会", "市場", map[string]float64{"いちば": -9, "しじょう": -5}, "▼史上",
			"株の[市場]はかい [いちば しじょう]"},
		// Not surer than the order of the dictionaries.
		{"about as likely", "この市場、会", "市場", map[string]float64{"いちば": -6, "しじょう": -5}, "▼一場",
			"この[市場] [いちば しじょう]"},
		{"okurigana", "会を行った", "行", map[string]float64{"おこなった": -9, "いった": -1}, "▼言った",
			"会を[行った] [おこなった いった]"},
		{"down", "この市場", "市場", nil, "▼一場", "この[市場] [いちば しじょう]"},
		// One reading: nothing to ask.
		{"one reading", "この投稿", "投稿", map[string]float64{}, "▼投降", ""},
	} {
		asked := ""
		s := newSim(t, Config{Dictionaries: []Dictionary{
			reverseDict(t), Fallback(readingRanker{scores: tc.scores, asked: &asked})}})
		s.line = tc.line
		s.reselect(tc.text)
		if s.preedit() != tc.want || asked != tc.asked {
			t.Errorf("%s: %q, asked %q", tc.name, s.preedit(), asked)
		}
	}
}
