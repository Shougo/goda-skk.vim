package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAutoHenkan(t *testing.T) {
	s := newSim(t, Config{AutoHenkanDelay: 300})
	s.typ("Kanj")
	if s.res.AutoHenkan != 0 {
		t.Errorf("a romaji pending: AutoHenkan = %d", s.res.AutoHenkan)
	}
	s.typ("i")
	if s.res.AutoHenkan != 300 {
		t.Errorf("AutoHenkan = %d, want 300", s.res.AutoHenkan)
	}
	s.call("autoHenkan")
	if got := s.preedit(); got != "▼漢字" {
		t.Fatalf("converted: %q", got)
	}
	if s.res.AutoHenkan != 0 {
		t.Errorf("after the conversion: AutoHenkan = %d", s.res.AutoHenkan)
	}
	// A letter confirms and is typed, as after <Space>.
	s.typ("wo")
	if got := s.preedit(); s.line != "漢字を" || got != "" {
		t.Fatalf("a letter: line %q, pre-edit %q", s.line, got)
	}
	// So does punctuation.
	s.line = ""
	s.typ("Kanji")
	s.call("autoHenkan")
	s.typ(",")
	if s.line != "漢字、" {
		t.Errorf("punctuation: line %q", s.line)
	}
	// And the start of another reading.
	s.line = ""
	s.typ("Kanji")
	s.call("autoHenkan")
	s.typ("Henkan ")
	if got := s.preedit(); s.line != "漢字▼変換" || got != "▼変換" {
		t.Errorf("another reading: line %q, pre-edit %q", s.line, got)
	}
}

func TestAutoHenkanFeedN(t *testing.T) {
	s := newSim(t, Config{AutoHenkanDelay: 300})
	s.typ("Henkan")
	if s.res.AutoHenkan != 300 {
		t.Fatalf("\"n\" pending: AutoHenkan = %d", s.res.AutoHenkan)
	}
	s.call("autoHenkan")
	if got := s.preedit(); got != "▼変換" {
		t.Fatalf("converted: %q", got)
	}
	// A letter confirms the "n" as ん.
	s.typ("a")
	if got := s.preedit(); s.line != "変換あ" || got != "" {
		t.Errorf("a letter: line %q, pre-edit %q", s.line, got)
	}
	s.line = ""
	s.typ("Henka")
	s.typ("n")
	s.call("autoHenkan")
	s.typ("<bs>")
	if got := s.preedit(); got != "▽へんかn" || s.res.AutoHenkan != 0 {
		t.Errorf("<BS>: %q, AutoHenkan %d", got, s.res.AutoHenkan)
	}
	s.typ("n")
	if got := s.preedit(); got != "▽へんかん" || s.res.AutoHenkan != 300 {
		t.Errorf("then n: %q, AutoHenkan %d", got, s.res.AutoHenkan)
	}
}

func TestAutoHenkanBackspace(t *testing.T) {
	for _, key := range []string{"<bs>", "<c-h>"} {
		s := newSim(t, Config{AutoHenkanDelay: 300})
		s.typ("Kanji")
		s.call("autoHenkan")
		s.typ(key)
		if got := s.preedit(); got != "▽かんじ" || s.line != "▽かんじ" {
			t.Fatalf("%s: %q, line %q", key, got, s.line)
		}
		// Not converted again until the reading changes.
		if s.res.AutoHenkan != 0 {
			t.Errorf("%s: AutoHenkan = %d", key, s.res.AutoHenkan)
		}
		s.call("autoHenkan")
		if got := s.preedit(); got != "▽かんじ" {
			t.Errorf("%s: converted again: %q", key, got)
		}
		s.typ(key)
		if got := s.preedit(); got != "▽かん" {
			t.Errorf("%s: then deletes: %q", key, got)
		}
		s.typ("ji")
		if s.res.AutoHenkan != 300 {
			t.Errorf("%s: typed again: AutoHenkan = %d", key, s.res.AutoHenkan)
		}
	}
}

