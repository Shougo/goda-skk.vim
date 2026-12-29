package engine

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Dictionary gives the candidates of a reading. A dictionary that cannot
// answer (a server that is down) returns an error; the others are still
// used.
type Dictionary interface {
	// Lookup returns the candidates of word ("かんじ", or "おくr" for
	// OkuriAri), each maybe with an annotation after ";".
	Lookup(ctx context.Context, typ HenkanType, word string) ([]string, error)
	// Complete returns the okuri-nasi entries whose reading starts with
	// prefix, for completion.
	Complete(ctx context.Context, prefix string) ([]Entry, error)
}

// Entry is an entry of a dictionary: a reading and its candidates.
type Entry struct {
	Word       string
	Candidates []string
}

// ContextDictionary is a Dictionary that converts better knowing the text
// before the reading (dictionary/karukan): LookupContext is called instead of
// Lookup, with before, the text of the line before the reading (empty on the
// command line of a terminal job). Only a dictionary that keeps the text on
// the machine should be one: the text may be anything in the buffer.
type ContextDictionary interface {
	Dictionary
	LookupContext(ctx context.Context, typ HenkanType, word, before string) ([]string, error)
}

// ContextCompleter is a Dictionary that completes the reading typed by
// converting it knowing the text before it (dictionary/convserver: the
// phrase of a long reading, as soon as it is typed): CompleteContext is
// called instead of Complete for the whole reading typed (not with romaji
// not yet kana), with before, the text of the line before the reading
// (Reading.Before; not the lines before it, which would ask Vim at every
// key). Its entries are of that reading. Rerank(d) completes nothing.
type ContextCompleter interface {
	Dictionary
	CompleteContext(ctx context.Context, reading, before string) ([]Entry, error)
}

// SureDictionary is a dictionary that says, with its candidates, whether it
// is sure of the first: wrapped with Prefer, LookupSure is called instead of
// the other lookups (okuri is the okurigana typed of a reading with
// okurigana, "" for one without), and its first candidate comes first only
// when it is sure (dictionary/karukan: by the scores of the model).
type SureDictionary interface {
	Dictionary
	LookupSure(ctx context.Context, typ HenkanType, word, okuri, before string) (candidates []string, sure bool, err error)
}

// RankDictionary is a dictionary that ranks the candidates of a reading by
// the text before it, with a score for each (dictionary/karukan: the log
// probability of the model): wrapped with Rerank or Blend, LookupRank is called
// instead of the other lookups (okuri as for SureDictionary).
type RankDictionary interface {
	Dictionary
	LookupRank(ctx context.Context, typ HenkanType, word, okuri, before string) ([]Ranked, error)
}

// CandidateRanker is a RankDictionary that is told the candidates to rank
// (dictionary/llama: the model scores those, and finds none itself):
// RankCandidates is called instead of LookupRank, with the words found by
// the other dictionaries (okuri as for SureDictionary).
type CandidateRanker interface {
	RankDictionary
	RankCandidates(ctx context.Context, typ HenkanType, word, okuri, before string, candidates []string) ([]Ranked, error)
}

// lookupRank asks rd to rank: a CandidateRanker, the candidates cands.
func lookupRank(ctx context.Context, rd RankDictionary, typ HenkanType, word, okuri, before string, cands []string) ([]Ranked, error) {
	if cr, ok := rd.(CandidateRanker); ok {
		if len(cands) == 0 {
			return nil, nil
		}
		return cr.RankCandidates(ctx, typ, word, okuri, before, cands)
	}
	return rd.LookupRank(ctx, typ, word, okuri, before)
}

// Scorer is a dictionary that gives no candidates, but scores those of the
// others by the text before the reading (dictionary/stats): wrapped with
// Blend, Score is called instead of the lookups, with the words found
// (okuri as for SureDictionary). It returns the score of each, higher for a
// more likely one, in natural logarithms, or none (nil) when it cannot tell.
type Scorer interface {
	Dictionary
	Score(ctx context.Context, typ HenkanType, word, okuri, before string, candidates []string) ([]float64, error)
}

// ReadingRanker is a dictionary that tells which reading a text has where it
// is (dictionary/llama: 市場 is いちば after "魚の", しじょう after "株式"),
// for the reconversion of a text with several (reconvertText): RankReadings
// returns the score of each of readings, higher for a more likely one, in
// natural logarithms, or none (nil) when it cannot tell. after is the reading
// of the text after it ("": unknown).
type ReadingRanker interface {
	Dictionary
	RankReadings(ctx context.Context, before, text string, readings []string, after string) ([]float64, error)
}

// PhraseReviewer is a dictionary that tells where a phrase, a reading
// converted whole after the text before, may be wrong (dictionary/llama: the
// model nearly wrote another character there), for Config.DoubtMargin. Without
// one, a CandidateRanker ranks the phrase among others (rankReviewer). It
// returns nil when it cannot tell, and an empty slice for no doubt.
type PhraseReviewer interface {
	Dictionary
	ReviewPhrase(ctx context.Context, reading, before, phrase string) ([]Doubt, error)
}

// Doubt is what may be in a phrase, from its byte Start, instead of what is
// there: Other, the first characters of it. Margin is how much more likely
// what is there is, in natural logarithms (negative: Other is).
type Doubt struct {
	Start  int
	Other  string
	Margin float64
}

