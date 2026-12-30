package setsuna

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shougo/goda-skk.vim/engine"
)

// fakeEnv makes the test binary setsuna-engine: how it starts.
const fakeEnv = "GODA_SKK_FAKE_SETSUNA"

func TestMain(m *testing.M) {
	if how := os.Getenv(fakeEnv); how != "" {
		fake(how)
		return
	}
	os.Exit(m.Run())
}

func fake(how string) {
	say := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Println(string(b))
	}
	switch how {
	case "broken":
		fmt.Fprintln(os.Stderr, "Error: load manifest\n\nCaused by:\n    0: No such file")
		os.Exit(1)
	case "junk":
		fmt.Println("hello")
	case "mute":
	default:
		fmt.Fprintln(os.Stderr, `[engine] effective {"beam_width":20}`)
		say(map[string]any{"ready": true, "version": "0"})
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var r request
		if err := json.Unmarshal(in.Bytes(), &r); err != nil {
			panic(err)
		}
		a := map[string]any{"id": r.ID, "candidate_scores": []float64{-1}}
		switch r.Reading {
		case "えらー":
			a["error"] = "no"
		case "しぬ":
			fmt.Fprintln(os.Stderr, "panicked")
			os.Exit(3)
		case "ひきすう":
			a["candidates"] = os.Args[1:]
		case "ぶんみゃく":
			a["candidates"] = []string{r.Context + "。", "前"}
		case "おそい":
			time.Sleep(300 * time.Millisecond)
			a["candidates"] = []string{"遅い"}
		default:
			a["candidates"] = []string{r.Reading, "漢字", "カンジ", "", "感じ", "漢字", "カんじ", "幹事", "監事"}
		}
		say(a)
	}
}

// newFake is a dictionary of the fake engine.
func newFake(t *testing.T, how string, p Params) *Dictionary {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeEnv, how)
	p.Engine = exe
	if p.Timeout == 0 {
		p.Timeout = 20 * time.Second
	}
	d := New(p)
	t.Cleanup(func() { d.Close() })
	return d
}

func lookup(t *testing.T, d *Dictionary, word, before string, want ...string) {
	t.Helper()
	got, err := d.LookupContext(t.Context(), engine.OkuriNasi, word, before)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%s: %q %v, want %q", word, got, err, want)
	}
}

func TestLookup(t *testing.T) {
	d := newFake(t, "ok", Params{Candidates: 3, ContextLength: new(4)})
	if err := d.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Not the reading, nor one in katakana only; one of both stays.
	lookup(t, d, "かんじ", "", "漢字", "感じ", "カんじ")
	lookup(t, d, "ぶんみゃく", "これは前の文", "は前の文。", "前")
	lookup(t, d, "ぶんみゃく", "a\nb", "a\u3000b。", "前")
	lookup(t, d, "#かい", "")
	lookup(t, d, "", "")
	lookup(t, d, strings.Repeat("あ", maxReading+1), "")
	if got, err := d.Lookup(t.Context(), engine.OkuriAri, "かk"); got != nil || err != nil {
		t.Errorf("with okurigana: %q %v", got, err)
	}
	// An error is that of the request only.
	if _, err := d.Lookup(t.Context(), engine.OkuriNasi, "えらー"); err == nil || err.Error() != "setsuna: no" {
		t.Errorf("error: %v", err)
	}
	lookup(t, d, "かんじ", "", "漢字", "感じ", "カんじ")
}

func TestArguments(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(t.TempDir(), "other.json")
	d := newFake(t, "ok", Params{Directory: dir, Candidates: 20, Analyzer: new(""), Model: other, Args: []string{"--x", "y"}})
	lookup(t, d, "ひきすう", "", "daemon", "--manifest", other,
		"--reranker", filepath.Join(dir, "Primula-v1.1-small", "Primula-v1.1-small.manifest.json"), "--x", "y")

	t.Setenv("XDG_DATA_HOME", dir)
	args, err := New(Params{Reranker: new("")}).command()
	in := func(p string) string { return filepath.Join(dir, "goda-skk", "setsuna", filepath.FromSlash(p)) }
	want := []string{in(engineName), "daemon", "--manifest", in(DefaultModel), "--analyzer", in(DefaultAnalyzer)}
	if err != nil || !slices.Equal(args, want) {
		t.Errorf("%q %v, want %q", args, err, want)
	}
}

