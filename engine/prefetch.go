package engine

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// prefetchKey is a call of a dictionary made ahead (library.prefetch): the
// dictionary, by its index in library.all(), whether it ranks (Rerank) or
// looks up, and what it is asked.
type prefetchKey struct {
	index        int
	rank         bool
	typ          HenkanType
	word, before string
}

// prefetchCall is a call made ahead, and what it gave once done is closed.
type prefetchCall struct {
	done   chan struct{}
	cs     []string
	sure   bool
	ranked []Ranked
	err    error
	// cands are the candidates a CandidateRanker was told.
	cands []string
}

// prefetcher keeps the calls of the latest prefetch.
type prefetcher struct {
	mu     sync.Mutex
	calls  map[prefetchKey]*prefetchCall
	cancel context.CancelFunc
}

// prefetches reports whether the lookup of a reading without okurigana in
// d, of options opt, is made ahead: that of a server of conversion, which
// takes time (a ContextDictionary, or a SureDictionary with Prefer), not
// that of a file.
func prefetches(d Dictionary, opt option) bool {
	if _, ok := d.(SureDictionary); ok && opt.prefer {
		return true
	}
	_, ok := d.(ContextDictionary)
	return ok
}

// prefetch looks word, a reading without okurigana, up after before in the
// dictionaries of the servers (prefetches) and the Rerank ones, in the
// background, as a conversion would: the conversion takes what they gave
// (prefetched) instead of asking again. The calls of the prefetch before
// are canceled and forgotten.
func (l *library) prefetch(word, before string) {
	l.pre.mu.Lock()
	defer l.pre.mu.Unlock()
	if l.pre.cancel != nil {
		l.pre.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.pre.cancel = cancel
	l.pre.calls = map[prefetchKey]*prefetchCall{}
	for i, d := range l.all() {
		d, opt := unwrap(d)
		if skipped(d, opt) {
			continue
		}
		key := prefetchKey{index: i, typ: OkuriNasi, word: word, before: before}
		call := &prefetchCall{done: make(chan struct{})}
		switch {
		case opt.rerank:
			rd, ok := d.(RankDictionary)
			if !ok {
				continue
			}
			if _, ok := rd.(CandidateRanker); ok {
				// Two or more, as the conversion asks.
				if call.cands = l.localCandidates(ctx, word); len(call.cands) < 2 {
					continue
				}
			}
			key.rank = true
			go func() {
				defer close(call.done)
				call.ranked, call.err = lookupRank(ctx, rd, OkuriNasi, word, "", before, call.cands)
			}()
		case prefetches(d, opt):
			go func() {
				defer close(call.done)
				if sd, ok := d.(SureDictionary); ok && opt.prefer {
					call.cs, call.sure, call.err = sd.LookupSure(ctx, OkuriNasi, word, "", before)
					return
				}
				call.cs, call.err = d.(ContextDictionary).LookupContext(ctx, OkuriNasi, word, before)
			}()
		default:
			continue
		}
		l.pre.calls[key] = call
	}
}

// keep keeps what a dictionary just gave for key as if it was made ahead:
// the lookup that follows takes it instead of asking again. cands are the
// candidates it ranked, for a CandidateRanker. The calls kept before are
// canceled and forgotten.
func (l *library) keep(key prefetchKey, cands []string, ranked []Ranked, err error) {
	call := &prefetchCall{done: make(chan struct{}), cands: cands, ranked: ranked, err: err}
	close(call.done)
	l.pre.mu.Lock()
	defer l.pre.mu.Unlock()
	if l.pre.cancel != nil {
		l.pre.cancel()
		l.pre.cancel = nil
	}
	l.pre.calls = map[prefetchKey]*prefetchCall{key: call}
}

// ranker returns the RankDictionary of d, wrapped with Rerank or Blend and
// looked up now.
func ranker(d Dictionary) (RankDictionary, bool) {
	inner, opt := unwrap(d)
	rd, ok := inner.(RankDictionary)
	return rd, ok && opt.rerank && !skipped(inner, opt)
}

// prefetched returns the call made ahead for key, once it is done: ok is
// false for none, or one canceled (it is asked again then).
func (l *library) prefetched(ctx context.Context, key prefetchKey) (_ *prefetchCall, ok bool) {
	l.pre.mu.Lock()
	call := l.pre.calls[key]
	l.pre.mu.Unlock()
	if call == nil {
		return nil, false
	}
	select {
	case <-call.done:
	case <-ctx.Done():
		return nil, false
	}
	return call, !errors.Is(call.err, context.Canceled)
}

// prefetchedRank is prefetched for rd, which is to rank cands: a
// CandidateRanker told others is asked again (another dictionary, a server,
// gave more).
func (l *library) prefetchedRank(ctx context.Context, key prefetchKey, rd RankDictionary, cands []string) (*prefetchCall, bool) {
	call, ok := l.prefetched(ctx, key)
	if _, told := rd.(CandidateRanker); ok && told && !sameWords(call.cands, cands) {
		return nil, false
	}
	return call, ok
}

// sameWords reports whether a and b, each word once, are the same words in
// any order.
func sameWords(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// stopPrefetch cancels the calls of the prefetch (the plugin stops).
func (l *library) stopPrefetch() {
	l.pre.mu.Lock()
	defer l.pre.mu.Unlock()
	if l.pre.cancel != nil {
		l.pre.cancel()
	}
	l.pre.calls, l.pre.cancel = nil, nil
}