// Ranked is a candidate of a RankDictionary and its score, higher for a
// more likely one (NaN: unknown).
type Ranked struct {
	Candidate string
	Score     float64
}

// OkuriDictionary is a ContextDictionary that also converts a reading with
// okurigana knowing the okurigana typed ("い" of "おおi"): LookupOkuri is
// called instead of LookupContext for one, with okuri.
type OkuriDictionary interface {
	ContextDictionary
	LookupOkuri(ctx context.Context, word, okuri, before string) ([]string, error)
}

// Initializer is a Dictionary that prepares itself (reads its file) when
// the plugin starts, in the background.
type Initializer interface {
	Init(ctx context.Context) error
}

// NoLearn returns d whose candidates are not learned in the user
// dictionary when they are confirmed, unless a dictionary that is not
// NoLearn gives them too: the phrases converted by dictionary/karukan would
// fill it with entries used once.
func NoLearn(d Dictionary) Dictionary {
	o := wrap(d)
	o.noLearn = true
	return o
}

// Fallback returns d that is looked up only when the dictionaries before
// it, the user dictionary included, give no candidates: dictionary/karukan
// after the dictionary files, for the readings they do not have.
func Fallback(d Dictionary) Dictionary {
	o := wrap(d)
	o.fallback = true
	return o
}

// Prefer returns d whose first candidate comes first, before those of the
// dictionaries before it and the order they learned, when the text before
// the reading is known: dictionary/karukan tells the words of a reading by
// it ("汽車" after "駅のホームに", "掻" of "かk" after "恥を"), where the user
// dictionary puts the one confirmed last. Without the text, the order is
// theirs, and so it is when d, a SureDictionary, is not sure of its first.
// Fallback(d) is looked up only when they give no candidates, so it never
// comes first.
func Prefer(d Dictionary) Dictionary {
	o := wrap(d)
	o.prefer = true
	return o
}

// Rerank returns d that orders the candidates of the dictionaries before it,
// and gives none of its own: those d ranks come first, in its order, then
// the others in theirs. d is asked only for a reading with two candidates
// or more. Where the user dictionary learned the first, the one confirmed
// last stays first, unless d ranks another first by margin more than it
// (its score minus that of the one learned; math.Inf(1): never); the
// others are not moved. dictionary/karukan with a model of zenz-v3.2 tells
// most homophones by the text before them, but loses to the order learned
// in ordinary text: in "こころ", with SKK-JISYO.L, 86.1% of the first
// candidates are right ordered by it, 87.6% by the order learned, and
// 88.3% with Rerank (margin 3, which keeps 72.1% of the homophones of
// ja-homophone-bench right, where the order learned has 42.5%).
func Rerank(d Dictionary, margin float64) Dictionary {
	o := wrap(d)
	o.rerank = true
	o.margin = margin
	return o
}

// Blend returns d that orders the candidates of the dictionaries before it,
// and gives none of its own, as Rerank does, but by a sum of scores of each:
// what d says (its score and its place in the order of d) times weight (1
// suits most), the order learned, the text before those confirmed
// (Config.StudyFile) and the order of the dictionaries (blend.go). Where
// Rerank takes either the order learned or the first of d, a word learned
// wins here over a better one never confirmed, and d and StudyFile choose
// together among those learned. Each Blend dictionary adds its own scores.
// When none ranks a candidate (the server is down), the order is that
// without them. d may be a Scorer too, which needs no server: a word never
// confirmed that it puts first by far wins over those learned.
func Blend(d Dictionary, weight float64) Dictionary {
	o := wrap(d)
	o.rerank = true
	o.blend = true
	o.weight = weight
	return o
}

// NoWait returns d skipped while it is still being read, rather than
// waited for: a large dictionary file (engine.NewJisyo) read when the plugin
// starts gives no candidates to a conversion or a completion before it is
// read, where the others do. A dictionary that is not read first (not an
// Initializer) is always looked up.
func NoWait(d Dictionary) Dictionary {
	o := wrap(d)
	o.noWait = true
	return o
}

// readier is an Initializer that tells whether it is ready (Init done),
// for NoWait.
type readier interface {
	ready() bool
}

// skipped reports whether d, of options opt, is not looked up now: NoWait
// and still being read.
func skipped(d Dictionary, opt option) bool {
	r, ok := d.(readier)
	return opt.noWait && ok && !r.ready()
}

// option is a dictionary with the options of NoLearn, Fallback, Prefer,
// Rerank (and its margin), Blend (a rerank too, and its weight) and NoWait.
type option struct {
	Dictionary
	noLearn, fallback, prefer, rerank, blend, noWait bool
	margin, weight                                   float64
}

// wrap returns d with its options, NoLearn(Fallback(d)) being one option.
func wrap(d Dictionary) *option {
	if o, ok := d.(*option); ok {
		c := *o
		return &c
	}
	return &option{Dictionary: d}
}

// unwrap returns the dictionary of d and its options: the dictionary of an
// option is what is a ContextDictionary, an Initializer or an io.Closer.
func unwrap(d Dictionary) (Dictionary, option) {
	if o, ok := d.(*option); ok {
		return o.Dictionary, *o
	}
	return d, option{}
}

// blockDictionary is a dictionary in the SKK format, whose entries with
// okurigana may have okuri blocks: lookupOkuri is called for a reading with
// okurigana, with the okurigana typed.
type blockDictionary interface {
	lookupOkuri(ctx context.Context, word, okuri string) ([]string, error)
}

