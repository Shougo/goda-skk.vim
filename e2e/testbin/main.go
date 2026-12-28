// The binary of the end-to-end tests: the input method with the dictionary
// $GODA_SKK_JISYO and the user dictionary $GODA_SKK_USER_JISYO, and
// AutoHenkanDelay $GODA_SKK_AUTO_HENKAN_DELAY and DoubtMargin
// $GODA_SKK_DOUBT_MARGIN.
package main

import (
	"context"
	"os"
	"strconv"
	"strings"

	"github.com/Shougo/goda-skk.vim/engine"
)

func main() {
	// The scenario of Config.AutoHenkanDelay sets it.
	delay, _ := strconv.Atoi(os.Getenv("GODA_SKK_AUTO_HENKAN_DELAY"))
	margin, _ := strconv.ParseFloat(os.Getenv("GODA_SKK_DOUBT_MARGIN"), 64)
	engine.Main(engine.Config{
		DoubtMargin:     margin,
		AutoHenkanDelay: delay,
		Dictionaries: []engine.Dictionary{
			engine.NewJisyo(os.Getenv("GODA_SKK_JISYO"), "utf-8"),
			contextDict{},
		},
		UserDictionary: os.Getenv("GODA_SKK_USER_JISYO"),
		KanaTable: engine.RomTable.With(
			engine.Rule{From: "jj", Func: "escape"},
			engine.Rule{From: "~", Kana: "〜"},
		),
		Keymaps: map[string]map[string]string{
			"input": {"<C-z>": "kakuteiUndo"},
		},
	})
}

// contextDict converts "ぶんみゃく", "もじ" and "けんさく" to the text before
// them, in brackets (each test its own: a conversion confirmed is learned),
// and a phrase as a server does, two words of which it doubts.
type contextDict struct{}

func (contextDict) Lookup(context.Context, engine.HenkanType, string) ([]string, error) {
	return nil, nil
}

func (contextDict) LookupContext(_ context.Context, typ engine.HenkanType, word, before string) ([]string, error) {
	switch word {
	case "きじのげんこうをおくる":
		return []string{"記事の現行を贈る"}, nil
	case "げんこうをおくる":
		return []string{"現行を贈る"}, nil
	}
	if typ != engine.OkuriNasi || (word != "ぶんみゃく" && word != "もじ" && word != "けんさく") {
		return nil, nil
	}
	return []string{"[" + before + "]"}, nil
}

func (contextDict) ReviewPhrase(_ context.Context, _, _, phrase string) ([]engine.Doubt, error) {
	return []engine.Doubt{
		{Start: strings.Index(phrase, "現"), Other: "原", Margin: 0.5},
		{Start: strings.Index(phrase, "贈"), Other: "送", Margin: 0.2},
	}, nil
}

func (contextDict) Complete(context.Context, string) ([]engine.Entry, error) {
	return nil, nil
}
