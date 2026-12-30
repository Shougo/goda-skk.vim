package engine

import (
	"context"
	"slices"
	"sync"
	"unicode/utf8"
)

// The loanwords of a dictionary. SKK dictionaries leave out the words
// written in katakana only (a reading is typed as katakana with "q"), so
// that their readings look like no word at all, though most are in the
// candidates of others: ダイアログ in 警告ダイアログ.

// loanwordMin is the shortest loanword, in kana (ドア of 自動ドア).
const loanwordMin = 2

// loanwords are the readings of those of a jisyo, collected when they are
// first needed.
type loanwords struct {
	once sync.Once
	m    map[string]bool
}

// loanwords returns the readings, in hiragana, of the runs of katakana in the
// candidates without okurigana.
func (j *jisyo) loanwords() map[string]bool {
	j.loan.once.Do(func() {
		j.loan.m = map[string]bool{}
		for _, entry := range j.okuriNasi {
			addLoanwords(j.loan.m, entry)
		}
	})
	return j.loan.m
}

// addLoanwords adds to m the loanwords of entry ("/c1/c2;note/"), those of
// the annotations left out.
func addLoanwords(m map[string]bool, entry string) {
	start, note := -1, false
	add := func(end int) {
		if start < 0 {
			return
		}
		if w := entry[start:end]; utf8.RuneCountInString(w) >= loanwordMin {
			if kana, ok := toHiragana(w); ok {
				m[kana] = true
			}
		}
		start = -1
	}
	for i, r := range entry {
		if !note && ('ァ' <= r && r <= 'ヶ' || r == 'ー' && start >= 0) {
			if start < 0 {
				start = i
			}
			continue
		}
		add(i)
		switch r {
		case ';':
			note = true
		case '/':
			note = false
		}
	}
	add(len(entry))
}

// loanwordDictionary is a dictionary that tells whether reading is that of a
// loanword in its candidates (the dictionary files).
type loanwordDictionary interface {
	hasLoanword(ctx context.Context, reading string) bool
}

func (d *Jisyo) hasLoanword(ctx context.Context, reading string) bool {
	j, err := d.contents(ctx)
	return err == nil && j.loanwords()[reading]
}

// hasLoanword reports whether a dictionary file has the loanword reading.
func (l *library) hasLoanword(ctx context.Context, reading string) bool {
	return slices.ContainsFunc(l.all(), func(d Dictionary) bool {
		inner, opt := unwrap(d)
		ld, ok := inner.(loanwordDictionary)
		return ok && !skipped(inner, opt) && ld.hasLoanword(ctx, reading)
	})
}
