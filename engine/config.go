package engine

import (
	"fmt"
	"maps"
	"unicode/utf8"
)

// Config is the configuration of the input method. Its zero values are the
// defaults (see Defaults); New fills them in.
type Config struct {
	// KanaTable is the table of the kana input (default RomTable). Add to
	// it with RomTable.With(...).
	KanaTable *KanaTable
	// ZenkakuTable is the table of the zenkaku mode (default ZenTable).
	ZenkakuTable *KanaTable

	// Dictionaries are looked up after the user dictionary, in order. See
	// NewJisyo for a dictionary file.
	Dictionaries []Dictionary
	// UserDictionary is the file the confirmed conversions are learned in
	// (default "~/.goda-skk-jisyo"; "-" for none). It is read again when it
	// changed, and written after every change.
	UserDictionary string
	// OrderFile keeps the candidates pinned and demoted (the key functions
	// pin and demote), in JSON Lines (default: UserDictionary with
	// ".order"; "-" for none).
	OrderFile string
	// StudyFile learns which candidate is confirmed after which text (the
	// characters before the reading), and orders the candidates by it with
	// the order learned (税を納める, 国を治める), in JSON Lines (default:
	// none).
	StudyFile string

	// Keymaps change what keys do: by state ("input" while typing,
	// "henkan" while choosing a candidate), the key in lower-case
	// notation ("<c-j>", "<space>", "x") and the name of a function
	// ("" removes the mapping). See the documentation for the functions.
	Keymaps map[string]map[string]string

	// MarkerHenkan and MarkerHenkanSelect mark a reading (default "▽") and
	// the candidate chosen (default "▼"); new("") for no marker (the
	// highlight GodaSkkHenkan shows the pre-edit then).
	MarkerHenkan       *string
	MarkerHenkanSelect *string
	// ShowCandidatesCount is how many candidates are shown one by one
	// before the rest is listed in a popup (default 4; new(0) lists them
	// from the first one).
	ShowCandidatesCount *int
	// SelectCandidateKeys are the 7 keys that choose from the popup
	// (default "asdfjkl").
	SelectCandidateKeys string
	// LowercaseMap maps a key typed with Shift to the key it starts a
	// conversion with (for keyboards where Shift gives another character).
	LowercaseMap map[string]string

	// AcceptIllegalResult keeps a feed that is no kana when the next key
	// does not continue it ("q" alone), instead of dropping it.
	AcceptIllegalResult bool
	// EggLikeNewline: <CR> while converting confirms without a new line.
	EggLikeNewline bool
	// ImmediatelyCancel: <C-g> while choosing a candidate cancels the
	// conversion at once (default true; false goes back to the reading).
	ImmediatelyCancel *bool
	// ImmediatelyOkuriConvert converts as soon as the okurigana is "っ"
	// (default true).
	ImmediatelyOkuriConvert *bool
	// KeepMode: enabling starts in the mode it was left in.
	KeepMode bool
	// KeepState: leaving insert mode with <Esc> enables again at the next
	// insert mode.
	KeepState bool
	// RegisterConvertResult learns a conversion to katakana in the user
	// dictionary.
	RegisterConvertResult bool
	// MaxLearnLength: a reading longer than this many characters is not
	// learned in the user dictionary (0: no limit). The conversions of
	// whole phrases (dictionary/karukan) would fill it with entries used
	// once. A word registered is kept whatever its length.
	MaxLearnLength int
	// MaxCompleteOkuriLength: the completion has no candidates with more
	// than this many kana of okurigana (default 4; new(0) for no limit).
	// Any beginning of a phrase is a stem with okurigana, the rest of the
	// phrase: 込んごやりたいことがあれば, of こんごやりたいことがあれば. The
	// conversions keep them.
	MaxCompleteOkuriLength *int
	// SetUndoPoint makes a confirmed conversion a step of undo (default
	// true).
	SetUndoPoint *bool
	// SahenConvert converts a reading with okurigana of a suru-verb
	// ("べんきょうs" of "BenkyouSuru") with the candidates of its stem
	// without okurigana (勉強), from the dictionary files (default true).
	SahenConvert *bool
	// ShowAnnotation shows the annotations of the candidates while
	// converting: that of the candidate shown in the popup, and those of
	// the list after their candidates (default true).
	ShowAnnotation *bool
	// ConvertLog: a file a line of JSON is appended to for each
	// conversion confirmed or canceled, with the reading, the candidate,
	// the dictionaries that gave it and how long each took ("": none). For
	// tuning the dictionaries; it keeps what is converted.
	ConvertLog string
	// TypoCorrection: a reading without okurigana that has no candidates
	// gets those of the readings in the dictionary files and the user
	// dictionary that its keys typed may have been meant for, a key off
	// ("でんさ" typed "denhsa" gets 電車 of でんしゃ), before the
	// registration (default false); a reading that only a Fallback
	// dictionary converts, after its first candidate or before it
	// (TypoFirstLength). A phrase that no dictionary has as a whole is
	// corrected when two of its keys were swapped (おねぎあしました). A
	// dictionary wrapped with Blend orders those readings by the text
	// before.
	TypoCorrection bool
	// TypoFile keeps the typos fixed by typing again, with
	// TypoCorrection, in JSON Lines (default: UserDictionary with ".typo";
	// "-" for none): a conversion given up (<C-g>, back to the reading,
	// or confirmed and deleted at once by backspaces, with up to 3
	// characters typed after it), then a reading a key or two off
	// converted and confirmed,
	// learns the word confirmed for the reading typed first, and so does
	// a candidate of a typo corrected confirmed. That reading
	// typed again gets it second, and first once it was chosen 3 times;
	// a candidate of the reading itself confirmed instead halves the
	// count, and at 0 the fix is forgotten.
	TypoFile string
	// AutoHenkanDelay converts a reading without okurigana as <Space>
	// does when no key is typed for this many milliseconds (0: never).
	// Only when it has candidates: no registration starts. <BS>, <C-h>
	// and <Tab> (for the completion of the reading) go back to the
	// reading, and any other key does what it does while converting (a
	// letter confirms and is typed).
	AutoHenkanDelay int
	// AutoHenkanLength is how many characters a reading needs for
	// AutoHenkanDelay (default 1).
	AutoHenkanLength int
	// TypoFirstLength: with TypoCorrection, a reading of at most this
	// many characters that only a Fallback dictionary converts gets the
	// candidates of a reading a key off first, before those of the
	// Fallback dictionary (default 5; new(0) for never). A longer one may
	// be a phrase that only it knows: first only when it is not made of
	// known words (おねぎあします), nor with new(0). Not for a verb or an
	// adjective of a conjugation dictionary typed without okurigana
	// ("あたらしい"): it is no typo. Nor for a reading that was confirmed as
	// it is before (kept in TypoFile), or with a candidate pinned.
	TypoFirstLength *int
	// DoubtMargin marks the words of a phrase converted whole (by a
	// server) that may be wrong, 2 at most, with GodaSkkDoubt: those that
	// a PhraseReviewer of Dictionaries (dictionary/llama), or without one a
	// CandidateRanker (dictionary/convserver), finds less than this much
	// likelier than another word of the same reading, in natural
	// logarithms: 1 is e times, about 3 (0, the default: none are
	// marked). A higher one marks more words, right ones too.
	DoubtMargin float64
}

