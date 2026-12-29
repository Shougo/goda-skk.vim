package engine

import (
	"context"
	"strings"
)

// maxReviewWords is how many other words are tried for each of a phrase, the
// first ones of the dictionaries.
const maxReviewWords = 6

// rankReviewer is a CandidateRanker as a PhraseReviewer: for each word of the
// phrase, it ranks the phrase among those with another word of the same
// reading there. So any model that scores candidates marks the words.
type rankReviewer struct {
	CandidateRanker
	p *Plugin
}

// ReviewPhrase asks for one word after another: a lookup that interrupts it
// waits less for a server that finishes what it was asked.
func (r rankReviewer) ReviewPhrase(ctx context.Context, reading, before, phrase string) ([]Doubt, error) {
	r.p.mu.Lock()
	words := r.p.lib.otherPhrases(ctx, reading, phrase)
	r.p.mu.Unlock()
	doubts := []Doubt{}
	for _, others := range words {
		cands := []string{phrase}
		for _, o := range others {
			cands = append(cands, o.phrase)
		}
		ranked, err := r.RankCandidates(ctx, OkuriNasi, reading, "", before, cands)
		if err != nil || len(ranked) == 0 {
			return nil, err
		}
		scores := map[string]float64{}
		for _, c := range ranked {
			scores[c.Candidate] = c.Score
		}
		score, ok := scores[phrase]
		if !ok {
			continue // with a character that the model does not know
		}
		for _, o := range others {
			if s, ok := scores[o.phrase]; ok {
				doubts = append(doubts, Doubt{Start: o.start, Other: o.other, Margin: score - s})
			}
		}
	}
	return doubts, nil
}

// otherPhrase is a phrase with one word changed: from its byte start, other
// is there instead.
type otherPhrase struct {
	phrase string
	start  int
	other  string
}

// otherPhrases are, for each word of phrase that has some, the phrases with
// another word of the same reading there, of the dictionary files or the user
// dictionary: with other kanji, not in kana.
func (l *library) otherPhrases(ctx context.Context, reading, phrase string) [][]otherPhrase {
	kana, text := []rune(reading), []rune(phrase)
	var words [][]otherPhrase
	for _, s := range l.readPhrase(ctx, kana, text, 0, len(text)) {
		word := string(text[s.text:s.textEnd])
		if !strings.ContainsFunc(word, isHan) {
			continue
		}
		start := len(string(text[:s.text]))
		var others []otherPhrase
		for _, w := range l.wordsOf(ctx, kana, s) {
			n := commonPrefix(word, w)
			if n == len(word) || !strings.ContainsFunc(w[n:], isHan) {
				continue
			}
			others = append(others, otherPhrase{phrase[:start] + w + phrase[start+len(word):], start + n, w[n:]})
			if len(others) == maxReviewWords {
				break
			}
		}
		if len(others) > 0 {
			words = append(words, others)
		}
	}
	return words
}

// wordsOf are the words that the dictionary files and the user dictionary
// have for the reading of s, a step of readPhrase over kana.
func (l *library) wordsOf(ctx context.Context, kana []rune, s phraseStep) []string {
	word := string(kana[s.kana:s.kanaEnd])
	if s.okuri {
		return l.localOkuri(ctx, okuriWord(word, string(kana[s.kanaEnd:min(len(kana), s.kanaEnd+2)])))
	}
	return l.localCandidates(ctx, word)
}

// commonPrefix is the length of what a and b both begin with, in whole
// characters.
func commonPrefix(a, b string) int {
	for i, r := range a {
		if !strings.HasPrefix(b[i:], string(r)) {
			return i
		}
	}
	return len(a)
}
