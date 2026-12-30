// Package setsuna is a dictionary of goda-skk.vim that converts phrases with
// the engine of Setsuna IME (https://github.com/esehehelp/setsuna-ime), a
// small model that writes the whole conversion at once and takes about 20
// milliseconds for a sentence:
//
//	Dictionaries: []engine.Dictionary{
//		engine.NewJisyo("~/.skk/SKK-JISYO.L", ""),
//		engine.Fallback(engine.NoLearn(setsuna.New(setsuna.Params{}))),
//	},
//
// There is no server: the dictionary runs "setsuna-engine daemon" and talks
// to it by its standard input and output. The command
// dictionary/setsuna/install downloads the engine and the models.
//
// It converts readings without okurigana as one phrase after the text before
// them (an engine.ContextDictionary), and, with CompleteLength, completes the
// reading typed with its conversion (an engine.ContextCompleter). The engine
// cannot be told the candidates of the other dictionaries: to order them
// (engine.Blend), use another one.
package setsuna

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Shougo/goda-skk.vim/dictionary/internal/model"
	"github.com/Shougo/goda-skk.vim/dictionary/internal/server"
	"github.com/Shougo/goda-skk.vim/engine"
)

const (
	// maxReading is the longest reading that the engine takes, in
	// characters.
	maxReading = 1024
	// retryAfter is how long an engine that failed is left alone.
	retryAfter = 5 * time.Second
)

// Params are the settings of the dictionary.
type Params struct {
	// Directory has the engine and the models (default goda-skk/setsuna in
	// $XDG_DATA_HOME, or ~/.local/share, where dictionary/setsuna/install
	// puts them). The paths below are from it, unless they are absolute or
	// begin with "~/".
	Directory string
	// Engine is setsuna-engine (default "setsuna-engine", with ".exe" on
	// MS-Windows).
	Engine string
	// Model is the manifest of the model that converts (default
	// DefaultModel).
	Model string
	// Reranker is the manifest of the model that orders the conversions
	// (default DefaultReranker, new("") for none).
	Reranker *string
	// Analyzer is the manifest of the analyzer that reads the text before
	// the reading, for the model to tell what it is about (default
	// DefaultAnalyzer, new("") for none).
	Analyzer *string
	// Args are more arguments of "setsuna-engine daemon".
	Args []string
	// Candidates is the number of candidates at most (default 5; the engine
	// gives up to 20, those in hiragana only or katakana only among them,
	// which are left out).
	Candidates int
	// ContextLength is how many characters of the text before the reading
	// the engine is told (default 40, new(0) for none).
	ContextLength *int
	// CompleteLength is the length, in kana, from which the reading typed
	// is completed with its conversion after the text before it (0, the
	// default: it completes nothing). The engine runs at every key then.
	CompleteLength int
	// Timeout bounds a request (default 1 second).
	Timeout time.Duration
}

// The manifests in Params.Directory by default.
const (
	DefaultModel    = "Diphylleia-v1.1-flash/Diphylleia-v1.1-flash.manifest.json"
	DefaultReranker = "Primula-v1.1-small/Primula-v1.1-small.manifest.json"
	DefaultAnalyzer = "nid-ma-v2-600k-tb-packed/analyzer.manifest.json"
)

// Dictionary is setsuna-engine as a dictionary.
type Dictionary struct {
	p             Params
	contextLength int

	// busy holds an item while a request is made: the engine answers one at
	// a time.
	busy chan struct{}

	mu       sync.Mutex
	proc     *process // the engine running, or nil
	failedAt time.Time
	closed   bool
}