// library looks the dictionaries up in order, merging their candidates.
type library struct {
	user  *UserDictionary
	dicts []Dictionary
	logf  func(format string, args ...any)
	// maxLearn: a longer reading is not learned (0: no limit).
	maxLearn int
	// sahen: Config.SahenConvert.
	sahen bool
	// conversions are the latest ones confirmed, the latest last, for
	// reconversion (they outlive the contexts).
	conversions []*kakuteiRecord
	// order: the candidates pinned and demoted (Config.OrderFile).
	order *candidateOrder
	// study: the candidates learned with the words before (Config.StudyFile).
	study *candidateStudy
	// typoFixes: the typos fixed by typing again (Config.TypoFile).
	typoFixes *typoFixes
	// tracing: lookupOkuri keeps trace, what it found (Config.ConvertLog).
	tracing bool
	trace   *lookupTrace
	// pre: the calls of the dictionaries made ahead (prefetch).
	pre prefetcher
	// review: the phrase reviewed (Config.DoubtMargin).
	review reviewer

	mu sync.Mutex
	// unlearned are the words of the candidates (candidateWord) that only
	// NoLearn dictionaries gave, by reading.
	unlearned map[learnKey]map[string]bool
}

type learnKey struct {
	typ  HenkanType
	word string
}

// maxUnlearned bounds the readings kept in library.unlearned: a candidate
// is confirmed soon after it is looked up.
const maxUnlearned = 256

func (l *library) all() []Dictionary {
	var ds []Dictionary
	if l.user != nil {
		ds = append(ds, l.user)
	}
	return append(ds, l.dicts...)
}

// hasContext reports whether a dictionary is told the text before the
// reading.
func (l *library) hasContext() bool {
	for _, d := range l.all() {
		d, _ := unwrap(d)
		switch d.(type) {
		case ContextDictionary, RankDictionary:
			return true
		}
	}
	return false
}

// remember records the candidates of word that are not learned: in place
// of those recorded before (a lookup), or with them (a completion, which
// sees part of the dictionaries).
func (l *library) remember(typ HenkanType, word string, cands map[string]bool, replace bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := learnKey{typ, word}
	if len(cands) == 0 {
		if replace {
			delete(l.unlearned, k)
		}
		return
	}
	if l.unlearned == nil || len(l.unlearned) >= maxUnlearned {
		l.unlearned = map[learnKey]map[string]bool{}
	}
	if old := l.unlearned[k]; !replace && old != nil {
		for c := range cands {
			old[c] = true
		}
		return
	}
	l.unlearned[k] = cands
}

// isUnlearned reports whether the candidate of word whose word (see
// candidateWord) is candidate is not learned.
func (l *library) isUnlearned(typ HenkanType, word, candidate string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.unlearned[learnKey{typ, word}][candidate]
}

// lookup returns the candidates of word from every dictionary, each word
// once (the first, whatever the annotations of the others), with readings
// of numbers converted (see numberWord). before gives the
// text before the reading, for a ContextDictionary (nil: unknown); it is
// called only when one is looked up, once.
func (l *library) lookup(ctx context.Context, typ HenkanType, word string, before func() string) []string {
	return l.lookupOkuri(ctx, typ, word, "", before)
}

// lookupOkuri is lookup with the okurigana typed of a reading with
// okurigana, for an OkuriDictionary ("": unknown).
func (l *library) lookupOkuri(ctx context.Context, typ HenkanType, word, okuri string, before func() string) []string {
	out, _ := l.lookupWith(ctx, typ, word, okuri, false, before)
	return out
}

// lookupFallback is lookupOkuri, and whether the candidates are those of a
// Fallback dictionary, the others giving none.
func (l *library) lookupFallback(ctx context.Context, typ HenkanType, word, okuri string, before func() string) ([]string, bool) {
	return l.lookupWith(ctx, typ, word, okuri, false, before)
}

// lookupBlocks is lookup of a reading with okurigana typed with okuri for
// the okuri blocks only (see blockDictionary): the other dictionaries are
// looked up as without it. The completion splits a reading every way, at
// every key: an OkuriDictionary (karukan) would be asked for each.
func (l *library) lookupBlocks(ctx context.Context, word, okuri string) []string {
	out, _ := l.lookupWith(ctx, OkuriAri, word, okuri, true, nil)
	return out
}