func TestAutoHenkanKeysOfConversion(t *testing.T) {
	s := newSim(t, Config{AutoHenkanDelay: 300})
	s.typ("Kanji")
	s.call("autoHenkan")
	s.typ(" ")
	if got := s.preedit(); got != "▼感じ" {
		t.Fatalf("<Space>: %q", got)
	}
	// Chosen by a key: a letter confirms then.
	s.typ("d")
	if s.line != "感じd" {
		t.Errorf("letter after <Space>: line %q", s.line)
	}

	s = newSim(t, Config{AutoHenkanDelay: 300})
	s.typ("Kanji")
	s.call("autoHenkan")
	s.typ("x")
	if got := s.preedit(); got != "▽かんじ" {
		t.Errorf("x: %q", got)
	}
	s.typ("<c-j>")
	s.typ("Kanji")
	s.call("autoHenkan")
	s.typ("<c-j>")
	if s.line != "かんじ漢字" {
		t.Errorf("<C-j>: line %q", s.line)
	}
}

func TestAutoHenkanNotConverted(t *testing.T) {
	// No candidates: no registration.
	s := newSim(t, Config{AutoHenkanDelay: 300})
	registered := false
	s.register = func(string) string { registered = true; return "" }
	s.typ("Hoge")
	s.call("autoHenkan")
	if got := s.preedit(); got != "▽ほげ" || s.res.Registering || s.res.AutoHenkan != 0 {
		t.Errorf("no candidates: %q, registering %v, AutoHenkan %d", got, s.res.Registering, s.res.AutoHenkan)
	}
	if registered {
		t.Errorf("registered")
	}
	s.typ(" ")
	if !registered {
		t.Errorf("<Space> still registers")
	}

	// Too short.
	s = newSim(t, Config{AutoHenkanDelay: 300, AutoHenkanLength: 4})
	s.typ("Kanji")
	if s.res.AutoHenkan != 0 {
		t.Errorf("AutoHenkanLength 4: AutoHenkan = %d", s.res.AutoHenkan)
	}
	s.call("autoHenkan")
	if got := s.preedit(); got != "▽かんじ" {
		t.Errorf("AutoHenkanLength 4: %q", got)
	}
	s.typ("ki")
	if s.res.AutoHenkan != 300 {
		t.Errorf("4 characters: AutoHenkan = %d", s.res.AutoHenkan)
	}

	// Off by default, and with okurigana.
	s = newSim(t, Config{})
	s.typ("Kanji")
	s.call("autoHenkan")
	if got := s.preedit(); got != "▽かんじ" || s.res.AutoHenkan != 0 {
		t.Errorf("off: %q, AutoHenkan %d", got, s.res.AutoHenkan)
	}
	s = newSim(t, Config{AutoHenkanDelay: 300})
	s.typ("OkuR")
	if s.res.AutoHenkan != 0 {
		t.Errorf("okurigana: AutoHenkan = %d", s.res.AutoHenkan)
	}
}

func TestAutoHenkanConfig(t *testing.T) {
	for _, cfg := range []Config{{AutoHenkanDelay: -1}, {AutoHenkanLength: -1}} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%+v: no error", cfg)
		}
	}
}

func TestAutoHenkanCompletion(t *testing.T) {
	// An item of the completion selected with <Tab> and inserted over
	// the reading: the timer does nothing, and the reading stays.
	s := newSim(t, Config{AutoHenkanDelay: 300})
	s.typ("Kanji")
	s.pum, s.selected, s.uninserted = true, 0, s.line
	s.line = "漢字"
	s.call("autoHenkan")
	if got := s.preedit(); got != "▽かんじ" || s.line != "漢字" || s.res.Stale != "" {
		t.Errorf("item inserted: pre-edit %q, line %q, stale %q", got, s.line, s.res.Stale)
	}
	// Back to no item selected, the reading there again: converted.
	s.selected, s.line = -1, s.uninserted
	s.call("autoHenkan")
	if got := s.preedit(); got != "▼漢字" {
		t.Errorf("no item selected: %q", got)
	}

	// Selected without being inserted (noinsert): not converted either.
	s = newSim(t, Config{AutoHenkanDelay: 300})
	s.typ("Kanji")
	s.pum, s.selected, s.uninserted = true, 0, s.line
	s.call("autoHenkan")
	if got := s.preedit(); got != "▽かんじ" {
		t.Errorf("item selected: %q", got)
	}
}

