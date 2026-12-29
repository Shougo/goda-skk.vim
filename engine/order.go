package engine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// candidateOrder keeps the candidates pinned (first whatever is learned)
// and demoted (last), by reading: a file of JSON Lines, apart from the user
// dictionary, which other SKK implementations read too.
type candidateOrder struct {
	path string
	logf func(string, ...any)

	mu      sync.Mutex
	entries map[orderKey][]orderEntry
	modTime time.Time
	unread  bool // the file is there, and could not be read
}

type orderKey struct {
	typ     HenkanType
	reading string
}

// orderEntry is a line of the file: a word of a reading, pinned or
// demoted. The lines of a reading are in the order they were made, the
// latest first.
type orderEntry struct {
	Type    HenkanType `json:"type"`
	Reading string     `json:"reading"`
	Word    string     `json:"word"`
	Order   string     `json:"order"`
}

const (
	orderPin    = "pin"
	orderDemote = "demote"
)

// The orders of the candidates pinned and demoted (the key functions pin
// and demote), as Completion.Order and OkuriCompletion.Order.
const (
	OrderPin    = orderPin
	OrderDemote = orderDemote
)

func newCandidateOrder(path string) *candidateOrder {
	return &candidateOrder{path: path, entries: map[orderKey][]orderEntry{}}
}

// load reads the file again when it changed (another Vim).
func (o *candidateOrder) load() {
	path := expandHome(o.path)
	fi, unread, err := statFile(path)
	o.unread = unread
	if err != nil {
		if unread {
			o.report(err)
		}
		return
	}
	if fi.ModTime().Equal(o.modTime) {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		o.unread = true
		o.report(err)
		return
	}
	entries := map[orderKey][]orderEntry{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var e orderEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil || e.Word == "" ||
			(e.Order != orderPin && e.Order != orderDemote) {
			continue
		}
		k := orderKey{e.Type, e.Reading}
		entries[k] = append(entries[k], e)
	}
	o.entries, o.modTime = entries, fi.ModTime()
}

func (o *candidateOrder) save() {
	path := expandHome(o.path)
	if o.unread {
		o.report(fmt.Errorf("%s: %w", path, errUnread))
		return
	}
	var buf bytes.Buffer
	keys := make([]orderKey, 0, len(o.entries))
	for k := range o.entries {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b orderKey) int {
		if a.typ != b.typ {
			return strings.Compare(string(a.typ), string(b.typ))
		}
		return strings.Compare(a.reading, b.reading)
	})
	for _, k := range keys {
		for _, e := range o.entries[k] {
			b, err := json.Marshal(e)
			if err != nil {
				o.report(err)
				return
			}
			buf.Write(b)
			buf.WriteByte('\n')
		}
	}
	if err := writeFile(path, buf.Bytes()); err != nil {
		o.report(err)
		return
	}
	if fi, err := os.Stat(path); err == nil {
		o.modTime = fi.ModTime()
	}
}

func (o *candidateOrder) report(err error) {
	if o.logf != nil {
		o.logf("goda-skk: %v", err)
	}
}

// toggle pins or demotes (order) the word of a reading, the latest first,
// or takes it back when it is already: it returns whether it is now.
func (o *candidateOrder) toggle(typ HenkanType, reading, word, order string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.load()
	k := orderKey{typ, reading}
	es := o.entries[k]
	i := slices.IndexFunc(es, func(e orderEntry) bool { return e.Word == word })
	was := i >= 0 && es[i].Order == order
	if i >= 0 {
		es = slices.Delete(es, i, i+1)
	}
	if !was {
		es = slices.Insert(es, 0, orderEntry{Type: typ, Reading: reading, Word: word, Order: order})
	}
	if len(es) == 0 {
		delete(o.entries, k)
	} else {
		o.entries[k] = es
	}
	o.save()
	return !was
}

// apply puts the words pinned for the reading first (the latest first),
// and those demoted last (the latest last), the others as they are.
func (o *candidateOrder) apply(typ HenkanType, reading string, cands []string) []string {
	return o.applier()(typ, reading, cands)
}

// applier returns apply, the file read again only once (when it changed):
// for the many readings of a completion (a stat for each took a tenth of
// the completion of "か" in SKK-JISYO.L).
func (o *candidateOrder) applier() func(typ HenkanType, reading string, cands []string) []string {
	if o == nil {
		return func(_ HenkanType, _ string, cands []string) []string { return cands }
	}
	o.mu.Lock()
	o.load()
	o.mu.Unlock()
	return func(typ HenkanType, reading string, cands []string) []string {
		if len(cands) < 2 {
			return cands
		}
		o.mu.Lock()
		defer o.mu.Unlock()
		return o.applyLoaded(typ, reading, cands)
	}
}

// applyLoaded is apply with the file read last. The caller holds o.mu.
func (o *candidateOrder) applyLoaded(typ HenkanType, reading string, cands []string) []string {
	es := o.entries[orderKey{typ, reading}]
	if len(es) == 0 {
		return cands
	}
	rank := map[string]int{}
	for i, e := range es {
		if e.Order == orderPin {
			rank[e.Word] = -len(es) + i
		} else {
			rank[e.Word] = len(es) - i
		}
	}
	out := slices.Clone(cands)
	slices.SortStableFunc(out, func(a, b string) int {
		return rank[candidateWord(a)] - rank[candidateWord(b)]
	})
	return out
}

// OrderMark returns the mark of an order: "★" for OrderPin, "↓" for
// OrderDemote (as vim-caskk shows them), "" for the others.
func OrderMark(order string) string {
	switch order {
	case orderPin:
		return "★"
	case orderDemote:
		return "↓"
	}
	return ""
}

// orders returns orderOf, the file read again only once (when it changed):
// for the many candidates of a completion.
func (o *candidateOrder) orders() func(typ HenkanType, reading, word string) string {
	if o == nil {
		return func(HenkanType, string, string) string { return "" }
	}
	o.mu.Lock()
	o.load()
	o.mu.Unlock()
	return func(typ HenkanType, reading, word string) string {
		o.mu.Lock()
		defer o.mu.Unlock()
		return o.find(typ, reading, word)
	}
}

// find returns the order of the word of a reading, of the file read last.
// The caller holds o.mu.
func (o *candidateOrder) find(typ HenkanType, reading, word string) string {
	for _, e := range o.entries[orderKey{typ, reading}] {
		if e.Word == word {
			return e.Order
		}
	}
	return ""
}

// hasPin reports whether a word of the reading is pinned.
func (o *candidateOrder) hasPin(typ HenkanType, reading string) bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.load()
	return slices.ContainsFunc(o.entries[orderKey{typ, reading}], func(e orderEntry) bool { return e.Order == orderPin })
}

// orderOf returns how the word of a reading is ordered: orderPin,
// orderDemote, or "".
func (o *candidateOrder) orderOf(typ HenkanType, reading, word string) string {
	return o.orders()(typ, reading, word)
}
