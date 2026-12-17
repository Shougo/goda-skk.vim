package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// typoJisyo is a dictionary file for the correction of typos.
const typoJisyo = `;; okuri-ari entries.
;; okuri-nasi entries.
でんしゃ /電車/
かいしゃ /会社/
しんかい /深海/
えいが /映画/
しょうりゅうけん /昇竜拳/
かった /勝った/
`

func newTypoSim(t *testing.T, on bool) *sim {
	t.Helper()
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(typoJisyo), 0o644); err != nil {
		t.Fatal(err)
	}
	return newSim(t, Config{
		Dictionaries:   []Dictionary{NewJisyo(path, "utf-8"), testDict},
		TypoCorrection: new(on),
	})
}

func TestTypoEdits(t *testing.T) {
	has := func(es []typoEdit, romaji string) (float64, bool) {
		i := slices.IndexFunc(es, func(e typoEdit) bool { return e.romaji == romaji })
		if i < 0 {
			return 0, false
		}
		return es[i].cost, true
	}
	for _, tc := range []struct {
		raw, want string
		cost      float64
	}{
		{"kaisua", "kaisya", typoSubstitution},                // a neighbor key
		{"sunkai", "sinkai", typoVowelSubstitution},           // a neighbor vowel
		{"denhsa", "densha", typoTransposition},               // two keys swapped
		{"kkaisya", "kaisya", typoDoubledDeletion},            // a key twice
		{"densa", "densya", typoInsertion},                    // a key missed
		{"eega", "eiga", typoLongVowel},                       // as it sounds
		{"kata", "katta", typoInsertion},                      // っ missed
		{"vaisya", "kaisya", 0},                               // not a neighbor
		{"aisya", "kaisya", typoRareInsertion + typoFirstKey}, // first key
	} {
		cost, ok := has(typoEdits(tc.raw, true), tc.want)
		if tc.cost == 0 {
			if ok {
				t.Errorf("%s: %s offered", tc.raw, tc.want)
			}
			continue
		}
		if !ok || cost != tc.cost {
			t.Errorf("%s: %s: %v %v, want %v", tc.raw, tc.want, cost, ok, tc.cost)
		}
	}
	if es := typoEdits("den.sa", true); es != nil {
		t.Errorf("not keys: %v", es)
	}
	if _, ok := has(typoTwoEdits("syooryuukwn", 1000), "syouryuuken"); !ok {
		t.Error("two edits: syouryuuken not offered")
	}
}

func TestKanaTableKanaAndRomaji(t *testing.T) {
	for _, tc := range []struct {
		romaji, kana, feed string
		strict             bool
	}{
		{"densya", "でんしゃ", "", true},
		{"katta", "かった", "", true},
		{"kan", "か", "n", true},
		// kanaInput drops the feed no rule goes on with.
		{"denhsa", "でんさ", "", false},
	} {
		kana, feed, ok := RomTable.kana(tc.romaji, tc.strict)
		if !ok || kana != tc.kana || feed != tc.feed {
			t.Errorf("%s: %q %q %v", tc.romaji, kana, feed, ok)
		}
	}
	if _, _, ok := RomTable.kana("denhsa", true); ok {
		t.Error("strict: denhsa typed")
	}
	for _, kana := range []string{"でんしゃ", "かった", "しんかい", "ほんや", "こんにちは", "ぎゅうにゅう"} {
		r, ok := RomTable.romaji(kana)
		if !ok {
			t.Errorf("%s: no romaji", kana)
			continue
		}
		if k, feed, _ := RomTable.kana(r, true); k != kana || feed != "" {
			t.Errorf("%s: %s types %q %q", kana, r, k, feed)
		}
	}
}

func TestTypoCorrection(t *testing.T) {
	for _, tc := range []struct{ keys, want, note string }{
		// The keys typed: "h" was dropped, the reading is でんさ.
		{"Denhsa ", "▼電車", "→でんしゃ"},
		{"Kaisua ", "▼会社", "→かいしゃ"},
		{"Sunkai ", "▼深海", "→しんかい"},
		{"Eega ", "▼映画", "→えいが"},
		// Two keys off.
		{"Syooryuukwn ", "▼昇竜拳", "→しょうりゅうけん"},
	} {
		s := newTypoSim(t, true)
		s.typ(tc.keys)
		if got := s.preedit(); got != tc.want || !slices.Equal(s.res.Popup, []string{tc.note}) {
			t.Errorf("%q: %q, popup %q", tc.keys, got, s.res.Popup)
		}
	}

	// Confirmed, it is learned for the reading corrected.
	s := newTypoSim(t, true)
	s.typ("Denhsa <c-j>")
	if s.line != "電車" {
		t.Fatalf("line %q", s.line)
	}
	if cs, _ := s.p.c.lib.user.Lookup(context.Background(), OkuriNasi, "でんしゃ"); !slices.Equal(cs, []string{"電車"}) {
		t.Errorf("learned: %q", cs)
	}
	if cs, _ := s.p.c.lib.user.Lookup(context.Background(), OkuriNasi, "でんさ"); cs != nil {
		t.Errorf("learned for the reading typed: %q", cs)
	}

	// The keys typed, those dropped too.
	s = newTypoSim(t, true)
	s.typ("Denhsa")
	if raw, ok := s.p.c.state.rawRomaji(); !ok || raw != "denhsa" {
		t.Errorf("keys %q %v", raw, ok)
	}
	s.typ("<c-g>")

	// A character deleted: the keys are those of the reading.
	s = newTypoSim(t, true)
	s.typ("Kaisy<bs>ua ")
	if got := s.preedit(); got != "▼会社" {
		t.Errorf("after a deletion: %q", got)
	}
	s = newTypoSim(t, true)
	s.typ("Kaisua<bs>a ")
	if got := s.preedit(); got != "▼会社" {
		t.Errorf("after a deletion of kana: %q", got)
	}

	// After the corrections, the registration of the reading typed.
	s = newTypoSim(t, true)
	registered := ""
	s.register = func(preEdit string) string { registered = preEdit; return "" }
	s.typ("Denhsa  ")
	if registered == "" {
		t.Errorf("no registration: %q", s.preedit())
	}

	// A reading with candidates is not corrected, nor one only a server
	// would have (testDict is not a file).
	s = newTypoSim(t, true)
	s.typ("Kanji ")
	if got := s.preedit(); got != "▼漢字" {
		t.Errorf("%q", got)
	}
	s = newTypoSim(t, true)
	registered = ""
	s.register = func(preEdit string) string { registered = preEdit; return "" }
	s.typ("Henkam ")
	if registered == "" {
		t.Errorf("corrected to a reading of testDict: %q", s.preedit())
	}

	// Off: the registration at once.
	s = newTypoSim(t, false)
	registered = ""
	s.register = func(preEdit string) string { registered = preEdit; return "" }
	s.typ("Denhsa ")
	if registered == "" {
		t.Errorf("off: %q", s.preedit())
	}
}