// Defaults is the default configuration.
var Defaults = Config{
	UserDictionary:      "~/.goda-skk-jisyo",
	MarkerHenkan:        new("▽"),
	MarkerHenkanSelect:  new("▼"),
	ShowCandidatesCount: new(4),
	SelectCandidateKeys: "asdfjkl",
	TypoFirstLength:     new(5),

	MaxCompleteOkuriLength: new(4),
}

// fill returns c with the defaults filled in, or an error for an invalid
// setting.
func (c Config) fill() (Config, error) {
	c.fillDefaults()
	if c.AutoHenkanDelay < 0 {
		return c, fmt.Errorf("AutoHenkanDelay must not be negative: %d", c.AutoHenkanDelay)
	}
	if c.AutoHenkanLength < 0 {
		return c, fmt.Errorf("AutoHenkanLength must not be negative: %d", c.AutoHenkanLength)
	}
	if c.MaxLearnLength < 0 {
		return c, fmt.Errorf("MaxLearnLength must not be negative: %d", c.MaxLearnLength)
	}
	if !(c.DoubtMargin >= 0) {
		return c, fmt.Errorf("DoubtMargin must not be negative: %v", c.DoubtMargin)
	}
	if err := c.checkSelectCandidateKeys(); err != nil {
		return c, err
	}
	c.LowercaseMap = maps.Clone(c.LowercaseMap)
	return c, c.checkFunctions()
}

