// Package skkokuri is the goda-cmp.vim source "skkokuri" of goda-skk.vim: it
// completes the reading being typed (▽) with the candidates with okurigana
// of its splits ("おくり" gives 送り and 贈り, from "おくr"), as skkeleton's
// ddc.vim source skkeleton_okuri did. See package skk (its sibling) for the
// configuration.
package skkokuri

import (
	"context"
	"strings"

	"github.com/Shougo/goda-cmp.vim/cmp"
	"github.com/Shougo/goda.vim/sdk"

	"github.com/Shougo/goda-skk.vim/engine"
)

type data struct {
	reading   string
	candidate string
	inserted  string
}

// Params are the parameters of the source, set from Vim script
// (sourceParams) or in the configuration (cmp.Config.SourceParams).
type Params struct {
	// ShowReading puts the reading of each candidate in the menu of its
	// item, split as SKK writes it ("おく*り" for 送り), instead of the mark
	// of the source.
	ShowReading bool `json:"showReading"`
}

type source struct {
	p      *engine.Plugin
	params Params
}

// New returns the source, named "skkokuri", of the input method p with params,
// those of the binary: the source params of the options go over them.
func New(p *engine.Plugin, params Params) cmp.Source { return source{p: p, params: params} }

func (source) Name() string { return "skkokuri" }

// WithParams sets the parameters from Vim script (sourceParams), by their
// JSON names: {"showReading": true}.
func (s source) WithParams(p cmp.Params) (any, error) {
	np, err := cmp.PatchParams(s.params, p)
	if err != nil {
		return nil, err
	}
	s.params = np
	return s, nil
}

// CompletePosition is where the pre-edit starts, -1 without a reading.
func (s source) CompletePosition(_ context.Context, _ sdk.Host, c *cmp.Context) int {
	r, ok := s.p.Reading()
	if !ok || r.PreEdit == "" || r.Feed != "" || r.VimMode != c.Mode || !strings.HasSuffix(c.Input, r.PreEdit) {
		return -1
	}
	return len(c.Input) - len(r.PreEdit)
}

func (s source) Gather(ctx context.Context, _ sdk.Host, c *cmp.Context) (cmp.Gathered, error) {
	r, ok := s.p.Reading()
	// The reading changes with every key: ask again each time.
	g := cmp.Gathered{Start: len(c.Input), Incomplete: true}
	if !ok || r.PreEdit == "" || r.Feed != "" || r.VimMode != c.Mode || !strings.HasSuffix(c.Input, r.PreEdit) {
		return g, nil
	}
	g.Start = len(c.Input) - len(r.PreEdit)
	for _, oc := range s.p.CompleteOkuri(ctx, r) {
		word, note := engine.CandidateWord(oc.Candidate)
		it := cmp.Item{
			Word: word + oc.Okuri,
			Info: note,
			Dup:  1,
			// Matchers that compare with what is typed keep the items.
			FilterText: r.PreEdit,
			UserData:   data{oc.Reading, oc.Candidate, word + oc.Okuri},
		}
		// Pinned ★ and demoted ↓, as the list of candidates shows them.
		if m := engine.OrderMark(oc.Order); m != "" {
			it.Abbr = m + it.Word
		}
		if s.params.ShowReading {
			it.Menu = oc.SplitReading()
		}
		g.Items = append(g.Items, it)
	}
	return g, nil
}

// OnCompleteDone learns the candidate, which kakuteiUndo can take back.
func (s source) OnCompleteDone(ctx context.Context, h sdk.Host, a cmp.DoneArgs) error {
	if d, ok := a.Item.UserData.(data); ok {
		s.p.CompleteDone(ctx, h, engine.OkuriAri, d.reading, d.candidate, d.inserted)
	}
	return nil
}

// Resolve is told the item the user moved to: the key functions pin,
// demote and purgeCandidate act on its candidate (see
// engine.Plugin.SelectCompletion).
func (s source) Resolve(ctx context.Context, _ sdk.Host, a cmp.DoneArgs) (cmp.Item, error) {
	if d, ok := a.Item.UserData.(data); ok {
		s.p.SelectCompletion(ctx, engine.OkuriAri, d.reading, d.candidate)
	}
	return a.Item, nil
}

var (
	_ cmp.Source             = source{}
	_ cmp.CompleteDoner      = source{}
	_ cmp.Resolver           = source{}
	_ cmp.CompletePositioner = source{}
	_ cmp.Configurable       = source{}
)
