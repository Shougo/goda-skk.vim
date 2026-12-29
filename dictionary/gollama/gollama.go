// Package gollama is a dictionary of goda-skk.vim that runs a small language
// model of kana-kanji conversion in a GGUF file, as zenz of Miwa-Keita, in
// the plugin itself, without a server: with go-llama
// (https://github.com/goccy/go-llama), llama.cpp translated to Go.
//
// It does what dictionary/llama does with llama-server: it ranks the
// candidates of the other dictionaries by the text before the reading (an
// engine.CandidateRanker, for engine.Blend and engine.Rerank), and converts
// the readings they do not have. One Dictionary holds one copy of the model,
// so use the same one for both:
//
//	zenz := gollama.New(gollama.Params{})
//	...
//	Dictionaries: []engine.Dictionary{
//		engine.NewJisyo("~/.skk/SKK-JISYO.L", ""),
//		engine.Blend(zenz, 1),
//		engine.Fallback(engine.NoLearn(zenz)),
//	},
//
// On amd64 it must be built with GOAMD64=v2 or higher: the vector
// instructions of the model are not used without it, and a word takes half
// a minute. Init refuses such a build. It must be the environment variable:
// go env -w GOAMD64=v3 does not set the build tag amd64.v2
// (https://go.dev/issue/72791), which go-llama tells it by.
package gollama

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	llama "github.com/goccy/go-llama"

	"github.com/Shougo/goda-skk.vim/dictionary/internal/model"
	"github.com/Shougo/goda-skk.vim/dictionary/internal/server"
	"github.com/Shougo/goda-skk.vim/engine"
)

const (
	// contextTokens is the size of the context: a line and the candidates.
	contextTokens = 1024
	// sequences is how many candidates are scored at a time, and one more.
	sequences = 32
)

// Params are the settings of the dictionary.
type Params struct {
	// Model is the GGUF file (default zenz-v3.1-small.gguf where the command
	// zenz puts it: goda-skk/llama in $XDG_DATA_HOME, or ~/.local/share).
	Model string
	// Prompt makes what the model continues with the conversion of
	// reading (hiragana, with the okurigana) after before, the text before
	// it ("": none). The default is Zenz.
	Prompt func(reading, before string) string
	// ContextLength is how many characters of the text before the reading
	// the model is told (default 40, new(0) for none), or up to half as
	// many more: it reads again only what is new since the last request.
	ContextLength *int
	// CompleteLength is the length, in kana, from which the reading typed
	// is completed with its conversion after the text before it (0, the
	// default: it completes nothing). The model runs at every key then.
	CompleteLength int
	// Threads is how many threads the model runs on (default 4, or one
	// less than the CPUs when there are fewer: it slows down several times
	// when another program takes one of them).
	Threads int
	// Timeout bounds the wait for the model, busy with another request, and
	// a conversion (default 1 second).
	Timeout time.Duration
}

// Zenz is the prompt of zenz-v3: U+EE02 and the text before, if any, U+EE00
// and the reading in katakana, and U+EE01.
func Zenz(reading, before string) string { return model.Zenz(reading, before) }

// Dictionary is a model as a dictionary.
type Dictionary struct {
	p             Params
	contextLength int

	once sync.Once
	err  error
	// loaded is the model once Init has read it.
	loaded atomic.Pointer[loaded]
	// busy holds an item while the model runs: it does one thing at a time.
	busy   chan struct{}
	closed atomic.Bool
}

// loaded is a model in memory.
type loaded struct {
	engine io.Closer
	model  tokenizer
	ctx    runner
	// end is the text of the token of the end.
	end string
	// ranks is whether it can score texts: go-llama cannot with a model
	// that is not a transformer (nagamochi, of RWKV).
	ranks bool
}

// tokenizer is what is used of llama.Model.
type tokenizer interface {
	Tokenize(text string, addSpecial, parseSpecial bool) ([]int32, error)
	TokenToPiece(token int32, renderSpecial bool) (string, error)
}

// runner is what is used of llama.Context.
type runner interface {
	Generate(prompt string, p llama.Params) (llama.Result, error)
	ScoreChoices(choices []string) ([]llama.ScoreResult, error)
	Interrupt() error
}

// New returns the dictionary. The model is read when the plugin starts.
func New(p Params) *Dictionary {
	if p.Prompt == nil {
		p.Prompt = Zenz
	}
	if p.Threads <= 0 {
		p.Threads = max(1, min(4, runtime.NumCPU()-1))
	}
	if p.Timeout <= 0 {
		p.Timeout = time.Second
	}
	d := &Dictionary{p: p, contextLength: 40, busy: make(chan struct{}, 1)}
	if p.ContextLength != nil && *p.ContextLength >= 0 {
		d.contextLength = *p.ContextLength
	}
	return d
}

