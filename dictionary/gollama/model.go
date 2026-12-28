package gollama

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"

	llama "github.com/goccy/go-llama"
	"github.com/goccy/llamawasm2go/base"
)

// guestPath is the only file that the model sees: the GGUF file.
const guestPath = "/model.gguf"

// modelFS is the file system of go-llama: the model alone, read only.
type modelFS struct {
	llama.FS // empty
	path     string
	// patches are the bytes read instead of those of the file, by offset.
	patches map[int64][]byte
}

func openModel(path string) (*modelFS, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, headLength))
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(head, []byte("GGUF")) {
		return nil, &fs.PathError{Op: "read", Path: path, Err: errors.New("not a GGUF file")}
	}
	return &modelFS{FS: base.NewMemFS(), path: path, patches: patches(head)}, nil
}

// headLength is enough for the metadata of a GGUF file of zenz.
const headLength = 1 << 20

// patches are the changes that the GGUF files of zenz need: they name a
// pre-tokenizer that llama.cpp does not know, and <s> as the token of the
// end instead of </s>. The key of the first is made another one, of the same
// length, as llama.cpp uses "default" without it.
func patches(head []byte) map[int64][]byte {
	const pre, eos = "tokenizer.ggml.pre", "tokenizer.ggml.eos_token_id"
	i := bytes.Index(head, append(ggufString(pre), append([]byte{8, 0, 0, 0}, ggufString("gpt2-small-japanese-char")...)...))
	if i < 0 {
		return nil
	}
	p := map[int64][]byte{int64(i + 8): []byte(strings.Replace(pre, "pre", "xxx", 1))}
	// A key of type 4, uint32.
	key := append(ggufString(eos), 4, 0, 0, 0)
	if i := bytes.Index(head, key); i >= 0 {
		p[int64(i+len(key))] = []byte{3, 0, 0, 0}
	}
	return p
}

// ggufString is s as in a GGUF file: its length and it.
func ggufString(s string) []byte {
	return append(binary.LittleEndian.AppendUint64(nil, uint64(len(s))), s...)
}

func (m *modelFS) is(name string) bool {
	return strings.TrimPrefix(name, "/") == strings.TrimPrefix(guestPath, "/")
}

func (m *modelFS) OpenFile(name string, flag int, perm os.FileMode) (base.File, error) {
	if !m.is(name) {
		return m.FS.OpenFile(name, flag, perm)
	}
	f, err := os.Open(m.path)
	if err != nil {
		return nil, err
	}
	return &modelFile{File: f, patches: m.patches}, nil
}

func (m *modelFS) Stat(name string) (os.FileInfo, error) {
	if !m.is(name) {
		return m.FS.Stat(name)
	}
	return os.Stat(m.path)
}

func (m *modelFS) Lstat(name string) (os.FileInfo, error) { return m.Stat(name) }

// modelFile is the GGUF file with the patches.
type modelFile struct {
	*os.File
	patches map[int64][]byte
}

func (f *modelFile) Read(p []byte) (int, error) {
	at, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	n, err := f.File.Read(p)
	f.patch(p[:n], at)
	return n, err
}

func (f *modelFile) ReadAt(p []byte, at int64) (int, error) {
	n, err := f.File.ReadAt(p, at)
	f.patch(p[:n], at)
	return n, err
}

// patch changes p, read at at.
func (f *modelFile) patch(p []byte, at int64) {
	end := at + int64(len(p))
	for start, b := range f.patches {
		from, to := max(at, start), min(end, start+int64(len(b)))
		if from < to {
			copy(p[from-at:to-at], b[from-start:to-start])
		}
	}
}
