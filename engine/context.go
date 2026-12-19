package engine

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Shougo/goda.vim/sdk"
)

// Modes of the input, as g:goda_skk#mode tells them.
const (
	ModeHira    = "hira"
	ModeKata    = "kata"
	ModeHankata = "hankata"
	ModeZenkaku = "zenkaku"
	ModeAbbrev  = "abbrev"
)

// candidateRef is a candidate that was confirmed, for purgeCandidate.
type candidateRef struct {
	typ       HenkanType
	word      string
	candidate string
}

// Context is the state of the input in the editor: one per plugin (the
// editor has one cursor).
type Context struct {
	cfg *Config
	lib *library

	state state
	mode  string
	// table is the kana table of the mode: the zenkaku mode has its own.
	table *KanaTable
	pre   preEdit

	keymaps map[string]keymap

	// recent is the text confirmed in the buffers (shared by the contexts
	// of the plugin).
	recent    recentText
	vimMode   string // "i", "c" or "t"
	cmdtype   string // getcmdtype() on the command line
	prevInput string // the text before the cursor
	// Where the cursor is: the buffer and the line.
	bufnr, lnum int

	lastCandidate candidateRef
	// pendingCandidate is a key function of candidateFunctions waiting for
	// a key of the list of candidates to say which one it acts on.
	pendingCandidate string
	// selectedCompletion is the candidate of the item of the completion
	// selected (Plugin.SelectCompletion), "" word for none, of the reading
	// selectedPreEdit.
	selectedCompletion candidateRef
	selectedPreEdit    string
	// inHenkanFirst guards against a key mapped to henkanFirst alone (it
	// would call itself).
	inHenkanFirst bool
	// inKanaInput: kanaInput types a key again.
	inKanaInput bool
	// typoLast is the last conversion, typoRetry a fix of it typed again
	// (Config.TypoFile).
	typoLast  *typoAttempt
	typoRetry *typoRetry

	// What the handling of keys asks the editor for, besides the keys to
	// feed.
	popup   []string
	disable bool
	// reenable: enable again at the next insert mode (KeepState).
	reenable bool

	undo undoState

	// regs are the registrations of words, the innermost last
	// (register.go).
	regs []*registration

	ctx  context.Context
	host sdk.Host
}

func newContext(cfg *Config, lib *library) *Context {
	c := &Context{cfg: cfg, lib: lib, mode: ModeHira, table: cfg.KanaTable, keymaps: defaultKeymaps()}
	c.state.reset(c.table, false, false)
	return c
}

// setStatus takes where the input goes from the status of Vim.
func (c *Context) setStatus(st Status) {
	c.vimMode, c.prevInput, c.cmdtype = st.Mode, st.PrevInput, st.Cmdtype
	c.bufnr, c.lnum = st.Bufnr, st.Lnum
}

// resetState puts the state back to direct input; keep is "converter" and
// maybe "table". In the abbrev mode, the mode goes back to hiragana and
// nothing is kept.
func (c *Context) resetState(keepConverter, keepTable bool) {
	if c.mode == ModeAbbrev {
		c.modeChange(ModeHira)
		keepConverter, keepTable = false, false
	}
	c.state.reset(c.table, keepConverter, keepTable)
}

func (c *Context) modeChange(mode string) { c.mode = mode }

// kakutei writes s to the buffer, before the pre-edit.
func (c *Context) kakutei(s string) {
	if c.registering() {
		// The word being registered, not the buffer.
		c.addRegistered(s)
		return
	}
	// What the handling writes after a kakutei to take back, which is not
	// part of it.
	if p := c.undo.pending; p != nil {
		p.tail += s
	}
	if c.undo.typedOn != nil {
		c.undo.typedOn.WriteString(s)
	}
	c.typoWritten(s)
	c.pre.doKakutei(s)
}

