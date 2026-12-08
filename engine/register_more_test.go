package engine

import (
	"strings"
	"testing"
)

func TestRegisterNoCompletion(t *testing.T) {
	// The completion would type into the buffer, under the registration.
	s := newSim(t, Config{})
	s.inline = true
	s.typ("Mikan Kan")
	if _, ok := s.p.Reading(); ok {
		t.Error("a reading to complete while registering")
	}
	s.typ("<c-g><c-g>a")
	if _, ok := s.p.Reading(); !ok {
		t.Error("no reading to complete")
	}
}

func TestRegisterAdopt(t *testing.T) {
	// What is not typed by a key goes into the word: the buffer says what
	// it is after the registration.
	for _, tc := range []struct{ name, keys, from, to, want string }{
		// Pasted after it.
		{"paste", "Mikan a", "あ", "あ貼", "▼[登録:みかん]あ貼c"},
		// A completion (of the keyword before the cursor) replaces the
		// word, a reading typed in it too.
		{"completion", "Mikan hoge", "ほげ", "ほげほげ", "▼[登録:みかん]ほげほげc"},
		{"completion of a reading", "Mikan Ho", "▽ほ", "ほげ", "▼[登録:みかん]ほげc"},
		// Deleted, by <C-w> say.
		{"deleted", "Mikan hoge", "ほげ", "", "▼[登録:みかん]c"},
	} {
		s := newSim(t, Config{})
		s.inline = true
		s.typ(tc.keys)
		s.line = strings.TrimSuffix(s.line, tc.from) + tc.to
		res := s.call("handleKey", "c")
		if !res.Registering || res.Stale != "" || s.preedit() != tc.want {
			t.Errorf("%s: %q, registering %v, stale %q", tc.name, s.preedit(), res.Registering, res.Stale)
		}
	}
	s := newSim(t, Config{})
	s.inline = true
	s.typ("Mikan hoge")
	s.line = strings.TrimSuffix(s.line, "ほげ") + "ほげ太郎"
	s.typ("<c-j>")
	if s.p.c.registering() || s.line != "ほげ太郎" {
		t.Errorf("registered: %q", s.line)
	}
}

func TestRegisterStale(t *testing.T) {
	// The registration not there any more (the cursor left it): given up,
	// the reading left.
	s := newSim(t, Config{})
	s.inline = true
	s.typ("Mikan ab")
	s.line += "\n"
	res := s.call("handleKey", "c")
	if res.Registering || s.p.c.registering() {
		t.Errorf("still registering: %+v", res)
	}
	if res.StaleText != "みかん" {
		t.Errorf("stale text %q", res.StaleText)
	}
}

func TestRegisterLeave(t *testing.T) {
	for _, tc := range []struct{ name, keys, want string }{
		// What is typed in it is given up with it.
		{"nothing typed", "Mikan <esc>", "みかん"},
		{"a reading typed", "Mikan Kan<esc>", "みかん"},
		{"a romaji typed", "Mikan k<esc>", "みかん"},
		{"a conversion in it", "Mikan Kanji <esc>", "みかん"},
		{"nested", "Mikan Mikann <esc>", "みかん"},
		{"nested, a reading typed", "Mikan Mikann Ka<esc>", "みかん"},
	} {
		s := newSim(t, Config{})
		s.inline = true
		s.typ(tc.keys)
		if s.p.c.registering() || s.line != tc.want {
			t.Errorf("%s: %q, registering %v", tc.name, s.line, s.p.c.registering())
		}
	}
}

// Leaving a registration after the candidates of a conversion confirms its
// reading, not the candidate shown before the registration.
func TestRegisterLeaveAfterCandidates(t *testing.T) {
	dict := memDict{nasi: map[string][]string{"かんじ": {"漢字", "感じ"}}}
	for _, tc := range []struct{ name, keys string }{
		{"nothing typed", "Kanji   <esc>"},
		{"a reading typed", "Kanji   Kan<esc>"},
		{"nested", "Kanji   Mikan <esc>"},
	} {
		s := newSim(t, Config{Dictionaries: []Dictionary{dict}})
		s.inline = true
		s.typ(tc.keys)
		if s.p.c.registering() || s.line != "かんじ" {
			t.Errorf("%s: %q, registering %v", tc.name, s.line, s.p.c.registering())
		}
	}
}

func TestRegisterEnableKey(t *testing.T) {
	// <Plug>(goda-skk-enable) with nothing typed in it confirms the word,
	// as <C-j> does: not a fresh start, which left the pre-edit as text.
	s := newSim(t, Config{})
	s.inline = true
	s.typ("Mikan Kanji <c-j>")
	if !s.p.c.registering() || s.preedit() != "▼[登録:みかん]漢字" {
		t.Fatalf("confirmed in it: %q", s.preedit())
	}
	res := s.call("enable")
	if s.p.c.registering() || res.Registering || s.line != "漢字" {
		t.Errorf("registered: %q, registering %v", s.line, s.p.c.registering())
	}
	// Nested: the inner one only.
	s = newSim(t, Config{})
	s.inline = true
	s.typ("Mikan Mikann a")
	res = s.call("enable")
	if !res.Registering || s.preedit() != "▼[登録:みかん]あ" {
		t.Errorf("nested: %q, registering %v", s.preedit(), res.Registering)
	}
}

func TestRegisterDisableTyped(t *testing.T) {
	// "l" on a reading: it is confirmed in the word, which goes on in its
	// ascii mode.
	s := newSim(t, Config{})
	s.inline = true
	s.typ("Mikan Kanlx")
	if !s.p.c.registering() || s.preedit() != "▼[登録:みかん]かんx" {
		t.Errorf("%q", s.preedit())
	}
}

func TestRegisterSpaceFirst(t *testing.T) {
	// The <Space> past the last candidate starts no word; one after a
	// character is typed.
	s := newSim(t, Config{})
	s.inline = true
	s.typ("Mikan  a b")
	if got := s.preedit(); got != "▼[登録:みかん]あ b" {
		t.Errorf("%q", got)
	}
}
