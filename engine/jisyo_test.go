package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/japanese"
)

const sampleJisyo = `;; -*- mode: fundamental; coding: euc-jp -*-
;; okuri-ari entries.
おくr /送/贈/
はしr /走/[る/走/]/
;; okuri-nasi entries.
かっこ /[/]/「/
かんじ /漢字/感じ;feeling/
かんじょう /感情/勘定/
がいひ /該非/
がいひ /外皮/外被/該非/
`

func TestParseJisyoLines(t *testing.T) {
	// The order of the lines, for the user dictionary only: a reading on
	// two lines is where it is first.
	j := parseJisyo(sampleJisyo, true)
	if want := []string{"おくr", "はしr"}; !slices.Equal(j.ariLines, want) {
		t.Errorf("ari: %q, want %q", j.ariLines, want)
	}
	if want := []string{"かっこ", "かんじ", "かんじょう", "がいひ"}; !slices.Equal(j.nasiLines, want) {
		t.Errorf("nasi: %q, want %q", j.nasiLines, want)
	}
	if j := parseJisyo(sampleJisyo, false); j.ariLines != nil || j.nasiLines != nil {
		t.Errorf("a dictionary file keeps them: %q %q", j.ariLines, j.nasiLines)
	}
}

func TestParseJisyo(t *testing.T) {
	j := parseJisyo(sampleJisyo, false)
	for _, tc := range []struct {
		typ  HenkanType
		word string
		want []string
	}{
		{OkuriAri, "おくr", []string{"送", "贈"}},
		{OkuriAri, "はしr", []string{"走"}}, // the okuri block is no candidate
		{OkuriNasi, "かっこ", []string{"[", "]", "「"}},
		{OkuriNasi, "かんじ", []string{"漢字", "感じ;feeling"}},
		{OkuriNasi, "ない", nil},
		// On two lines: both, the first's first (#48 of skkeleton.nvim).
		{OkuriNasi, "がいひ", []string{"該非", "外皮", "外被"}},
	} {
		if got := j.lookup(tc.typ, tc.word); !slices.Equal(got, tc.want) {
			t.Errorf("%s %q: %q, want %q", tc.typ, tc.word, got, tc.want)
		}
	}
	var words []string
	for _, e := range j.complete("かんじ") {
		words = append(words, e.Word)
	}
	if !slices.Equal(words, []string{"かんじ", "かんじょう"}) {
		t.Errorf("complete: %q", words)
	}
}

// The readings completed are sorted and once each, the lines of the file
// sorted or not.
func TestJisyoWords(t *testing.T) {
	for _, text := range []string{
		"かい /貝/\nかう /買う/\nかえ /替え/\n",
		"かえ /替え/\nかい /貝/\nかう /買う/\nかい /解/\n",
	} {
		j := parseJisyo(okuriAriMarker+"\nかr /借/\n"+okuriNasiMarker+"\n"+text, false)
		if want := []string{"かい", "かう", "かえ"}; !slices.Equal(j.words, want) {
			t.Errorf("%q: %q, want %q", text, j.words, want)
		}
	}
}

func TestJisyoEncodings(t *testing.T) {
	dir := t.TempDir()
	text := okuriNasiMarker + "\nから /〜/\nかんじ /漢字/\n"
	// EUC-JP has the wave dash where Go's decoder puts the full-width
	// tilde.
	euc, err := japanese.EUCJP.NewEncoder().String(strings.ReplaceAll(text, "〜", "～"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"euc": euc, "utf8": text}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ file, enc string }{
		{"euc", "euc-jp"}, {"euc", ""}, {"utf8", "utf-8"}, {"utf8", ""},
	} {
		d := NewJisyo(filepath.Join(dir, tc.file), tc.enc)
		got, err := d.Lookup(context.Background(), OkuriNasi, "かんじ")
		if err != nil || !slices.Equal(got, []string{"漢字"}) {
			t.Errorf("%s (%q): %q, %v", tc.file, tc.enc, got, err)
		}
		// The wave dash stays the wave dash.
		if got, _ := d.Lookup(context.Background(), OkuriNasi, "から"); !slices.Equal(got, []string{"〜"}) {
			t.Errorf("%s (%q): wave dash %q", tc.file, tc.enc, got)
		}
	}
	if _, err := NewJisyo(filepath.Join(dir, "euc"), "sjis").Lookup(context.Background(), OkuriNasi, "x"); err == nil {
		t.Error("an unsupported encoding was accepted")
	}
	if _, err := NewJisyo(filepath.Join(dir, "none"), "").Lookup(context.Background(), OkuriNasi, "x"); err == nil {
		t.Error("a missing file gave no error")
	}
}

func TestConvertNumber(t *testing.T) {
	for _, tc := range []struct{ pattern, word, want string }{
		{"#0年", "2026ねん", "2026年"},
		{"#1年", "2026ねん", "２０２６年"},
		{"#2年", "2026ねん", "二〇二六年"},
		{"#3年", "2026ねん", "二千二十六年"},
		{"#3円", "10000えん", "一万円"},
		{"#3円", "1234えん", "千二百三十四円"},
		{"#5円", "1234えん", "阡弐佰参拾肆円"},
		{"#8", "2026", "MMXXVI"},
		{"#9歩", "34ふ", "３四歩"},
		{"#1月#1日", "10がつ26にち", "１０月２６日"},
		// The digits as typed: the leading zeros, and those past 64 bits
		// (#273 of skkeleton).
		{"第#1回", "だい007かい", "第００７回"},
		{"第#2回", "だい007かい", "第〇〇七回"},
		{"第#1回", "だい12345678901234567890123かい", "第１２３４５６７８９０１２３４５６７８９０１２３回"},
		{"第#2回", "だい12345678901234567890123かい", "第一二三四五六七八九〇一二三四五六七八九〇一二三回"},
		{"第#3回", "だい12345678901234567890123かい", "第12345678901234567890123回"},
	} {
		if got := convertNumber(tc.pattern, tc.word); got != tc.want {
			t.Errorf("%q %q: %q, want %q", tc.pattern, tc.word, got, tc.want)
		}
	}
	if got := numberWord("10がつ26にち"); got != "#がつ#にち" {
		t.Errorf("numberWord: %q", got)
	}
}

