package engine

import "math"

// The weights of the sum of Blend, in natural logarithms: a log-linear
// model of the candidate chosen, chosen on novels typed in order and on
// ja-homophone-bench, and rounded. The results change little around them.
const (
	// blendScore is for the score of the model (a log probability). The
	// model is too sure of itself: a part of it tells more, with the rest,
	// than all of it.
	blendScore = 0.15
	// blendRank is for the logarithm of the place in the order of the
	// model, which is not that of its scores alone (sweet-server with its
	// context statistics).
	blendRank = 0.6
	// blendMissing is how much less than the lowest score a candidate that
	// the model gives no score has.
	blendMissing = 2.0
	// blendScorer is for the scores of a Scorer.
	blendScorer = 0.25
	// blendLearned is for a candidate of the user dictionary: the model
	// seldom wins over it with one never confirmed.
	blendLearned = 3.0
	// blendOrder is for the logarithm of the place in the order learned.
	blendOrder = 0.5
	// blendDictionary is for the logarithm of the place among those not
	// learned, in the order of the dictionaries.
	blendDictionary = 0.25
	// blendStudy is for the log probability of Config.StudyFile.
	blendStudy = 0.8
)

// addRanked adds to scores, those of the candidates cands, what a
// dictionary wrapped with Blend says of them: ranked are the words it
// ranks, in its order, each once.
func addRanked(scores []float64, cands []string, ranked []Ranked, weight float64) {
	lowest := math.Inf(1)
	for _, r := range ranked {
		if !math.IsNaN(r.Score) {
			lowest = min(lowest, r.Score)
		}
	}
	missing := lowest - blendMissing
	if math.IsInf(lowest, 0) {
		missing = 0 // no scores: the order only
	}
	at := make(map[string]int, len(ranked))
	for i, r := range ranked {
		at[r.Candidate] = i
	}
	for i, c := range cands {
		score, place := missing, len(ranked)
		if j, ok := at[candidateWord(c)]; ok {
			place = j
			if s := ranked[j].Score; !math.IsNaN(s) && !math.IsInf(s, 0) {
				score = s
			}
		}
		scores[i] += weight * (blendScore*score - blendRank*math.Log(float64(1+place)))
	}
}

// addKnown adds to scores what is known of the candidates found without the
// dictionaries wrapped with Blend: the order learned, that of the
// dictionaries, and Config.StudyFile.
func (q *lookupQuery) addKnown(scores []float64, f *lookupFound, x *lookupScratch) {
	for i := range scores {
		if i < q.learned {
			scores[i] += blendLearned - blendOrder*math.Log(float64(1+i))
		} else {
			scores[i] -= blendDictionary * math.Log(float64(1+i-q.learned))
		}
	}
	for i, s := range q.l.study.scores(x.beforeText, q.typ, q.word, f.out) {
		scores[i] += blendStudy * s
	}
}