// lookupWith is lookupFallback, okuri for the okuri blocks only with
// blocksOnly.
func (l *library) lookupWith(ctx context.Context, typ HenkanType, word, okuri string, blocksOnly bool, before func() string) ([]string, bool) {
	if !blocksOnly {
		l.interruptReview()
	}
	q := lookupQuery{l: l, typ: typ, word: word, okuri: okuri, typed: okuri}
	x := lookupScratch{before: before, seen: map[string]int{}, learned: map[string]bool{}}
	if blocksOnly {
		q.typed = ""
	}
	if l.user != nil {
		l.user.reload()
	}
	var f lookupFound
	if l.tracing && !blocksOnly {
		f.trace = &lookupTrace{sources: map[string][]string{}, times: map[string]float64{}, context: -1}
	}
	pattern := numberWord(word)
	var rankers []int
	fellBack := false
	for i, d := range l.all() {
		if i == 1 && l.user != nil {
			q.learned = len(f.out)
		}
		d, opt := unwrap(d)
		if (opt.fallback && len(f.out) > 0) || skipped(d, opt) {
			continue
		}
		if opt.rerank {
			// It orders the candidates, those of the inflections too.
			rankers = append(rankers, i)
			continue
		}
		fellBack = fellBack || opt.fallback
		q.index = i
		q.lookupIn(ctx, &f, &x, dictionaryName(i, d), d, opt, pattern)
	}
	q.lookupInflected(ctx, &f, &x)
	blended := false
	if !blocksOnly && pattern == word {
		blended = q.order(ctx, &f, &x, rankers)
	}
	q.putPreferredFirst(&f, &x)
	// Learned after the words before, whatever the dictionaries, the order
	// learned and Prefer say: but not the completions, nor again after
	// Blend, whose sum has it.
	if !blocksOnly && !blended {
		f.out = l.study.apply(x.beforeText, typ, word, f.out)
	}
	if fellBack && !blocksOnly && typ == OkuriNasi {
		q.convertPhrase(ctx, &f, &x)
	}
	// Pinned and demoted, whatever all those say.
	f.out = l.order.apply(typ, word, f.out)
	l.remember(typ, word, x.unlearned(f.out), true)
	q.finishTrace(&f, &x)
	return f.out, fellBack && len(f.out) > 0
}

// lookupQuery is one lookup of lookupWith: what is asked, and where it
// is. What it finds is in a lookupFound, with a lookupScratch.
type lookupQuery struct {
	l     *library
	typ   HenkanType
	word  string
	okuri string
	// typed: the okurigana for the dictionaries that convert with it.
	typed string
	// name: that of the dictionary looked up, for trace; index: its
	// index in library.all(), for the calls made ahead (prefetch).
	name  string
	index int
	// preferred: the first word of a Prefer dictionary, with the text.
	preferred string
	// learned: how many of the first candidates are the user dictionary's.
	// Prefer does not take the place of the first of them (a homophone
	// chosen by the text before was wrong where it did).
	learned int
	// sure: the dictionary looked up is sure of its first candidate for
	// word.
	sure bool
}

// lookupFound is what lookupWith found: the candidates, in order, and
// the trace of the lookup (nil: not traced).
type lookupFound struct {
	out   []string
	trace *lookupTrace
}

// lookupScratch is what lookupWith keeps to itself: how to ask for the
// text before the reading, and what is known of the words of
// lookupFound.out. It is apart from lookupQuery and lookupFound, whose
// contents leave lookupWith (to the dictionaries, returned): so its maps
// stay on the stack, and before (c.before, a method value) is not made on
// the heap.
type lookupScratch struct {
	before func() string
	// text: the text before the reading, once asked (beforeText).
	text *string
	// seen: the index in out of each word.
	seen map[string]int
	// learned: the words a dictionary that is not NoLearn gave.
	learned map[string]bool
}

// add puts the candidates cs of a dictionary after those found, each word
// once.
func (q *lookupQuery) add(f *lookupFound, x *lookupScratch, cs []string, noLearn bool) {
	for _, c := range cs {
		// As the user dictionary writes it: the same candidate of
		// another dictionary is the same.
		c = normalizeCandidate(c)
		if _, ok := stemTag(c); ok && q.typ == OkuriNasi {
			// A stem of a conjugation dictionary: no word of its
			// own (lookupConjugated).
			continue
		}
		w := candidateWord(c)
		if f.trace != nil && !slices.Contains(f.trace.sources[w], q.name) {
			f.trace.sources[w] = append(f.trace.sources[w], q.name)
		}
		if !noLearn {
			x.learned[w] = true
		}
		if i, ok := x.seen[w]; !ok {
			x.seen[w] = len(f.out)
			f.out = append(f.out, c)
		} else {
			f.out[i] = annotated(f.out[i], c)
		}
	}
}

// beforeText is the text before the reading. It may ask Vim
// (getbufline()): not for a conversion that looks up no ContextDictionary
// (engine.Fallback).
func (x *lookupScratch) beforeText() string {
	if x.text == nil {
		s := ""
		if x.before != nil {
			s = x.before()
		}
		x.text = &s
	}
	return *x.text
}

// prefer remembers the first of cs of a Prefer dictionary.
func (q *lookupQuery) prefer(x *lookupScratch, cs []string, opt option) {
	if opt.prefer && q.sure && q.preferred == "" && len(cs) > 0 && x.beforeText() != "" {
		q.preferred = candidateWord(normalizeCandidate(cs[0]))
	}
}

// find looks up w in d: with the okurigana or the text before, as d can.
func (q *lookupQuery) find(ctx context.Context, x *lookupScratch, d Dictionary, opt option, w string) ([]string, error) {
	if q.typ == OkuriNasi && w == q.word && prefetches(d, opt) {
		key := prefetchKey{index: q.index, typ: q.typ, word: w, before: x.beforeText()}
		if call, ok := q.l.prefetched(ctx, key); ok {
			if opt.prefer {
				q.sure = call.sure
			}
			return call.cs, call.err
		}
	}
	if sd, ok := d.(SureDictionary); ok && opt.prefer {
		o := ""
		if q.typ == OkuriAri {
			o = q.typed
		}
		cs, sure, err := sd.LookupSure(ctx, q.typ, w, o, x.beforeText())
		if w == q.word {
			q.sure = sure
		}
		return cs, err
	}
	if od, ok := d.(OkuriDictionary); ok && q.typ == OkuriAri && q.typed != "" {
		return od.LookupOkuri(ctx, w, q.typed, x.beforeText())
	}
	if bd, ok := d.(blockDictionary); ok && q.typ == OkuriAri && q.okuri != "" {
		return bd.lookupOkuri(ctx, w, q.okuri)
	}
	if cd, ok := d.(ContextDictionary); ok {
		return cd.LookupContext(ctx, q.typ, w, x.beforeText())
	}
	return d.Lookup(ctx, q.typ, w)
}

