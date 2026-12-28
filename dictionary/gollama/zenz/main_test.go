package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDownload(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path != "/model" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("GGUF"))
	}))
	defer srv.Close()
	b := sha256.Sum256([]byte("GGUF"))
	sum := hex.EncodeToString(b[:])
	dir := filepath.Join(t.TempDir(), "a", "b")
	path := filepath.Join(dir, "model.gguf")
	for _, bad := range [][2]string{{"/none", sum}, {"/model", "00"}} {
		if err := download(path, srv.URL+bad[0], bad[1]); err == nil {
			t.Errorf("%s: no error", bad)
		}
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s: a file", bad)
		}
	}
	asked = 0
	for range 2 { // the second time, it is there
		if err := download(path, srv.URL+"/model", sum); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(path); string(got) != "GGUF" || err != nil || asked != 1 {
		t.Errorf("%q %v, asked %d times", got, err, asked)
	}
	if fs, _ := os.ReadDir(dir); len(fs) != 1 {
		t.Errorf("files left: %v", fs)
	}
}
