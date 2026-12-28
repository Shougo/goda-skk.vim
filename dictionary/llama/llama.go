// Package llama is a dictionary of goda-skk.vim that asks llama-server of
// llama.cpp (https://github.com/ggml-org/llama.cpp) running a small language
// model of kana-kanji conversion in a GGUF file, as nagamochi and zenz of
// Miwa-Keita: another model is another file given to llama-server.
//
// It ranks the candidates of the other dictionaries by the text before the
// reading (an engine.CandidateRanker, for engine.Blend and engine.Rerank),
// and converts the readings they do not have:
//
//	Dictionaries: []engine.Dictionary{
//		engine.NewJisyo("~/.skk/SKK-JISYO.L", ""),
//		engine.Blend(llama.New(llama.Params{}), 1),
//		engine.Fallback(engine.NoLearn(llama.New(llama.Params{}))),
//	},
//
// The candidates are scored by one request: the model converts the reading
// with a grammar that allows only them, and llama-server tells the
// probabilities of the tokens at each step, before the grammar. The score of
// a candidate is the sum of the logarithms of those up to where it leaves
// what the model wrote.
//
// As dictionary/convserver, a request that is not answered in time gives
// nothing, and a server that cannot be reached is tried again every few
// seconds only.
package llama

import (
	"bytes"
	"cmp"
	"context"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Shougo/goda-skk.vim/dictionary/internal/server"
	"github.com/Shougo/goda-skk.vim/engine"
)

// DefaultURL is where llama-server listens by default.
const DefaultURL = "http://127.0.0.1:8080"

// probabilities is how many tokens, the most likely ones, llama-server
// tells the probabilities of at each step.
const probabilities = 200

// Params are the settings of the dictionary.
type Params struct {
	// URL of llama-server (default DefaultURL).
	URL string
	// Prompt makes what the model continues with the conversion of
	// reading (hiragana, with the okurigana) after before, the text before
	// it ("": none). The default is Zenz.
	Prompt func(reading, before string) string
	// ContextLength is how many characters of the text before the reading
	// go to the server with it (new(0) for none). The default is 40 for a
	// server on the local machine, and none for another one: the text may
	// be anything in the buffer.
	ContextLength *int
	// CompleteLength is the length, in kana, from which the reading typed
	// is completed with its conversion after the text before it (0, the
	// default: it completes nothing). A request goes at every key then.
	CompleteLength int
	// Timeout bounds a request (default 1 second).
	Timeout time.Duration
	// Client makes the requests (default http.DefaultClient).
	Client *http.Client
}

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

// Dictionary is llama-server as a dictionary.
type Dictionary struct {
	p      Params
	server *server.Client
}

// New returns the dictionary.
func New(p Params) *Dictionary {
	if p.URL == "" {
		p.URL = DefaultURL
	}
	if p.Prompt == nil {
		p.Prompt = Zenz
	}
	p.ContextLength = new(server.ContextLength(p.URL, p.ContextLength))
	return &Dictionary{p: p, server: server.New("llama", p.URL, p.Timeout, p.Client)}
}

// token is a token of the vocabulary and its log probability. A control
// token, as that of the end, has no bytes.
type token struct {
	Bytes   tokenBytes `json:"bytes"`
	Logprob float64    `json:"logprob"`
}

// tokenBytes are the bytes of a token: a part of a character, for a rare
// one. llama-server writes them as numbers, which a []byte does not read.
type tokenBytes []uint16

func (t tokenBytes) bytes() []byte {
	b := make([]byte, len(t))
	for i, c := range t {
		b[i] = byte(c)
	}
	return b
}

// step is a token that the model wrote, and the most likely ones there.
type step struct {
	token
	Top []token `json:"top_logprobs"`
}

type response struct {
	Content  string `json:"content"`
	StopType string `json:"stop_type"`
	Steps    []step `json:"completion_probabilities"`
}

// complete asks the model for the conversion of reading after before, of
// length bytes at most, with more fields of the request.
func (d *Dictionary) complete(ctx context.Context, reading, before string, length int, more map[string]any) (r response, ok bool, err error) {
	return d.request(ctx, d.p.Prompt(reading, d.context(before)), length, more)
}