// lookupIn adds the candidates of the dictionary d (name): those of word,
// then, for a word with digits, those of its pattern (see numberWord),
// converted.
func (q *lookupQuery) lookupIn(ctx context.Context, f *lookupFound, x *lookupScratch, name string, d Dictionary, opt option, pattern string) {
	q.name = name
	start := time.Now()
	q.sure = true
	cs, err := q.find(ctx, x, d, opt, q.word)
	q.l.report(err)
	if pattern != q.word {
		// The entries of the digits as typed come first, then those of
		// "#", converted.
		ps, err := q.find(ctx, x, d, opt, pattern)
		q.l.report(err)
		for _, p := range ps {
			cs = append(cs, convertNumber(p, q.word))
		}
	}
	f.trace.took(name, start)
	q.add(f, x, cs, opt.noLearn)
	q.prefer(x, cs, opt)
}

// lookupInflected adds the candidates made of others: a sahen verb of its
// stem, a word of its conjugation.
func (q *lookupQuery) lookupInflected(ctx context.Context, f *lookupFound, x *lookupScratch) {
	if stem, ok := sahenStem(q.typ, q.word, q.okuri); ok && q.l.sahen {
		q.name = "sahen"
		q.add(f, x, q.l.lookupSahen(ctx, stem), false)
	}
	if q.typ == OkuriAri && q.okuri != "" {
		q.name = "conjugation"
		q.add(f, x, q.l.lookupConjugated(ctx, q.word, q.okuri), false)
	}
}

// finishTrace keeps the trace of the lookup, if traced.
func (q *lookupQuery) finishTrace(f *lookupFound, x *lookupScratch) {
	if f.trace == nil {
		return
	}
	f.trace.count = len(f.out)
	if x.text != nil {
		f.trace.context = utf8.RuneCountInString(*x.text)
	}
	q.l.trace = f.trace
}

// order orders the candidates found by the dictionaries of rankers (their
// indexes in library.all()), wrapped with Rerank or Blend, and reports
// whether those of Blend did.
func (q *lookupQuery) order(ctx context.Context, f *lookupFound, x *lookupScratch, rankers []int) (blended bool) {
	if len(f.out) < 2 {
		return false
	}
	// The scores of Blend are added once the Rerank ones ordered: they are
	// those of f.out by its order.
	type blend struct {
		ranked []Ranked
		weight float64
	}
	var blends []blend
	var scorers []int
	for _, i := range rankers {
		d, opt := unwrap(q.l.all()[i])
		if _, ok := d.(Scorer); ok && opt.blend {
			scorers = append(scorers, i)
			continue
		}
		rd, ok := d.(RankDictionary)
		if !ok {
			continue
		}
		q.index = i
		ranked := q.rank(ctx, f, x, dictionaryName(i, d), rd)
		switch {
		case len(ranked) == 0:
		case opt.blend:
			blends = append(blends, blend{ranked, opt.weight})
		default:
			q.rerank(f, x, ranked, opt.margin)
		}
	}
	scores := make([]float64, len(f.out))
	for _, b := range blends {
		addRanked(scores, f.out, b.ranked, b.weight)
		blended = true
	}
	for _, i := range scorers {
		d, opt := unwrap(q.l.all()[i])
		if said := q.score(ctx, f, x, dictionaryName(i, d), d.(Scorer)); said != nil {
			q.addScored(scores, said, opt.weight)
			blended = true
		}
	}
	if !blended {
		return false
	}
	q.addKnown(scores, f, x)
	q.reorder(f, x, sortByScore(f.out, scores))
	return true
}

// score is what sd (name) says of the candidates found: the score of each,
// or nil.
func (q *lookupQuery) score(ctx context.Context, f *lookupFound, x *lookupScratch, name string, sd Scorer) []float64 {
	words := candidateWords(f.out)
	o := ""
	if q.typ == OkuriAri {
		o = q.typed
	}
	start := time.Now()
	said, err := sd.Score(ctx, q.typ, q.word, o, x.beforeText(), words)
	f.trace.took(name, start)
	q.l.report(err)
	if err != nil || len(said) != len(f.out) {
		return nil
	}
	return said
}

// rank asks rd (name) for the candidates found: the words of those it
// ranks, in its order, each once.
func (q *lookupQuery) rank(ctx context.Context, f *lookupFound, x *lookupScratch, name string, rd RankDictionary) []Ranked {
	o := ""
	if q.typ == OkuriAri {
		o = q.typed
	}
	start := time.Now()
	var ranked []Ranked
	var err error
	key := prefetchKey{index: q.index, rank: true, typ: q.typ, word: q.word, before: x.beforeText()}
	cands := candidateWords(f.out)
	if call, ok := q.l.prefetchedRank(ctx, key, rd, cands); ok {
		ranked, err = call.ranked, call.err
	} else {
		ranked, err = lookupRank(ctx, rd, q.typ, q.word, o, x.beforeText(), cands)
	}
	f.trace.took(name, start)
	q.l.report(err)
	var order []Ranked
	seen := map[string]bool{}
	for _, r := range ranked {
		w := candidateWord(normalizeCandidate(r.Candidate))
		if _, found := x.seen[w]; !found {
			continue
		}
		if !seen[w] {
			seen[w] = true
			order = append(order, Ranked{Candidate: w, Score: r.Score})
		}
	}
	return order
}

