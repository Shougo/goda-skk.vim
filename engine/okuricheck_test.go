package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCompleteOkuriConjugated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKK-JISYO.verb-adjective")
	jisyo := okuriAriMarker + "\n" + okuriNasiMarker + "\n" +
		"か /書;@verb-5-k/買;@verb-5-w/\n" +
		"く /来;@verb-henkaku-k/\n" +
		"こ /込;@verb-5-m/\n" +
		"こね /捏ね;@verb-1/\n" +
		"わか /分か;@verb-5-r/\n" +
		"おそろし /恐ろし;@adj/\n" +
		"かんがえ /考え;@verb-1/\n"
	if err := os.WriteFile(path, []byte(jisyo), 0o600); err != nil {
		t.Fatal(err)
	}
	dict := memDict{ari: map[string][]string{
		"こn":   {"込", "来", "捏", "此"},
		"かi":   {"書", "買"},
		"わかn":  {"分か"},
		"おそr":  {"恐"},
		"かんがe": {"考"},
		"しずk":  {"静"},
	}}
	conjugated := []Dictionary{dict, NewJisyo(path, "")}
	for _, tc := range []struct {
		name  string
		dicts []Dictionary
		kana  string
		learn func(l *library)
		want  []string
	}{
		{"no conjugation", conjugated, "こんご", nil, nil},
		{"音便", conjugated, "こんで", nil, []string{"込んで", "来んで"}},
		{"the third kana is not judged", conjugated, "こんでご", nil, []string{"込んでご", "来んでご"}},
		{"one kana is not judged", conjugated, "こん", nil, []string{"込ん", "来ん", "捏ん", "此ん"}},
		{"来", conjugated, "こない", nil, []string{"来ない"}},
		{"連用形", conjugated, "かいもの", nil, []string{"買いもの"}},
		{"dialects", conjugated, "わかんない", nil, []string{"分かんない"}},
		{"a longer stem", conjugated, "おそろしい", nil, []string{"恐ろしい"}},
		{"a noun with its particle", conjugated, "かんがえを", nil, []string{"考えを"}},
		{"not a verb", conjugated, "しずかに", nil, nil},
		{"not a verb, learned", conjugated, "しずかに", func(l *library) {
			l.learn(OkuriAri, "しずk", "か", "静")
		}, []string{"静かに"}},
		{"learned with other okurigana", conjugated, "しずかに", func(l *library) {
			l.learn(OkuriAri, "しずk", "け", "静")
		}, nil},
		{"learned, but no word", conjugated, "こんご", func(l *library) {
			l.learn(OkuriAri, "こn", "ん", "込")
		}, nil},
		{"no conjugation dictionary", []Dictionary{dict}, "こんご", nil,
			[]string{"込んご", "来んご", "捏んご", "此んご"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSim(t, Config{Dictionaries: tc.dicts})
			if tc.learn != nil {
				tc.learn(s.p.lib)
			}
			var got []string
			for _, c := range s.p.CompleteOkuri(t.Context(), Reading{Kana: tc.kana}) {
				got = append(got, c.Candidate+c.Okuri)
			}
			// Of several splits (恐*ろしい, 恐ろし*い).
			got = slices.Compact(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s: %q, want %q", tc.kana, got, tc.want)
			}
		})
	}
	// The conversions keep them.
	s := newSim(t, Config{Dictionaries: conjugated})
	if got := s.p.lib.lookupOkuri(t.Context(), OkuriAri, "こn", "んご", nil); len(got) != 4 {
		t.Errorf("conversion of こ*んご: %q", got)
	}
}

func TestLearnedOkuri(t *testing.T) {
	u := NewUserDictionary("")
	u.setJisyo(parseJisyo(okuriAriMarker+"\nしずk /静/鎮/[か/静/]/[め/鎮/]/閑;note/\n"+okuriNasiMarker+"\n", true))
	for _, tc := range []struct {
		okuri, candidate string
		want             bool
	}{
		{"かに", "静", true}, {"めた", "静", false}, {"めた", "鎮", true},
		// In no block: another SKK wrote it.
		{"かに", "閑", true}, {"かに", "黙", false},
	} {
		if got := u.learnedOkuri("しずk", tc.okuri, tc.candidate); got != tc.want {
			t.Errorf("%s %s: %v, want %v", tc.candidate, tc.okuri, got, tc.want)
		}
	}
}