// Init reads the model, once. Until then, the dictionary gives nothing.
func (d *Dictionary) Init(context.Context) error {
	d.once.Do(func() {
		if err := d.load(); err != nil {
			d.err = fmt.Errorf("gollama: %w", err)
		}
	})
	return d.err
}

func (d *Dictionary) load() error {
	if !vectorized {
		return errors.New("built for GOAMD64=v1, with which a word takes half a minute: set the environment variable GOAMD64=v3 (let $GOAMD64 = 'v3' in the vimrc; v2 for a CPU without AVX2; go env -w is not enough) and build again")
	}
	path, err := model.Path(d.p.Model)
	if err != nil {
		return err
	}
	fsys, err := openModel(path)
	if err != nil {
		return err
	}
	l, err := llama.New(llama.WithFS(fsys))
	if err != nil {
		return err
	}
	defer func() {
		if d.loaded.Load() == nil {
			l.Close()
		}
	}()
	m, err := l.LoadModel(guestPath)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	info, err := m.Info()
	if err != nil {
		return err
	}
	end, err := m.TokenToPiece(info.EOSToken, true)
	if err != nil || end == "" {
		return fmt.Errorf("%s: no token of the end: %v", path, err)
	}
	c, err := m.NewContext(llama.ContextParams{
		NCtx:     contextTokens,
		NThreads: uint32(d.p.Threads),
		NSeqMax:  sequences,
		// The candidates share the cells of the prompt.
		KVUnified: true,
	})
	if err != nil {
		return err
	}
	d.busy <- struct{}{}
	defer func() { <-d.busy }()
	if d.closed.Load() {
		return nil
	}
	ranks := info.NHead > 0
	d.loaded.Store(&loaded{engine: l, model: m, ctx: c, end: end, ranks: ranks})
	if !ranks {
		return fmt.Errorf("%s: go-llama cannot rank with this model (%s), only convert: use dictionary/llama", path, info.Desc)
	}
	return nil
}

// Close frees the model.
func (d *Dictionary) Close() error {
	d.closed.Store(true)
	d.busy <- struct{}{}
	defer func() { <-d.busy }()
	if l := d.loaded.Swap(nil); l != nil {
		return l.engine.Close()
	}
	return nil
}

// run calls f with the model once it is free. It does nothing without an
// error when the model is not read yet, or not free in time.
func (d *Dictionary) run(ctx context.Context, f func(context.Context, *loaded) error) error {
	if d.loaded.Load() == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, d.p.Timeout)
	defer cancel()
	select {
	case d.busy <- struct{}{}:
	case <-ctx.Done():
		return nil
	}
	defer func() { <-d.busy }()
	l := d.loaded.Load()
	if l == nil || ctx.Err() != nil {
		return nil
	}
	if err := f(ctx, l); err != nil {
		return fmt.Errorf("gollama: %w", err)
	}
	return nil
}

// read makes the model read prompt, but for what it has read last and prompt
// begins with too: the text before is often the same, a request after the
// other.
func (l *loaded) read(prompt string) error {
	// It writes a token, but does not read it.
	_, err := l.ctx.Generate(prompt, llama.Params{NPredict: 1, CachePrompt: true})
	return err
}

// logProbs gives the log probability of each of texts after what was read.
func (l *loaded) logProbs(texts []string) ([]float64, error) {
	scores, err := l.ctx.ScoreChoices(texts)
	if err != nil {
		return nil, err
	}
	out := make([]float64, len(scores))
	for i, s := range scores {
		out[i] = -s.NLL
	}
	return out, nil
}

const (
	// fewTexts are scored whole at once: it takes about as long as to find
	// which are worth it.
	fewTexts = 8
	// margin is how much less likely than the best one, in natural
	// logarithms, a text is for the rest of it not to be read.
	margin = 3
)

// best gives the log probability of each of texts after what was read, as
// logProbs, but only that of the first token for those much less likely than
// the best one already with it: the time is that of the tokens read.
func (l *loaded) best(texts []string) ([]float64, error) {
	if len(texts) <= fewTexts {
		return l.logProbs(texts)
	}
	firsts := make([]string, len(texts))
	for i, t := range texts {
		var err error
		if firsts[i], err = l.first(t); err != nil {
			return nil, err
		}
	}
	scores, err := l.logProbs(firsts)
	if err != nil {
		return nil, err
	}
	order := make([]int, len(texts)) // the most likely first tokens first
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(scores[b], scores[a]) })
	whole := func(is []int) error {
		if len(is) == 0 {
			return nil
		}
		ts := make([]string, len(is))
		for k, i := range is {
			ts[k] = texts[i]
		}
		ss, err := l.logProbs(ts)
		if err != nil {
			return err
		}
		for k, i := range is {
			scores[i] = ss[k]
		}
		return nil
	}
	likely, rest := order[:fewTexts], order[fewTexts:]
	if err := whole(likely); err != nil {
		return nil, err
	}
	top := scores[likely[0]]
	for _, i := range likely {
		top = max(top, scores[i])
	}
	n := 0
	for n < len(rest) && scores[rest[n]] > top-margin {
		n++
	}
	return scores, whole(rest[:n])
}

