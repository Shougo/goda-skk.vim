package engine

import (
	"cmp"
	"context"
	"log"
	"slices"
	"strings"
	"sync"

	"github.com/Shougo/goda.vim/sdk"
)

// maxDoubts is how many words of a phrase are marked, at most: with more,
// the marks are noise.
const maxDoubts = 2

// doubtedWord is a word of a phrase that may be another: its bytes in the
// phrase.
type doubtedWord struct {
	start, end int
	margin     float64
}

// doubtedWords are the words of phrase, what reading was converted to, that
// doubts, of a PhraseReviewer, say may be another, with a margin less than
// margin: the most doubtful ones, in the order of the phrase. The other must
// be a word that the dictionary files or the user dictionary have for the
// reading of the word: a model gives a character by itself, not knowing that
// no word is written with it, and it could not be chosen anyway.
func (l *library) doubtedWords(ctx context.Context, reading, phrase string, doubts []Doubt, margin float64) []doubtedWord {
	doubts = slices.DeleteFunc(slices.Clone(doubts), func(d Doubt) bool {
		return !(d.Margin < margin) || d.Start < 0 || d.Start >= len(phrase) || !strings.ContainsFunc(d.Other, isHan)
	})
	if len(doubts) == 0 {
		return nil
	}
	kana, text := []rune(reading), []rune(phrase)
	var out []doubtedWord
	for _, s := range l.readPhrase(ctx, kana, text, 0, len(text)) {
		start, end := len(string(text[:s.text])), len(string(text[:s.textEnd]))
		if !strings.ContainsFunc(phrase[start:end], isHan) {
			continue
		}
		words := l.wordsOf(ctx, kana, s)
		w := doubtedWord{start, end, margin}
		for _, d := range doubts {
			if d.Start >= start && d.Start < end && d.Margin < w.margin &&
				slices.ContainsFunc(words, func(c string) bool { return strings.HasPrefix(c, phrase[start:d.Start]+d.Other) }) {
				w.margin = d.Margin
			}
		}
		if w.margin < margin {
			out = append(out, w)
		}
	}
	if len(out) > maxDoubts {
		slices.SortStableFunc(out, func(a, b doubtedWord) int { return cmp.Compare(a.margin, b.margin) })
		out = out[:maxDoubts]
		slices.SortFunc(out, func(a, b doubtedWord) int { return cmp.Compare(a.start, b.start) })
	}
	return out
}

// review is what a PhraseReviewer is asked: the phrase text, of reading after
// before.
type review struct {
	reading, before, text string
}

// phraseReviewer is the first PhraseReviewer of the dictionaries, or else the
// first CandidateRanker as one (nil: none).
func (p *Plugin) phraseReviewer() PhraseReviewer {
	var ranker CandidateRanker
	for _, d := range p.lib.all() {
		d, opt := unwrap(d)
		if skipped(d, opt) {
			continue
		}
		if r, ok := d.(PhraseReviewer); ok {
			return r
		}
		if r, ok := d.(CandidateRanker); ok && ranker == nil {
			ranker = r
		}
	}
	if ranker == nil {
		return nil
	}
	return rankReviewer{ranker, p}
}

// reviewsPhrase reports whether text, a candidate of reading, is a phrase
// converted whole whose words may be wrong: not a word of the dictionary
// files, nor one learned.
func (l *library) reviewsPhrase(ctx context.Context, reading, text string) bool {
	return strings.ContainsFunc(text, isHan) && !l.hasReadingIn(ctx, reading, false) &&
		!slices.Contains(l.localCandidates(ctx, reading), text)
}

// reviewer asks the PhraseReviewer in the background: it takes longer than a
// conversion, and is not to delay one.
type reviewer struct {
	// asking: one at a time.
	asking sync.Mutex

	mu sync.Mutex
	// last is the latest review, and lastWords what it found once done.
	last      review
	lastWords []doubtedWord
	done      bool
	// interrupt cancels the request being made (nil: none); stopped: no
	// more are.
	interrupt context.CancelFunc
	stopped   bool
}

// maxReviewRequests is how many times a review is asked again after a lookup
// interrupted it.
const maxReviewRequests = 5

// interruptReview cancels the request of a review being made, to be made
// again later: a server that answers one request at a time would have the
// lookup wait for it.
func (l *library) interruptReview() {
	l.review.mu.Lock()
	defer l.review.mu.Unlock()
	if l.review.interrupt != nil {
		l.review.interrupt()
	}
}

