package engine

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// phraseDict is a dictionary file with the words of the phrases below.
func phraseDict(t *testing.T) *Jisyo {
	t.Helper()
	path := filepath.Join(t.TempDir(), "jisyo")
	if err := os.WriteFile(path, []byte(`;; okuri-ari entries.
かi /欠/書/描/
かk /欠/書/描/
かえt /返/帰/変/
かきあg /書き上/
;; okuri-nasi entries.
きじ /記事/生地/
げん /原/
げんこう /現行/原稿/言行/
こう /校/稿/
さいしゅう /最終/採集/
へんかん /変換/
へんかんき /変換機/変換器/
`), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewJisyo(path, "")
}

func TestPartOf(t *testing.T) {
	l := &library{dicts: []Dictionary{phraseDict(t)}}
	for _, tc := range []struct {
		// The word selected is between the brackets, text without them.
		reading, before, selected, after string
		want                             string // what is converted: reading*okuri=text
	}{
		{"きじのげんこうをかきあげて", "記事の", "現行", "を書き上げて", "げんこう=現行"},
		// The kana around are left out.
		{"きじのげんこうをかきあげて", "記事", "の現行を", "書き上げて", "げんこう=現行"},
		// The okurigana goes with it, selected or not, and "っ" with the
		// kana after it.
		{"きじのげんこうをかきあげて", "記事の現行を", "書", "き上げて", "か*き=書き"},
		{"きじのげんこうをかきあげて", "記事の現行を", "書き上", "げて", "かきあ*げ=書き上げ"},
		{"きじをかえって", "記事を", "変", "って", "かえ*って=変って"},
		{"きじをかえって", "記事を", "変っ", "て", "かえ*って=変って"},
		// A word that no dictionary has is what is left.
		{"きじのげんこうだ", "記事の", "元功", "だ", "げんこう=元功"},
		{"なぞなげんこうだ", "謎な", "現行", "だ", "げんこう=現行"},
		// A part of a word of the dictionaries.
		{"げんこうだ", "現", "行", "だ", "こう=行"},
		// Kana.
		{"きじのげんこうだ", "記事の", "げんこう", "だ", "げんこう=げんこう"},
		{"きじのげんこうだ", "記事の", "ゲンコウ", "だ", "げんこう=ゲンコウ"},
		{"さいしゅうげんこう", "採集", "現行", "", "げんこう=現行"},
		// Not the text of the reading.
		{"きじのげんこうだ", "生地と", "現行", "だ", ""},
		{"げ", "現", "行", "", ""},
	} {
		text := tc.before + tc.selected + tc.after
		p, ok := l.partOf(t.Context(), tc.reading, text, len(tc.before), len(tc.before+tc.selected))
		got := ""
		if ok {
			got = p.reading
			if p.okuri != "" {
				got += "*" + p.okuri
			}
			got += "=" + text[p.start:p.end]
		}
		if got != tc.want {
			t.Errorf("%s[%s]%s: %q, want %q", tc.before, tc.selected, tc.after, got, tc.want)
		}
	}
}

// reselect asks what the selection of selected in the line reconverts, and
// runs it as goda_skk#reconvert_selection() does.
func (s *sim) reselect(selected string) string {
	s.t.Helper()
	s.typ("<c-j>") // the next key tells where the last conversion is
	line := s.line + s.after
	start := strings.Index(line, selected)
	v, err := s.p.reconvertRange(s.t.Context(), s, []any{1, 1, start, start + len(selected), line})
	if err != nil {
		s.t.Fatal(err)
	}
	r := v.(map[string]any)
	if part, ok := r["part"].([]string); ok {
		s.line, s.after = line[:r["start"].(int)], line[r["end"].(int):]
		s.call("reconvertPart", part...)
		return "part"
	}
	if text, ok := r["text"].([]string); ok {
		s.line, s.after = line[:r["start"].(int)], line[r["end"].(int):]
		s.call("reconvertText", text...)
		return "text"
	}
	if id, ok := r["id"].(int); ok {
		end := r["end"].(int)
		s.line, s.after = line[:end], line[end:]
		s.call("reconvert", strconv.Itoa(id))
		return "id"
	}
	return ""
}

func TestReconvertPart(t *testing.T) {
	const reading, phrase = "きじのげんこうをかいた", "記事の現行を欠いた"
	server := memDict{nasi: map[string][]string{reading: {phrase, "生地の現行を書いた"}}}
	s := newSim(t, Config{Dictionaries: []Dictionary{phraseDict(t), Fallback(NoLearn(server))}})
	s.line = "あ"
	s.call("convertKana", reading)
	s.typ("<c-j>")
	s.typ("Kiji <c-j>")
	if s.line != "あ"+phrase+"記事" && s.line != "あ"+phrase+"生地" {
		t.Fatalf("phrase: %q", s.line)
	}
	tail := s.line[len("あ"+phrase):]
	// The candidate replaced is second.
	if kind := s.reselect("現行"); kind != "part" || s.preedit() != "▼原稿" {
		t.Fatalf("part: %s %q", kind, s.preedit())
	}
	s.typ("<c-j>")
	if got := s.line + s.after; got != "あ記事の原稿を欠いた"+tail {
		t.Errorf("confirmed: %q", got)
	}
	// Learned as a word, and the phrase not.
	if cs := s.p.lib.lookup(t.Context(), OkuriNasi, "げんこう", nil); cs[0] != "原稿" {
		t.Errorf("learned: %q", cs)
	}
	// Another word of the phrase, with okurigana.
	if kind := s.reselect("欠"); kind != "part" || s.preedit() != "▼書い" {
		t.Fatalf("another part: %s %q", kind, s.preedit())
	}
	s.typ("<c-j>")
	if got := s.line + s.after; got != "あ記事の原稿を書いた"+tail {
		t.Errorf("another confirmed: %q", got)
	}
	// The word chosen again: a conversion of its own now.
	if kind := s.reselect("原稿"); kind != "id" || s.preedit() != "▼原稿" {
		t.Fatalf("again: %s %q", kind, s.preedit())
	}
	s.typ("<c-j>")
	// The whole phrase, as it is now, and it is still not learned.
	if kind := s.reselect("記事の原稿を書いた"); kind != "id" || s.preedit() != "▼記事の原稿を書いた" {
		t.Fatalf("whole: %s %q", kind, s.preedit())
	}
	s.typ("<c-j>")
	if cs, _ := s.p.lib.user.Lookup(t.Context(), OkuriNasi, reading); len(cs) > 0 {
		t.Errorf("phrase learned: %q", cs)
	}
}

func TestReconvertPartOfWord(t *testing.T) {
	// A word of the dictionaries is converted again whole.
	s := newSim(t, Config{Dictionaries: []Dictionary{phraseDict(t)}})
	s.typ("Henkanki <c-j>")
	if kind := s.reselect("変換"); kind != "id" || s.preedit() != "▼変換機" {
		t.Errorf("word: %s %q", kind, s.preedit())
	}
	// A phrase learned, of a server without NoLearn, is still one.
	const reading = "げんこうのへんかんき"
	server := memDict{nasi: map[string][]string{reading: {"現行の変換機"}}}
	s = newSim(t, Config{Dictionaries: []Dictionary{phraseDict(t), Fallback(server)}})
	s.call("convertKana", reading)
	s.typ("<c-j>")
	if kind := s.reselect("現行"); kind != "part" || s.preedit() != "▼原稿" {
		t.Errorf("phrase learned: %s %q", kind, s.preedit())
	}
	// Given up, and taken back.
	s.typ("<c-g>")
	if got := s.line + s.after; got != "の変換機" {
		t.Errorf("canceled: %q", got)
	}
}
