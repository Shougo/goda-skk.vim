#!/bin/sh
# Makes zenz-v3.2 of azooKey ready for karukan-server (see
# |goda-skk-zenz|): its GGUF with the pre-tokenizer "default", which
# llama.cpp knows, and the tokenizer.json karukan wants beside it.
#
#	sh tools/zenz-model.sh [small|xsmall] [directory]
#
# The directory is ~/.local/share/zenz-v3.2-{small,xsmall} by default. It
# needs curl and python3 (with venv): the Python packages gguf and
# tokenizers are installed in a temporary directory, removed after.
set -eu

variant=${1:-small}
case $variant in
small | xsmall) ;;
*)
	echo "usage: $0 [small|xsmall] [directory]" >&2
	exit 2
	;;
esac
name=zenz-v3.2-$variant
dir=${2:-${XDG_DATA_HOME:-$HOME/.local/share}/$name}
hf=https://huggingface.co/Miwa-Keita

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

echo "Downloading $name..."
curl -fsSL -o "$tmp/model.gguf" "$hf/$name-gguf/resolve/main/ggml-model-Q5_K_M.gguf"
curl -fsSL -o "$tmp/vocab.json" "$hf/$name/resolve/main/vocab.json"
curl -fsSL -o "$tmp/merges.txt" "$hf/$name/resolve/main/merges.txt"

echo "Installing gguf and tokenizers in $tmp..."
python3 -m venv "$tmp/venv"
# tokenizers 1.0 has no BPE.from_file, which makes tokenizer.json below.
PIP_DISABLE_PIP_VERSION_CHECK=1 "$tmp/venv/bin/pip" install -q \
	gguf "tokenizers<1"

mkdir -p "$dir"
"$tmp/venv/bin/gguf-new-metadata" --pre-tokenizer default --force \
	"$tmp/model.gguf" "$dir/$name.gguf" >"$tmp/log" 2>&1 || {
	cat "$tmp/log" >&2
	exit 1
}
"$tmp/venv/bin/python3" - "$tmp/vocab.json" "$tmp/merges.txt" "$dir/tokenizer.json" <<'PY'
import sys
from tokenizers import Tokenizer, models, pre_tokenizers, decoders
vocab, merges, out = sys.argv[1:]
t = Tokenizer(models.BPE.from_file(vocab, merges))
t.pre_tokenizer = pre_tokenizers.ByteLevel(add_prefix_space=False)
t.decoder = decoders.ByteLevel()
t.add_special_tokens(["<s>", "</s>", "[PAD]", "[UNK]"])
t.save(out)
PY

cat <<EOF
Made $dir/$name.gguf and $dir/tokenizer.json.
Add this to the [models] table of ~/.config/karukan-im/config.toml:

	"$name" = "$dir/$name.gguf"

and restart karukan-server (as a user service of systemd:
"systemctl --user restart karukan-server").

Then give "$name" as Model of karukan.Params.
EOF
