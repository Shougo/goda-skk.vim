package stats

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"os"
)

// table is a packed table of fcitx5-dll (DLLNGRMH, version 2): the counts
// of the keys, without the keys. A key is known by its fingerprint, the
// top bits of a 64-bit hash; one that is not there is taken for another
// about once in 4,000 lookups. The file, all of it little-endian:
//
//	0   "DLLNGRMH"
//	8   uint32 version
//	12  uint32 the order of the n-grams, 16 uint64 their total and 24 uint64
//	    the entries of the table it was packed from: not read here
//	32  uint64 n, the number of entries
//	40  uint8 lowBits, uint8 codeBits, uint8 highBits, 0
//	44  uint32 the length of the codebook
//	48  the codebook: a uint32 count for each code
//	    the index: uint64 words, whose bits are, for each value of the high
//	    bits in order, a 1 for each entry with it, then a 0
//	    the entries: lowBits of the fingerprint, then codeBits of the code,
//	    from the lowest bit on, in the order of the fingerprints
//	    8 bytes of padding
type table struct {
	lowBits, codeBits, highBits uint
	codes                       []byte // the codebook
	index                       []byte
	entries                     []byte
	// zeros are the positions in the index of the zeros number 0,
	// zeroStep, 2*zeroStep...
	zeros []uint32
}

const (
	tableMagic   = "DLLNGRMH"
	tableVersion = 2
	headerSize   = 48
	entryPadding = 8
	zeroStep     = 256
)

// flagBit of a count is a mark of the tables of n-grams, not a part of it.
const flagBit = 1 << 31

var errTable = errors.New("not a table that goda-skk reads")

// readTable reads the table of the file path.
func readTable(path string) (*table, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t, err := newTable(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return t, nil
}

// newTable reads the table of the file data, and checks it: count then
// stays in its bounds.
func newTable(data []byte) (*table, error) {
	le := binary.LittleEndian
	if len(data) < headerSize || string(data[:8]) != tableMagic {
		return nil, errTable
	}
	if v := le.Uint32(data[8:]); v != tableVersion {
		return nil, fmt.Errorf("%w: version %d", errTable, v)
	}
	size := uint64(len(data))
	n, codes := le.Uint64(data[32:]), uint64(le.Uint32(data[44:]))
	t := &table{lowBits: uint(data[40]), codeBits: uint(data[41]), highBits: uint(data[42])}
	// n and codes are bounded by the size first, not to overflow below.
	if n > 8*size || codes > size || t.lowBits == 0 || t.lowBits+t.codeBits > 56 || t.highBits > 32 {
		return nil, fmt.Errorf("%w: bad header", errTable)
	}
	indexBits := n + 1<<t.highBits
	index := headerSize + 4*codes
	entries := index + (indexBits+63)/64*8
	end := entries + (n*uint64(t.lowBits+t.codeBits)+7)/8 + entryPadding
	if size < end {
		return nil, fmt.Errorf("%w: truncated", errTable)
	}
	t.codes, t.index, t.entries = data[headerSize:index], data[index:entries], data[entries:]
	zeros := uint64(0)
	for i := range len(t.index) / 8 {
		w := ^t.indexWord(i)
		if rest := indexBits - 64*uint64(i); rest < 64 {
			w &= 1<<rest - 1
		}
		for ; w != 0; w &= w - 1 {
			if zeros%zeroStep == 0 {
				t.zeros = append(t.zeros, uint32(64*i+bits.TrailingZeros64(w)))
			}
			zeros++
		}
	}
	if zeros != 1<<t.highBits {
		return nil, fmt.Errorf("%w: bad index", errTable)
	}
	return t, nil
}

func (t *table) indexWord(i int) uint64 {
	return binary.LittleEndian.Uint64(t.index[8*i:])
}

// zero returns the position in the index of the zero number k.
func (t *table) zero(k int) int {
	pos := int(t.zeros[k/zeroStep])
	left := k % zeroStep // zeros to pass after pos
	i := pos / 64
	w := ^t.indexWord(i) >> (pos % 64) << (pos % 64) // from pos on
	for {
		n := bits.OnesCount64(w)
		if left < n {
			break
		}
		left -= n
		i++
		w = ^t.indexWord(i)
	}
	for ; left > 0; left-- {
		w &= w - 1
	}
	return 64*i + bits.TrailingZeros64(w)
}

// entryBits returns the n bits (56 at most) of the entries from pos on.
func (t *table) entryBits(pos int, n uint) uint64 {
	return binary.LittleEndian.Uint64(t.entries[pos/8:]) >> (pos % 8) & (1<<n - 1)
}

// count returns the count of the key made of parts, 0 for one that is not
// there.
func (t *table) count(parts ...string) uint32 {
	print := hash(parts) >> (64 - t.highBits - t.lowBits)
	high, low := int(print>>t.lowBits), print&(1<<t.lowBits-1)
	// The entries of high are the ones between two zeros of the index.
	from, to := 0, t.zero(high)-high
	if high > 0 {
		from = t.zero(high-1) - (high - 1)
	}
	width := int(t.lowBits + t.codeBits)
	for from < to {
		mid := (from + to) / 2
		switch v := t.entryBits(mid*width, t.lowBits); {
		case v < low:
			from = mid + 1
		case v > low:
			to = mid
		default:
			code := int(t.entryBits(mid*width+int(t.lowBits), t.codeBits))
			if 4*code >= len(t.codes) {
				return 0
			}
			return binary.LittleEndian.Uint32(t.codes[4*code:]) &^ flagBit
		}
	}
	return 0
}

// hash is the hash of the keys: FNV-1a, then the finalizer of SplitMix64.
func hash(parts []string) uint64 {
	h := uint64(0xcbf29ce484222325)
	for _, s := range parts {
		for i := range len(s) {
			h = (h ^ uint64(s[i])) * 0x100000001b3
		}
	}
	h = (h ^ h>>30) * 0xbf58476d1ce4e5b9
	h = (h ^ h>>27) * 0x94d049bb133111eb
	return h ^ h>>31
}