// <Tab> on a conversion of AutoHenkanDelay (Vim maps it meanwhile) goes
// back to the reading, whose completion it would choose from.
func TestAutoHenkanTab(t *testing.T) {
	s := newSim(t, Config{AutoHenkanDelay: 300})
	s.typ("Kanji")
	if s.res.AutoHenkanShown {
		t.Errorf("a reading: AutoHenkanShown")
	}
	s.pum = true
	s.call("autoHenkan")
	if got := s.preedit(); got != "▼漢字" || !s.res.AutoHenkanShown {
		t.Fatalf("converted: %q, AutoHenkanShown %v", got, s.res.AutoHenkanShown)
	}
	s.typ("<Tab>")
	if got := s.preedit(); got != "▽かんじ" || s.line != "▽かんじ" || s.res.AutoHenkanShown || s.res.AutoHenkan != 0 {
		t.Errorf("<Tab>: %q, line %q, AutoHenkanShown %v, AutoHenkan %d", got, s.line, s.res.AutoHenkanShown, s.res.AutoHenkan)
	}
	// A conversion by <Space>: not mapped.
	s.typ(" ")
	if got := s.preedit(); got != "▼漢字" || s.res.AutoHenkanShown {
		t.Errorf("<Space>: %q, AutoHenkanShown %v", got, s.res.AutoHenkanShown)
	}
}

// The timer in the middle of an adjective: the reading goes on with "i".
func TestAutoHenkanAdjective(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.adj")
	if err := os.WriteFile(path, []byte(";; okuri-nasi entries.\n"+
		"あたらし /新子/新し;@adj/\nかんじ /漢字/感じ;@verb-1/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	typos := filepath.Join(t.TempDir(), "typo")
	s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), Fallback(convertAll{})},
		AutoHenkanDelay: 300, TypoCorrection: true, TypoFile: typos})
	s.typ("Atarasi")
	s.call("autoHenkan")
	if got := s.preedit(); got != "▼新子" {
		t.Fatalf("converted: %q", got)
	}
	s.typ("i")
	if got := s.preedit(); got != "▽あたらしい" || s.line != "▽あたらしい" || s.res.AutoHenkan != 300 {
		t.Fatalf("i: %q, line %q, AutoHenkan %d", got, s.line, s.res.AutoHenkan)
	}
	s.call("autoHenkan")
	if got := s.preedit(); got != "▼あたらしい!" {
		t.Errorf("converted again: %q", got)
	}
	// Confirmed: あたらし was no typo.
	s.typ("<c-j>")
	if b, err := os.ReadFile(typos); err == nil && len(b) > 0 {
		t.Errorf("learned: %s", b)
	}

	// Another letter confirms, and so does "i" after a noun, or after
	// <Space>.
	for _, tc := range []struct{ keys, then, want string }{
		{"Atarasi", "ga", "新子が"},
		{"Kanji", "i", "漢字い"},
	} {
		s.line = ""
		s.typ(tc.keys)
		s.call("autoHenkan")
		s.typ(tc.then)
		if s.line != tc.want {
			t.Errorf("%s, then %s: line %q", tc.keys, tc.then, s.line)
		}
	}
	s.line = ""
	s.typ("Atarasi i")
	if s.line != "新子い" {
		t.Errorf("after <Space>: line %q", s.line)
	}
}

// Back to the reading from a conversion of <Space> or of the timer: the
// timer does not convert it again until it changes.
func TestAutoHenkanBackToReading(t *testing.T) {
	for _, key := range []string{"<c-h>", "x", "<c-g>"} {
		for _, auto := range []bool{false, true} {
			s := newSim(t, Config{AutoHenkanDelay: 300, ImmediatelyCancel: new(false)})
			s.typ("Kanji")
			if auto {
				s.call("autoHenkan")
			} else {
				s.typ(" ")
			}
			s.typ(key)
			if got := s.preedit(); got != "▽かんじ" || s.res.AutoHenkan != 0 {
				t.Errorf("%s, auto %v: %q, AutoHenkan %d", key, auto, got, s.res.AutoHenkan)
			}
			s.call("autoHenkan")
			if got := s.preedit(); got != "▽かんじ" {
				t.Errorf("%s, auto %v: converted again: %q", key, auto, got)
			}
			s.typ("<bs>ji")
			if got := s.preedit(); got != "▽かんじ" || s.res.AutoHenkan != 300 {
				t.Errorf("%s, auto %v: typed again: %q, AutoHenkan %d", key, auto, got, s.res.AutoHenkan)
			}
		}
	}
	// "x" on the second candidate shows the first.
	s := newSim(t, Config{AutoHenkanDelay: 300})
	s.typ("Kanji  x")
	if got := s.preedit(); got != "▼漢字" {
		t.Errorf("x on the second candidate: %q", got)
	}
}