func TestGraphemes(t *testing.T) {
	for s, want := range map[string]int{"": 0, "▽かな": 3, "が": 1, "が": 1, "👍🏻": 1, "é": 1} {
		if got := graphemes(s); got != want {
			t.Errorf("%q: %d, want %d", s, got, want)
		}
	}
}

const sampleTSV = "\ufeffかんじ\t漢字\t名詞\t\n" +
	"かんじ\t感じ\t名詞\tfeeling\r\n" +
	"かんじ\t漢字\t名詞\tdup\n" +
	"かんじ\t幹事\t抑制単語\t\n" +
	"すらっしゅ\ta/b;c\t記号\tx;y\n" +
	"はしる\t走る\t動詞五段\n" +
	"\n" +
	"broken line\n" +
	"\tword\n"

func TestParseTSV(t *testing.T) {
	j := parseTSV(sampleTSV)
	for _, tc := range []struct {
		word string
		want []string
	}{
		// In the order of the lines, a word once, the comment its
		// annotation; not the suppressed one.
		{"かんじ", []string{"漢字", "感じ;feeling"}},
		// Whole words, no okurigana.
		{"はしる", []string{"走る"}},
	} {
		if got := j.lookup(OkuriNasi, tc.word); !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.word, got, tc.want)
		}
	}
	// "/" and ";" stay in the word and the annotation.
	cs := j.lookup(OkuriNasi, "すらっしゅ")
	if len(cs) != 1 {
		t.Fatalf("すらっしゅ: %q", cs)
	}
	if w, n := CandidateWord(cs[0]); w != "a/b;c" || n != "x;y" {
		t.Errorf("すらっしゅ: %q %q", w, n)
	}
	if want := []string{"かんじ", "すらっしゅ", "はしる"}; !slices.Equal(j.words, want) {
		t.Errorf("words: %q", j.words)
	}
	if len(j.okuriAri) != 0 {
		t.Errorf("okuri-ari: %v", j.okuriAri)
	}
}

// eventually waits for f to be true, a second at most.
func eventually(t *testing.T, f func() bool) {
	t.Helper()
	for range 200 {
		if f() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestAutoReload(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	write := func(name, text string, mod time.Time) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		// Another time whatever the resolution of the file system.
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	first := time.Now().Add(-time.Hour)
	write("a.tsv", "かんじ\t漢字\n", first)
	write("SKK-JISYO.a", ";; okuri-nasi entries.\nかんじ /漢字/\n", first)
	for _, d := range []*Jisyo{
		NewTSV(filepath.Join(dir, "a.tsv")).AutoReload(),
		NewJisyo(filepath.Join(dir, "SKK-JISYO.a"), "").AutoReload(),
	} {
		lookup := func(word string) []string {
			cs, err := d.Lookup(ctx, OkuriNasi, word)
			if err != nil {
				t.Fatal(err)
			}
			return cs
		}
		if got := lookup("かんじ"); !slices.Equal(got, []string{"漢字"}) {
			t.Fatalf("%s: %q", d.path, got)
		}
		if d.tsv {
			write("a.tsv", "かんじ\t感じ\nてんき\t晴れ\n", first.Add(time.Minute))
		} else {
			write("SKK-JISYO.a", ";; okuri-nasi entries.\nかんじ /感じ/\nてんき /晴れ/\n", first.Add(time.Minute))
		}
		eventually(t, func() bool { return slices.Equal(lookup("かんじ"), []string{"感じ"}) })
		if got := lookup("てんき"); !slices.Equal(got, []string{"晴れ"}) {
			t.Errorf("%s: %q", d.path, got)
		}
		es, err := d.Complete(ctx, "てん")
		if err != nil || len(es) != 1 || es[0].Word != "てんき" {
			t.Errorf("%s: complete %v %v", d.path, es, err)
		}
	}
}

func TestAutoReloadLaterFile(t *testing.T) {
	// A file written later (by a program): no candidates, then its.
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "rate.tsv")
	d := NewTSV(p).AutoReload()
	if err := d.Init(ctx); err == nil {
		t.Error("no error for a file that is not")
	}
	if cs, err := d.Lookup(ctx, OkuriNasi, "どる"); err != nil || cs != nil {
		t.Errorf("before: %q %v", cs, err)
	}
	if err := os.WriteFile(p, []byte("どる\t150円\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		cs, _ := d.Lookup(ctx, OkuriNasi, "どる")
		return slices.Equal(cs, []string{"150円"})
	})
	// Without AutoReload, read once: the error stays.
	if _, err := NewTSV(p+".none").Lookup(ctx, OkuriNasi, "どる"); err == nil {
		t.Error("no error without AutoReload")
	}
}
