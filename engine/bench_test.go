package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The benchmarks of what a key does, and of reading a dictionary file.
// $GODA_SKK_BENCH_JISYO is a dictionary file to use instead of the one
// made here (SKK-JISYO.L or SKK-JISYO.jawiki, say): its size is the point.

// benchJisyo is the text of a dictionary of n okuri-nasi readings of kana
// (and the readings of testDict), as big as SKK-JISYO.L for n 150000.
func benchJisyo(n int) string {
	var b strings.Builder
	b.WriteString(";; okuri-ari entries.\nおくr /送/\n;; okuri-nasi entries.\n")
	b.WriteString("へんかん /変換/返還/\nかんじ /漢字/感じ/幹事/\n")
	kana := []rune("あいうえおかきくけこさしすせそたちつてとなにぬねの")
	for i := range n {
		r := make([]rune, 0, 6)
		for j := i; ; j /= len(kana) {
			r = append(r, kana[j%len(kana)])
			if j < len(kana) {
				break
			}
		}
		fmt.Fprintf(&b, "%sか /候補%d/別%d;注釈/三つ目/\n", string(r), i, i)
	}
	return b.String()
}

// benchJisyoFile is the path of the dictionary file of the benchmarks.
func benchJisyoFile(b *testing.B) string {
	if path := os.Getenv("GODA_SKK_BENCH_JISYO"); path != "" {
		return path
	}
	path := filepath.Join(b.TempDir(), "SKK-JISYO.bench")
	if err := os.WriteFile(path, []byte(benchJisyo(150000)), 0o644); err != nil {
		b.Fatal(err)
	}
	return path
}

// BenchmarkJisyoInit is reading a dictionary file once, when the plugin
// starts (in the background).
func BenchmarkJisyoInit(b *testing.B) {
	path := benchJisyoFile(b)
	b.ReportAllocs()
	for b.Loop() {
		if err := NewJisyo(path, "").Init(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}

// benchSim is the editor of the benchmarks, with the dictionary file.
func benchSim(b *testing.B) *sim {
	d := NewJisyo(benchJisyoFile(b), "")
	if err := d.Init(context.Background()); err != nil {
		b.Fatal(err)
	}
	return newSim(b, Config{Dictionaries: []Dictionary{d}})
}

// BenchmarkKanaInput is the keys of a word of kana, committed.
func BenchmarkKanaInput(b *testing.B) {
	s := benchSim(b)
	b.ReportAllocs()
	for b.Loop() {
		s.typ("nihongoutteiki")
		s.line = ""
	}
}

// BenchmarkHenkan is a reading converted, the next candidate, and the
// candidate confirmed (and learnt in the user dictionary).
func BenchmarkHenkan(b *testing.B) {
	s := benchSim(b)
	b.ReportAllocs()
	for b.Loop() {
		s.typ("Henkan  <c-j>")
		s.line = ""
	}
}

// BenchmarkJisyoComplete is the completion of a reading of one kana in
// the dictionary file (every reading after it).
func BenchmarkJisyoComplete(b *testing.B) {
	d := NewJisyo(benchJisyoFile(b), "")
	if err := d.Init(context.Background()); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := d.Complete(context.Background(), "かん"); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkUserDictionaryRegister is a conversion confirmed (learnt and
// the file written) with a user dictionary of 20000 readings, that of one
// who has used SKK for years.
func BenchmarkUserDictionaryRegister(b *testing.B) {
	const n = 20000
	var sb strings.Builder
	sb.WriteString(okuriAriMarker + "\n" + okuriNasiMarker + "\n")
	for i := range n {
		fmt.Fprintf(&sb, "よみ%d /候補%d/別%d/\n", i, i, i)
	}
	path := filepath.Join(b.TempDir(), "jisyo")
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	u := NewUserDictionary(path)
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		u.Register(OkuriNasi, fmt.Sprint("よみ", i*7919%n), "候補")
		i++
	}
}

// BenchmarkComplete is the completion of a reading of one kana by the
// plugin (the dictionary file merged with the user dictionary, the
// candidates ordered): the completion source asks it as the kana is
// typed.
func BenchmarkComplete(b *testing.B) {
	s := benchSim(b)
	b.ReportAllocs()
	for b.Loop() {
		if len(s.p.Complete(context.Background(), Reading{Kana: "か"})) == 0 {
			b.Fatal("no completion")
		}
	}
}
