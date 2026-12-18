package engine

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestPinDemote(t *testing.T) {
	dict := memDict{
		ari:  map[string][]string{"みt": {"見", "観"}},
		nasi: map[string][]string{"かんじ": {"漢字", "感じ", "幹事"}},
	}
	keymaps := map[string]map[string]string{
		"henkan": {"<c-p>": "pin", "<c-d>": "demote"},
		"input":  {"<c-p>": "pin"},
	}
	s := newSim(t, Config{Dictionaries: []Dictionary{dict}, Keymaps: keymaps})
	steps := []struct {
		keys, preedit string
		popup         []string
	}{
		// Pinned: first, whatever is learned after.
		{"MiTa<c-p>", "▼見た", []string{"pin: 見"}},
		{"<c-j>MiTa <c-j>", "", nil}, // 観 confirmed: learned
		{"MiTa", "▼見た", nil},
		// Again: taken back, and the order learned is back.
		{"<c-p>", "▼見た", []string{"unpin: 見"}},
		{"<c-j>MiTa <c-j>MiTa", "▼観た", nil},
		// Demoted: last.
		{"<c-j>Kanji <c-d>", "▼漢字", []string{"demote: 漢字"}},
		{"<c-j>Kanji ", "▼感じ", nil},
		// The candidate confirmed last, out of a conversion.
		{"<c-j><c-p>", "", []string{"pin: 感じ"}},
	}
	for _, st := range steps {
		s.typ(st.keys)
		if s.preedit() != st.preedit || !slices.Equal(s.res.Popup, st.popup) {
			t.Errorf("%q: pre-edit %q popup %q, want %q %q", st.keys, s.preedit(), s.res.Popup, st.preedit, st.popup)
		}
	}
	ctx := context.Background()
	if got, want := s.p.lib.lookup(ctx, OkuriNasi, "かんじ", nil), []string{"感じ", "幹事", "漢字"}; !slices.Equal(got, want) {
		t.Errorf("lookup: %q, want %q", got, want)
	}
	es := s.p.lib.complete(ctx, []string{"かんじ"})
	if len(es) != 1 || !slices.Equal(es[0].Candidates, []string{"感じ", "幹事", "漢字"}) {
		t.Errorf("complete: %+v", es)
	}
	lines := readLines(t, s.p.cfg.OrderFile)
	want := []string{
		`{"type":"okurinasi","reading":"かんじ","word":"感じ","order":"pin"}`,
		`{"type":"okurinasi","reading":"かんじ","word":"漢字","order":"demote"}`,
	}
	if !slices.Equal(lines, want) {
		t.Errorf("file:\n%q\nwant\n%q", lines, want)
	}
	// Read by another plugin (another Vim).
	o := newCandidateOrder(s.p.cfg.OrderFile)
	if got := o.apply(OkuriNasi, "かんじ", []string{"漢字", "感じ", "幹事"}); !slices.Equal(got, []string{"感じ", "幹事", "漢字"}) {
		t.Errorf("read again: %q", got)
	}

	// As vim-caskk: "p" and "P" while choosing.
	s = newSim(t, Config{Dictionaries: []Dictionary{dict},
		Keymaps: map[string]map[string]string{"henkan": {"p": "pin", "P": "demote"}}})
	for _, st := range []struct {
		keys, preedit string
		popup         []string
	}{
		{"Kanji p", "▼漢字", []string{"pin: 漢字"}},
		{" P", "▼感じ", []string{"demote: 感じ"}},
		{"<c-j>Kanji ", "▼漢字", nil},
		{"  ", "▼感じ", nil},
		// Out of a conversion, "p" is typed.
		{"<c-j>pa", "", nil},
	} {
		s.typ(st.keys)
		if s.preedit() != st.preedit || !slices.Equal(s.res.Popup, st.popup) {
			t.Errorf("%q: pre-edit %q popup %q, want %q %q", st.keys, s.preedit(), s.res.Popup, st.preedit, st.popup)
		}
	}
	if !strings.HasSuffix(s.line, "感じぱ") {
		t.Errorf("line %q", s.line)
	}

	// Marked in the list.
	s = newSim(t, Config{Dictionaries: []Dictionary{memDict{nasi: map[string][]string{
		"かんじ": {"漢字", "感じ", "幹事"},
	}}}, ShowCandidatesCount: new(0)})
	s.p.lib.order.toggle(OkuriNasi, "かんじ", "幹事", orderPin)
	s.p.lib.order.toggle(OkuriNasi, "かんじ", "漢字", orderDemote)
	s.typ("Kanji ")
	if want := []string{"a: ★幹事", "s: 感じ", "d: ↓漢字"}; !slices.Equal(s.res.Popup, want) {
		t.Errorf("list: %q, want %q", s.res.Popup, want)
	}

	// In the list, a key of the list says which candidate: any of the
	// page, not only its first one.
	s = newSim(t, Config{Dictionaries: []Dictionary{memDict{nasi: map[string][]string{
		"かんじ": {"漢字", "感じ", "幹事"},
	}}}, ShowCandidatesCount: new(0),
		Keymaps: map[string]map[string]string{"henkan": {"p": "pin", "P": "demote"}}})
	for _, st := range []struct {
		keys, preedit string
		popup         []string
	}{
		{"Kanji P", "▼漢字", []string{"demote?", "a: 漢字", "s: 感じ", "d: 幹事"}},
		{"d", "▼漢字", []string{"demote: 幹事", "a: 漢字", "s: 感じ", "d: ↓幹事"}},
		{"Pd", "▼漢字", []string{"undemote: 幹事", "a: 漢字", "s: 感じ", "d: 幹事"}},
		{"ps", "▼漢字", []string{"pin: 感じ", "a: 漢字", "s: ★感じ", "d: 幹事"}},
		// Another key cancels, and is not typed.
		{"Pq", "▼漢字", []string{"a: 漢字", "s: ★感じ", "d: 幹事"}},
		// The keys of the list choose again.
		{"<c-j>Kanji a", "", nil},
	} {
		s.typ(st.keys)
		if s.preedit() != st.preedit || !slices.Equal(s.res.Popup, st.popup) {
			t.Errorf("%q: pre-edit %q popup %q, want %q %q", st.keys, s.preedit(), s.res.Popup, st.preedit, st.popup)
		}
	}
	if !strings.HasSuffix(s.line, "感じ") {
		t.Errorf("line %q", s.line)
	}
	// purgeCandidate too: the one of the key, after asking.
	s = newSim(t, Config{Dictionaries: []Dictionary{memDict{nasi: map[string][]string{
		"かんじ": {"漢字", "感じ", "幹事"},
	}}}, ShowCandidatesCount: new(0),
		Keymaps: map[string]map[string]string{"henkan": {"X": "purgeCandidate"}}})
	s.p.lib.learn(OkuriNasi, "かんじ", "", "幹事")
	s.p.lib.learn(OkuriNasi, "かんじ", "", "感じ")
	s.confirm = 1
	s.typ("Kanji Xs") // 感じ 幹事 漢字: 幹事
	if s.preedit() != "" {
		t.Errorf("purge: pre-edit %q", s.preedit())
	}
	if got, _ := s.p.lib.user.Lookup(context.Background(), OkuriNasi, "かんじ"); !slices.Equal(got, []string{"感じ"}) {
		t.Errorf("purge: %q", got)
	}

	// No file: nothing to pin.
	s = newSim(t, Config{Dictionaries: []Dictionary{dict}, Keymaps: keymaps, OrderFile: "-"})
	s.typ("Kanji <c-p>")
	if s.res.Popup != nil || s.p.lib.order != nil {
		t.Errorf("no file: %q", s.res.Popup)
	}
}