// stopReview cancels the reviews for good (the plugin stops).
func (l *library) stopReview() {
	l.review.mu.Lock()
	defer l.review.mu.Unlock()
	l.review.stopped = true
	if l.review.interrupt != nil {
		l.review.interrupt()
	}
}

// beginReview returns the context of a request of a review, which
// interruptReview cancels, and what ends it. ok is false once stopped.
func (l *library) beginReview() (_ context.Context, end func(), ok bool) {
	l.review.mu.Lock()
	defer l.review.mu.Unlock()
	if l.review.stopped {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.review.interrupt = cancel
	return ctx, func() {
		l.review.mu.Lock()
		defer l.review.mu.Unlock()
		l.review.interrupt = nil
		cancel()
	}, true
}

// reviewShown has the phrase shown while converting (its first candidate: one
// chosen after it was looked at) reviewed, for Config.DoubtMargin.
func (p *Plugin) reviewShown() {
	c := p.c
	s := &c.state
	if p.cfg.DoubtMargin <= 0 || s.kind != stateHenkan || s.index != 0 || len(s.candidates) == 0 ||
		s.mode != modeOkuriNasi || s.affix != affixNone || s.directInput || s.part != nil {
		return
	}
	reading, text := s.candidateReading(0), candidateText(s.candidates[0], affixNone)
	if p.reviews(reading, text) {
		p.reviewPhrase(reading, text, c.before())
	}
}

// reviews reports whether text, what reading was converted to at the cursor,
// is a phrase for reviewPhrase.
func (p *Plugin) reviews(reading, text string) bool {
	c := p.c
	return p.cfg.DoubtMargin > 0 && c.vimMode == "i" && !c.registering() && c.host != nil &&
		p.phraseReviewer() != nil && p.lib.reviewsPhrase(context.Background(), reading, text)
}

// reviewPhrase asks which words of text, a phrase (reviews) that reading was
// converted to after before, are doubtful, and tells Vim
// (goda_skk#doubt#_found()) when it is known: the keys typed meanwhile do not
// wait. p.mu is held.
func (p *Plugin) reviewPhrase(reading, text, before string) {
	c, l := p.c, p.lib
	rd := p.phraseReviewer()
	r := review{reading, before, text}
	host, bufnr := c.host, c.bufnr
	l.review.mu.Lock()
	again, done, words := l.review.last == r, l.review.done, l.review.lastWords
	if !again {
		l.review.last, l.review.done, l.review.lastWords = r, false, nil
	}
	l.review.mu.Unlock()
	if again {
		if done {
			go tellDoubts(host, bufnr, text, words)
		}
		return // or it is on its way
	}
	go func() {
		words, ok := p.review(rd, r)
		l.review.mu.Lock()
		if l.review.last == r {
			l.review.done, l.review.lastWords = ok, words
			if !ok {
				l.review.last = review{} // asked again the next time
			}
		}
		l.review.mu.Unlock()
		if ok {
			tellDoubts(host, bufnr, text, words)
		}
	}()
}

// review asks rd, again when a lookup interrupts it. ok is false when it
// gave no answer.
func (p *Plugin) review(rd PhraseReviewer, r review) (_ []doubtedWord, ok bool) {
	l := p.lib
	l.review.asking.Lock()
	defer l.review.asking.Unlock()
	for range maxReviewRequests {
		ctx, end, ok := l.beginReview()
		if !ok {
			return nil, false
		}
		doubts, err := rd.ReviewPhrase(ctx, r.reading, r.before, r.text)
		interrupted := ctx.Err() != nil
		end()
		// A lookup is made with the lock: this waits for the one that
		// interrupted.
		p.mu.Lock()
		if interrupted {
			p.mu.Unlock()
			continue
		}
		l.report(err)
		var words []doubtedWord
		if err == nil {
			words = l.doubtedWords(context.Background(), r.reading, r.text, doubts, p.cfg.DoubtMargin)
		}
		p.mu.Unlock()
		return words, err == nil && doubts != nil
	}
	return nil, false
}

// tellDoubts has Vim mark words of text, a phrase at the cursor of bufnr or
// just before.
func tellDoubts(h sdk.Host, bufnr int, text string, words []doubtedWord) {
	if len(words) == 0 {
		return
	}
	marks := make([][]int, len(words))
	for i, w := range words {
		marks[i] = []int{w.start, w.end}
	}
	if err := h.Notify(context.Background(), "goda_skk#doubt#_found", bufnr, text, marks); err != nil {
		log.Printf("goda-skk: %v", err)
	}
}
