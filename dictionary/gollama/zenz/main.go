// Zenz downloads the model of dictionary/gollama (see |goda-skk-gollama|),
// zenz-v3.1-small of Miwa-Keita (https://huggingface.co/Miwa-Keita, CC BY-SA
// 4.0), 74 MB, checked by its SHA-256, to where gollama.New finds it:
//
//	go run github.com/Shougo/goda-skk.vim/dictionary/gollama/zenz@latest
//
// tools/llama-server.sh downloads the same file.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/Shougo/goda-skk.vim/dictionary/internal/model"
)

const (
	url = "https://huggingface.co/Miwa-Keita/zenz-v3.1-small-gguf/resolve/ddf6e44b2e05ab7ea9a3e31559c5e7948761365c/ggml-model-Q5_K_M.gguf"
	sum = "4de930c06bef8c263aa1aa40684af206db4ce1b96375b3b8ed0ea508e0b14f6c"
)

func main() {
	log.SetFlags(0)
	path, err := model.Path("")
	if err != nil {
		log.Fatal(err)
	}
	if err := download(path, url, sum); err != nil {
		log.Fatal(err)
	}
	fmt.Println("The model is", path)
}

// download makes path the file at url, whose SHA-256 is sum, unless it is
// already.
func download(path, url, sum string) error {
	if f, err := os.Open(path); err == nil {
		h := sha256.New()
		_, err := io.Copy(h, f)
		f.Close()
		if err == nil && hex.EncodeToString(h.Sum(nil)) == sum {
			return nil
		}
	}
	fmt.Println("Downloading", url)
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	part, err := os.CreateTemp(filepath.Dir(path), ".part-*")
	if err != nil {
		return err
	}
	defer os.Remove(part.Name())
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(part, h), resp.Body)
	if cerr := part.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("the SHA-256 of %s is %s, not %s", url, got, sum)
	}
	if err := os.Chmod(part.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(part.Name(), path)
}
