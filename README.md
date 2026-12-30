# goda-skk.vim

SKK input method for Vim and Neovim, built on
[goda.vim](https://github.com/Shougo/goda.vim). The successor of
[skkeleton](https://github.com/vim-skk/skkeleton): the same way of typing,
with the input method written in Go and configured in Go — a small program
you own.

Conversion with okurigana, registering words, the user dictionary and
dictionary files, kakuteiUndo, insert mode, the command line and terminal jobs
work; the highlight of the pre-edit and the state popup
(skkeleton-henkan-highlight and skkeleton-state-popup) are built in, and
[goda-cmp.vim](https://github.com/Shougo/goda-cmp.vim) completes readings (the
sources `cmp/source/skk` and `cmp/source/skkokuri`, the ddc.vim sources of
skkeleton). Besides dictionary files (in the SKK format or the TSV of Mozc,
read again when they change if asked), an SKK server (`dictionary/skkserv`),
Google Japanese Input (`dictionary/google`), the neural kana-kanji
conversion of [karukan](https://github.com/togatoga/karukan)
(`dictionary/karukan`), sweet-server of
[Sweet IME](https://github.com/frost-1256/sweet-ime) (`dictionary/sweet`),
other servers with their API, whatever the model (`dictionary/convserver`;
`tools/mitsume-server.sh` installs one for
[Mitsume](https://github.com/sizumita/mitsume-engine)), and llama-server of
[llama.cpp](https://github.com/ggml-org/llama.cpp) with a model of kana-kanji
conversion in a GGUF file (`dictionary/llama`), or the same model without a
server (`dictionary/gollama`), and the engine of
[Setsuna IME](https://github.com/esehehelp/setsuna-ime), without a server too
(`dictionary/setsuna`), can be dictionaries. Statistics of Wikipedia
(`dictionary/stats`) tell homophones apart by the text before them, without a
server.

Before 1.0.0, a change that breaks extensions or configurations is made only
in a minor version and said in its release.

The author's configuration of goda-cmp.vim completes with them:
[goda-cmp/main.go](https://github.com/Shougo/shougo-s-github/blob/master/vim/rc/goda-cmp/main.go)
and [goda-skk.vim](https://github.com/Shougo/shougo-s-github/blob/master/vim/rc/goda-skk.vim).

## Try it

You need Go 1.26 or newer, Vim 9.1 or newer (with `+job +channel +popupwin`)
or Neovim 0.11 or newer, and an SKK dictionary (SKK-JISYO.L, say). Install
`Shougo/goda.vim` (0.20.0 or newer) and `Shougo/goda-skk.vim` with your plugin
manager, then create your configuration, a Go module of your own (keep it in
your dotfiles), with its `main.go` (below):

```sh
mkdir -p ~/.vim/goda-skk && cd ~/.vim/goda-skk        # Neovim: ~/.config/nvim/goda-skk
go mod init goda-skk-config
go get github.com/Shougo/goda-skk.vim@latest
go mod tidy
```

The configuration, `main.go`:

```go
package main

import "github.com/Shougo/goda-skk.vim/engine"

func main() {
	engine.Main(engine.Config{
		Dictionaries: []engine.Dictionary{
			engine.NewJisyo("~/.skk/SKK-JISYO.L", ""),
		},
		EggLikeNewline: true,
	})
}
```

Add to your vimrc / init.vim:

```vim
map! <C-j> <Plug>(goda-skk-enable)
tmap <C-j> <Plug>(goda-skk-enable)
```

Then build it once (and after every change of the configuration):

```vim
:call goda#rebuild('skk')
```

In insert mode, <C-j> and type: `Kanji<Space>` gives ▼漢字, <C-j> confirms.
If nothing happens, `:echo goda#log()` shows what the plugin said.

Everything else is in `:help goda_skk` ([doc/goda_skk.txt](doc/goda_skk.txt)).

## With goda-pm.vim

With [goda-pm.vim](https://github.com/Shougo/goda-pm.vim), the build uses
the plugins installed (`g:goda#workspace` of goda.vim): after an update,
it is built again, with no `go get -u`: by the installer of goda-pm-ext
(0.2.1 or later) at once if goda-skk is loaded, or when it starts next (its
sources are newer). No `hook_post_update` is needed:

```toml
[[plugins]]
repo = 'Shougo/goda.vim'

[[plugins]]
repo = 'Shougo/goda-skk.vim'
depends = 'goda.vim'
```

## Tests

```sh
go test ./...        # unit tests; also real Vim and Neovim if present
go test -short ./... # unit tests only
```

## Credits

goda-skk.vim is a port of [skkeleton](https://github.com/vim-skk/skkeleton)
by kuuote: its kana tables and much of its logic come from skkeleton, under
the zlib license (see [NOTICE](NOTICE)). Thanks!

## License

MIT; see [LICENSE](LICENSE). The parts from skkeleton: zlib, see
[NOTICE](NOTICE).
