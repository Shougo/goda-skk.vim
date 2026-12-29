package engine

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
いっすん /一寸/
いっしゅん /一瞬/
しゅうえい /秀英/
しゅうせい /修正/
`

func newTypoSim(t *testing.T, on bool) *sim {
	t.Helper()
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(typoJisyo), 0o644); err != nil {
		t.Fatal(err)
	}
	return newSim(t, Config{
		Dictionaries:   []Dictionary{NewJisyo(path, "utf-8"), testDict},
		TypoCorrection: on,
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

func TestTypoFix(t *testing.T) {
	s := newTypoSim(t, true)
	conv := func(keys, want string) {
		t.Helper()
		s.typ(keys)
		if got := s.preedit(); got != want {
			t.Errorf("%q: %q", keys, got)
		}
	}
	// Not learned: the first conversion confirmed, or the second too far.
	conv("Issunn ", "▼一寸")
	s.typ("<c-j>")
	conv("Issyunn ", "▼一瞬")
	s.typ("<c-j>")
	conv("Issunn ", "▼一寸")
	s.typ("<c-g>")
	conv("Kaisya ", "▼会社")
	s.typ("<c-j>")
	conv("Issunn ", "▼一寸")
	s.typ("<c-j>")

	// Given up, typed again and confirmed: learned, second.
	conv("Issunn ", "▼一寸")
	s.typ("<c-g>")
	conv("Issyunn ", "▼一瞬")
	s.typ("<c-j>")
	conv("Issunn ", "▼一寸")
	conv(" ", "▼一瞬")
	if !slices.Equal(s.res.Popup, []string{"→いっしゅん"}) {
		t.Errorf("popup %q", s.res.Popup)
	}
	s.typ("<c-j>")
	if cs, _ := s.p.c.lib.user.Lookup(context.Background(), OkuriNasi, "いっすん"); slices.Contains(cs, "一瞬") {
		t.Errorf("learned for the reading typed: %q", cs)
	}
	// Back to the reading, a fix typed again counts too: chosen 3 times,
	// first.
	conv("Issunn x", "▽いっすん")
	s.typ("<c-g>")
	conv("Issyunn ", "▼一瞬")
	s.typ("<c-j>")
	conv("Issunn ", "▼一瞬")
	// The reading itself confirmed: the count halved, second again.
	conv(" ", "▼一寸")
	s.typ("<c-j>")
	conv("Issunn ", "▼一寸")
	conv(" ", "▼一瞬")
	s.typ("<c-g>")
	b, err := os.ReadFile(s.p.cfg.TypoFile)
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\"typed\":\"いっすん\",\"fix\":\"いっしゅん\",\"word\":\"一瞬\",\"count\":1}\n"; string(b) != want {
		t.Errorf("file %q", b)
	}
	// Again: forgotten.
	conv("Issunn ", "▼一寸")
	s.typ("<c-j>")
	if _, ok := s.p.c.lib.typoFixes.find("いっすん"); ok {
		t.Error("not forgotten")
	}

	// Without a file, nothing is learned.
	s = newSim(t, Config{TypoCorrection: true, TypoFile: "-"})
	if s.p.c.lib.typoFixes != nil {
		t.Error("a file of fixes")
	}
}

// convertAll is a dictionary that converts any reading, as karukan does.
type convertAll struct{}

func (convertAll) Lookup(_ context.Context, typ HenkanType, word string) ([]string, error) {
	if word == "がっこお" {
		return []string{"学校お", "学校"}, nil
	}
	return []string{word + "!"}, nil
}

func (convertAll) Complete(context.Context, string) ([]Entry, error) { return nil, nil }

func TestTypoCorrectionFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(typoJisyo+"がっこう /学校/學校/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		d    Dictionary
		want []string
	}{
		// Only the Fallback dictionary converts the reading: the
		// corrections after its first candidate.
		{Fallback(convertAll{}), []string{"でんさ!", "電車"}},
		// Another dictionary does: no corrections.
		{convertAll{}, []string{"でんさ!"}},
	} {
		s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), tc.d}, TypoCorrection: true, TypoFirstLength: new(0)})
		s.typ("Denhsa ")
		if !slices.Equal(s.p.c.state.candidates, tc.want) {
			t.Errorf("%T: %q", tc.d, s.p.c.state.candidates)
		}
		s.typ("<c-g>")
	}
	// Not twice what the Fallback dictionary gave.
	s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), Fallback(convertAll{})}, TypoCorrection: true, TypoFirstLength: new(0)})
	s.typ("Gakkoo ")
	if got := s.p.c.state.candidates; !slices.Equal(got, []string{"学校お", "學校", "学校"}) {
		t.Errorf("%q", got)
	}
	s.typ(" ")
	if got := s.preedit(); got != "▼學校" || !slices.Equal(s.res.Popup, []string{"→がっこう"}) {
		t.Errorf("%q %q", got, s.res.Popup)
	}
}

// A short reading that only the Fallback dictionary converts, a key off:
// the corrections first (TypoFirstLength), the fix learned first of them.
func TestTypoCorrectionFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(typoJisyo+"もんだい /問題/\nよてい /予定/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		keys   string
		length int
		want   []string
	}{
		// a and i swapped (mondai).
		{"Mondia ", 5, []string{"問題", "もんぢあ!"}},
		{"Mondia ", 4, []string{"問題", "もんぢあ!"}},
		{"Mondia ", 3, []string{"もんぢあ!", "問題"}},
		{"Denhsa ", 0, []string{"でんさ!", "電車"}},
	} {
		s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), Fallback(convertAll{})}, TypoCorrection: true, TypoFirstLength: new(tc.length)})
		s.typ(tc.keys)
		if got := s.p.c.state.candidates; !slices.Equal(got, tc.want) {
			t.Errorf("%q, TypoFirstLength %d: %q", tc.keys, tc.length, got)
		}
	}

	// The fix learned of "yotie" (予定) stays first, and the reading's own
	// candidate comes after.
	s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), Fallback(convertAll{})}, TypoCorrection: true})
	s.typ("Yotie ")
	if got := s.p.c.state.candidates; !slices.Equal(got, []string{"予定", "よちえ!"}) {
		t.Errorf("yotie: %q", got)
	}
	s.typ("<c-j>")
	s.typ("Yotie ")
	if got := s.p.c.state.candidates; !slices.Equal(got, []string{"予定", "よちえ!"}) {
		t.Errorf("yotie learned: %q", got)
	}
}

func TestTypoCorrectionLearned(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(typoJisyo+"よてい /予定/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), Fallback(convertAll{})}, TypoCorrection: true, TypoFirstLength: new(0)})
	conv := func(keys string, want ...string) {
		t.Helper()
		s.typ(keys)
		if got := s.p.c.state.candidates; !slices.Equal(got, want) {
			t.Errorf("%q: %q", keys, got)
		}
	}
	// A typo corrected, chosen 3 times: first.
	for range 3 {
		conv("Yotie ", "よちえ!", "予定")
		s.typ(" <c-j>")
	}
	conv("Yotie ", "予定", "よちえ!")
	s.typ("<c-j>")
	// The reading itself chosen: second again.
	conv("Yotie ", "予定", "よちえ!")
	s.typ(" <c-j>")
	conv("Yotie ", "よちえ!", "予定")
	s.typ("<c-g>")

	// No candidates: the others corrected too, after the one learned.
	if err := os.WriteFile(path, []byte(typoJisyo+"うんかい /雲海/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s = newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8")}, TypoCorrection: true})
	conv("Sunkai ", "深海", "雲海")
	s.typ("<c-j>")
	conv("Sunkai ", "深海", "雲海")
	s.typ("<c-g>")
}

// A reading that only the Fallback dictionary knows, confirmed as it is or
// pinned, comes before the corrections from then on.
func TestTypoCorrectionMeant(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(";; okuri-nasi entries.\nりんし /臨死/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	typos := filepath.Join(t.TempDir(), "typo")
	config := func() Config {
		return Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), Fallback(NoLearn(convertAll{}))}, TypoCorrection: true, TypoFile: typos}
	}
	s := newSim(t, config())
	conv := func(when string, want ...string) {
		t.Helper()
		s.typ("Rinsu ")
		if got := s.p.c.state.candidates; !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
	}
	// The completion puts the corrections first where the conversion does.
	first := func(when string, want bool) {
		t.Helper()
		typo := s.p.CompleteTypo(t.Context(), Reading{Kana: "りんす", Raw: "rinsu"})
		if got := s.p.TypoFirst(t.Context(), "りんす", typo); got != want || len(typo) == 0 || typo[0].Reading != "りんし" {
			t.Errorf("%s: TypoFirst %v of %v", when, got, typo)
		}
	}
	first("new", true)
	conv("new", "臨死", "りんす!")
	s.typ(" <c-j>")
	first("confirmed", false)
	conv("confirmed", "りんす!", "臨死")
	s.typ("<c-g>")
	// Kept in the file.
	s = newSim(t, config())
	conv("read again", "りんす!", "臨死")
	// A correction chosen after all: a typo again.
	s.typ(" <c-j>")
	first("corrected", true)
	conv("corrected", "臨死", "りんす!")
	s.typ(" <c-j>")
	conv("confirmed again", "りんす!", "臨死")
	s.typ("<c-g>")

	// Chosen in the completion.
	s = newSim(t, Config{Dictionaries: config().Dictionaries, TypoCorrection: true})
	s.p.TypoDone("りんす", "りんす", "りんす!")
	conv("completed", "りんす!", "臨死")
	s.typ("<c-g>")

	// Pinned: before the fix learned, whatever it was chosen.
	s = newSim(t, Config{Dictionaries: config().Dictionaries, TypoCorrection: true})
	s.p.lib.order.toggle(OkuriNasi, "りんす", "りんす!", orderPin)
	first("pinned", false)
	conv("pinned", "りんす!", "臨死")
	s.typ("<c-g>")
	for range typoFixFirst {
		s.p.lib.typoFixes.learn("りんす", "りんし", "臨死")
	}
	first("pinned, fix learned", false)
	conv("pinned, fix learned", "りんす!", "臨死")
	s.typ("<c-g>")
	// Without a file of fixes nor of the order.
	s = newSim(t, Config{Dictionaries: config().Dictionaries, TypoCorrection: true, TypoFile: "-", OrderFile: "-"})
	conv("no files", "臨死", "りんす!")
	s.typ(" <c-j>")
	first("no files", true)
}

// The fix learned comes before the other corrections, also of a reading too
// long for TypoFirstLength.
func TestTypoCorrectionLearnedLong(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(";; okuri-nasi entries.\nしゅうせいあん /修正案/\nしゅうせいあい /集成愛/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), Fallback(convertAll{})}, TypoCorrection: true})
	for n, want := range [][]string{
		{"しゅうせいあ!", "集成愛", "修正案"},
		{"しゅうせいあ!", "修正案", "集成愛"},
		{"しゅうせいあ!", "修正案", "集成愛"},
		{"修正案", "集成愛", "しゅうせいあ!"},
	} {
		s.typ("Syuuseiaj ")
		got := s.p.c.state.candidates
		if !slices.Equal(got, want) {
			t.Errorf("chosen %d times: %q, want %q", n, got, want)
		}
		s.typ(strings.Repeat(" ", max(slices.Index(got, "修正案"), 0)) + "<c-j>")
	}
}

// A conversion confirmed and deleted at once by backspaces is given up.
func TestTypoFixDeleted(t *testing.T) {
	for _, tc := range []struct {
		keys    string
		learned bool
	}{
		{"Syuuei <c-j><bs><bs>Syuusei <c-j>", true},
		// Not all of it deleted.
		{"Syuuei <c-j><bs>Syuusei <c-j>", false},
		// A few characters typed after it, deleted with it.
		{"Syuuei <c-j>a<bs><bs><bs>Syuusei <c-j>", true},
		{"Syuuei <c-j>aiu<bs><bs><bs><bs><bs>Syuusei <c-j>", true},
		// More than typoFixAfter.
		{"Syuuei <c-j>aiue<bs><bs><bs><bs><bs><bs>Syuusei <c-j>", false},
		// Typed again over a part deleted.
		{"Syuuei <c-j><bs>a<bs><bs>Syuusei <c-j>", false},
		// Deleted, but another word typed.
		{"Syuuei <c-j><bs><bs>Kaisya <c-j>", false},
	} {
		s := newTypoSim(t, true)
		s.typ(tc.keys)
		_, ok := s.p.c.lib.typoFixes.find("しゅうえい")
		if ok != tc.learned {
			t.Errorf("%q: learned %v", tc.keys, ok)
		}
		if !tc.learned {
			continue
		}
		s.typ("Syuuei ")
		if got := s.p.c.state.candidates; !slices.Equal(got, []string{"秀英", "修正"}) {
			t.Errorf("%q: %q", tc.keys, got)
		}
	}
}

// A conversion of AutoHenkanDelay given up learns the fix typed again too:
// gone back to the reading by <BS> and edited, or confirmed by the letter
// typed after it and deleted with it.
func TestTypoFixAutoHenkan(t *testing.T) {
	for _, tc := range []struct {
		keys    []string // "" for the timer of AutoHenkanDelay
		learned bool
	}{
		{[]string{"Syuuei", "", "<bs><bs><bs>sei", "", "."}, true},
		{[]string{"Syuuei", "", "<bs><bs><bs>sei <c-j>"}, true},
		{[]string{"Syuuei", "", "wo<bs><bs><bs>Syuusei", "", "."}, true},
		{[]string{"Syuuei", "", ".<bs><bs><bs>Syuusei", "", "."}, true},
		// Another word typed again.
		{[]string{"Syuuei", "", "<bs><bs><bs><bs><bs>kaisya", "", "."}, false},
	} {
		s := newTypoSim(t, true)
		s.p.cfg.AutoHenkanDelay = 300
		for _, k := range tc.keys {
			if k == "" {
				s.call("autoHenkan")
			} else {
				s.typ(k)
			}
		}
		if _, ok := s.p.c.lib.typoFixes.find("しゅうえい"); ok != tc.learned {
			t.Errorf("%q: learned %v, line %q", tc.keys, ok, s.line)
		}
	}
}

// A reading only the user dictionary has (a typo converted to katakana,
// learned with RegisterConvertResult) gets the corrections after what it
// learned, not before even for a short reading.
func TestTypoCorrectionLearnedReading(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(typoJisyo+"もんだい /問題/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), Fallback(NoLearn(convertAll{}))}, TypoCorrection: true, RegisterConvertResult: true})
	s.typ("Mondiaq")
	if s.line != "モンヂア" {
		t.Fatalf("katakana: %q", s.line)
	}
	s.line = ""
	s.typ("Mondia ")
	if got := s.p.c.state.candidates; !slices.Equal(got, []string{"モンヂア", "問題"}) {
		t.Errorf("learned: %q", got)
	}
	// A reading of a dictionary file learned: not corrected.
	s.typ("<c-g>")
	s.line = ""
	s.typ("Denhsa ")
	s.typ("<c-j>")
	s.line = ""
	s.typ("Densya ")
	if got := s.p.c.state.candidates; !slices.Equal(got, []string{"電車"}) {
		t.Errorf("of a file: %q", got)
	}
}

// A verb or an adjective of a conjugation dictionary typed without its
// okurigana is no typo: the Fallback dictionary first, whatever
// TypoFirstLength (新しい, not 新子 of あたらし).
func TestTypoCorrectionInflected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(";; okuri-nasi entries.\n"+
		"あたらし /新子/新し;@adj/\nはな /話;@verb-5-s/\nはなし /話/\nたべ /食べ;@verb-1/\nたべり /他縁/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		keys string
		want []string
	}{
		{"Atarasii ", []string{"あたらしい!", "新子"}},
		{"Hanasu ", []string{"はなす!", "話"}},
		{"Taberu ", []string{"たべる!", "他縁"}},
		// No form of them: a typo still.
		{"Atarasiu ", []string{"新子", "あたらしう!"}},
		{"Hanaso ", []string{"話", "はなそ!"}},
	} {
		s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), Fallback(convertAll{})}, TypoCorrection: true})
		s.typ(tc.keys)
		if got := s.p.c.state.candidates; !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.keys, got, tc.want)
		}
		// The completion too.
		typed := s.p.c.state.word
		typo := s.p.CompleteTypo(t.Context(), Reading{Kana: typed, Raw: strings.ToLower(strings.TrimSpace(tc.keys))})
		if first := s.p.TypoFirst(t.Context(), typed, typo); first != (tc.want[0] != typed+"!") {
			t.Errorf("%q: TypoFirst %v of %v", typed, first, typo)
		}
	}
}

// typoRanker scores the first candidate of the readings by the text before
// (nil: a server that does not answer).
type typoRanker struct {
	memDict
	scores map[string]map[string]float64
}

func (d typoRanker) LookupRank(_ context.Context, _ HenkanType, word, _, before string) ([]Ranked, error) {
	if d.scores == nil {
		return nil, errors.New("no answer")
	}
	s, ok := d.scores[before][word]
	if !ok {
		return nil, nil
	}
	first := map[string]string{"でんだ": "伝田", "でんわ": "電話"}[word]
	return []Ranked{{first, s}, {"ほか", math.NaN()}}, nil
}

// The readings a typo is corrected to, in the order that a dictionary
// wrapped with Rerank or Blend tells by the text before.
func TestTypoCorrectionRanked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.typo")
	if err := os.WriteFile(path, []byte(typoJisyo+"でんだ /伝田/\nでんわ /電話/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain, ranked := []string{"伝田", "電話"}, []string{"電話", "伝田"}
	nan := math.NaN()
	for name, tc := range map[string]struct {
		scores map[string]map[string]float64
		want   []string
	}{
		"no answer":          {nil, plain},
		"nothing ranked":     {map[string]map[string]float64{}, plain},
		"scores":             {map[string]map[string]float64{"会社に": {"でんだ": -3, "でんわ": -0.1}}, ranked},
		"the other text":     {map[string]map[string]float64{"社長の": {"でんだ": -3, "でんわ": -0.1}}, plain},
		"the first best":     {map[string]map[string]float64{"会社に": {"でんだ": -0.1, "でんわ": -3}}, plain},
		"only one scored":    {map[string]map[string]float64{"会社に": {"でんわ": -9}}, ranked},
		"no doubt, no score": {map[string]map[string]float64{"会社に": {"でんだ": -0.1, "でんわ": nan}}, ranked},
		"no scores":          {map[string]map[string]float64{"会社に": {"でんだ": nan, "でんわ": nan}}, plain},
	} {
		for _, d := range []Dictionary{Rerank(typoRanker{scores: tc.scores}, 3), Blend(typoRanker{scores: tc.scores}, 1)} {
			s := newSim(t, Config{Dictionaries: []Dictionary{NewJisyo(path, "utf-8"), d}, TypoCorrection: true})
			s.line = "会社に"
			s.typ("Denea ")
			if got := s.p.c.state.candidates; !slices.Equal(got, tc.want) {
				t.Errorf("%s: %q, want %q", name, got, tc.want)
			}
			// Each is learned for its own reading.
			if got, want := s.p.c.state.candidateReading(0), map[string]string{"伝田": "でんだ", "電話": "でんわ"}[tc.want[0]]; got != want {
				t.Errorf("%s: reading %q, want %q", name, got, want)
			}
		}
	}
}

// downRanker is a server that does not answer: calls counts the requests.
type downRanker struct {
	memDict
	calls *int
}

func (d downRanker) LookupRank(context.Context, HenkanType, string, string, string) ([]Ranked, error) {
	*d.calls++
	return nil, nil
}

// The readings are chosen from more than are shown.
func TestLookupTyposLimit(t *testing.T) {
	j := memDict{nasi: map[string][]string{
		"でんば": {"電場"}, "でん": {"殿"}, "でんだ": {"伝田"}, "でんわ": {"電話"},
	}}
	readings := []typoReading{{"でんば", 1, false}, {"でん", 1, false}, {"でんだ", 1.3, false}, {"でんわ", 1.3, false}}
	before := func() string { return "会社に" }
	words := func(l *library, limit int) []string {
		var out []string
		for _, f := range l.lookupTypos(t.Context(), readings, before, limit) {
			out = append(out, f.cands...)
		}
		return out
	}
	ranker := typoRanker{scores: map[string]map[string]float64{"会社に": {"でんわ": -0.1, "でんだ": -3}}}
	calls := 0
	for _, tc := range []struct {
		name  string
		dicts []Dictionary
		want  []string
	}{
		{"no ranker", []Dictionary{j}, []string{"電場", "殿"}},
		{"down", []Dictionary{j, Blend(downRanker{calls: &calls}, 1)}, []string{"電場", "殿"}},
		{"ranked", []Dictionary{j, Blend(scoreAll{ranker}, 1)}, []string{"電話", "伝田"}},
	} {
		if got := words(&library{dicts: tc.dicts}, 2); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	// Not asked for each of the 4 readings when it does not answer.
	if calls != 2 {
		t.Errorf("%d requests to a server that does not answer", calls)
	}
}

// scoreAll gives a low score to what typoRanker does not rank.
type scoreAll struct{ typoRanker }

func (d scoreAll) LookupRank(ctx context.Context, typ HenkanType, word, okuri, before string) ([]Ranked, error) {
	if r, err := d.typoRanker.LookupRank(ctx, typ, word, okuri, before); len(r) > 0 || err != nil {
		return r, err
	}
	return []Ranked{{"ほか", -9}}, nil
}
