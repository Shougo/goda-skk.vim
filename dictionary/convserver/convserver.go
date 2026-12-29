// Package convserver is a dictionary of goda-skk.vim that asks a server of
// kana-kanji conversion with the API of karukan-server
// (https://github.com/togatoga/karukan): POST /api/kanji/convert
// {"hiragana", "context", "num_candidates"} gives {"candidates"}, and
// "candidate_tokens" with their scores when the server knows them. The
// dictionaries of such servers (dictionary/karukan, dictionary/sweet) are
// made from it, and it serves another one as it is, whatever its model:
//
//	Dictionaries: []engine.Dictionary{
//		engine.NewJisyo("~/.skk/SKK-JISYO.L", ""),
//		convserver.New(convserver.Params{URL: "http://127.0.0.1:3001"}),
//	},
//
// Wrapped as engine.Blend or engine.Rerank, it orders the candidates of the
// dictionaries before it. A server may have a second request for that, which
// karukan-server does not have, and give a score to every one of them: POST
// /api/kanji/rank {"hiragana", "context", "candidates"} gives {"scores"},
// one for each candidate in their order (RankCandidates):
//
//	{"hiragana": "かく", "context": "漫画を", "candidates": ["書く", "描く"]}
//	{"scores": [-3.1, -0.2]}
//
// A score is the natural logarithm of the probability of the candidate, or
// as near to it as the model has, and null for one that it cannot score.
// The reading and the candidates have the okurigana. Of a server without the
// request, the scores are those of its own conversions. One that only ranks
// answers /api/kanji/convert with {"candidates": []}. tools/mitsume-server
// is a server with these and the next.
//
// A third one tells which reading a text has where it is, to convert it again
// (RankReadings): POST /api/kanji/readings {"text", "readings", "context",
// "after"} gives {"scores"}, one for each reading, where "after" is the
// reading of what comes next:
//
//	{"text": "市場", "readings": ["しじょう", "いちば"], "context": "魚の", "after": "で"}
//	{"scores": [-9.5, -6.1]}
//
// It converts readings without okurigana as one phrase (with OkuriAri,
// those with okurigana too: an engine.OkuriDictionary), and, with
// CompleteLength, completes the reading typed with its conversion (an
// engine.ContextCompleter). Its candidates come after those of the dictionaries before it;
// wrapped as engine.Fallback(engine.NoLearn(...)), it converts only the
// readings they do not have, and its phrases are not learned.
// It is an engine.ContextDictionary: the end of the text before the reading
// (ContextLength) goes to the server with it, as a model converts better
// knowing it; by default only to a server on the local machine (a URL of
// the loopback address or localhost).
// A request that is not answered in time (Timeout) gives nothing, a server
// still loading its models (503) gives nothing, and a server that cannot be
// reached is tried again every few seconds only: typing does not wait for
// it.
package convserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Shougo/goda-skk.vim/dictionary/internal/model"
	"github.com/Shougo/goda-skk.vim/dictionary/internal/server"
	"github.com/Shougo/goda-skk.vim/engine"
)

// DefaultURL is where karukan-server listens by default.
const DefaultURL = "http://127.0.0.1:3000"

// missingFor is how long a server without /api/kanji/rank or
// /api/kanji/readings is not asked for it again: another one may listen there
// later.
const missingFor = time.Minute

// DefaultName is the server in the errors by default.
const DefaultName = "convserver"

