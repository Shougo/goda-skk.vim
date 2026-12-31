package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestConvertPhrase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jisyo")
	if err := os.WriteFile(path, []byte(`;; okuri-ari entries.
;; okuri-nasi entries.
うち /内/
えた /枝/
おら /己/
こなた /此方/
すもも /李/酸桃/
ため /為/
なし /無し/梨/
はあく /把握/
むやみ /無闇/
もも /桃/股/
ろく /六/
てれび /電視/
らじお /ラジオ/
`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		reading string
		server  []string
		want    []string
	}{
		{"すもももももももものうち", []string{"すもももももももものうち", "素桃も"},
			[]string{"すもももももももものうち", "李も桃も桃のうち", "素桃も"}},
		// All katakana, and nothing.
		{"すもももももももものうち", []string{"スモモモモモモモモノウチ"},
			[]string{"スモモモモモモモモノウチ", "李も桃も桃のうち"}},
		{"すもももももももものうち", nil, []string{"李も桃も桃のうち"}},
		// Beside kanji, by the text before in the phrase (なし is also な
		// and し).
		{"かきとすももとなしをかう", []string{"柿とすももとなしを買う"},
			[]string{"柿とすももとなしを買う", "柿と李となしを買う"}},
		{"むやみなかねつ", []string{"むやみな過熱"}, []string{"むやみな過熱", "無闇な過熱"}},
		// The server has it: its place.
		{"むやみなかねつ", []string{"むやみな過熱", "無闇な加熱", "無闇な過熱"},
			[]string{"むやみな過熱", "無闇な加熱", "無闇な過熱"}},
		// Pieces of inflections, short words alone, words written in kana,
		// and katakana words.
		{"むかえたひと", []string{"迎えた人"}, []string{"迎えた人"}},
		{"せんこうしておらず", []string{"専攻しておらず"}, []string{"専攻しておらず"}},
		{"いろでもろく", []string{"色でもろく"}, []string{"色でもろく"}},
		{"てんじするために", []string{"展示するために"}, []string{"展示するために"}},
		{"かれはあくまで", []string{"彼はあくまで"}, []string{"彼はあくまで"}},
		{"てれびとらじお", []string{"テレビとラジオ"}, []string{"テレビとラジオ"}},
		// A word they do not have beside one that they have.
		{"すももぬるぽ", []string{"すももぬるぽ"}, []string{"すももぬるぽ"}},
	} {
		ranker := newToldRank(map[string]float64{"李": -0.1})
		l := &library{dicts: []Dictionary{
			NewJisyo(path, "utf-8"),
			Blend(ranker, 1),
			Fallback(NoLearn(memDict{nasi: map[string][]string{tc.reading: tc.server}})),
		}}
		got, fellBack := l.lookupAfter(t.Context(), OkuriNasi, tc.reading, "", func() string { return "" }, "")
		if !slices.Equal(got, tc.want) || !fellBack {
			t.Errorf("%s %q: %q, %v, want %q", tc.reading, tc.server, got, fellBack, tc.want)
		}
		if want := "すもも||柿と|李,酸桃"; tc.reading == "かきとすももとなしをかう" && !slices.Contains(*ranker.asked, want) {
			t.Errorf("asked %q, want %q", *ranker.asked, want)
		}
		for _, c := range got {
			if !l.isUnlearned(OkuriNasi, tc.reading, c) {
				t.Errorf("%s: %s of a NoLearn dictionary is learned", tc.reading, c)
			}
		}
	}

	// A dictionary that is no Fallback says what the reading is.
	l := &library{dicts: []Dictionary{NewJisyo(path, "utf-8"), memDict{nasi: map[string][]string{"むやみに": {"むやみに"}}}}}
	if got := l.lookupOkuri(t.Context(), OkuriNasi, "むやみに", "", nil); !slices.Equal(got, []string{"むやみに"}) {
		t.Errorf("without Fallback: %q", got)
	}
}