// request asks the model for what comes after prompt, as complete.
func (d *Dictionary) request(ctx context.Context, prompt string, length int, more map[string]any) (r response, ok bool, err error) {
	fields := map[string]any{
		"prompt":      prompt,
		"temperature": 0,
		// A token has a byte or more, and that of the end none.
		"n_predict": length + 1,
	}
	for k, v := range more {
		fields[k] = v
	}
	ok, err = d.server.Post(ctx, "/completion", fields, &r)
	return r, ok, err
}

// context is the end of before for the model: without the characters that
// separate the parts of the prompt, and with the space of Japanese.
func (d *Dictionary) context(before string) string {
	return server.Tail(strings.Map(func(r rune) rune {
		switch {
		case server.IsPrivate(r):
			return -1
		case unicode.IsSpace(r):
			return '\u3000'
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, before), *d.p.ContextLength)
}

// RankCandidates ranks candidates by the log probability that the model
// gives to each after before. Of a reading with okurigana, okuri, they are
// the stems.
func (d *Dictionary) RankCandidates(ctx context.Context, typ engine.HenkanType, word, okuri, before string, candidates []string) ([]engine.Ranked, error) {
	reading := word
	if typ == engine.OkuriAri {
		if okuri == "" {
			return nil, nil
		}
		// "おおi": the stem, without the consonant of the okurigana.
		reading = strings.TrimRightFunc(word, func(r rune) bool { return r < utf8.RuneSelf }) + okuri
	} else {
		okuri = ""
	}
	if word == "" || strings.Contains(word, "#") {
		return nil, nil
	}
	var words, rules []string
	length := 0
	for _, c := range candidates {
		if c == "" || strings.ContainsFunc(c, unwritable) {
			continue
		}
		words = append(words, c)
		rules = append(rules, quote(c+okuri))
		length = max(length, len(c+okuri))
	}
	if len(words) == 0 {
		return nil, nil
	}
	r, ok, err := d.complete(ctx, reading, before, length, map[string]any{
		"grammar": "root ::= " + strings.Join(rules, " | "),
		"n_probs": probabilities,
	})
	if !ok || len(r.Steps) == 0 {
		return nil, err
	}
	out := make([]engine.Ranked, len(words))
	for i, w := range words {
		out[i] = engine.Ranked{Candidate: w, Score: score(r.Steps, w+okuri)}
	}
	slices.SortStableFunc(out, func(a, b engine.Ranked) int { return cmp.Compare(b.Score, a.Score) })
	return out, nil
}

// textWeight is that of the text of a reading in RankReadings: it is there
// to be converted again, often as it is wrong (現行 for 原稿), and says little
// of the reading then. With weight 1, the first reading was right for 67% of
// the wrong words, with 0.25 for 86%, and for as many of the right ones.
const textWeight = 0.25

// RankReadings scores readings of text by the log probability that the model
// gives, after before, to each reading with after, the reading of what comes
// next, and then to text: it writes both, a request for each reading.
func (d *Dictionary) RankReadings(ctx context.Context, before, text string, readings []string, after string) ([]float64, error) {
	if text == "" || strings.ContainsFunc(text+after, unwritable) {
		return nil, nil
	}
	out := make([]float64, len(readings))
	for i, reading := range readings {
		// The prompt up to the reading, and the rest of it, which the
		// model writes here.
		prompt := d.p.Prompt(reading+after, d.context(before))
		n := commonPrefix(prompt, d.p.Prompt("", d.context(before)))
		written := prompt[n:] + text
		r, ok, err := d.request(ctx, prompt[:n], len(written), map[string]any{
			"grammar": "root ::= " + quote(written),
			"n_probs": 1,
		})
		if !ok || len(r.Steps) == 0 {
			return nil, err
		}
		at := 0
		for _, s := range r.Steps {
			switch {
			case len(s.Bytes) == 0: // the end
			case at < len(written)-len(text):
				out[i] += s.Logprob
			default:
				out[i] += textWeight * s.Logprob
			}
			at += len(s.Bytes)
		}
	}
	return out, nil
}

// commonPrefix is the length of what a and b both begin with, in whole
// characters.
func commonPrefix(a, b string) int {
	for i, r := range a {
		if !strings.HasPrefix(b[min(i, len(b)):], string(r)) {
			return i
		}
	}
	return len(a)
}

// score is the log probability of text by steps, up to the token where it
// leaves what the model wrote: the rest is not known, and seldom changes
// which is first.
func score(steps []step, text string) float64 {
	sum := 0.0
	rest := []byte(text)
	for _, s := range steps {
		written := s.Bytes.bytes()
		if len(rest) == 0 && len(written) == 0 {
			return sum + s.Logprob
		}
		// The token of the text here is the longest one that it begins
		// with, or that of the end (the control token most likely).
		best, longest, lowest := math.Inf(-1), -1, s.Logprob
		for _, t := range append(s.Top, s.token) {
			lowest = min(lowest, t.Logprob)
			b := t.Bytes.bytes()
			if !bytes.HasPrefix(rest, b) || (len(b) == 0) != (len(rest) == 0) {
				continue
			}
			if len(b) > longest || (len(b) == longest && t.Logprob > best) {
				best, longest = t.Logprob, len(b)
			}
		}
		if longest < 0 {
			return sum + lowest // less likely than all those told
		}
		sum += best
		if !bytes.Equal(rest[:longest], written) {
			return sum
		}
		rest = rest[longest:]
	}
	return sum
}

// unwritable reports whether a grammar or a model cannot have r in a
// candidate.
func unwritable(r rune) bool {
	return unicode.IsControl(r) || r == utf8.RuneError || server.IsPrivate(r)
}

// quote is s as a string of the grammars of llama.cpp (GBNF).
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// LookupRank ranks nothing: the engine calls RankCandidates, which knows the
// candidates.
func (d *Dictionary) LookupRank(context.Context, engine.HenkanType, string, string, string) ([]engine.Ranked, error) {
	return nil, nil
}

// Lookup is LookupContext with no text before.
func (d *Dictionary) Lookup(ctx context.Context, typ engine.HenkanType, word string) ([]string, error) {
	return d.LookupContext(ctx, typ, word, "")
}

// LookupContext gives the conversion of word, without okurigana, as one
// phrase after before: one candidate, or none.
func (d *Dictionary) LookupContext(ctx context.Context, typ engine.HenkanType, word, before string) ([]string, error) {
	if typ != engine.OkuriNasi || word == "" || strings.Contains(word, "#") {
		return nil, nil
	}
	// No longer than the reading, but for the likes of 𠮟 and "AI".
	r, ok, err := d.complete(ctx, word, before, len(word)+8, nil)
	// A conversion cut at the length ("limit") went wrong.
	if !ok || r.StopType == "limit" || r.Content == "" || r.Content == word ||
		strings.ContainsFunc(r.Content, unwritable) {
		return nil, err
	}
	return []string{r.Content}, nil
}

// Complete is CompleteContext with no text before.
func (d *Dictionary) Complete(ctx context.Context, prefix string) ([]engine.Entry, error) {
	return d.CompleteContext(ctx, prefix, "")
}

// CompleteContext gives the conversion of reading after before, as an entry
// of reading, when it is CompleteLength kana or longer.
func (d *Dictionary) CompleteContext(ctx context.Context, reading, before string) ([]engine.Entry, error) {
	if d.p.CompleteLength <= 0 || utf8.RuneCountInString(reading) < d.p.CompleteLength {
		return nil, nil
	}
	cs, err := d.LookupContext(ctx, engine.OkuriNasi, reading, before)
	if len(cs) == 0 {
		return nil, err
	}
	return []engine.Entry{{Word: reading, Candidates: cs}}, nil
}

var (
	_ engine.CandidateRanker   = (*Dictionary)(nil)
	_ engine.ReadingRanker     = (*Dictionary)(nil)
	_ engine.ContextDictionary = (*Dictionary)(nil)
	_ engine.ContextCompleter  = (*Dictionary)(nil)
)
