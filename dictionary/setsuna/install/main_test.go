package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Shougo/goda-skk.vim/dictionary/setsuna"
)

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestInstall(t *testing.T) {
	const name = "a/module/setsuna-engine"
	program := []byte("program")
	var tgz, zipped bytes.Buffer
	g := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(g)
	zw := zip.NewWriter(&zipped)
	for _, n := range []string{"a/setsuna-engine", name} {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o755, Size: int64(len(program))})
		w, _ := zw.Create(n)
		b := program
		if n != name {
			b = []byte("another")
		}
		tw.Write(b)
		w.Write(b)
	}
	tw.Close()
	g.Close()
	zw.Close()
	files := map[string][]byte{"/x.tar.gz": tgz.Bytes(), "/x.zip": zipped.Bytes()}
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.Write(files[r.URL.Path])
	}))
	defer srv.Close()
	for path, b := range files {
		engine := filepath.Join(t.TempDir(), "setsuna-engine")
		if err := os.WriteFile(engine, []byte("old"), 0o755); err != nil {
			t.Fatal(err)
		}
		r := release{srv.URL + path, sum(b), name, sum(program)}
		for _, bad := range []release{{r.url, r.sum, "none", r.engineSum}, {r.url, r.sum, r.engine, "00"}, {r.url, "00", r.engine, r.engineSum}} {
			if err := install(engine, bad); err == nil {
				t.Errorf("%v: no error", bad)
			}
			if got, _ := os.ReadFile(engine); string(got) != "old" {
				t.Errorf("%v: %q", bad, got)
			}
		}
		asked = 0
		for range 2 { // the second time, it is there
			if err := install(engine, r); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := os.ReadFile(engine); string(got) != "program" || err != nil || asked != 1 {
			t.Errorf("%s: %q %v, asked %d times", path, got, err, asked)
		}
		if fs, _ := os.ReadDir(filepath.Dir(engine)); len(fs) != 1 {
			t.Errorf("files left: %v", fs)
		}
	}
}

// The defaults of the dictionary are files that are downloaded.
func TestFiles(t *testing.T) {
	there := map[string]bool{}
	for _, f := range files {
		there[filepath.ToSlash(filepath.Join(f.directory, f.path))] = true
	}
	for _, m := range []string{setsuna.DefaultModel, setsuna.DefaultReranker, setsuna.DefaultAnalyzer} {
		if !there[m] {
			t.Errorf("no %s in %v", m, there)
		}
	}
}
