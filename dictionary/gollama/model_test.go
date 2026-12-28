package gollama

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestModelFS(t *testing.T) {
	str := func(key, value string) []byte {
		return append(append(ggufString(key), 8, 0, 0, 0), ggufString(value)...)
	}
	eos := func(id byte) []byte {
		return append(ggufString("tokenizer.ggml.eos_token_id"), 4, 0, 0, 0, id, 0, 0, 0)
	}
	file := func(parts ...[]byte) []byte { return append([]byte("GGUF"), bytes.Join(parts, nil)...) }
	zenz := file(str("tokenizer.ggml.pre", "gpt2-small-japanese-char"), eos(2), []byte("weights"))
	other := file(str("tokenizer.ggml.pre", "default"), eos(2), []byte("weights"))
	for _, tc := range []struct{ content, want []byte }{
		{zenz, file(str("tokenizer.ggml.xxx", "gpt2-small-japanese-char"), eos(3), []byte("weights"))},
		{other, other},
	} {
		path := filepath.Join(t.TempDir(), "model")
		if err := os.WriteFile(path, tc.content, 0o600); err != nil {
			t.Fatal(err)
		}
		fsys, err := openModel(path)
		if err != nil {
			t.Fatal(err)
		}
		if info, err := fsys.Stat(guestPath); err != nil || info.Size() != int64(len(tc.want)) {
			t.Errorf("stat: %v %v", info, err)
		}
		// Whatever the parts it is read in.
		for size := 1; size <= len(tc.want); size++ {
			f, err := fsys.OpenFile(guestPath, os.O_RDONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			var got, at []byte
			for b := make([]byte, size); ; {
				n, err := f.Read(b)
				got = append(got, b[:n]...)
				if err == io.EOF {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				n, _ = f.ReadAt(b, int64(len(at)))
				at = append(at, b[:n]...)
			}
			f.Close()
			if !bytes.Equal(got, tc.want) || !bytes.Equal(at, tc.want) {
				t.Fatalf("read by %d: %q, at %q, want %q", size, got, at, tc.want)
			}
		}
		if _, err := fsys.OpenFile(path, os.O_RDONLY, 0); err == nil {
			t.Error("another file is seen")
		}
	}
}