// Params are the settings of the dictionary.
type Params struct {
	// URL of the server (default DefaultURL).
	URL string
	// Name is the server in the errors (default DefaultName).
	Name string
	// Candidates is the number of candidates asked for (default 5).
	Candidates int
	// Extra are more fields of each request, for a server that takes them
	// (karukan's "model"). They do not replace those of the API.
	Extra map[string]any
	// ContextLength is how many characters of the text before the reading
	// go to the server with it (new(0) for none). The default is 40 for a
	// server on the local machine (karukan's model is as fast with it, and
	// a little better than with 10, karukan's input method's), and none for
	// another one: the text may be anything in the buffer. Set it to send
	// the text to another machine. To rank, up to half as many more go: the
	// text begins at the same character while some words are typed, for a
	// server that keeps what its model has read.
	ContextLength *int
	// OkuriAri converts readings with okurigana too (off by default): the
	// stem and the okurigana typed as a phrase after the text before them
	// ("おおい" after "人が"), and the stems of the candidates that end with
	// the okurigana ("多"). The text before tells "書く" from "掻く"; the
	// text after ("大いに") is not typed yet. A conversion with okurigana
	// asks the server then. A server with /api/kanji/rank ranks the
	// readings with okurigana without it.
	OkuriAri bool
	// Margin is how much the score of the model for the first candidate
	// must exceed that of the second for engine.Prefer to put it first
	// (default 2; new(0.0) for always); without the scores, it is first.
	// With karukan, of 37 words of the same reading after a text that
	// tells them, the first is right for 32: with 2, 26 come first and 1
	// of them is wrong; with 0, 37 and 5.
	Margin *float64
	// CompleteLength is the length, in kana, from which the reading typed
	// is completed with its conversion after the text of the line before
	// it (0, the default: it completes nothing). A request goes at every
	// key then: for a server as fast as sweet-server (about 10
	// milliseconds a word). Wrapped as engine.Fallback(engine.NoLearn(...)),
	// it completes only the readings the dictionaries before it do not
	// complete: a phrase.
	CompleteLength int
	// Timeout bounds a request (default 1 second).
	Timeout time.Duration
	// Client makes the requests (default http.DefaultClient).
	Client *http.Client
}

// Dictionary is a server of the API as a dictionary.
type Dictionary struct {
	p      Params
	server *server.Client
	// noRank and noReadings are of /api/kanji/rank and /api/kanji/readings.
	noRank, noReadings missing
}

// missing is when the server said that it does not have a request.
type missing struct{ at atomic.Pointer[time.Time] }

// is reports whether the server said so in the last missingFor.
func (m *missing) is() bool {
	at := m.at.Load()
	return at != nil && time.Since(*at) < missingFor
}

// said reports whether err says so, and keeps when.
func (m *missing) said(err error) bool {
	status, ok := errors.AsType[*server.StatusError](err)
	if !ok || (status.Code != http.StatusNotFound && status.Code != http.StatusMethodNotAllowed) {
		return false
	}
	m.at.Store(new(time.Now()))
	return true
}

// New returns the dictionary.
func New(p Params) *Dictionary {
	if p.URL == "" {
		p.URL = DefaultURL
	}
	if p.Name == "" {
		p.Name = DefaultName
	}
	if p.Candidates <= 0 {
		p.Candidates = 5
	}
	p.ContextLength = new(server.ContextLength(p.URL, p.ContextLength))
	if p.Margin == nil {
		p.Margin = new(2.0)
	}
	if p.Timeout <= 0 {
		p.Timeout = time.Second
	}
	if p.Client == nil {
		p.Client = http.DefaultClient
	}
	return &Dictionary{p: p, server: server.New(p.Name, p.URL, p.Timeout, p.Client)}
}

type response struct {
	Candidates []string `json:"candidates"`
	// CandidateTokens have the scores of the candidates (log
	// probabilities), when the server gives them.
	CandidateTokens []struct {
		Text  string  `json:"text"`
		Score float64 `json:"score"`
	} `json:"candidate_tokens"`
}

// scored is a candidate with the score of the model, when known.
type scored struct {
	text  string
	score float64
	known bool
}

// converted are the candidates of cs for reading, without those in hiragana
// only or katakana only (server.Converted): convert keeps them for LookupRank,
// as another dictionary may have them.
func converted(reading string, cs []scored) []string {
	return texts(slices.DeleteFunc(slices.Clone(cs), func(c scored) bool {
		return !server.Converted(reading, c.text)
	}))
}

// texts are the candidates of cs.
func texts(cs []scored) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.text)
	}
	return out
}

// Lookup asks for the candidates of word, as one phrase.
func (d *Dictionary) Lookup(ctx context.Context, typ engine.HenkanType, word string) ([]string, error) {
	return d.LookupContext(ctx, typ, word, "")
}

// LookupContext asks for the candidates of word, as one phrase, after
// before.
func (d *Dictionary) LookupContext(ctx context.Context, typ engine.HenkanType, word, before string) ([]string, error) {
	// "#" is the pattern of the readings with digits: the model converts
	// the digits as typed.
	if typ != engine.OkuriNasi || word == "" || strings.Contains(word, "#") {
		return nil, nil
	}
	cs, err := d.convert(ctx, word, before)
	return converted(word, cs), err
}

