package model

import (
	"strings"
	"testing"

	"github.com/Shougo/goda-skk.vim/engine"
)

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
