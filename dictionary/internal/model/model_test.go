package model

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Shougo/goda-skk.vim/engine"
)

func TestSteadyContext(t *testing.T) {
	for _, tc := range []struct {
		before string
		n      int
		want   string
	}{
		{"あいう", 4, "あいう"},
		{"あいうえ", 4, "あいうえ"},
		{"あいうえお", 4, "あいうえお"},
		{"あいうえおか", 4, "うえおか"},
		{"あいうえおかき", 4, "うえおかき"},
		{"あいうえおかきく", 4, "おかきく"},
		{"あい", 1, "い"},
		{"あい", 0, ""},
		{"あ\tい\uEE00う\x00", 9, "あ\u3000いう"},
	} {
		if got := SteadyContext(tc.before, tc.n); got != tc.want {
			t.Errorf("%q, %d: %q, want %q", tc.before, tc.n, got, tc.want)
		}
	}
	if got := Context("あ\tいう", 3); got != "\u3000いう" {
		t.Errorf("Context: %q", got)
	}
	for n, want := range []string{"", "あ", "あ\u3000", "あ\u3000い", "あ\u3000い"} {
		if got := After("あ\t\uEE00い", n); got != want {
			t.Errorf("After %d: %q, want %q", n, got, want)
		}
	}
}

func TestReading(t *testing.T) {
	for _, tc := range []struct {
		typ                          engine.HenkanType
		word, okuri, reading, suffix string
		ok                           bool
	}{
		{engine.OkuriNasi, "かんじ", "い", "かんじ", "", true},
		{engine.OkuriAri, "おおi", "い", "おおい", "い", true},
		{engine.OkuriAri, "おおi", "", "", "", false},
		{engine.OkuriNasi, "#かい", "", "", "", false},
		{engine.OkuriNasi, "", "", "", "", false},
	} {
		if r, s, ok := Reading(tc.typ, tc.word, tc.okuri); r != tc.reading || s != tc.suffix || ok != tc.ok {
			t.Errorf("%s %s: %q %q %v", tc.word, tc.okuri, r, s, ok)
		}
	}
}

func TestWritable(t *testing.T) {
	for s, want := range map[string]bool{"漢字": true, "": false, "a\nb": false, "\uEE00": false, "\xe3": false} {
		if Writable(s) != want {
			t.Errorf("%q: %v", s, !want)
		}
	}
}

func TestCommonPrefix(t *testing.T) {
	for _, tc := range [][3]string{{"", "あ", ""}, {"あい", "あ", "あ"}, {"あい", "あう", "あ"}, {"あ", "あい", "あ"}, {"あ", "い", ""}} {
		if n := CommonPrefix(tc[0], tc[1]); n != len(tc[2]) || !strings.HasPrefix(tc[0], tc[2]) {
			t.Errorf("%q %q: %d", tc[0], tc[1], n)
		}
	}
}

func TestPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	for _, tc := range []struct{ data, path, want string }{
		{"", "", filepath.Join(dir, ".local", "share", "goda-skk", "llama", "zenz-v3.1-small.gguf")},
		{filepath.Join(dir, "data"), "", filepath.Join(dir, "data", "goda-skk", "llama", "zenz-v3.1-small.gguf")},
		{"", "~/a.gguf", filepath.Join(dir, "a.gguf")},
		{"", "a.gguf", "a.gguf"},
	} {
		t.Setenv("XDG_DATA_HOME", tc.data)
		if got, err := Path(tc.path); err != nil || got != tc.want {
			t.Errorf("%q: %q %v, want %q", tc.path, got, err, tc.want)
		}
	}
}
