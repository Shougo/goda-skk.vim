// Package skk is the goda-cmp.vim source "skk" of goda-skk.vim: it completes
// the reading being typed (▽) with the candidates of the readings that start
// with it, as skkeleton's ddc.vim source skkeleton did. Those learned in this
// Vim come first. Package skkokuri has the source with okurigana; with the
// parameter okuri, this source has those too, mixed with the others.
//
// The source asks the input method directly, so the input method must be
// in the binary of goda-cmp.vim:
//
//	import (
//		"github.com/Shougo/goda-skk.vim/cmp/source/skk"
//		"github.com/Shougo/goda-skk.vim/cmp/source/skkokuri"
//		"github.com/Shougo/goda-skk.vim/engine"
//	)
//
//	p, err := engine.New(engine.Config{...})
//	b := cmp.New()
//	b.AddSource(skk.New(p, skk.Params{}))
//	b.AddSource(skkokuri.New(p, skkokuri.Params{}))
//	...
//	b.Main(p) // goda-cmp.vim and the input method, in one binary
//
// The items replace the pre-edit, marker included. Give the source no
// matchers and no sorters: the items are ordered already, and do not start
// with what is typed. The source says where the reading starts
// (cmp.CompletePositioner), whatever the keywordPattern.
//
//	"skk": {Matchers: []string{}, Sorters: []string{}},
package skk

import (
	"context"
	"slices"
	"strings"

	"github.com/Shougo/goda-cmp.vim/cmp"
	"github.com/Shougo/goda.vim/sdk"

	"github.com/Shougo/goda-skk.vim/engine"
)

type data struct {
	typ       engine.HenkanType
	reading   string
	candidate string
	inserted  string
	// typed is the reading typed, when the items have candidates of a
	// typo corrected (Params.Typo): for engine.Plugin.TypoDone.
	typed string
}

// Params are the parameters of the source, set from Vim script
// (sourceParams) or in the configuration (cmp.Config.SourceParams).
type Params struct {
	// ShowReading puts the reading of each candidate in the menu of its
	// item ("かんじ" for 漢字), instead of the mark of the source.
	ShowReading bool `json:"showReading"`
	// Okuri puts the candidates with okurigana too, those of the source
	// skkokuri (use it without that source), mixed with the others so
	// that the long readings do not push them down; and those learned
	// first, but those with more than one kana of okurigana after the
	// reading typed (see engine.Plugin.CompleteMixed). With
	// ShowReading, the reading of those is split as SKK writes it
	// ("おく*り" for 送り).
	Okuri bool `json:"okuri"`
	// Typo puts, after the first item, the candidates of the readings that
	// the keys typed may have been meant for, a key off, and each reading
	// in hiragana, when no reading of a dictionary file or of the user
	// dictionary starts with the reading typed (see
	// engine.Plugin.CompleteTypo): their menu is the reading corrected
	// ("→でんしゃ" for "でんさ" typed "denhsa"). With
	// engine.Config.TypoCorrection, the one chosen is learned in its
	// TypoFile (see engine.Plugin.TypoDone): it comes first among them,
	// also for a reading of a dictionary file, and they come first once
	// it was chosen 3 times, or for a short reading
	// (engine.Config.TypoFirstLength).
	Typo bool `json:"typo"`
}

type source struct {
	p      *engine.Plugin
	params Params
}

// New returns the source, named "skk", of the input method p with params,
// those of the binary: the source params of the options go over them.
func New(p *engine.Plugin, params Params) cmp.Source { return source{p: p, params: params} }

func (source) Name() string { return "skk" }

// WithParams sets the parameters from Vim script (sourceParams), by their
// JSON names: {"showReading": true, "okuri": true}.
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
	if !ok || r.PreEdit == "" || r.VimMode != c.Mode || !strings.HasSuffix(c.Input, r.PreEdit) {
		return -1
	}
	return len(c.Input) - len(r.PreEdit)
}