// rerank orders the candidates found by order, those ranked by a dictionary
// wrapped with Rerank (see there).
func (q *lookupQuery) rerank(f *lookupFound, x *lookupScratch, order []Ranked, margin float64) {
	at := make(map[string]int, len(order))
	for i, r := range order {
		at[r.Candidate] = i
	}
	first := candidateWord(f.out[0])
	if q.learned > 0 {
		// The one learned stays first, unless d is sure of another.
		j, ok := at[first]
		if !ok || order[0].Candidate == first || !(order[0].Score-order[j].Score >= margin) {
			return
		}
		order = order[:1]
	}
	out := make([]string, 0, len(f.out))
	for _, r := range order {
		out = append(out, f.out[x.seen[r.Candidate]])
	}
	for _, c := range f.out {
		if _, ok := at[candidateWord(c)]; !ok || (q.learned > 0 && candidateWord(c) != order[0].Candidate) {
			out = append(out, c)
		}
	}
	q.reorder(f, x, out)
}

// reorder puts the candidates found in the order of out.
func (q *lookupQuery) reorder(f *lookupFound, x *lookupScratch, out []string) {
	if first, now := candidateWord(f.out[0]), candidateWord(out[0]); f.trace != nil && now != first {
		f.trace.first, f.trace.preferred = first, now
	}
	f.out = out
	for i, c := range f.out {
		x.seen[candidateWord(c)] = i
	}
}

// convertPhrase puts, after the first candidate of a Fallback dictionary,
// the same with the words left in kana converted (library.convertPhrase);
// of the reading, when it gave none (that is what it gave, or it did not
// answer). It is learned only if the first one is.
func (q *lookupQuery) convertPhrase(ctx context.Context, f *lookupFound, x *lookupScratch) {
	first := q.word
	if len(f.out) > 0 {
		first = candidateWord(f.out[0])
	}
	c := q.l.convertPhrase(ctx, first, x.beforeText())
	if c == "" || slices.ContainsFunc(f.out, func(o string) bool { return candidateWord(o) == c }) {
		return // the server knows it, and its place
	}
	if f.trace != nil {
		f.trace.sources[c] = []string{"phrase"}
	}
	if x.learned[first] {
		x.learned[c] = true
	}
	f.out = slices.Insert(f.out, min(1, len(f.out)), encodeField(c))
}

// putPreferredFirst moves the word preferred to the top, unless the user
// dictionary learned the first.
func (q *lookupQuery) putPreferredFirst(f *lookupFound, x *lookupScratch) {
	i, ok := x.seen[q.preferred]
	if !ok || i == 0 || q.learned > 0 {
		return
	}
	if f.trace != nil {
		f.trace.first, f.trace.preferred = candidateWord(f.out[0]), q.preferred
	}
	c := f.out[i]
	copy(f.out[1:i+1], f.out[:i])
	f.out[0] = c
}

// unlearned is the words found that no dictionary to learn gave (nil:
// none).
func (x *lookupScratch) unlearned(out []string) map[string]bool {
	var unlearned map[string]bool
	for _, c := range out {
		if w := candidateWord(c); !x.learned[w] {
			if unlearned == nil {
				unlearned = map[string]bool{}
			}
			unlearned[w] = true
		}
	}
	return unlearned
}

// complete returns the entries whose reading starts with one of prefixes,
// merged by reading, each word of a reading once as in lookup.
func (l *library) complete(ctx context.Context, prefixes []string) []Entry {
	return l.completeContext(ctx, prefixes, "", "")
}

// completeContext is complete, a ContextCompleter asked for reading, the
// whole reading typed ("" for none: it is not asked), after before.
func (l *library) completeContext(ctx context.Context, prefixes []string, reading, before string) []Entry {
	if l.user != nil {
		l.user.reload()
	}
	// out is not in m: m stays on the stack.
	var out []Entry
	var m entryMerge
	for _, d := range l.all() {
		d, opt := unwrap(d)
		// Rerank(d) gives no candidates of its own.
		if (opt.fallback && len(out) > 0) || skipped(d, opt) || opt.rerank {
			continue
		}
		if cc, ok := d.(ContextCompleter); ok {
			if reading != "" {
				es, err := cc.CompleteContext(ctx, reading, before)
				l.report(err)
				for _, e := range es {
					out = m.add(out, e, opt.noLearn)
				}
			}
			continue
		}
		for _, p := range prefixes {
			es, err := d.Complete(ctx, p)
			l.report(err)
			out = m.grow(out, len(es))
			for _, e := range es {
				out = m.add(out, e, opt.noLearn)
			}
		}
	}
	for i, e := range out {
		l.remember(OkuriNasi, e.Word, m.unlearned(i), false)
	}
	// The readings of stems only (a conjugation dictionary) complete
	// nothing.
	out = slices.DeleteFunc(out, func(e Entry) bool { return len(e.Candidates) == 0 })
	apply := l.order.applier()
	for i := range out {
		out[i].Candidates = apply(OkuriNasi, out[i].Word, out[i].Candidates)
	}
	slices.SortStableFunc(out, func(a, b Entry) int { return strings.Compare(a.Word, b.Word) })
	return out
}