// first is the first token of text, or text when the token alone is not a
// text (a part of a character).
func (l *loaded) first(text string) (string, error) {
	tokens, err := l.model.Tokenize(text, false, true)
	if err != nil || len(tokens) == 0 {
		return text, err
	}
	first, err := l.model.TokenToPiece(tokens[0], true)
	if err != nil || !utf8.ValidString(first) || first == "" {
		return text, err
	}
	return first, nil
}

// RankCandidates ranks candidates by the log probability that the model
// gives to each after before. Of a reading with okurigana, okuri, they are
// the stems.
func (d *Dictionary) RankCandidates(ctx context.Context, typ engine.HenkanType, word, okuri, before string, candidates []string) ([]engine.Ranked, error) {
	reading, okuri, ok := model.Reading(typ, word, okuri)
	if !ok {
		return nil, nil
	}
	var out []engine.Ranked
	for _, c := range candidates {
		if model.Writable(c) {
			out = append(out, engine.Ranked{Candidate: c})
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	ranked := false
	err := d.run(ctx, func(_ context.Context, l *loaded) error {
		if !l.ranks {
			return nil
		}
		texts := make([]string, len(out))
		for i, r := range out {
			texts[i] = r.Candidate + okuri + l.end
		}
		if err := l.read(d.prompt(reading, before)); err != nil {
			return err
		}
		scores, err := l.best(texts)
		if err != nil {
			return err
		}
		for i, s := range scores {
			out[i].Score = s
		}
		ranked = true
		return nil
	})
	if !ranked {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b engine.Ranked) int { return cmp.Compare(b.Score, a.Score) })
	return out, nil
}

func (d *Dictionary) prompt(reading, before string) string {
	return d.p.Prompt(reading, model.SteadyContext(before, d.contextLength))
}

// RankReadings scores readings of text by the log probability that the model
// gives, after before, to each reading with after, the reading of what comes
// next, and then to text.
func (d *Dictionary) RankReadings(ctx context.Context, before, text string, readings []string, after string) (out []float64, err error) {
	if len(readings) == 0 || !model.Writable(text) || (after != "" && !model.Writable(after)) {
		return nil, nil
	}
	// What all the prompts begin with, and the rest of each, without and
	// with the text.
	start := d.prompt("", before)
	prompts := make([]string, len(readings))
	for i, r := range readings {
		prompts[i] = d.prompt(r+after, before)
		start = start[:model.CommonPrefix(start, prompts[i])]
	}
	if start == "" {
		return nil, nil
	}
	var texts []string
	for _, p := range prompts {
		texts = append(texts, p[len(start):], p[len(start):]+text)
	}
	err = d.run(ctx, func(_ context.Context, l *loaded) error {
		if !l.ranks {
			return nil
		}
		if err := l.read(start); err != nil {
			return err
		}
		scores, err := l.logProbs(texts)
		if err != nil {
			return err
		}
		out = make([]float64, len(readings))
		for i := range out {
			reading, both := scores[2*i], scores[2*i+1]
			out[i] = reading + model.TextWeight*(both-reading)
		}
		return nil
	})
	return out, err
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
	if typ != engine.OkuriNasi {
		return nil, nil
	}
	if _, _, ok := model.Reading(typ, word, ""); !ok {
		return nil, nil
	}
	var r llama.Result
	err := d.run(ctx, func(ctx context.Context, l *loaded) error {
		defer context.AfterFunc(ctx, func() { l.ctx.Interrupt() })()
		var err error
		// No longer than the reading, but for the likes of 𠮟 and "AI":
		// a token has a byte or more, and that of the end none.
		r, err = l.ctx.Generate(d.prompt(word, before), llama.Params{
			NPredict:    len(word) + 9,
			CachePrompt: true,
		})
		return err
	})
	// A conversion cut at the length, or in time, went wrong.
	if err != nil || r.Reason != llama.StopEOS || !server.Converted(word, r.Text) || !model.Writable(r.Text) {
		return nil, err
	}
	return []string{r.Text}, nil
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
	_ engine.Initializer       = (*Dictionary)(nil)
)
