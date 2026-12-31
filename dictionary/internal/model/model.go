// Package model is what the dictionaries that run a model of kana-kanji
// conversion themselves share (dictionary/llama and dictionary/gollama): the
// text that the model continues.
package model

import (
	"os"
	"path/filepath"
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

// SteadyContext is as Context, up to half as many characters more: it begins
// at the same character of the line while some words are typed, for a model
// that needs not read again what a prompt begins with.
func SteadyContext(before string, n int) string {
	before = clean(before)
	if over, step := utf8.RuneCountInString(before)-n, n/2; over > 0 && step > 0 {
		n += over % step
	}
	return server.Tail(before, n)
}

// After is the start of after for the model, n characters at most, cleaned as
// Context.
func After(after string, n int) string {
	r := []rune(clean(after))
	return string(r[:min(len(r), n)])
}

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

// Default is the model that Path is of by default.
const Default = "zenz-v3.1-small"

// Path is the path of the GGUF file path, or by default ("") that of
// Default: goda-skk/llama/zenz-v3.1-small.gguf in $XDG_DATA_HOME, or
// ~/.local/share, where tools/llama-server.sh and dictionary/gollama/zenz put it.
func Path(path string) (string, error) {
	if path == "" {
		dir, err := DataDirectory("llama")
		return filepath.Join(dir, Default+".gguf"), err
	}
	return Expand(path)
}

// Expand is path with the home directory for "~/".
func Expand(path string) (string, error) {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, err := os.UserHomeDir()
		return filepath.Join(home, rest), err
	}
	return path, nil
}

// DataDirectory is where the files of a dictionary, name, are downloaded:
// goda-skk/name in $XDG_DATA_HOME, or ~/.local/share.
func DataDirectory(name string) (string, error) {
	if data := os.Getenv("XDG_DATA_HOME"); data != "" {
		return filepath.Join(data, "goda-skk", name), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "goda-skk", name), err
}