// entryMerge merges the entries of the dictionaries by reading, each word
// of a reading once, into the entries out of add.
type entryMerge struct {
	// byWord: the index in out of each reading.
	byWord map[string]int
	// words: those of the candidates of each entry of out.
	words []mergedWords
}

// mergedWords is the words of the candidates of an entry merged (see
// candidateWord), and whether a dictionary that is not NoLearn gave each.
// Kept by entry, not in maps of all the words of the completion: those
// of "か" in SKK-JISYO.L are tens of thousands.
type mergedWords struct {
	words   []string
	learned []bool
	// index: the index of each word, once they are many (a reading of
	// hundreds of candidates); a few are scanned.
	index map[string]int
}

// mergedIndexMin is the number of words of a reading indexed by a map.
const mergedIndexMin = 16

func (w *mergedWords) find(word string) int {
	if w.index == nil {
		return slices.Index(w.words, word)
	}
	if j, ok := w.index[word]; ok {
		return j
	}
	return -1
}

func (w *mergedWords) push(word string, learned bool) {
	w.words = append(w.words, word)
	w.learned = append(w.learned, learned)
	switch {
	case w.index != nil:
		w.index[word] = len(w.words) - 1
	case len(w.words) >= mergedIndexMin:
		w.index = make(map[string]int, 2*len(w.words))
		for j, x := range w.words {
			w.index[x] = j
		}
	}
}

// grow makes room in out for n entries more (the many of a reading of one
// kana: growing out by append took a fifth of its completion).
func (m *entryMerge) grow(out []Entry, n int) []Entry {
	if m.byWord == nil {
		m.byWord = make(map[string]int, n)
	}
	m.words = slices.Grow(m.words, n)
	return slices.Grow(out, n)
}

// add merges e, of a dictionary that is NoLearn with noLearn, into out.
func (m *entryMerge) add(out []Entry, e Entry, noLearn bool) []Entry {
	if m.byWord == nil {
		m.byWord = map[string]int{}
	}
	i, ok := m.byWord[e.Word]
	if !ok {
		m.byWord[e.Word] = len(out)
		out = append(out, Entry{Word: e.Word})
		m.words = append(m.words, mergedWords{})
		i = len(out) - 1
	}
	mw := &m.words[i]
	for _, c := range e.Candidates {
		c = normalizeCandidate(c)
		if _, ok := stemTag(c); ok {
			continue
		}
		w := candidateWord(c)
		if j := mw.find(w); j < 0 {
			mw.push(w, !noLearn)
			out[i].Candidates = append(out[i].Candidates, c)
		} else {
			mw.learned[j] = mw.learned[j] || !noLearn
			out[i].Candidates[j] = annotated(out[i].Candidates[j], c)
		}
	}
	return out
}

// unlearned is the words of the entry i of out that only NoLearn
// dictionaries gave (nil: none).
func (m *entryMerge) unlearned(i int) map[string]bool {
	var unlearned map[string]bool
	mw := &m.words[i]
	for j, w := range mw.words {
		if !mw.learned[j] {
			if unlearned == nil {
				unlearned = map[string]bool{}
			}
			unlearned[w] = true
		}
	}
	return unlearned
}

func (l *library) report(err error) {
	if err != nil && l.logf != nil {
		l.logf("goda-skk: %v", err)
	}
}

// learn puts candidate first for word in the user dictionary, unless word
// is longer than maxLearn or only NoLearn dictionaries gave candidate. okuri
// is the okurigana typed of a reading with okurigana, for its okuri block
// ("": none).
func (l *library) learn(typ HenkanType, word, okuri, candidate string) {
	if l.maxLearn > 0 && utf8.RuneCountInString(word) > l.maxLearn {
		return
	}
	if l.isUnlearned(typ, word, candidateWord(normalizeCandidate(candidate))) {
		return
	}
	l.register(typ, word, okuri, candidate)
}

// learnStudy learns candidate confirmed for word after the text before with
// the words confirmed before it (Config.StudyFile), unless learn does not
// learn it. The text is asked for only then.
func (l *library) learnStudy(before func() string, typ HenkanType, word, candidate string) {
	if l.study == nil || (l.maxLearn > 0 && utf8.RuneCountInString(word) > l.maxLearn) {
		return
	}
	w := candidateWord(normalizeCandidate(candidate))
	if l.isUnlearned(typ, word, w) {
		return
	}
	l.study.record(before(), typ, word, w)
}

// register puts candidate first for word in the user dictionary, whatever
// the length of word: a word registered is asked for.
func (l *library) register(typ HenkanType, word, okuri, candidate string) {
	if l.user != nil && candidate != "" {
		candidate = normalizeCandidate(candidate)
		if _, ok := stemTag(candidate); ok {
			// With its conjugation ("思;@verb-5-w"): the stem for every
			// okurigana, and the word for this one.
			if stem, written, ok := conjugationStem(word, okuri, candidate); ok && typ == OkuriAri {
				l.user.Register(OkuriNasi, stem, written)
			}
			candidate = candidateWord(candidate)
		}
		l.user.register(typ, word, okuri, candidate)
	}
}

func (l *library) purge(typ HenkanType, word, candidate string) {
	if l.user != nil {
		l.user.Purge(typ, word, candidate)
	}
}

