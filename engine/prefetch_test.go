package engine

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

// serverDict is a server of conversion: a ContextDictionary and a
// RankDictionary that counts its calls, each taking delay.
type serverDict struct {
	delay time.Duration

	mu            sync.Mutex
	lookups, rank int
	befores       []string
}

func (d *serverDict) Lookup(ctx context.Context, typ HenkanType, word string) ([]string, error) {
	return d.LookupContext(ctx, typ, word, "")
}

func (d *serverDict) LookupContext(ctx context.Context, typ HenkanType, word, before string) ([]string, error) {
	select {
	case <-time.After(d.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lookups++
	d.befores = append(d.befores, before)
	if typ == OkuriNasi && word == "ふつう" {
		return []string{"普通", "不通"}, nil
	}
	return nil, nil
}

func (d *serverDict) LookupRank(ctx context.Context, typ HenkanType, word, okuri, before string) ([]Ranked, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rank++
	return nil, nil
}

func (d *serverDict) Complete(context.Context, string) ([]Entry, error) { return nil, nil }

func (d *serverDict) counts() (lookups, rank int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lookups, d.rank
}

// prefetch calls the method prefetch as Vim's timer does, with the line.
func (s *sim) prefetch() {
	s.t.Helper()
	_, prev, lnum := s.cursorLine()
	b, err := json.Marshal(Status{Mode: s.mode, PrevInput: prev, Bufnr: max(s.bufnr, 1), Lnum: lnum, Selected: -1})
	if err != nil {
		s.t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal(b, &st); err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.p.prefetch(context.Background(), s, []any{st}); err != nil {
		s.t.Fatal(err)
	}
}

// waitPrefetch waits for the calls of the prefetch.
func (s *sim) waitPrefetch() {
	s.p.lib.pre.mu.Lock()
	calls := s.p.lib.pre.calls
	s.p.lib.pre.mu.Unlock()
	for _, c := range calls {
		<-c.done
	}
}

func TestPrefetch(t *testing.T) {
	d := &serverDict{delay: 50 * time.Millisecond}
	s := newSim(t, Config{AutoHenkanDelay: 300, Dictionaries: []Dictionary{testDict, d, Rerank(d, 3)}})
	s.line = "abc "
	s.typ("Futuu")
	s.prefetch()
	// Converted while the server is still asked: it waits for that call.
	s.call("autoHenkan")
	if got := s.preedit(); got != "▼普通" {
		t.Fatalf("converted: %q", got)
	}
	if l, r := d.counts(); l != 1 || r != 1 {
		t.Errorf("calls: lookup %d, rank %d, want 1 and 1", l, r)
	}
	if d.befores[0] != "abc " {
		t.Errorf("before = %q", d.befores[0])
	}
	// <Space> takes it too.
	s.typ("<bs>")
	s.typ(" ")
	if l, _ := d.counts(); l != 1 {
		t.Errorf("<Space>: lookups %d, want 1", l)
	}
}

func TestPrefetchOther(t *testing.T) {
	d := &serverDict{}
	s := newSim(t, Config{AutoHenkanDelay: 300, Dictionaries: []Dictionary{testDict, d}})
	// Of another reading: asked again.
	s.typ("Futu")
	s.prefetch()
	s.waitPrefetch()
	s.typ("u")
	s.call("autoHenkan")
	if got := s.preedit(); got != "▼普通" {
		t.Fatalf("converted: %q", got)
	}
	if l, _ := d.counts(); l != 2 {
		t.Errorf("another reading: lookups %d, want 2", l)
	}

	// A romaji left is the kana it is ("n" of ▽ふつn), and the reading of
	// a file is not asked ahead.
	s = newSim(t, Config{AutoHenkanDelay: 300, Dictionaries: []Dictionary{testDict, d}})
	s.typ("Henkan")
	s.prefetch()
	s.waitPrefetch()
	s.call("autoHenkan")
	if got := s.preedit(); got != "▼変換" {
		t.Fatalf("converted: %q", got)
	}
	if l, _ := d.counts(); l != 3 {
		t.Errorf("\"n\": lookups %d, want 3", l)
	}

	// Not when autoHenkan would not convert.
	s = newSim(t, Config{Dictionaries: []Dictionary{testDict, d}})
	s.typ("Futuu")
	s.prefetch()
	if l, _ := d.counts(); l != 3 {
		t.Errorf("AutoHenkanDelay 0: lookups %d, want 3", l)
	}
}

func TestPrefetchCanceled(t *testing.T) {
	d := &serverDict{delay: time.Hour}
	s := newSim(t, Config{AutoHenkanDelay: 300, Dictionaries: []Dictionary{testDict, d}})
	s.typ("Futuu")
	s.prefetch()
	key := prefetchKey{index: 2, typ: OkuriNasi, word: "ふつう"}
	s.p.lib.pre.mu.Lock()
	call := s.p.lib.pre.calls[key]
	s.p.lib.pre.mu.Unlock()
	if call == nil {
		t.Fatal("not prefetched")
	}
	s.p.lib.prefetch("ほか", "")
	select {
	case <-call.done:
	case <-time.After(5 * time.Second):
		t.Fatal("not canceled")
	}
	if _, ok := s.p.lib.prefetched(context.Background(), key); ok {
		t.Error("the call canceled is taken")
	}
	s.p.Close(context.Background())
}