// New returns the dictionary. The engine starts with the plugin.
func New(p Params) *Dictionary {
	if p.Engine == "" {
		p.Engine = engineName
	}
	if p.Model == "" {
		p.Model = DefaultModel
	}
	if p.Reranker == nil {
		p.Reranker = new(DefaultReranker)
	}
	if p.Analyzer == nil {
		p.Analyzer = new(DefaultAnalyzer)
	}
	if p.Candidates <= 0 {
		p.Candidates = 5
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

// command is the engine and its arguments.
func (d *Dictionary) command() ([]string, error) {
	dir, err := model.Expand(d.p.Directory)
	if dir == "" && err == nil {
		dir, err = model.DataDirectory("setsuna")
	}
	if err != nil {
		return nil, err
	}
	path := func(p string) string {
		p, perr := model.Expand(p)
		err = errors.Join(err, perr)
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(dir, p)
	}
	args := []string{path(d.p.Engine), "daemon", "--manifest", path(d.p.Model)}
	if *d.p.Reranker != "" {
		args = append(args, "--reranker", path(*d.p.Reranker))
	}
	if *d.p.Analyzer != "" {
		args = append(args, "--analyzer", path(*d.p.Analyzer))
	}
	return append(args, d.p.Args...), err
}

// running returns the engine, started if it does not run; nil without an
// error when it failed a moment ago, or after Close.
func (d *Dictionary) running() (*process, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, nil
	}
	if d.proc != nil && !d.proc.exited() {
		return d.proc, nil
	}
	if !d.failedAt.IsZero() && time.Since(d.failedAt) < retryAfter {
		return nil, nil
	}
	d.proc = nil
	command, err := d.command()
	if err == nil {
		d.proc, err = start(command)
	}
	if err != nil {
		d.failedAt = time.Now()
		return nil, err
	}
	return d.proc, nil
}

// failed is what stopped the engine p while it was needed: it is not started
// again at once.
func (d *Dictionary) failed(p *process) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	d.failedAt = time.Now()
	return p.err()
}

// Init starts the engine, and waits until it has read the models.
func (d *Dictionary) Init(ctx context.Context) error {
	p, err := d.running()
	if err == nil && p != nil {
		select {
		case <-p.ready:
		case <-ctx.Done():
		case <-p.done:
			err = d.failed(p)
		}
	}
	if err != nil {
		return fmt.Errorf("setsuna: %w", err)
	}
	return nil
}

// Close stops the engine.
func (d *Dictionary) Close() error {
	d.mu.Lock()
	d.closed = true
	p := d.proc
	d.mu.Unlock()
	if p != nil {
		p.stop()
	}
	return nil
}

// ask makes the request r. It returns nil without an error when there is no
// answer this time: the engine still reads the models, failed a moment ago,
// or did not answer in time.
func (d *Dictionary) ask(ctx context.Context, r request) (*response, error) {
	ctx, cancel := context.WithTimeout(ctx, d.p.Timeout)
	defer cancel()
	select {
	case d.busy <- struct{}{}:
	case <-ctx.Done():
		return nil, nil
	}
	defer func() { <-d.busy }()
	p, err := d.running()
	if p == nil {
		return nil, err
	}
	a, err := p.ask(ctx, r)
	switch {
	case errors.Is(err, errExited):
		return nil, d.failed(p)
	case ctx.Err() != nil:
		return nil, nil
	}
	return a, err
}

// Lookup is LookupContext with no text before.
func (d *Dictionary) Lookup(ctx context.Context, typ engine.HenkanType, word string) ([]string, error) {
	return d.LookupContext(ctx, typ, word, "")
}

// LookupContext gives the conversions of word, without okurigana, as one
// phrase after before.
func (d *Dictionary) LookupContext(ctx context.Context, typ engine.HenkanType, word, before string) ([]string, error) {
	if typ != engine.OkuriNasi || utf8.RuneCountInString(word) > maxReading {
		return nil, nil
	}
	if _, _, ok := model.Reading(typ, word, ""); !ok {
		return nil, nil
	}
	a, err := d.ask(ctx, request{Reading: word, Context: model.Context(before, d.contextLength)})
	if err != nil {
		return nil, fmt.Errorf("setsuna: %w", err)
	}
	if a == nil {
		return nil, nil
	}
	var out []string
	for _, c := range a.Candidates {
		if len(out) == d.p.Candidates {
			break
		}
		if server.Converted(word, c) && model.Writable(c) && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out, nil
}

// Complete is CompleteContext with no text before.
func (d *Dictionary) Complete(ctx context.Context, prefix string) ([]engine.Entry, error) {
	return d.CompleteContext(ctx, prefix, "")
}

// CompleteContext gives the conversions of reading after before, as an entry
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
	_ engine.ContextDictionary = (*Dictionary)(nil)
	_ engine.ContextCompleter  = (*Dictionary)(nil)
	_ engine.Initializer       = (*Dictionary)(nil)
)
