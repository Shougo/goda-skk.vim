package llama

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Shougo/goda-skk.vim/engine"
)

// doubtProbabilities is how many tokens ReviewPhrase is told at each step:
// it looks for those nearly as likely as the one written.
const doubtProbabilities = 10

// ReviewPhrase tells where phrase may be wrong: the model writes it as the
// conversion of reading after before, by one request, and what it would
// rather have written, or nearly did, at each step is told.
func (d *Dictionary) ReviewPhrase(ctx context.Context, reading, before, phrase string) ([]engine.Doubt, error) {
	if phrase == "" || strings.ContainsFunc(phrase, unicode.IsControl) {
		// No model writes the latter, nor a grammar.
		return nil, nil
	}
	r, ok, err := d.complete(ctx, reading, before, len(phrase), map[string]any{
		"grammar": "root ::= " + quote(phrase),
		"n_probs": doubtProbabilities,
	})
	if !ok || len(r.Steps) == 0 {
		return nil, err
	}
	doubts := []engine.Doubt{}
	at := 0
	for _, s := range r.Steps {
		written := string(s.Bytes.bytes())
		if !strings.HasPrefix(phrase[at:], written) {
			break // not what was asked
		}
		for _, t := range s.Top {
			// A part of a character is not told.
			if o := string(t.Bytes.bytes()); o != "" && o != written && utf8.ValidString(o) {
				doubts = append(doubts, engine.Doubt{Start: at, Other: o, Margin: s.Logprob - t.Logprob})
			}
		}
		at += len(written)
	}
	return doubts, nil
}

var _ engine.PhraseReviewer = (*Dictionary)(nil)
