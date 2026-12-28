// Package model is what the dictionaries that run a model of kana-kanji
// conversion themselves share (dictionary/llama and dictionary/gollama): the
// text that the model continues.
package model

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Shougo/goda-skk.vim/dictionary/internal/server"
	"github.com/Shougo/goda-skk.vim/engine"
)

// TextWeight is that of the text of a reading, for engine.ReadingRanker: it
// is there to be converted again, often as it is wrong (現行 for 原稿), and
// says little of the reading then. With weight 1, the first reading was right
// for 67% of the wrong words, with 0.25 for 86%, and for as many of the right
// ones.
const TextWeight = 0.25

// Zenz is the prompt of zenz-v3 and nagamochi: U+EE02 and the text before,
// if any, U+EE00 and the reading in katakana, and U+EE01.
func Zenz(reading, before string) string {
	var b strings.Builder
	if before != "" {
		b.WriteString("\uEE02" + before)
	}
	b.WriteString("\uEE00")
	for _, r := range reading {
		if r >= 'ぁ' && r <= 'ゖ' {
			r += 'ァ' - 'ぁ'
		}
		b.WriteRune(r)
	}
	b.WriteString("\uEE01")
	return b.String()
}

// Context is the end of before for the model, n characters at most: without
// the characters that separate the parts of the prompt, and with the space
// of Japanese.
func Context(before string, n int) string { return server.Tail(clean(before), n) }

func clean(before string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case server.IsPrivate(r):
			return -1
		case unicode.IsSpace(r):
			return '\u3000'
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, before)
}

// Reading is the whole reading of word, with the okurigana, and the okurigana
// that its candidates lack ("" without okurigana). ok is false for a word
// that the model cannot convert: a number, or okurigana not known.
func Reading(typ engine.HenkanType, word, okuri string) (reading, suffix string, ok bool) {
	if word == "" || strings.Contains(word, "#") {
		return "", "", false
	}
	if typ != engine.OkuriAri {
		return word, "", true
	}
	if okuri == "" {
		return "", "", false
	}
	// "おおi": the stem, without the consonant of the okurigana.
	return strings.TrimRightFunc(word, func(r rune) bool { return r < utf8.RuneSelf }) + okuri, okuri, true
}

// Writable reports whether the model can write s, a candidate.
func Writable(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || r == utf8.RuneError || server.IsPrivate(r)
	})
}

// CommonPrefix is the length of what a and b both begin with, in whole
// characters.
func CommonPrefix(a, b string) int {
	for i, r := range a {
		if !strings.HasPrefix(b[min(i, len(b)):], string(r)) {
			return i
		}
	}
	return len(a)
}
