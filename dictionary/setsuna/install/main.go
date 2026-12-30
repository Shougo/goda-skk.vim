// Install downloads what dictionary/setsuna runs (see |goda-skk-setsuna|) to
// where setsuna.New finds it, each file checked by its SHA-256:
//
//	go run github.com/Shougo/goda-skk.vim/dictionary/setsuna/install@latest
//
// The engine (MIT) is that of the release of Setsuna IME
// (https://github.com/esehehelp/setsuna-ime) for Linux and MS-Windows on
// x86-64. For another system, or to run one that you built yourself, build it
// ("cargo build --release -p setsuna-engine"), copy it there, and download
// the models only:
//
//	go run github.com/Shougo/goda-skk.vim/dictionary/setsuna/install@latest -models
//
// The models are Diphylleia-v1.1-flash and Primula-v1.1-small (Apache-2.0)
// and the analyzer of setsuna-ime-dict (CC BY-SA 4.0) of esehe on Hugging
// Face (https://huggingface.co/esehe), 47 MB.
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"runtime"

	"github.com/Shougo/goda-skk.vim/dictionary/internal/download"
	"github.com/Shougo/goda-skk.vim/dictionary/internal/model"
)

// release is an archive of a release of Setsuna IME.
type release struct {
	url, sum string
	// engine is the path of setsuna-engine in it, and engineSum its SHA-256.
	engine, engineSum string
}

const releases = "https://github.com/esehehelp/setsuna-ime/releases/download/v0.4.1/"

// engines are the releases by GOOS/GOARCH.
var engines = map[string]release{
	"linux/amd64": {
		url:       releases + "setsuna-ime-0.4.1-linux-x86_64.tar.gz",
		sum:       "63c13ec40ec3bcc43f098b822e848f5596fc57dd518e888bdc293aa41768a07d",
		engine:    "setsuna-ime-0.4.1-linux-x86_64/module/setsuna-engine",
		engineSum: "a9dcc17968c48fde05100ea46ceb22b5fd43e8b37ca8df654b473fe4e9b9925f",
	},
	"windows/amd64": {
		url:       releases + "setsuna-ime-0.4.1-windows-x64.zip",
		sum:       "733e571bfaf45b1ac25cc146b7c9a22ae881d9122fd34a5a2ae8dc36483cf475",
		engine:    "setsuna-ime-0.4.1-windows-x64/setsuna-engine.exe",
		engineSum: "b90ad0e543dc2e5ac6afe2c20ef5dcd76feaed86330f89b4acec7db3d821fcea",
	},
}

// file is a file of a model on Hugging Face.
type file struct {
	repository, revision, path, sum string
	// directory is where it goes, when path has none.
	directory string
}

const (
	diphylleia = "Diphylleia-v1.1-flash"
	primula    = "Primula-v1.1-small"
	analyzer   = "nid-ma-v2-600k-tb-packed"
)

