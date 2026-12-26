package stats

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Shougo/goda-skk.vim/engine"
)

// pack makes the file of a table of counts, as fcitx5-dll packs them.
func pack(counts map[string]uint32) []byte {
	const codeBits = 8
	highBits := uint(max(bits.Len(uint(len(counts)))-1, 0))
	const lowBits = 20
	type entry struct {
		print uint64
		code  int
	}
	var codes []uint32
	var es []entry
	for k, n := range counts {
		i := slices.Index(codes, n)
		if i < 0 {
			i = len(codes)
			codes = append(codes, n)
		}
		es = append(es, entry{hash([]string{k}) >> (64 - highBits - lowBits), i})
	}
	slices.SortFunc(es, func(a, b entry) int { return cmp.Compare(a.print, b.print) })
	le := binary.LittleEndian
	b := []byte(tableMagic)
	b = le.AppendUint32(b, tableVersion)
	b = append(b, make([]byte, 4+8+8)...)
	b = le.AppendUint64(b, uint64(len(es)))
	b = append(b, lowBits, codeBits, byte(highBits), 0)
	b = le.AppendUint32(b, uint32(len(codes)))
	for _, n := range codes {
		b = le.AppendUint32(b, n)
	}
	index := make([]uint64, (len(es)+1<<highBits+63)/64)
	entries := make([]byte, (len(es)*(lowBits+codeBits)+7)/8+entryPadding)
	for i, e := range es {
		at := i + int(e.print>>lowBits)
		index[at/64] |= 1 << (at % 64)
		pos := i * (lowBits + codeBits)
		v := e.print&(1<<lowBits-1) | uint64(e.code)<<lowBits
		le.PutUint64(entries[pos/8:], le.Uint64(entries[pos/8:])|v<<(pos%8))
	}
	for _, w := range index {
		b = le.AppendUint64(b, w)
	}
	return append(b, entries...)
}

func TestTable(t *testing.T) {
	// 3000 entries have more zeros in the index than zeroStep.
	for _, n := range []int{0, 1, 2, 63, 64, 3000} {
		counts := map[string]uint32{}
		for i := range n {
			counts[fmt.Sprintf("語%d\tを", i)] = uint32(i%200 + 1)
		}
		tab, err := newTable(pack(counts))
		if err != nil {
			t.Fatalf("%d entries: %v", n, err)
		}
		for k, want := range counts {
			if got := tab.count(k); got != want {
				t.Fatalf("%d entries: count(%q) = %d, want %d", n, k, got, want)
			}
		}
		if n > 0 {
			if got := tab.count("語", "0", "\t", "を"); got != 1 {
				t.Errorf("%d entries: count of a key in parts = %d, want 1", n, got)
			}
		}
		for i := range 100 {
			if k := fmt.Sprintf("無%d", i); tab.count(k) != 0 {
				t.Errorf("%d entries: count(%q) = %d, want 0", n, k, tab.count(k))
			}
		}
	}
}

// A file cut or broken is an error, or counts something: it does not
// panic.
func TestTableBroken(t *testing.T) {
	counts := map[string]uint32{}
	for i := range 300 {
		counts[fmt.Sprint(i)] = uint32(i + 1)
	}
	b := pack(counts)
	for i := range len(b) {
		if _, err := newTable(b[:i]); !errors.Is(err, errTable) {
			t.Fatalf("%d bytes of %d: %v, want an error", i, len(b), err)
		}
	}
	for i := range len(b) {
		for _, x := range []byte{0x01, 0x80, 0xff} {
			c := slices.Clone(b)
			c[i] ^= x
			tab, err := newTable(c)
			if err != nil {
				continue
			}
			for k := range counts {
				tab.count(k)
			}
		}
	}
}

