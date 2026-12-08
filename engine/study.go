package engine

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// candidateStudy learns which candidate is confirmed after which text, and
// orders the candidates by it: a naive Bayes of the characters just before
// the reading, with the order of the user dictionary (the latest confirmed
// first). The user dictionary alone puts first the candidate confirmed
// last, which a homophone confirmed in another context undoes (税を納める,
// then 国を治める, and 税を おさめる converts to 治める); the characters
// before tell them apart. It is a file of JSON Lines, a line appended for
// each candidate confirmed, rewritten when it has grown too long.
//
// On ja-homophone-bench (wikipedia.jsonl) it chose 61% of the homophones
// first, against 45% for the order learned alone, and in a novel typed
// through (こころ) 90.2% of the words, against 88.8%.
type candidateStudy struct {
	path string
	logf func(string, ...any)

	mu sync.Mutex
	// events are the candidates confirmed, the oldest first.
	events []studyEvent
	// counts are those of events, by reading.
	counts  map[learnKey]*studyCounts
	modTime time.Time
	loaded  bool
}

// studyEvent is a candidate confirmed, a line of the file.
type studyEvent struct {
	Type    HenkanType `json:"type"`
	Reading string     `json:"reading"`
	Word    string     `json:"word"`
	// Before is the text just before the reading (studyChars characters
	// at most).
	Before string `json:"before"`
}

// studyCounts are how many times each word of a reading was confirmed,
// in all and after each feature (studyFeatures).
type studyCounts struct {
	words    map[string]float64
	features map[[2]string]float64 // word, feature
	seen     map[string]bool       // the features
	total    float64
}

const (
	// studyChars: the characters before the reading that tell the words
	// apart, each by its place.
	studyChars = 2
	// studyAlpha smooths the counts (additive smoothing).
	studyAlpha = 0.5
	// studyRank is what each place down the order of the user dictionary
	// takes from the score of a word: the order learned still counts.
	studyRank = 0.5
	// maxStudy bounds the events kept, the oldest dropped: when they are
	// a quarter more, and the file when it has twice as many lines.
	maxStudy = 100000
)

func newCandidateStudy(path string) *candidateStudy {
	return &candidateStudy{path: path}
}

func (s *candidateStudy) report(err error) {
	if s.logf != nil {
		s.logf("goda-skk: %v", err)
	}
}

// studyFeatures are the characters of the text before the reading, each
// with its place ("1の", "2金"; "1^" at the start of the text).
func studyFeatures(before string) []string {
	r := []rune(before)
	out := make([]string, studyChars)
	for i := range studyChars {
		c := "^"
		if len(r) > i {
			c = string(r[len(r)-1-i])
		}
		out[i] = string(rune('1'+i)) + c
	}
	return out
}

// lastChars is the end of before that studyFeatures reads.
func lastChars(before string) string {
	if r := []rune(before); len(r) > studyChars {
		return string(r[len(r)-studyChars:])
	}
	return before
}

func (s *candidateStudy) count(e studyEvent) {
	k := learnKey{e.Type, e.Reading}
	c := s.counts[k]
	if c == nil {
		c = &studyCounts{words: map[string]float64{}, features: map[[2]string]float64{}, seen: map[string]bool{}}
		s.counts[k] = c
	}
	c.words[e.Word]++
	c.total++
	for _, f := range studyFeatures(e.Before) {
		c.features[[2]string{e.Word, f}]++
		c.seen[f] = true
	}
}

// recount makes the counts of the events.
func (s *candidateStudy) recount() {
	s.counts = map[learnKey]*studyCounts{}
	for _, e := range s.events {
		s.count(e)
	}
}

// load reads the file when it changed (or for the first time). Without
// one (path ""), it is kept in memory.
func (s *candidateStudy) load() {
	if s.path == "" {
		if !s.loaded {
			s.counts, s.loaded = map[learnKey]*studyCounts{}, true
		}
		return
	}
	path := expandHome(s.path)
	fi, err := os.Stat(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.report(err)
		}
		if !s.loaded {
			s.counts, s.loaded = map[learnKey]*studyCounts{}, true
		}
		return
	}
	if s.loaded && fi.ModTime().Equal(s.modTime) {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		s.report(err)
		return
	}
	s.events = s.events[:0]
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var e studyEvent
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Reading != "" && e.Word != "" {
			s.events = append(s.events, e)
		}
	}
	s.modTime, s.loaded = fi.ModTime(), true
	if len(s.events) > 2*maxStudy {
		s.events = slices.Clone(s.events[len(s.events)-maxStudy:])
		s.write(s.events, false)
	}
	s.recount()
}

// write writes events to the file, appended or in its place.
func (s *candidateStudy) write(events []studyEvent, appended bool) {
	if s.path == "" {
		return
	}
	var buf bytes.Buffer
	for _, e := range events {
		b, err := json.Marshal(e)
		if err != nil {
			s.report(err)
			return
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	path := expandHome(s.path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.report(err)
		return
	}
	if appended {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			s.report(err)
			return
		}
		_, err = f.Write(buf.Bytes())
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			s.report(err)
			return
		}
	} else {
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
			s.report(err)
			return
		}
		if err := os.Rename(tmp, path); err != nil {
			s.report(err)
			return
		}
	}
	// What it wrote itself is not read again.
	if fi, err := os.Stat(path); err == nil {
		s.modTime = fi.ModTime()
	}
}

// record learns word confirmed for reading after the text before.
func (s *candidateStudy) record(before string, typ HenkanType, reading, word string) {
	if s == nil || word == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	e := studyEvent{typ, reading, word, lastChars(before)}
	s.events = append(s.events, e)
	s.count(e)
	if len(s.events) > maxStudy*5/4 {
		s.events = slices.Clone(s.events[len(s.events)-maxStudy:])
		s.recount()
		s.write(s.events, false)
	} else {
		s.write([]studyEvent{e}, true)
	}
}

// apply orders cands, in the order of the user dictionary, by the score of
// their words after the text before less studyRank for each place down
// that order. The text is asked for only when the reading has learned
// some.
func (s *candidateStudy) apply(before func() string, typ HenkanType, reading string, cands []string) []string {
	if s == nil || len(cands) < 2 || before == nil {
		return cands
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	c := s.counts[learnKey{typ, reading}]
	if c == nil {
		return cands
	}
	features := studyFeatures(before())
	v := float64(len(c.seen) + 1)
	n := float64(len(cands))
	type scored struct {
		cand  string
		score float64
	}
	out := make([]scored, len(cands))
	for i, cand := range cands {
		w := candidateWord(cand)
		score := math.Log((c.words[w]+studyAlpha)/(c.total+studyAlpha*n)) - studyRank*float64(i)
		for _, f := range features {
			score += math.Log((c.features[[2]string{w, f}] + studyAlpha) / (c.words[w] + studyAlpha*v))
		}
		out[i] = scored{cand, score}
	}
	slices.SortStableFunc(out, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	res := make([]string, len(out))
	for i, x := range out {
		res[i] = x.cand
	}
	return res
}