// sahenStem is the stem of a reading with okurigana of a suru-verb: the
// reading without its "s" ("べんきょう" of "べんきょうs"), of okurigana of
// the sa row (する, し, さ, せ). A stem of one kana is no verb noun (かs is
// 貸す, not 蚊す).
func sahenStem(typ HenkanType, word, okuri string) (string, bool) {
	stem, ok := strings.CutSuffix(word, "s")
	if typ != OkuriAri || !ok || utf8.RuneCountInString(stem) < 2 ||
		strings.ContainsFunc(stem, func(r rune) bool { return r < utf8.RuneSelf }) {
		return "", false
	}
	switch r, _ := utf8.DecodeRuneInString(okuri); r {
	case 'さ', 'し', 'す', 'せ':
		return stem, true
	}
	return "", false
}

// lookupSahen returns the candidates without okurigana of the stem of a
// suru-verb, those of the user dictionary and the dictionary files (see
// blockDictionary) only: the others (karukan, Google) convert the reading
// with its okurigana, or would be asked at each conversion of one.
func (l *library) lookupSahen(ctx context.Context, stem string) []string {
	var out []string
	for _, d := range l.all() {
		d, opt := unwrap(d)
		if _, ok := d.(blockDictionary); !ok || skipped(d, opt) {
			continue
		}
		cs, err := d.Lookup(ctx, OkuriNasi, stem)
		l.report(err)
		for _, c := range cs {
			// The stems of verbs have their own conversion.
			if _, ok := stemTag(c); !ok {
				out = append(out, c)
			}
		}
	}
	return out
}

var digits = regexp.MustCompile(`[0-9]+`)

// numberWord is word with its numbers replaced by "#", the reading of the
// numeric entries of SKK dictionaries ("#ねん /#1年/#3年/").
func numberWord(word string) string { return digits.ReplaceAllString(word, "#") }

var numberField = regexp.MustCompile(`#[0-9]?`)

// convertNumber fills the numbers of word into the candidate pattern of a
// numeric entry: "#0" (and "#") as typed, "#1" full-width, "#2" kanji digit
// by digit, "#3" kanji numerals, "#5" daiji, "#8" Roman, "#9" shogi.
func convertNumber(pattern, word string) string {
	nums := digits.FindAllString(word, -1)
	i := 0
	return numberField.ReplaceAllStringFunc(pattern, func(f string) string {
		if i >= len(nums) {
			return f
		}
		n := nums[i]
		i++
		v, err := strconv.ParseUint(n, 10, 64)
		if err != nil {
			return n
		}
		switch f {
		case "#1":
			return zenkakuDigits(n)
		case "#2":
			return kanjiDigits(n)
		case "#3":
			return kanjiNumber(v)
		case "#5":
			return daiji(v)
		case "#8":
			return roman(v)
		case "#9":
			return kifu(v, n)
		}
		return n
	})
}

func zenkakuDigits(n string) string {
	var b strings.Builder
	for _, r := range n {
		b.WriteRune('０' + (r - '0'))
	}
	return b.String()
}

var kanjiDigit = []string{"〇", "一", "二", "三", "四", "五", "六", "七", "八", "九"}

func kanjiDigits(n string) string {
	var b strings.Builder
	for _, r := range n {
		b.WriteString(kanjiDigit[r-'0'])
	}
	return b.String()
}

// kanjiNumber writes v in kanji numerals: 1234 is 千二百三十四, 10000 is
// 一万.
func kanjiNumber(v uint64) string {
	if v == 0 {
		return "〇"
	}
	units := []string{"", "万", "億", "兆", "京"}
	var parts []string
	for u := 0; v > 0 && u < len(units); u++ {
		g := v % 10000
		v /= 10000
		if g == 0 {
			continue
		}
		parts = append([]string{under10000(g) + units[u]}, parts...)
	}
	return strings.Join(parts, "")
}

func under10000(g uint64) string {
	var b strings.Builder
	for _, p := range []struct {
		div  uint64
		name string
	}{{1000, "千"}, {100, "百"}, {10, "十"}} {
		d := g / p.div
		g %= p.div
		if d == 0 {
			continue
		}
		if d > 1 {
			b.WriteString(kanjiDigit[d])
		}
		b.WriteString(p.name)
	}
	if g > 0 {
		b.WriteString(kanjiDigit[g])
	}
	return b.String()
}

// daiji writes v in the numerals of legal documents (壱, 弐, 拾...).
func daiji(v uint64) string {
	r := strings.NewReplacer("一", "壱", "二", "弐", "三", "参", "四", "肆", "五", "伍",
		"六", "陸", "七", "漆", "八", "捌", "九", "玖", "〇", "零", "十", "拾", "百", "佰",
		"千", "阡", "万", "萬")
	return r.Replace(kanjiNumber(v))
}

func roman(v uint64) string {
	if v == 0 || v >= 4000 {
		return strconv.FormatUint(v, 10)
	}
	vals := []uint64{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var b strings.Builder
	for i, n := range vals {
		for v >= n {
			b.WriteString(syms[i])
			v -= n
		}
	}
	return b.String()
}

// kifu writes a square of shogi: 34 is ３四.
func kifu(v uint64, n string) string {
	x, y := v/10, v%10
	if 0 < x && x < 10 && 0 < y && y < 10 {
		return zenkakuDigits(strconv.FormatUint(x, 10)) + kanjiDigit[y]
	}
	return n
}