func TestComplete(t *testing.T) {
	d := newFake(t, "ok", Params{Candidates: 1, CompleteLength: 3})
	es, err := d.CompleteContext(t.Context(), "かんじ", "前")
	if err != nil || len(es) != 1 || es[0].Word != "かんじ" || !slices.Equal(es[0].Candidates, []string{"漢字"}) {
		t.Errorf("%v %v", es, err)
	}
	for _, d := range []*Dictionary{d, newFake(t, "ok", Params{})} {
		if es, err := d.Complete(t.Context(), "かん"); es != nil || err != nil {
			t.Errorf("too short, or off: %v %v", es, err)
		}
	}
}

// A request given up does not give its answer to the next one.
func TestGivenUp(t *testing.T) {
	d := newFake(t, "ok", Params{Candidates: 1})
	if err := d.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		if cs, err := d.Lookup(ctx, engine.OkuriNasi, "おそい"); cs != nil || err != nil {
			t.Errorf("given up: %q %v", cs, err)
		}
		cancel()
	}
	// The engine was asked once: the others waited for it.
	if d.proc.asked != 1 {
		t.Errorf("asked %d times", d.proc.asked)
	}
	lookup(t, d, "かんじ", "", "漢字")
}

func TestExit(t *testing.T) {
	d := newFake(t, "ok", Params{Candidates: 1})
	lookup(t, d, "かんじ", "", "漢字")
	// Killed while it had nothing to do: started again at once.
	p := d.proc
	p.cmd.Process.Kill()
	<-p.done
	lookup(t, d, "かんじ", "", "漢字")
	// It fails with a request: left alone for a while.
	_, err := d.Lookup(t.Context(), engine.OkuriNasi, "しぬ")
	if err == nil || !strings.HasPrefix(err.Error(), "setsuna: ") || !strings.HasSuffix(err.Error(), "exit status 3: panicked") {
		t.Errorf("error: %v", err)
	}
	lookup(t, d, "かんじ", "")
	d.failedAt = time.Now().Add(-retryAfter)
	lookup(t, d, "かんじ", "", "漢字")
}

func TestStartFails(t *testing.T) {
	for how, want := range map[string]string{
		"broken": "Error: load manifest Caused by: 0: No such file",
		"junk":   "not a response",
	} {
		d := newFake(t, how, Params{})
		if err := d.Init(t.Context()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", how, err)
		}
		lookup(t, d, "かんじ", "") // said once
	}
	d := New(Params{Engine: filepath.Join(t.TempDir(), "none")})
	if err := d.Init(t.Context()); err == nil {
		t.Error("no engine: no error")
	}
}

// Typing does not wait for an engine that still reads the models.
func TestNotReady(t *testing.T) {
	d := newFake(t, "mute", Params{Timeout: 20 * time.Millisecond})
	started := make(chan error)
	go func() { started <- d.Init(context.Background()) }()
	lookup(t, d, "かんじ", "")
	// Close ends Init, without an error.
	d.Close()
	if err := <-started; err != nil {
		t.Error(err)
	}
}

func TestClose(t *testing.T) {
	d := newFake(t, "ok", Params{})
	lookup(t, d, "かんじ", "", "漢字", "感じ", "カんじ", "幹事", "監事")
	p := d.proc
	if err := d.Close(); err != nil {
		t.Error(err)
	}
	<-p.done
	// The plugin calls Init in the background: after Close too.
	if err := d.Init(t.Context()); err != nil {
		t.Error(err)
	}
	lookup(t, d, "かんじ", "")
	if d.proc != p {
		t.Error("started after Close")
	}
}

func TestTail(t *testing.T) {
	var l tail
	fmt.Fprintln(&l, "あ"+strings.Repeat("x", maxTail))
	fmt.Fprintln(&l, "  the end")
	if s := l.String(); len(s) > maxTail || !strings.HasSuffix(s, "x the end") {
		t.Errorf("%q", s)
	}
}