// files are those of the models, pinned by crates/tsf/models.json of Setsuna
// IME.
var files = []file{
	{diphylleia, "aa1731051c93a7e09e7b607a5a4601ebead86936", diphylleia + ".manifest.json", "61e102bd2f3b46f0a4a0e8a139f00654477cfbe6e75eb68624836a28ccf10ff4", diphylleia},
	{diphylleia, "aa1731051c93a7e09e7b607a5a4601ebead86936", diphylleia + ".encoder.safetensors", "ed86884a348da74399112c7cbaa91323ca7aa246df10ab8a3bc95e00fe219094", diphylleia},
	{diphylleia, "aa1731051c93a7e09e7b607a5a4601ebead86936", diphylleia + ".ar_step.safetensors", "05502ea539838948b632ccaf6896f8b933c3be9b7c39c3ed0a24cfd569b927d7", diphylleia},
	{diphylleia, "aa1731051c93a7e09e7b607a5a4601ebead86936", diphylleia + ".vocab.hex.tsv", "5a15c688b99120c68e72d7cb47f056ca0a82081a1a25ff0649d8bf873f895072", diphylleia},
	{diphylleia, "aa1731051c93a7e09e7b607a5a4601ebead86936", "config.json", "77e769be52fef61c8b4d2f09a35069106f3f141b0a7ac918af6abe3ac8799c1b", diphylleia},
	{primula, "dbb9eba030595d020800cbf339e3c6bfd15d7bd0", primula + ".manifest.json", "29f9c2078e2bf9df9fac020c7bf99bffb133588427de829b5559051af2ea206e", primula},
	{primula, "dbb9eba030595d020800cbf339e3c6bfd15d7bd0", primula + ".reranker.safetensors", "d619b6e9357f1e8d008f26e7d2f3d5086fbc87b3caa49b0fca325ba356f1b01a", primula},
	{primula, "dbb9eba030595d020800cbf339e3c6bfd15d7bd0", primula + ".vocab.hex.tsv", "4885b6d220da45fbfd0538ca18a2291e7ea5c46f0ce7b7f8a4f90441a10899a7", primula},
	{primula, "dbb9eba030595d020800cbf339e3c6bfd15d7bd0", "config.json", "f05dd1bb9468a23f4396ffc70cb6e1737de38cdfe52c7c44477f358b2b3c65b8", primula},
	{"setsuna-ime-dict", "a211a4a57a589eb3ef1404a4a4863c755702f1e3", analyzer + "/analyzer.manifest.json", "fd6268dbda447edfa20ef49274a1b82f161f6e8c5ab6341115a4ef9e1a2f1dc1", ""},
	{"setsuna-ime-dict", "a211a4a57a589eb3ef1404a4a4863c755702f1e3", analyzer + "/system.dic.zst", "b64e2ff1e4b2e894c260704c103444b0d57b43a829b8380311b2afd8e5d92f39", ""},
}

func main() {
	log.SetFlags(0)
	models := flag.Bool("models", false, "download the models only, not the engine")
	flag.Parse()
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	dir, err := model.DataDirectory("setsuna")
	if err != nil {
		log.Fatal(err)
	}
	for _, f := range files {
		url := "https://huggingface.co/esehe/" + f.repository + "/resolve/" + f.revision + "/" + f.path
		if err := download.File(filepath.Join(dir, f.directory, filepath.FromSlash(f.path)), url, f.sum); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Println("The models are in", dir)
	if *models {
		return
	}
	system := runtime.GOOS + "/" + runtime.GOARCH
	r, ok := engines[system]
	if !ok {
		log.Fatalf("Setsuna IME has no release for %s: build setsuna-engine (cargo build --release -p setsuna-engine in https://github.com/esehehelp/setsuna-ime) and copy it to %s", system, dir)
	}
	engine := filepath.Join(dir, path.Base(r.engine))
	if err := install(engine, r); err != nil {
		log.Fatal(err)
	}
	fmt.Println("The engine is", engine)
}

// install makes engine that of r, unless it is already.
func install(engine string, r release) error {
	if download.Is(engine, r.engineSum) {
		return nil
	}
	archive := filepath.Join(filepath.Dir(engine), path.Base(r.url))
	if err := download.File(archive, r.url, r.sum); err != nil {
		return err
	}
	defer os.Remove(archive)
	part := engine + ".part"
	defer os.Remove(part)
	if err := extract(part, archive, r.engine); err != nil {
		return fmt.Errorf("%s: %w", archive, err)
	}
	if !download.Is(part, r.engineSum) {
		return fmt.Errorf("the SHA-256 of %s in %s is not %s", r.engine, r.url, r.engineSum)
	}
	// MS-Windows does not replace a program that runs, but renames it.
	if runtime.GOOS == "windows" {
		old := engine + ".old"
		os.Remove(old)
		if err := os.Rename(engine, old); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		defer os.Remove(old)
	}
	return os.Rename(part, engine)
}

// extract writes the file name of archive, a .zip or a .tar.gz, to path.
func extract(path, archive, name string) error {
	if filepath.Ext(archive) == ".zip" {
		z, err := zip.OpenReader(archive)
		if err != nil {
			return err
		}
		defer z.Close()
		f, err := z.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		return write(path, f)
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	g, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	t := tar.NewReader(g)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("no %s", name)
		}
		if err != nil {
			return err
		}
		if h.Name == name {
			return write(path, t)
		}
	}
}

// write makes path a program, r.
func write(path string, r io.Reader) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Close())
}
