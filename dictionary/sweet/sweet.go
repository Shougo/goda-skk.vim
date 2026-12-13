// Package sweet is a dictionary of goda-skk.vim that asks sweet-server of
// Sweet IME (https://github.com/frost-1256/sweet-ime): a lattice of the
// dictionaries of Mozc and SudachiDict, reranked by a small language model
// (zenz) when it is given one, converting in a few milliseconds on the
// local machine:
//
//	Dictionaries: []engine.Dictionary{
//		engine.NewJisyo("~/.skk/SKK-JISYO.L", ""),
//		sweet.New(sweet.Params{}),
//	},
//
// sweet-server has the API of karukan-server: it is a dictionary of
// convserver, see convserver for what it does.
package sweet

import (
	"net/http"
	"time"

	"github.com/Shougo/goda-skk.vim/dictionary/convserver"
	"github.com/Shougo/goda-skk.vim/engine"
)

// DefaultURL is where sweet-server listens by default (that of
// karukan-server).
const DefaultURL = convserver.DefaultURL

// Params are the settings of the dictionary, those of convserver.Params.
type Params struct {
	// URL of sweet-server (default DefaultURL).
	URL string
	// Candidates is the number of candidates asked for (default 5).
	Candidates int
	// ContextLength: convserver.Params.ContextLength.
	ContextLength *int
	// OkuriAri: convserver.Params.OkuriAri.
	OkuriAri bool
	// Margin: convserver.Params.Margin. sweet-server after Sweet IME 2.2.0
	// gives the scores of the candidates its model ranks (log
	// probabilities); an older one gives none, and its first candidate is
	// always sure.
	Margin *float64
	// CompleteLength: convserver.Params.CompleteLength.
	CompleteLength int
	// Timeout bounds a request (default 1 second).
	Timeout time.Duration
	// Client makes the requests (default http.DefaultClient).
	Client *http.Client
}

// Dictionary is sweet-server as a dictionary: a type of its own, so that
// the conversion log (engine.Config.ConvertLog) says it.
type Dictionary struct {
	*convserver.Dictionary
}

// New returns the dictionary.
func New(p Params) *Dictionary {
	return &Dictionary{convserver.New(convserver.Params{
		URL:            p.URL,
		Name:           "sweet",
		Candidates:     p.Candidates,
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
