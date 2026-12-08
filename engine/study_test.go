package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var studyDict = memDict{
	ari: map[string][]string{"おさm": {"納", "治"}},
	nasi: map[string][]string{
		"ぜい": {"税"}, "くに": {"国"}, "こうか": {"効果", "硬貨"},
		"くすり": {"薬"}, "おかね": {"お金"},
	},
}

func studySim(t *testing.T) *sim {
	t.Helper()
	return newSim(t, Config{Dictionaries: []Dictionary{studyDict},
		StudyFile: filepath.Join(t.TempDir(), "study")})
}

// A homophone is chosen by the text before it, whatever was learned last.
func TestStudy(t *testing.T) {
	s := studySim(t)
	for _, tc := range []struct{ keys, want string }{
		// Learned: 硬貨 after お金, then 効果 after 薬 (learned last).
		{"Okane noKouka  <c-j>", "お金の硬貨"},
		{"Kusuri noKouka  <c-j>", "薬の効果"},
		// After お金 again: 硬貨, not 効果, the latest learned.
		{"Okane noKouka <c-j>", "お金の硬貨"},
		// After 薬 again: 効果, though 硬貨 was learned last.
		{"Kusuri noKouka <c-j>", "薬の効果"},
		// With okurigana (converted by "M"e).
		{"Zei woOsaMe <c-j>ru", "税を治める"},
		{"Kuni woOsaMe <c-j>ru", "国を納める"},
		{"Zei woOsaMe<c-j>ru", "税を治める"},
		{"Kuni woOsaMe<c-j>ru", "国を納める"},
	} {
		s.line = ""
		s.typ(tc.keys)
		if s.line != tc.want {
			t.Errorf("%s: %q, want %q", tc.keys, s.line, tc.want)
		}
	}
	// Without a word learned before it: the order learned (効果 last).
	s.line = ""
	s.typ("Kouka <c-j>")
	if s.line != "効果" {
		t.Errorf("no word before: %q", s.line)
	}
	b, err := os.ReadFile(s.p.cfg.StudyFile)
	if err != nil || !strings.Contains(string(b), `{"type":"okurinasi","reading":"こうか","word":"硬貨","before":"金の"}`) {
		t.Errorf("file: %s %v", b, err)
	}
}

// The characters just before the reading, each by its place.
func TestStudyFeatures(t *testing.T) {
	for _, tc := range []struct {
		before string
		want   []string
	}{
		{"税を", []string{"1を", "2税"}},
		{"お金の", []string{"1の", "2金"}},
		{"を", []string{"1を", "2^"}},
		{"", []string{"1^", "2^"}},
	} {
		if got := studyFeatures(tc.before); !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.before, got, tc.want)
		}
	}
	if got := lastChars("お金の"); got != "金の" {
		t.Errorf("lastChars: %q", got)
	}
}

// The file is read by another Vim, appended to, and pinned wins.
func TestStudyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "study")
	a := newCandidateStudy(path)
	a.record("", OkuriNasi, "くすり", "薬")
	a.record("薬の", OkuriNasi, "こうか", "効果")
	a.record("", OkuriNasi, "おかね", "お金")
	a.record("お金の", OkuriNasi, "こうか", "硬貨")
	b := newCandidateStudy(path)
	cands := []string{"硬貨", "効果"}
	if got := b.apply(func() string { return "薬の" }, OkuriNasi, "こうか", cands); !slices.Equal(got, []string{"効果", "硬貨"}) {
		t.Errorf("read: %q", got)
	}
	lines, _ := os.ReadFile(path)
	if n := strings.Count(string(lines), "\n"); n != 4 {
		t.Errorf("lines: %d\n%s", n, lines)
	}
	// Pinned, whatever was learned with the words before.
	s := newSim(t, Config{Dictionaries: []Dictionary{studyDict},
		StudyFile: filepath.Join(t.TempDir(), "study"),
		Keymaps:   map[string]map[string]string{"henkan": {"<c-p>": "pin"}}})
	s.typ("Kusuri noKouka <c-j>") // 効果 after 薬
	s.line = ""
	s.typ("Okane noKouka  <c-p><c-j>") // 硬貨 pinned
	s.line = ""
	s.typ("Kusuri noKouka <c-j>")
	if s.line != "薬の硬貨" {
		t.Errorf("pinned: %q", s.line)
	}
}
