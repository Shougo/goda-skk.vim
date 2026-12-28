package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shougo/goda.vim/sdk"
)

// marked is phrase with the words of ws in brackets.
func marked(phrase string, ws []doubtedWord) string {
	for _, w := range slices.Backward(ws) {
		phrase = phrase[:w.start] + "[" + phrase[w.start:w.end] + "]" + phrase[w.end:]
	}
	return phrase
}

func TestDoubtedWords(t *testing.T) {
	l := &library{dicts: []Dictionary{phraseDict(t)}}
	const reading, phrase = "きじのげんこうをかいた", "記事の現行を欠いた"
	at := func(before string) int { return strings.Index(phrase, before) }
	for _, tc := range []struct {
		name   string
		doubts []Doubt
		want   string
	}{
		{"none", nil, phrase},
		{"a word", []Doubt{{at("現"), "原", 0.5}}, "記事の[現行]を欠いた"},
		{"with okurigana", []Doubt{{at("欠"), "書", -0.5}}, "記事の現行を[欠]いた"},
		{"sure", []Doubt{{at("現"), "原", 1}, {at("欠"), "書", 3}}, phrase},
		// No word of the reading is written so: 記字, 言行 has no 限.
		{"no word", []Doubt{{at("事"), "字", 0.1}, {at("現"), "限", 0.1}}, phrase},
		{"the rest of a word", []Doubt{{at("行"), "校", 0.1}}, phrase},
		{"kana", []Doubt{{at("欠"), "か", 0.1}, {at("の"), "野", 0.1}}, phrase},
		{"out of the phrase", []Doubt{{-1, "原", 0}, {len(phrase), "原", 0}}, phrase},
		// The two most doubtful.
		{"many", []Doubt{{at("記"), "生", 0.4}, {at("現"), "原", 0.6}, {at("現"), "言", 0.2}, {at("欠"), "描", 0.5}}, "[記事]の[現行]を欠いた"},
	} {
		ws := l.doubtedWords(t.Context(), reading, phrase, tc.doubts, 1)
		if got := marked(phrase, ws); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	// A phrase that is not of the reading.
	if ws := l.doubtedWords(t.Context(), "きじ", phrase, []Doubt{{at("現"), "原", 0}}, 1); len(ws) != 0 {
		t.Errorf("another reading: %v", ws)
	}
}

// reviewDict is a server that converts phrases and reviews them: a review is
// told to asked, and answered by answer.
type reviewDict struct {
	memDict
	asked  chan string
	answer chan []Doubt
}

func (d reviewDict) ReviewPhrase(ctx context.Context, reading, before, phrase string) ([]Doubt, error) {
	d.asked <- before + "|" + reading + "|" + phrase
	select {
	case ds := <-d.answer:
		return ds, nil
	case <-ctx.Done():
		return nil, nil
	}
}

// doubtHost is a sim that keeps what goda_skk#doubt#_found() is told.
type doubtHost struct {
	*sim
	found chan string
}

func (h doubtHost) Notify(_ context.Context, fn string, args ...any) error {
	h.found <- fmt.Sprint(append([]any{fn}, args...)...)
	return nil
}

// receive is what c gives soon, or "" for nothing.
func receive(c chan string, wait time.Duration) string {
	select {
	case s := <-c:
		return s
	case <-time.After(wait):
		return ""
	}
}

func TestReviewPhrase(t *testing.T) {
	const reading, phrase = "きじのげんこうをかいた", "記事の現行を欠いた"
	d := reviewDict{memDict{nasi: map[string][]string{reading: {phrase, "生地の現行を書いた"}}},
		make(chan string, 10), make(chan []Doubt)}
	s := newSim(t, Config{DoubtMargin: 1, Dictionaries: []Dictionary{phraseDict(t), Fallback(NoLearn(d))}})
	h := doubtHost{s, make(chan string, 10)}
	handle := func(fn string, keys ...string) Result {
		t.Helper()
		_, prev, lnum := s.cursorLine()
		s.p.mu.Lock()
		defer s.p.mu.Unlock()
		res, err := s.p.run(t.Context(), h, fn, keys, Status{Mode: "i", PrevInput: prev, Bufnr: 1, Lnum: lnum, Selected: -1}, true)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	const wait = 5 * time.Second
	s.line = "あ"
	handle("convertKana", reading)
	if got, want := receive(d.asked, wait), "あ|"+reading+"|"+phrase; got != want {
		t.Fatalf("asked %q, want %q", got, want)
	}
	// The conversion of another word meanwhile interrupts it, and it is
	// asked again after that.
	s.p.mu.Lock()
	s.p.lib.lookup(t.Context(), OkuriNasi, "きじ", nil)
	s.p.mu.Unlock()
	if got := receive(d.asked, wait); got == "" {
		t.Fatal("not asked again")
	}
	d.answer <- []Doubt{{strings.Index(phrase, "現"), "原", 0.5}}
	found := receive(h.found, wait)
	if want := fmt.Sprint("goda_skk#doubt#_found", 1, phrase, [][]int{{9, 15}}); found != want {
		t.Fatalf("found %q, want %q", found, want)
	}
	// The same phrase shown again is not asked again.
	s.p.mu.Lock()
	s.p.reviewShown()
	s.p.mu.Unlock()
	if got := receive(h.found, wait); got != found {
		t.Errorf("again: %q", got)
	}
	// Nothing for the candidate chosen after it.
	handle("henkanForward")
	if got := receive(d.asked, 50*time.Millisecond); got != "" {
		t.Errorf("the second candidate: asked %q", got)
	}
}

func TestReviewsPhrase(t *testing.T) {
	d := reviewDict{memDict{}, make(chan string, 1), make(chan []Doubt)}
	s := newSim(t, Config{DoubtMargin: 1, Dictionaries: []Dictionary{phraseDict(t), Fallback(NoLearn(d))}})
	s.p.lib.learn(OkuriNasi, "げんこうのきじ", "", "原稿の記事")
	for _, tc := range []struct {
		reading, text string
		want          bool
	}{
		{"きじのげんこう", "記事の現行", true},
		{"へんかんき", "変換機", false},       // a word
		{"げんこうのきじ", "原稿の記事", false},   // learned
		{"きじのげんこう", "キジノゲンコウ", false}, // no kanji
	} {
		if got := s.p.reviews(tc.reading, tc.text); got != tc.want {
			t.Errorf("%s: %v", tc.text, got)
		}
	}
	s.p.cfg.DoubtMargin = 0
	if s.p.reviews("きじのげんこう", "記事の現行") {
		t.Error("reviewed without DoubtMargin")
	}
	if _, err := New(Config{DoubtMargin: -1}); err == nil {
		t.Error("a negative DoubtMargin is no error")
	}
}

func TestReviewStops(t *testing.T) {
	d := reviewDict{memDict{}, make(chan string, 1), make(chan []Doubt)}
	s := newSim(t, Config{DoubtMargin: 1, Dictionaries: []Dictionary{d}})
	done := make(chan bool)
	go func() {
		_, ok := s.p.review(d, review{"きじのげんこう", "", "記事の現行"})
		done <- ok
	}()
	if receive(d.asked, 5*time.Second) == "" {
		t.Fatal("not asked")
	}
	if err := s.p.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-done:
		if ok {
			t.Error("answered after Close")
		}
	case <-time.After(5 * time.Second):
		t.Error("still asking after Close")
	}
}

var (
	_ PhraseReviewer = reviewDict{}
	_ sdk.Host       = doubtHost{}
)