func (s source) Gather(ctx context.Context, _ sdk.Host, c *cmp.Context) (cmp.Gathered, error) {
	r, ok := s.p.Reading()
	// The reading changes with every key: ask again each time.
	g := cmp.Gathered{Start: len(c.Input), Incomplete: true}
	if !ok || r.PreEdit == "" || r.VimMode != c.Mode || !strings.HasSuffix(c.Input, r.PreEdit) {
		return g, nil
	}
	g.Start = len(c.Input) - len(r.PreEdit)
	r.Before = c.Input[:g.Start]
	var cs []engine.OkuriCompletion
	if s.params.Okuri {
		cs = s.p.CompleteMixed(ctx, r)
	} else {
		for _, co := range s.p.Complete(ctx, r) {
			cs = append(cs, engine.OkuriCompletion{Reading: co.Reading, Candidate: co.Candidate})
		}
	}
	// typo: the candidates of a typo corrected, from typoAt. The items
	// before are those of the servers (no dictionary file has the
	// reading): they come after the first (a conversion of the reading
	// typed by dictionary/karukan), or first for a short reading or once
	// the fix learned was chosen often enough (as in a conversion).
	var typo []engine.OkuriCompletion
	var typos []engine.Completion
	if s.params.Typo {
		typos = s.p.CompleteTypo(ctx, r)
		for _, co := range typos {
			typo = append(typo, engine.OkuriCompletion{Reading: co.Reading, Candidate: co.Candidate, Order: co.Order})
		}
	}
	typoAt := min(1, len(cs))
	if len(typo) > 0 && s.p.TypoFirst(r.Kana, typos) {
		typoAt = 0
	}
	cs = slices.Insert(cs, typoAt, typo...)
	// seen: the words put, which the others do not repeat (当たり of あたり,
	// and of あたr with り).
	seen := map[string]bool{}
	for i, co := range cs {
		word, note := engine.CandidateWord(co.Candidate)
		if word == "" {
			continue
		}
		word += co.Okuri
		if s.params.Okuri {
			if seen[word] {
				continue
			}
			seen[word] = true
		}
		d := data{typ: engine.OkuriNasi, reading: co.Reading, candidate: co.Candidate, inserted: word}
		if len(typo) > 0 && co.Okuri == "" {
			d.typed = r.Kana
		}
		if co.Okuri != "" {
			d.typ = engine.OkuriAri
		}
		it := cmp.Item{
			Word: word,
			Info: note,
			Dup:  1,
			// Matchers that compare with what is typed keep the items.
			FilterText: r.PreEdit,
			UserData:   d,
		}
		// Pinned ★ and demoted ↓, as the list of candidates shows them.
		if m := engine.OrderMark(co.Order); m != "" {
			it.Abbr = m + word
		}
		switch {
		case typoAt <= i && i < typoAt+len(typo):
			it.Menu = "→" + co.Reading
		case s.params.ShowReading:
			it.Menu = co.SplitReading()
		}
		g.Items = append(g.Items, it)
	}
	return g, nil
}

// OnCompleteDone learns the candidate, which kakuteiUndo can take back.
func (s source) OnCompleteDone(ctx context.Context, h sdk.Host, a cmp.DoneArgs) error {
	if d, ok := a.Item.UserData.(data); ok {
		s.p.CompleteDone(ctx, h, d.typ, d.reading, d.candidate, d.inserted)
		if d.typed != "" {
			s.p.TypoDone(d.typed, d.reading, d.candidate)
		}
	}
	return nil
}

// Resolve is told the item the user moved to: the key functions pin,
// demote and purgeCandidate act on its candidate (see
// engine.Plugin.SelectCompletion).
func (s source) Resolve(ctx context.Context, _ sdk.Host, a cmp.DoneArgs) (cmp.Item, error) {
	if d, ok := a.Item.UserData.(data); ok {
		s.p.SelectCompletion(ctx, d.typ, d.reading, d.candidate)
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
