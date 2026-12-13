// Package karukan is a dictionary of goda-skk.vim that asks karukan-server
// (https://github.com/togatoga/karukan), a neural kana-kanji conversion
// engine running a small language model with llama.cpp on the local
// machine:
//
//	Dictionaries: []engine.Dictionary{
//		engine.NewJisyo("~/.skk/SKK-JISYO.L", ""),
//		karukan.New(karukan.Params{}),
//	},
//
// It is a dictionary of convserver (the API of karukan-server), with the
// model and the beam search of karukan: see convserver for what it does.
package karukan

import (
	"net/http"
	"time"

	"github.com/Shougo/goda-skk.vim/dictionary/convserver"
	"github.com/Shougo/goda-skk.vim/engine"
)

// DefaultURL is where karukan-server listens by default.
const DefaultURL = convserver.DefaultURL

// Params are the settings of the dictionary: those of convserver.Params,
// and karukan's.
type Params struct {
	// URL of karukan-server (default DefaultURL).
	URL string
	// Model is the key of the model in the [models] table of karukan's
	// config.toml (default: the server's default model).
	Model string
	// Candidates is the number of candidates asked for (default 5).
	Candidates int
	// BeamSearch is the beam search of the server: "" (the server's
	// default, the full beam search) or "d1_greedy" (faster).
	BeamSearch string
	// ContextLength: convserver.Params.ContextLength.
	ContextLength *int
	// OkuriAri: convserver.Params.OkuriAri.
	OkuriAri bool
	// Margin: convserver.Params.Margin.
	Margin *float64
	// CompleteLength: convserver.Params.CompleteLength.
	CompleteLength int
	// Timeout bounds a request (default 1 second).
	Timeout time.Duration
	// Client makes the requests (default http.DefaultClient).
	Client *http.Client
}

// Dictionary is karukan-server as a dictionary: a type of its own, so that
// the conversion log (engine.Config.ConvertLog) says it.
type Dictionary struct {
	*convserver.Dictionary
}

// New returns the dictionary.
func New(p Params) *Dictionary {
	extra := map[string]any{}
	if p.Model != "" {
		extra["model"] = p.Model
	}
	if p.BeamSearch != "" {
		extra["beam_search_type"] = p.BeamSearch
	}
	return &Dictionary{convserver.New(convserver.Params{
		URL:            p.URL,
		Name:           "karukan",
		Candidates:     p.Candidates,
		Extra:          extra,
		ContextLength:  p.ContextLength,
		OkuriAri:       p.OkuriAri,
		Margin:         p.Margin,
		CompleteLength: p.CompleteLength,
		Timeout:        p.Timeout,
		Client:         p.Client,
	})}
}

var (
	_ engine.OkuriDictionary   = (*Dictionary)(nil)
	_ engine.SureDictionary    = (*Dictionary)(nil)
	_ engine.RankDictionary    = (*Dictionary)(nil)
	_ engine.ContextDictionary = (*Dictionary)(nil)
	_ engine.ContextCompleter  = (*Dictionary)(nil)
)
