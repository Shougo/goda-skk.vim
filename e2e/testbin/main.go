// The binary of the end-to-end tests: the input method with the dictionary
// $GODA_SKK_JISYO and the user dictionary $GODA_SKK_USER_JISYO, and
// AutoHenkanDelay $GODA_SKK_AUTO_HENKAN_DELAY.
package main

import (
	"context"
	"os"
	"strconv"

	"github.com/Shougo/goda-skk.vim/engine"
)

func main() {
	// The scenario of Config.AutoHenkanDelay sets it.
	delay, _ := strconv.Atoi(os.Getenv("GODA_SKK_AUTO_HENKAN_DELAY"))
	engine.Main(engine.Config{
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
// and a phrase as a server does.
type contextDict struct{}

func (contextDict) Lookup(context.Context, engine.HenkanType, string) ([]string, error) {
	return nil, nil
}

func (contextDict) LookupContext(_ context.Context, typ engine.HenkanType, word, before string) ([]string, error) {
	if word == "きじのげんこうをおくる" {
		return []string{"記事の現行を贈る"}, nil
	}
	if typ != engine.OkuriNasi || (word != "ぶんみゃく" && word != "もじ" && word != "けんさく") {
		return nil, nil
	}
	return []string{"[" + before + "]"}, nil
}

func (contextDict) Complete(context.Context, string) ([]engine.Entry, error) {
	return nil, nil
}