// LookupOkuri asks for the candidates of the stem of word with okuri, the
// okurigana typed, after before (Params.OkuriAri).
func (d *Dictionary) LookupOkuri(ctx context.Context, word, okuri, before string) ([]string, error) {
	cs, err := d.stems(ctx, word, okuri, before)
	return texts(cs), err
}

// LookupSure is LookupContext or LookupOkuri, and whether the score of the
// first candidate exceeds that of the second by Margin (engine.Prefer).
func (d *Dictionary) LookupSure(ctx context.Context, typ engine.HenkanType, word, okuri, before string) ([]string, bool, error) {
	var cs []scored
	var err error
	switch {
	case typ == engine.OkuriAri:
		cs, err = d.stems(ctx, word, okuri, before)
	case word != "" && !strings.Contains(word, "#"):
		cs, err = d.convert(ctx, word, before)
	}
	sure := len(cs) < 2 || !cs[0].known || !cs[1].known ||
		cs[0].score-cs[1].score >= *d.p.Margin
	if typ == engine.OkuriAri {
		return texts(cs), sure, err
	}
	// Sure of one left out, it is not of the candidate after it.
	sure = sure && (len(cs) == 0 || server.Converted(word, cs[0].text))
	return converted(word, cs), sure, err
}

// LookupRank is LookupSure with the scores of the candidates (NaN where
// the server gives none), for engine.Rerank and engine.Blend.
func (d *Dictionary) LookupRank(ctx context.Context, typ engine.HenkanType, word, okuri, before string) ([]engine.Ranked, error) {
	var cs []scored
	var err error
	switch {
	case typ == engine.OkuriAri:
		cs, err = d.stems(ctx, word, okuri, before)
	case word != "" && !strings.Contains(word, "#"):
		cs, err = d.convert(ctx, word, before)
	}
	var out []engine.Ranked
	for _, c := range cs {
		s := math.NaN()
		if c.known {
			s = c.score
		}
		out = append(out, engine.Ranked{Candidate: c.text, Score: s})
	}
	return out, err
}

// RankCandidates ranks candidates, the stems of a reading with okurigana, by
// the scores that the server gives to each after before (/api/kanji/rank).
// Of a server without it, they are those of LookupRank.
func (d *Dictionary) RankCandidates(ctx context.Context, typ engine.HenkanType, word, okuri, before string, candidates []string) ([]engine.Ranked, error) {
	if d.noRank.is() {
		return d.LookupRank(ctx, typ, word, okuri, before)
	}
	reading, okurigana, ok := model.Reading(typ, word, okuri)
	if !ok {
		return nil, nil
	}
	var words, full []string
	for _, c := range candidates {
		if model.Writable(c) {
			words = append(words, c)
			full = append(full, c+okurigana)
		}
	}
	if len(words) == 0 {
		return nil, nil
	}
	fields := d.fields(reading, model.SteadyContext(before, *d.p.ContextLength))
	fields["candidates"] = full
	var r struct {
		Scores []*float64 `json:"scores"`
	}
	ok, err := d.server.Post(ctx, "/api/kanji/rank", fields, &r)
	if d.noRank.said(err) {
		return d.LookupRank(ctx, typ, word, okuri, before)
	}
	if !ok {
		return nil, err
	}
	if len(r.Scores) != len(words) {
		return nil, fmt.Errorf("%s %s: %d scores for %d candidates", d.p.Name, d.p.URL, len(r.Scores), len(words))
	}
	var out []engine.Ranked
	for i, s := range r.Scores {
		if s != nil {
			out = append(out, engine.Ranked{Candidate: words[i], Score: *s})
		}
	}
	slices.SortStableFunc(out, func(a, b engine.Ranked) int { return cmp.Compare(b.Score, a.Score) })
	return out, nil
}

// RankReadings scores readings of text between before and after, the reading
// of what comes next, as the server tells (/api/kanji/readings). A server
// without it cannot tell.
func (d *Dictionary) RankReadings(ctx context.Context, before, text string, readings []string, after string) ([]float64, error) {
	if len(readings) == 0 || !model.Writable(text) || (after != "" && !model.Writable(after)) || d.noReadings.is() {
		return nil, nil
	}
	fields := d.fields("", model.SteadyContext(before, *d.p.ContextLength))
	delete(fields, "hiragana")
	fields["text"] = text
	fields["readings"] = readings
	fields["after"] = after
	var r struct {
		Scores []float64 `json:"scores"`
	}
	ok, err := d.server.Post(ctx, "/api/kanji/readings", fields, &r)
	if !ok {
		if d.noReadings.said(err) {
			err = nil
		}
		return nil, err
	}
	if len(r.Scores) != len(readings) {
		return nil, fmt.Errorf("%s %s: %d scores for %d readings", d.p.Name, d.p.URL, len(r.Scores), len(readings))
	}
	return r.Scores, nil
}