// kakuteiWithUndoPoint is kakutei, also starting a new step of undo in
// insert mode (<C-g>u).
func (c *Context) kakuteiWithUndoPoint(s string) {
	c.kakutei(s)
	if *c.cfg.SetUndoPoint && c.vimMode == "i" && !c.registering() {
		c.pre.doKakutei("\x07u")
	}
}

func (c *Context) text() string { return c.registrationText() + c.state.text(c.cfg) }

// output is the keys to feed for the pre-edit now; the text confirmed in a
// buffer is remembered (recentText), not that of the command line.
func (c *Context) output() string {
	if c.vimMode != "c" {
		c.recent.add(c.bufnr, c.pre.kakutei.String())
	}
	return c.pre.output(c.text())
}

// contextLines is how many lines before the cursor's go into the text before
// the reading, those of the paragraph only: enough for what a dictionary
// takes of it (karukan.Params.ContextLength), which says how much.
const contextLines = 20

// before is the text before the pre-edit: the line before the cursor when
// the keys came, without the pre-edit then, and what was confirmed since.
// In a terminal job, it is the text confirmed there before (recentText); on
// the command line, after the text confirmed in the buffer.
// In a buffer it goes on the lines before it in the paragraph, when a
// dictionary is told the text (ContextDictionary).
func (c *Context) before() string {
	if c.vimMode == "t" {
		// What the job shows is not what is typed: what was confirmed in
		// the buffer before.
		var t recentText
		if c.recent != nil {
			t = recentText{c.bufnr: c.recent[c.bufnr]}
			t.add(c.bufnr, c.pre.kakutei.String())
		}
		return t[c.bufnr]
	}
	b := strings.TrimSuffix(c.prevInput, c.pre.current) + cleanKakutei(c.pre.kakutei.String())
	if c.vimMode == "c" {
		// The command is about the buffer: what was written in it.
		return joinLines(c.recent[c.bufnr], strings.TrimLeft(b, " \t"))
	}
	if c.vimMode != "i" || c.host == nil || c.lnum <= 1 || !c.lib.hasContext() {
		return b
	}
	v, err := c.host.Call(c.ctx, "getbufline", c.bufnr, max(1, c.lnum-contextLines), c.lnum-1)
	lines, _ := v.([]any)
	if err != nil || len(lines) == 0 {
		return b
	}
	text := strings.TrimLeft(b, " \t")
	for _, line := range slices.Backward(lines) {
		l, _ := line.(string)
		l = strings.TrimSpace(l)
		if l == "" {
			break // the paragraph starts after it
		}
		text = joinLines(l, text)
	}
	return text
}

// joinLines joins two lines of a paragraph: Japanese ones as they are, as
// 'formatoptions' "M" does, others with a space.
func joinLines(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	last, _ := utf8.DecodeLastRuneInString(a)
	first, _ := utf8.DecodeRuneInString(b)
	if last >= utf8.RuneSelf && first >= utf8.RuneSelf {
		return a + b
	}
	return a + " " + b
}

// keyChar is the character a key notation types.
func keyChar(key string) string {
	switch strings.ToLower(key) {
	case "<space>":
		return " "
	case "<lt>":
		return "<"
	case "<bar>":
		return "|"
	case "<bs>", "<c-h>":
		return "\b"
	case "<cr>", "<c-m>":
		return "\r"
	case "<c-j>", "<nl>":
		return "\n"
	case "<tab>", "<c-i>":
		return "\t"
	case "<esc>":
		return "\x1b"
	case "<c-g>":
		return "\x07"
	case "<c-q>":
		return "\x11"
	}
	return key
}

// keyNotation is the notation of the key that types char (the inverse of
// keyChar).
func keyNotation(char string) string {
	switch char {
	case " ":
		return "<space>"
	case "\b":
		return "<bs>"
	case "\r":
		return "<cr>"
	case "\n":
		return "<c-j>"
	case "\x1b":
		return "<esc>"
	case "\x07":
		return "<c-g>"
	case "\x11":
		return "<c-q>"
	}
	return char
}