// The completions say which candidates are pinned and demoted.
func TestCompleteOrder(t *testing.T) {
	dict := memDict{
		ari:  map[string][]string{"みt": {"見", "観"}},
		nasi: map[string][]string{"かんじ": {"漢字", "感じ", "幹事"}},
	}
	keymaps := map[string]map[string]string{"henkan": {"<c-p>": "pin", "<c-d>": "demote"}}
	s := newSim(t, Config{Dictionaries: []Dictionary{dict}, Keymaps: keymaps})
	s.typ("Kanji <c-d><c-j>Kanji  <c-p><c-j>MiTa<c-p><c-j>")
	ctx := context.Background()
	var got []string
	for _, c := range s.p.Complete(ctx, Reading{Kana: "かんじ"}) {
		got = append(got, c.Candidate+":"+c.Order)
	}
	if want := []string{"幹事:pin", "感じ:", "漢字:demote"}; !slices.Equal(got, want) {
		t.Errorf("complete: %q, want %q", got, want)
	}
	got = got[:0]
	for _, c := range s.p.CompleteOkuri(ctx, Reading{Kana: "みた"}) {
		got = append(got, c.Candidate+c.Okuri+":"+c.Order)
	}
	if want := []string{"見た:pin", "観た:"}; !slices.Equal(got, want) {
		t.Errorf("complete okuri: %q, want %q", got, want)
	}
	// Mixed: kept.
	got = got[:0]
	for _, c := range s.p.CompleteMixed(ctx, Reading{Kana: "かんじ"}) {
		got = append(got, c.Candidate+":"+c.Order)
	}
	if !slices.Contains(got, "幹事:pin") || !slices.Contains(got, "漢字:demote") {
		t.Errorf("complete mixed: %q", got)
	}
	if OrderMark(OrderPin) != "★" || OrderMark(OrderDemote) != "↓" || OrderMark("") != "" {
		t.Errorf("marks: %q %q", OrderMark(OrderPin), OrderMark(OrderDemote))
	}
}

