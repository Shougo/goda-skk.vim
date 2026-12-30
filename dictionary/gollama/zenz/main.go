// Zenz downloads the model of dictionary/gollama (see |goda-skk-gollama|),
// zenz-v3.1-small of Miwa-Keita (https://huggingface.co/Miwa-Keita, CC BY-SA
// 4.0), 74 MB, checked by its SHA-256, to where gollama.New finds it:
//
//	go run github.com/Shougo/goda-skk.vim/dictionary/gollama/zenz@latest
//
// tools/llama-server.sh downloads the same file.
package main

import (
	"fmt"
	"log"

	"github.com/Shougo/goda-skk.vim/dictionary/internal/download"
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
	if err := download.File(path, url, sum); err != nil {
		log.Fatal(err)
	}
	fmt.Println("The model is", path)
}
