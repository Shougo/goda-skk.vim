package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"
	"sync"

	"github.com/Shougo/goda.vim/host"
	"github.com/Shougo/goda.vim/sdk"
)

// PluginName is the name of the plugin: goda#request('skk', ...).
const PluginName = "skk"

// Plugin is the input method, a goda.vim plugin.
type Plugin struct {
	cfg     Config
	lib     *library
	keymaps map[string]keymap

	// mappedKeys are the keys Vim maps while enabled.
	mappedKeys []string

	mu sync.Mutex
	c  *Context
	// recent is the text confirmed in the buffers.
	recent   recentText
	lastMode string
	// nested are the contexts of the command lines put aside while Vim is
	// in a command line in them (<C-r>=): the inner one has its own, and
	// the outer one is back as it was when it is (#246 of skkeleton.nvim).
	nested []outerContext
	// stale is the pre-edit left where the cursor is no more (the input
	// started over), for Result.Stale; staleText is its text without the
	// markers, for Result.StaleText.
	stale, staleText string
	// startedOver: a key found the buffer not what the pre-edit says and
	// started over while a completion was shown (it was accepted by typing
	// on), since the last CompleteDone, which must not reset what the key
	// typed then. (Not since the last Reading(): the key typed has the
	// completion gather again, maybe before it tells it was done.)
	startedOver bool
}

type outerContext struct {
	c        *Context
	lastMode string
}

// New returns the plugin with the configuration, or an error for an
// invalid one. The dictionaries that read files start reading them now, in
// the background.
func New(cfg Config) (*Plugin, error) {
	cfg, err := cfg.fill()
	if err != nil {
		return nil, fmt.Errorf("goda-skk: %w", err)
	}
	lib := &library{dicts: cfg.Dictionaries, logf: log.Printf, maxLearn: cfg.MaxLearnLength, sahen: *cfg.SahenConvert,
		tracing: cfg.ConvertLog != ""}
	if cfg.UserDictionary != "-" {
		lib.user = NewUserDictionary(cfg.UserDictionary)
		lib.user.logf = log.Printf
	}
	if cfg.OrderFile != "" && cfg.OrderFile != "-" {
		lib.order = newCandidateOrder(cfg.OrderFile)
		lib.order.logf = log.Printf
	}
	if cfg.TypoCorrection && cfg.TypoFile != "" && cfg.TypoFile != "-" {
		lib.typoFixes = newTypoFixes(cfg.TypoFile)
		lib.typoFixes.logf = log.Printf
	}
	if cfg.StudyFile != "" && cfg.StudyFile != "-" {
		lib.study = newCandidateStudy(cfg.StudyFile)
		lib.study.logf = log.Printf
	}
	for _, d := range cfg.Dictionaries {
		d, _ := unwrap(d)
		if in, ok := d.(Initializer); ok {
			go func() {
				if err := in.Init(context.Background()); err != nil {
					log.Printf("goda-skk: %v", err)
				}
			}()
		}
	}
	p := &Plugin{cfg: cfg, lib: lib, keymaps: buildKeymaps(cfg.Keymaps), lastMode: ModeHira}
	p.mappedKeys = mappedKeys(&p.cfg, p.keymaps)
	p.c = p.newContext()
	return p, nil
}

// Main runs the plugin as the whole program (the last line of a main
// function); with an invalid configuration, it exits with the error.
func Main(cfg Config) {
	p, err := New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	host.Main(p)
}

func (p *Plugin) newContext() *Context {
	c := newContext(&p.cfg, p.lib)
	c.keymaps = p.keymaps
	if p.recent == nil && p.lib.hasContext() {
		p.recent = recentText{}
	}
	c.recent = p.recent
	return c
}

func (p *Plugin) Name() string { return PluginName }