// fillDefaults sets what is not set to its default.
func (c *Config) fillDefaults() {
	if c.KanaTable == nil {
		c.KanaTable = RomTable
	}
	if c.ZenkakuTable == nil {
		c.ZenkakuTable = ZenTable
	}
	if c.UserDictionary == "" {
		c.UserDictionary = Defaults.UserDictionary
	}
	if c.OrderFile == "" && c.UserDictionary != "-" {
		c.OrderFile = c.UserDictionary + ".order"
	}
	if c.TypoFile == "" && c.UserDictionary != "-" {
		c.TypoFile = c.UserDictionary + ".typo"
	}
	if c.MarkerHenkan == nil {
		c.MarkerHenkan = new(*Defaults.MarkerHenkan)
	}
	if c.MarkerHenkanSelect == nil {
		c.MarkerHenkanSelect = new(*Defaults.MarkerHenkanSelect)
	}
	if c.ShowCandidatesCount == nil || *c.ShowCandidatesCount < 0 {
		c.ShowCandidatesCount = new(*Defaults.ShowCandidatesCount)
	}
	if c.TypoFirstLength == nil || *c.TypoFirstLength < 0 {
		c.TypoFirstLength = new(*Defaults.TypoFirstLength)
	}
	if c.MaxCompleteOkuriLength == nil || *c.MaxCompleteOkuriLength < 0 {
		c.MaxCompleteOkuriLength = new(*Defaults.MaxCompleteOkuriLength)
	}
	if c.SelectCandidateKeys == "" {
		c.SelectCandidateKeys = Defaults.SelectCandidateKeys
	}
	for _, p := range []**bool{&c.ImmediatelyCancel, &c.ImmediatelyOkuriConvert, &c.SetUndoPoint, &c.SahenConvert, &c.ShowAnnotation} {
		if *p == nil {
			*p = new(true)
		}
	}
}

// typoFirst reports whether the corrections of the typos of reading come
// before the candidates of a Fallback dictionary (TypoFirstLength).
func (c *Config) typoFirst(reading string) bool {
	return utf8.RuneCountInString(reading) <= *c.TypoFirstLength
}

// checkSelectCandidateKeys: a key for each of the 7 candidates shown.
func (c *Config) checkSelectCandidateKeys() error {
	keys := map[rune]bool{}
	for _, r := range c.SelectCandidateKeys {
		keys[r] = true
	}
	if utf8.RuneCountInString(c.SelectCandidateKeys) != 7 || len(keys) != 7 {
		return fmt.Errorf("SelectCandidateKeys must be 7 distinct characters: %q", c.SelectCandidateKeys)
	}
	return nil
}

// checkFunctions: the functions of Keymaps and of the kana tables must
// be known, and Keymaps for a state of them.
func (c *Config) checkFunctions() error {
	for st, m := range c.Keymaps {
		if st != "input" && st != "henkan" {
			return fmt.Errorf("unknown state %q in Keymaps (input or henkan)", st)
		}
		for key, fn := range m {
			if fn != "" && functions[fn] == nil {
				return fmt.Errorf("unknown function %q in Keymaps[%q][%q]", fn, st, key)
			}
		}
	}
	for _, t := range []*KanaTable{c.KanaTable, c.ZenkakuTable} {
		for _, r := range t.rules {
			if r.Func != "" && functions[r.Func] == nil {
				return fmt.Errorf("kana table: %q: unknown function %q", r.From, r.Func)
			}
		}
	}
	return nil
}