func testDictionary(t *testing.T) *Dictionary {
	t.Helper()
	dir := t.TempDir()
	for name, counts := range map[string]map[string]uint32{
		"words.bin": {
			"しこう\t思考": 3850, "しこう\t施行": 4267, "しこう\t指向": 5070,
			"かわく\t乾く": 2963, "かわく\t渇く": 4001,
			"み\t見": 501,
		},
		"starts.bin": {
			"\t": 100000, "\t*": 500, "\t乾く": 100, "\t渇く": 20,
			"が\t": 5000, "が\t*": 300, "が\t乾く": 20, "が\t渇く": 15,
			"喉が\t": 20, "喉が\t*": 5, "喉が\t渇く": 14,
		},
		"links.bin": {
			"\tを": 100000, "\tを\t*": 900, "\tを\t思考": 30, "\tを\t施行": 30,
			"法律\tを": 40, "法律\tを\t*": 10, "法律\tを\t施行": 15,
			"律\tを": 3, "律\tを\t*": 1, "律\tを\t思考": 3,
		},
	} {
		if err := os.WriteFile(filepath.Join(dir, name), pack(counts), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return New(Params{Directory: dir})
}

func TestScore(t *testing.T) {
	d := testDictionary(t)
	for _, tt := range []struct {
		name        string
		typ         engine.HenkanType
		word, okuri string
		before      string
		cands       []string
		want        string
	}{
		{"the cost alone", engine.OkuriNasi, "しこう", "", "", []string{"施行", "思考", "指向"}, "思考"},
		{"the word linked", engine.OkuriNasi, "しこう", "", "この法律を", []string{"思考", "施行", "指向"}, "施行"},
		{"another line", engine.OkuriNasi, "しこう", "", "この法律を\n", []string{"施行", "思考"}, "思考"},
		{"a verb", engine.OkuriAri, "かわk", "く", "洗濯物", []string{"渇", "乾"}, "乾"},
		{"a verb after the text", engine.OkuriAri, "かわk", "く", "喉が", []string{"乾", "渇"}, "渇"},
		{"another form", engine.OkuriAri, "かわk", "い", "喉が", []string{"乾", "渇"}, "渇"},
		{"a stem of one kana", engine.OkuriAri, "みt", "て", "", []string{"診", "見"}, "見"},
		{"not kanji", engine.OkuriAri, "かわk", "く", "喉が", []string{"カワ", "渇"}, "渇"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := d.Score(t.Context(), tt.typ, tt.word, tt.okuri, tt.before, tt.cands)
			if err != nil || len(got) != len(tt.cands) {
				t.Fatalf("Score() = %v, %v", got, err)
			}
			if best := tt.cands[slices.Index(got, slices.Max(got))]; best != tt.want {
				t.Errorf("%v scored %v: %s first, want %s", tt.cands, got, best, tt.want)
			}
		})
	}
}

func TestNoTables(t *testing.T) {
	d := New(Params{Directory: t.TempDir()})
	if err := d.Init(context.Background()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Init() = %v, want %v", err, fs.ErrNotExist)
	}
}

func TestBaseForms(t *testing.T) {
	for _, tt := range []struct {
		stem, okuri string
		want        []string
	}{
		{"渇", "い", []string{"渇い", "渇く", "渇ぐ", "渇う"}},
		{"入", "れ", []string{"入れ", "入る"}},
		{"見", "て", []string{"見て", "見つ", "見る"}},
		{"カワ", "く", nil},
		{"", "く", nil},
	} {
		if got := baseForms(tt.stem, tt.okuri); !slices.Equal(got, tt.want) {
			t.Errorf("baseForms(%q, %q) = %q, want %q", tt.stem, tt.okuri, got, tt.want)
		}
	}
}

// The hash is that of the tables downloaded.
func TestHash(t *testing.T) {
	if got, want := hash([]string{"法律", "\tを"}), uint64(0xadbf9b4489c7907f); got != want {
		t.Errorf("hash() = %#x, want %#x", got, want)
	}
}
