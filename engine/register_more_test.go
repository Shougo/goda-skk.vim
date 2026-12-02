package engine

import "testing"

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

func TestRegisterStale(t *testing.T) {
	// Something typed that is not a mapped key (pasted): given up, the
	// reading left.
	s := newSim(t, Config{})
	s.inline = true
	s.typ("Mikan ab")
	s.line += "貼"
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