// ScriptVersion is the version of the Vim script (autoload/goda_skk.vim) this
// binary goes with (sdk.ScriptVersioner): goda.vim refuses a binary of
// another one and says to build it again. An update builds the binary again
// anyway (goda#outdated() of goda.vim), so bump it with s:version there only
// when an older binary would go wrong without saying so: a request or a
// function of the Vim script whose arguments or results changed, or a
// function removed. A new method needs no bump: an older binary says
// "unknown method".
const ScriptVersion = 6

func (p *Plugin) ScriptVersion() int { return ScriptVersion }

func (p *Plugin) Handlers() map[string]sdk.Handler {
	return map[string]sdk.Handler{
		"handle":         p.handle,
		"reset":          p.reset,
		"preedit":        p.preedit,
		"prefetch":       p.prefetch,
		"push":           p.push,
		"pop":            p.pop,
		"reconvertRange": p.reconvertRange,
		"reconvertAt":    p.reconvertAt,
	}
}

// reconvertAt finds the conversion under the cursor of Normal mode (args:
// bufnr, lnum, the byte column, 0-based, and the line), for reconversion:
// {"id": its index for the function "reconvert", "end": the byte where its
// text ends}; the word there with the readings that the dictionaries have for
// it, as reconvertRange; or {}.
func (p *Plugin) reconvertAt(ctx context.Context, _ sdk.Host, args []any) (any, error) {
	var bufnr, lnum, col int
	var line string
	if err := sdk.DecodeArgs(args, &bufnr, &lnum, &col, &line); err != nil {
		return nil, fmt.Errorf("reconvertAt(bufnr, lnum, col, line): %w", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	i, r := p.lib.conversionAt(bufnr, lnum, col, col+1, line)
	if r == nil {
		if start, end, ok := p.lib.wordAt(ctx, line, col); ok {
			return p.reconvertText(ctx, line, start, end), nil
		}
		return map[string]any{}, nil
	}
	return map[string]any{"id": i, "end": len(r.bufferText)}, nil
}

// reconvertRange finds what the selection of Visual mode reconverts (args:
// bufnr, lnum, its start and end bytes, 0-based, the end after it, and the
// line): a word of a phrase converted whole ({"part": its index and reading,
// and the text after it, for the function "reconvertPart", "start" and "end": its bytes, which that
// replaces); the conversion it is in, as reconvertAt; or, for kana only, its
// reading ({"kana": the hiragana and the text after it, for the function
// "convertKana"}); or
// another text with the readings that the dictionaries have for it ({"text":
// it, its okurigana, the reading of what is after it, that itself, and its
// readings, for the function "reconvertText",
// "start" and "end": its bytes, which that replaces}); or {}.
func (p *Plugin) reconvertRange(ctx context.Context, _ sdk.Host, args []any) (any, error) {
	var bufnr, lnum, start, end int
	var line string
	if err := sdk.DecodeArgs(args, &bufnr, &lnum, &start, &end, &line); err != nil {
		return nil, fmt.Errorf("reconvertRange(bufnr, lnum, start, end, line): %w", err)
	}
	if start < 0 || end > len(line) || start >= end {
		return map[string]any{}, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if i, r := p.lib.conversionAt(bufnr, lnum, start, end, line); r != nil {
		if w, ok := p.lib.partOfConversion(ctx, r, start-r.start(), end-r.start()); ok {
			return map[string]any{
				"part":  []string{strconv.Itoa(i), strconv.Itoa(w.start), strconv.Itoa(w.end), w.reading, w.okuri, textAfter(line, r.start()+w.end)},
				"start": r.start() + w.start, "end": r.start() + w.end,
			}, nil
		}
		return map[string]any{"id": i, "end": len(r.bufferText)}, nil
	}
	if kana, ok := toHiragana(line[start:end]); ok {
		return map[string]any{"kana": []string{kana, textAfter(line, end)}}, nil
	}
	return p.reconvertText(ctx, line, start, end), nil
}

// reconvertText is what reconvertRange tells of a text not converted here:
// written before, or pasted.
func (p *Plugin) reconvertText(ctx context.Context, line string, start, end int) map[string]any {
	t, ok := p.lib.readingsOf(ctx, line, start, end)
	if !ok {
		return map[string]any{}
	}
	return map[string]any{
		"text":  append([]string{line[t.start:t.end], t.okuri, t.after, textAfter(line, t.end)}, t.readings...),
		"start": t.start, "end": t.end,
	}
}

// Status is what Vim tells with every key: where the input goes and what
// is before the cursor, and the completion popup.
type Status struct {
	Mode       string `json:"mode"`
	PrevInput  string `json:"prevInput"`
	Bufnr      int    `json:"bufnr"`
	Lnum       int    `json:"lnum"`
	PumVisible bool   `json:"pumVisible"`
	Selected   int    `json:"selected"`
	// CanConfirm: the completion has keys that choose the item selected.
	CanConfirm bool `json:"canConfirm"`
	// CanCancel: the completion has keys that cancel it (the text before
	// the item inserted comes back).
	CanCancel bool `json:"canCancel"`
	// Cmdtype is getcmdtype() on the command line.
	Cmdtype string `json:"cmdtype"`
}

// Result is the answer to handle.
type Result struct {
	// Keys to feed: backspaces over the old pre-edit, what was confirmed,
	// and the new pre-edit.
	Keys string `json:"keys"`
	// Mode of the input after the keys ("" when disabled).
	Mode string `json:"mode"`
	// Phase is the state ("input", "input:okurinasi", "input:okuriari",
	// "henkan" or "escape"), HenkanFeed the reading.
	Phase      string `json:"phase"`
	HenkanFeed string `json:"henkanFeed"`
	// Popup lists candidates to show; Enable and Disable turn the input
	// method on and off.
	Popup   []string `json:"popup"`
	Enable  bool     `json:"enable"`
	Disable bool     `json:"disable"`
	// Reenable: enable again at the next insert mode (Config.KeepState).
	Reenable bool `json:"reenable"`
	// PreEdit is the pre-edit after the keys: it ends at the cursor.
	PreEdit string `json:"preEdit"`
	// PreEditText is PreEdit without the markers: in insert mode, what
	// Vim leaves of it when the input is reset (leaving insert mode with
	// <C-c>, say).
	PreEditText string `json:"preEditText"`
	// Restore is where to put the cursor after the keys (kakuteiUndo).
	Restore *cursorPoint `json:"restore"`
	// MappedKeys are the keys to map, with Enable.
	MappedKeys []string `json:"mappedKeys"`
	// Stale is the pre-edit the input started over from, which the keys do
	// not take back (the cursor moved): on the command line, where it is
	// text, Vim removes it (#12 of skkeleton.nvim).
	Stale string `json:"stale"`
	// StaleText is Stale without the markers: in insert mode, what Vim
	// leaves of it (what else was typed there, a completion that appended
	// to the reading, say, stays too; #20 of skkeleton.nvim).
	StaleText string `json:"staleText"`
	// Registering: a word is being registered in the pre-edit; Vim maps
	// <Tab> meanwhile (registerTab).
	Registering bool `json:"registering"`
	// CompletionConfirm: Vim chooses the item selected of the completion
	// (the confirm of g:goda_skk#completion_backend). The keys are not
	// sent from here: they may have special keys ("\<Cmd>"), whose bytes
	// are not UTF-8, and a result goes through JSON in Neovim.
	CompletionConfirm bool `json:"completionConfirm"`
	// CompletionCancel: Vim cancels the completion (the cancel of
	// g:goda_skk#completion_backend): the reading the item replaced comes
	// back, still a reading.
	CompletionCancel bool `json:"completionCancel"`
	// CompletionClose: Vim closes the completion (the close of
	// g:goda_skk#completion_backend), if it is still shown: the reading it
	// completed was confirmed or canceled. A UI that closes only when the
	// line or the text after the cursor changes (pum.vim) would keep the
	// list of the reading after EggLikeNewline.
	CompletionClose bool `json:"completionClose"`
	// AutoHenkan is Config.AutoHenkanDelay when the reading typed may be
	// converted by it: Vim calls the function autoHenkan when no key
	// comes for so many milliseconds (0: not).
	AutoHenkan int `json:"autoHenkan"`
	// AutoHenkanShown: a conversion of it is shown; Vim maps <Tab>
	// meanwhile, which goes back to the reading (and its completion)
	// rather than leaving the conversion as text.
	AutoHenkanShown bool `json:"autoHenkanShown"`
}

// handle runs fn ("handleKey", "enable", "disable", "toggle",
// "reconvert" or the name of a function) for keys, with the status of
// Vim.
func (p *Plugin) handle(ctx context.Context, h sdk.Host, params []any) (any, error) {
	var args struct {
		Fn      string
		Keys    []string
		Status  Status
		Enabled bool
	}
	if err := sdk.DecodeArgs(params, &args.Fn, &args.Keys, &args.Status, sdk.Optional(&args.Enabled)); err != nil {
		return nil, fmt.Errorf("handle(fn, keys, status[, enabled]): %w", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.run(ctx, h, args.Fn, args.Keys, args.Status, args.Enabled)
}

func (p *Plugin) run(ctx context.Context, h sdk.Host, fn string, keys []string, st Status, enabled bool) (Result, error) {
	c := p.c
	c.ctx, c.host = ctx, h
	c.popup, c.disable, c.reenable = nil, false, false
	c.setStatus(st)
	if fn == "autoHenkan" && (st.PumVisible && st.Selected >= 0 || !strings.HasSuffix(st.PrevInput, c.text())) {
		// The timer of Config.AutoHenkanDelay came after something
		// else than a key of the input method: an item of the
		// completion selected (<Tab>) or inserted over the reading,
		// a cursor moved. Nothing is done, not even starting over
		// from the buffer, which would leave the reading there as
		// text.
		return p.result(""), nil
	}
	// Where the cursor goes back to after kakuteiUndo is only good while
	// something is typed there.
	if !c.hasPendingInput() {
		c.undo.remembered = nil
	}
	// Only now is it known where the last conversion was typed.
	resolved := c.resolvePendingKakutei()
	if p.cancelsCompletion(fn, keys, st) {
		// <C-g> on an item inserted over the reading cancels the
		// completion, not the reading, which comes back to be typed
		// again (#6). Before the check below: the item is not the
		// pre-edit.
		res := p.result("")
		res.CompletionCancel = true
		return res, nil
	}
	if f, ok := p.onSelectedCompletion(fn, keys, st); ok {
		// pin, demote or purgeCandidate on the item of the completion
		// selected: the reading and the item stay as they are. Before the
		// check below: the item is not the pre-edit.
		f(c, c.selectedCompletion)
		return p.result(""), nil
	}
	p.startOverIfChanged(st, resolved)
	fn, res, done := p.switchEnabled(ctx, h, fn, keys, st, enabled)
	if done {
		return res, nil
	}
	if res, ok := p.runEdit(fn, keys); ok {
		return res, nil
	}
	if p.confirmsCompletion(fn, keys, st) {
		// <CR> accepts the completion. In a registration, the item goes
		// into its word (startOverIfChanged, at the next key).
		if !c.registering() {
			c.resetState(true, false)
			c.pre.output("")
		}
		res := p.result("")
		res.CompletionConfirm = true
		return res, nil
	}
	before := c.mode
	// reading: a reading is typed (▽), which the completion completes.
	reading := c.state.kind == stateInput && c.state.mode != modeDirect
	if err := p.apply(fn, keys); err != nil {
		return Result{}, err
	}
	if st := &c.state; st.autoDeclined != st.autoKey() {
		// Another reading: Config.AutoHenkanDelay converts it.
		st.autoDeclined = ""
	}
	p.showChoosing()
	p.reviewShown()
	out := c.output()
	if out == "" && before != c.mode {
		// Something to feed, so that the mode shown is redrawn.
		out = " \b"
	}
	res = p.result(out)
	if st.PumVisible && reading &&
		c.state.kind == stateInput && c.state.mode == modeDirect {
		res.CompletionClose = true
	}
	res.Registering = c.registering()
	if fn == "handleKey" && len(keys) > 0 && c.canAutoHenkan() {
		res.AutoHenkan = c.cfg.AutoHenkanDelay
	}
	res.AutoHenkanShown = c.state.kind == stateHenkan && c.state.auto
	return res, nil
}

// cancelsCompletion is whether the key (a single one) cancels the item of
// the completion selected over the pre-edit.
func (p *Plugin) cancelsCompletion(fn string, keys []string, st Status) bool {
	return st.PumVisible && fn == "handleKey" && len(keys) == 1 && st.Selected >= 0 && st.CanCancel &&
		p.c.pre.current != "" && keyFunction(p.c, keys[0]) == "cancel"
}

// onSelectedCompletion returns what the keys do to the item of the
// completion selected (Plugin.SelectCompletion), if they are mapped to
// pin, demote or purgeCandidate.
func (p *Plugin) onSelectedCompletion(fn string, keys []string, st Status) (func(*Context, candidateRef), bool) {
	c := p.c
	if !st.PumVisible || fn != "handleKey" || len(keys) != 1 || st.Selected < 0 ||
		c.selectedCompletion.word == "" || c.state.kind != stateInput || c.pre.current == "" ||
		c.pre.current != c.selectedPreEdit {
		return nil, false
	}
	f, ok := candidateFunctions[keyFunction(c, keys[0])]
	return f, ok
}

// confirmsCompletion is whether the keys (<CR>) accept the item of the
// completion selected (eggLikeNewline).
func (p *Plugin) confirmsCompletion(fn string, keys []string, st Status) bool {
	return st.PumVisible && fn == "handleKey" && strings.Join(keys, "") == "<cr>" &&
		st.Selected >= 0 && p.cfg.EggLikeNewline && st.CanConfirm
}

// startOverIfChanged starts over from the buffer if it is not what the
// pre-edit says (a completion changed it, or the cursor moved). resolved
// is whether the last conversion was resolved just now.
func (p *Plugin) startOverIfChanged(st Status, resolved bool) {
	c := p.c
	if st.Mode == "t" || strings.HasSuffix(st.PrevInput, c.text()) {
		return
	}
	// Typed into a registration, not by a key (a completion, a paste):
	// part of its word.
	if c.registering() && c.adoptRegistered(st.PrevInput) {
		return
	}
	if !resolved {
		c.invalidateKakutei()
	}
	p.stale, p.staleText = c.pre.current, c.bareText()
	// A registration not there any more (the cursor left it) is given
	// up too.
	c.regs = nil
	c.resetState(true, false)
	c.pre.output("")
	if st.PumVisible {
		p.startedOver = true
		c.undo.typedOn = &strings.Builder{}
	}
}

// switchEnabled runs "enable", "disable" and "toggle" (as enable or
// disable, with enabled). done is whether it is done with res; otherwise
// fn is what to run (the key is typed: "handleKey").
func (p *Plugin) switchEnabled(ctx context.Context, h sdk.Host, fn string, keys []string, st Status, enabled bool) (_ string, res Result, done bool) {
	if fn == "toggle" {
		fn = "enable"
		if enabled {
			fn = "disable"
		}
	}
	if fn != "enable" && fn != "disable" {
		return fn, Result{}, false
	}
	// Converting, or a romaji typed: the enabling key confirms.
	s := p.c.state
	converting := s.kind != stateInput || s.mode != modeDirect || s.feed != ""
	switch {
	case fn == "enable" && enabled && !converting && p.c.registering():
		// The enabling key confirms the word registered, as <C-j> does,
		// rather than starting afresh over it.
		registerDone(p.c, p.c.regs[len(p.c.regs)-1].text)
		res := p.result(p.c.output())
		res.Registering = p.c.registering()
		return fn, res, true
	case fn == "enable" && (!enabled || !converting):
		// Enabling starts afresh; while converting, the key is typed.
		c := p.newContext()
		c.ctx, c.host = ctx, h
		c.setStatus(st)
		p.c = c
		if p.cfg.KeepMode && p.lastMode != ModeHira {
			if f := modeFunctions[p.lastMode]; f != nil {
				f(c, "")
			}
		}
		res := p.result("")
		res.Enable = true
		res.MappedKeys = p.mappedKeys
		return fn, res, true
	case fn == "disable" && !(converting && len(keys) > 0):
		disableFunc(p.c, "")
		res := p.result(p.c.output())
		res.Registering = p.c.registering()
		return fn, res, true
	}
	return "handleKey", Result{}, false
}

// runEdit runs "convertKana", "reconvert", "reconvertPart" and "reconvertText", which edit the text typed:
// ok is whether fn is one of them.
func (p *Plugin) runEdit(fn string, keys []string) (_ Result, ok bool) {
	c := p.c
	switch fn {
	case "convertKana":
		if len(keys) > 0 {
			convertKana(c, keys[0], strings.Join(keys[1:], ""))
		}
	case "reconvert":
		i := -1
		if len(keys) > 0 {
			i, _ = strconv.Atoi(keys[0])
		}
		reconvert(c, i)
	case "reconvertText":
		if len(keys) > 4 {
			reconvertText(c, keys[0], textReadings{okuri: keys[1], after: keys[2], textAfter: keys[3], readings: keys[4:]})
		}
	case "reconvertPart":
		if len(keys) == 6 {
			i, _ := strconv.Atoi(keys[0])
			start, _ := strconv.Atoi(keys[1])
			end, _ := strconv.Atoi(keys[2])
			reconvertPart(c, i, phrasePart{start, end, keys[3], keys[4]}, keys[5])
		}
	default:
		return Result{}, false
	}
	p.showChoosing()
	p.reviewShown()
	res := p.result(c.output())
	res.Registering = c.registering()
	return res, true
}

// apply runs fn ("handleKey" or a function) for each key, once with none
// for a function without keys.
func (p *Plugin) apply(fn string, keys []string) error {
	c := p.c
	if fn == "handleKey" {
		for _, k := range keys {
			handleKey(c, k)
		}
		return nil
	}
	f := functions[fn]
	if f == nil {
		return fmt.Errorf("goda-skk: unknown function %q", fn)
	}
	for _, k := range keys {
		f(c, k)
	}
	if len(keys) == 0 {
		f(c, "")
	}
	return nil
}

// showChoosing shows the candidates again while still choosing (a key not
// of the page, say): the list stays (#14 of skkeleton.nvim). Or the
// annotation of the candidate shown one by one.
func (p *Plugin) showChoosing() {
	c := p.c
	if c.state.kind != stateHenkan || len(c.popup) > 0 {
		return
	}
	if c.state.index >= *c.cfg.ShowCandidatesCount {
		showCandidates(c)
	} else {
		showAnnotation(c)
	}
}

// result is the Result of the handling, with keys to feed.
func (p *Plugin) result(keys string) Result {
	c := p.c
	if p.cfg.KeepMode {
		p.lastMode = c.mode
	}
	mode := c.mode
	if c.disable {
		mode = ""
	}
	// The cursor belongs to what is typed now, if anything.
	restore := c.undo.restore
	c.undo.restore = nil
	if c.hasPendingInput() {
		restore = nil
	}
	pre, preText := c.pre.current, c.bareText()
	if c.state.kind == stateEscape || pre == "" {
		pre, preText = "", ""
	}
	stale, staleText := p.stale, p.staleText
	p.stale, p.staleText = "", ""
	return Result{
		Stale:       stale,
		StaleText:   staleText,
		PreEdit:     pre,
		PreEditText: preText,
		Restore:     restore,
		Keys:        keys,
		Mode:        mode,
		Phase:       c.state.phase(),
		HenkanFeed:  c.state.henkanFeed,
		Popup:       c.popup,
		Disable:     c.disable,
		Reenable:    c.reenable,
	}
}

// reset forgets the input (Vim left insert mode).
func (p *Plugin) reset(context.Context, sdk.Host, []any) (any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.c, p.nested = p.newContext(), nil
	return nil, nil
}

// push puts the context aside: Vim entered a command line in the command
// line of the input (<C-r>=), whose keys have a context of their own, in
// the same mode.
func (p *Plugin) push(ctx context.Context, h sdk.Host, _ []any) (any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nested = append(p.nested, outerContext{p.c, p.lastMode})
	c := p.newContext()
	c.ctx, c.host = ctx, h
	if f := modeFunctions[p.c.mode]; f != nil && p.c.mode != ModeHira {
		f(c, "")
	}
	p.c = c
	return p.result(""), nil
}

// pop brings back the context push put aside: Vim is back in its command
// line.
func (p *Plugin) pop(context.Context, sdk.Host, []any) (any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.nested) == 0 {
		return nil, nil
	}
	o := p.nested[len(p.nested)-1]
	p.nested = p.nested[:len(p.nested)-1]
	p.c, p.lastMode = o.c, o.lastMode
	return nil, nil
}

// prefetch looks the reading typed up ahead in the dictionaries of the
// servers (library.prefetch), with the status of Vim, when
// Config.AutoHenkanDelay is to convert it: Vim's timer calls it before
// that of the function autoHenkan, whose conversion then takes what they
// gave. A <Space> before it does too.
func (p *Plugin) prefetch(ctx context.Context, h sdk.Host, params []any) (any, error) {
	var st Status
	if err := sdk.DecodeArgs(params, &st); err != nil {
		return nil, fmt.Errorf("prefetch(status): %w", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.c
	// The text before is that of the pre-edit as it is now.
	if !c.canAutoHenkan() || !strings.HasSuffix(st.PrevInput, c.text()) {
		return nil, nil
	}
	c.ctx, c.host = ctx, h
	c.setStatus(st)
	s := c.state
	word := s.henkanFeed
	if r, ok := s.table.find(s.feed); ok && s.feed != "" {
		word += r.Kana
	}
	if numberWord(word) != word {
		return nil, nil
	}
	before := ""
	if c.lib.hasContext() {
		before = c.before()
	}
	c.lib.prefetch(word, before)
	return nil, nil
}

// preedit is the pre-edit: what is being typed.
func (p *Plugin) preedit(context.Context, sdk.Host, []any) (any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.c.text(), nil
}

// modeFunctions start the modes, for KeepMode.
var modeFunctions = map[string]Func{
	ModeHira:    hirakana,
	ModeKata:    katakana,
	ModeHankata: hankatakana,
	ModeZenkaku: zenkaku,
}

// Close closes the dictionaries that hold something (the connection of an
// SKK server), when the plugin stops.
func (p *Plugin) Close(context.Context) error {
	p.lib.stopPrefetch()
	p.lib.stopReview()
	var errs []error
	for _, d := range p.cfg.Dictionaries {
		d, _ := unwrap(d)
		if c, ok := d.(io.Closer); ok {
			errs = append(errs, c.Close())
		}
	}
	return errors.Join(errs...)
}

var (
	_ sdk.Plugin = (*Plugin)(nil)
	_ sdk.Closer = (*Plugin)(nil)
)