// stems are the stems of the candidates of the stem of word with okuri,
// after before (Params.OkuriAri), each with the score of its first one.
func (d *Dictionary) stems(ctx context.Context, word, okuri, before string) ([]scored, error) {
	if !d.p.OkuriAri || okuri == "" || strings.Contains(word, "#") {
		return nil, nil
	}
	// "おおi": the stem, without the consonant of the okurigana.
	stem := strings.TrimRightFunc(word, func(r rune) bool { return r < utf8.RuneSelf })
	if stem == "" {
		return nil, nil
	}
	cs, err := d.convert(ctx, stem+okuri, before)
	var out []scored
	for _, c := range cs {
		s, ok := strings.CutSuffix(c.text, okuri)
		if ok && s != stem && isStem(s) && !slices.ContainsFunc(out, func(o scored) bool { return o.text == s }) {
			c.text = s
			out = append(out, c)
		}
	}
	return out, err
}

// isStem reports whether s may be the stem of a word: Japanese, with a
// kanji ("多", not "多(タ)" or "おお").
func isStem(s string) bool {
	kanji := false
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r) || r == '々':
			kanji = true
		case unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || r == 'ー':
		default:
			return false
		}
	}
	return kanji
}

// fields are those of a request for reading after before: Params.Extra, and
// those of the API.
func (d *Dictionary) fields(reading, before string) map[string]any {
	fields := maps.Clone(d.p.Extra)
	if fields == nil {
		fields = map[string]any{}
	}
	fields["hiragana"] = reading
	delete(fields, "context")
	if before != "" {
		fields["context"] = before
	}
	return fields
}

// convert asks the server for the candidates of reading after before.
func (d *Dictionary) convert(ctx context.Context, word, before string) ([]scored, error) {
	fields := d.fields(word, server.Tail(before, *d.p.ContextLength))
	fields["num_candidates"] = d.p.Candidates
	var r response
	if ok, err := d.server.Post(ctx, "/api/kanji/convert", fields, &r); !ok {
		return nil, err
	}
	scores := map[string]float64{}
	for _, t := range r.CandidateTokens {
		if _, ok := scores[t.Text]; !ok {
			scores[t.Text] = t.Score
		}
	}
	var cs []scored
	for _, c := range r.Candidates {
		// The reading itself is no conversion, and a control character
		// of the model (zenz's U+EE08) is no text.
		if c != "" && c != word && !strings.ContainsFunc(c, server.IsPrivate) {
			s, ok := scores[c]
			cs = append(cs, scored{text: c, score: s, known: ok})
		}
	}
	return cs, nil
}

// Complete is CompleteContext with no text before.
func (d *Dictionary) Complete(ctx context.Context, prefix string) ([]engine.Entry, error) {
	return d.CompleteContext(ctx, prefix, "")
}

// CompleteContext gives the conversion of reading after before, as an entry
// of reading, when it is CompleteLength kana or longer.
func (d *Dictionary) CompleteContext(ctx context.Context, reading, before string) ([]engine.Entry, error) {
	if d.p.CompleteLength <= 0 || utf8.RuneCountInString(reading) < d.p.CompleteLength ||
		strings.Contains(reading, "#") {
		return nil, nil
	}
	scored, err := d.convert(ctx, reading, before)
	cs := converted(reading, scored)
	if len(cs) == 0 {
		return nil, err
	}
	return []engine.Entry{{Word: reading, Candidates: cs}}, err
}

var (
	_ engine.OkuriDictionary  = (*Dictionary)(nil)
	_ engine.SureDictionary   = (*Dictionary)(nil)
	_ engine.CandidateRanker  = (*Dictionary)(nil)
	_ engine.ReadingRanker    = (*Dictionary)(nil)
	_ engine.ContextCompleter = (*Dictionary)(nil)
)