// Of a reading with okurigana learned, the candidate pinned comes first in
// CompleteMixed, as in a conversion, though another one was learned after.
func TestCompleteMixedPinned(t *testing.T) {
	dict := memDict{
		ari:  map[string][]string{"みt": {"見", "観"}},
		nasi: map[string][]string{"みた": {"三田"}, "みたけ": {"御岳"}},
	}
	keymaps := map[string]map[string]string{"henkan": {"<c-p>": "pin"}}
	s := newSim(t, Config{Dictionaries: []Dictionary{dict}, Keymaps: keymaps})
	s.typ("MiTa <c-p><c-g><c-g>") // 観 pinned
	s.typ("MiTa <c-j>")           // 見 learned
	s.typ("MiTa")
	if s.preedit() != "▼観た" {
		t.Errorf("conversion: %q", s.preedit())
	}
	s.typ("<c-g><c-g>")
	var got []string
	for _, c := range s.p.CompleteMixed(context.Background(), Reading{Kana: "みた"}) {
		got = append(got, c.Candidate+c.Okuri)
	}
	if want := []string{"観た", "三田", "見た", "御岳"}; !slices.Equal(got, want) {
		t.Errorf("complete mixed: %q, want %q", got, want)
	}
}

// Pin, demote and purgeCandidate act on the item of the completion
// selected, inserted over the reading or not; the reading stays.
func TestCandidateFunctionsOnCompletion(t *testing.T) {
	dict := memDict{
		ari:  map[string][]string{"かi": {"書", "買"}},
		nasi: map[string][]string{"かいとう": {"回答", "解答"}},
	}
	keymaps := map[string]map[string]string{
		"input": {"<c-p>": "pin", "<c-d>": "demote", "<c-x>": "purgeCandidate"},
	}
	s := newSim(t, Config{Dictionaries: []Dictionary{dict}, Keymaps: keymaps})
	ctx := context.Background()
	s.typ("Kaitou")
	// 解答 selected, inserted over the reading.
	s.p.SelectCompletion(ctx, OkuriNasi, "かいとう", "解答")
	s.uninserted, s.line = s.line, "解答"
	s.pum, s.selected = true, 1
	s.typ("<c-p>")
	if !slices.Equal(s.res.Popup, []string{"pin: 解答"}) || s.res.Keys != "" || s.line != "解答" {
		t.Errorf("pin: %q %q %q", s.res.Popup, s.res.Keys, s.line)
	}
	if got := s.p.lib.lookup(ctx, OkuriNasi, "かいとう", nil); got[0] != "解答" {
		t.Errorf("pinned: %q", got)
	}
	// Not inserted: 書いとう selected.
	s.line = s.uninserted
	s.p.SelectCompletion(ctx, OkuriAri, "かi", "書")
	s.typ("<c-d>")
	if !slices.Equal(s.res.Popup, []string{"demote: 書"}) || s.preedit() != "▽かいとう" {
		t.Errorf("demote: %q %q", s.res.Popup, s.preedit())
	}
	if got := s.p.lib.lookup(ctx, OkuriAri, "かi", nil); !slices.Equal(got, []string{"買", "書"}) {
		t.Errorf("demoted: %q", got)
	}
	// Purged after asking; the reading stays.
	s.line = "回答"
	s.p.lib.learn(OkuriNasi, "かいとう", "", "回答")
	s.p.SelectCompletion(ctx, OkuriNasi, "かいとう", "回答")
	s.confirm = 1
	s.typ("<c-x>")
	s.line = s.uninserted
	if got, _ := s.p.lib.user.Lookup(ctx, OkuriNasi, "かいとう"); len(got) != 0 || s.preedit() != "▽かいとう" {
		t.Errorf("purged: %q %q", got, s.preedit())
	}
	// Nothing selected: the candidate confirmed last, none after purging.
	s.p.SelectCompletion(ctx, OkuriNasi, "", "")
	s.typ("<c-p>")
	if s.res.Popup != nil || s.preedit() != "▽かいとう" {
		t.Errorf("pin without an item: %q %q", s.res.Popup, s.preedit())
	}
	// Resolved after the user moved to another item: not selected.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	s.p.SelectCompletion(cctx, OkuriNasi, "かいとう", "解答")
	s.typ("<c-p>")
	if s.res.Popup != nil {
		t.Errorf("pin of an item moved from: %q", s.res.Popup)
	}
}
