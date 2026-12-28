#!/bin/sh
# Builds llama-server of llama.cpp (see |goda-skk-llama|), downloads a model
# of kana-kanji conversion, and starts the server with it as a user service
# of systemd, or restarts it: run it again to update llama.cpp, or with
# --model to change the model only, without a build.
#
#	sh tools/llama-server.sh --uninstall
#	sh tools/llama-server.sh [--port PORT] [--model MODEL] [directory]
#
# The llama.cpp repository is cloned into the directory, or pulled there
# (default ~/.cache/goda-skk/llama.cpp). It needs git, cmake, a C/C++
# compiler and curl, and is built for this CPU. Set LLAMA_SERVER to the
# path of a llama-server already installed to use that one: nothing is
# built then.
#
# MODEL is zenz-v3.1-small (the default), zenz-v3.2-small, nagamochi-v1
# (nagamochi-v1-stage2) or the path of a GGUF file; without --model the one
# in use is kept. The models are of Miwa-Keita on Hugging Face, 74 to 79 MB
# each, checked by their SHA-256: zenz is under CC BY-SA 4.0, nagamochi
# under Apache-2.0 and its tokenizer under CC BY-SA 4.0.
#
# llama-server and the models go in ~/.local/share/goda-skk/llama. The
# service, goda-skk-llama, listens on 127.0.0.1:PORT (default 8080, that of
# llama.DefaultURL): its unit is written again each time. Without systemd
# (macOS), it only installs, and tells the command to start.
set -eu

usage() {
	echo "usage: $0 [--port PORT]" \
		"[--model zenz-v3.1-small|zenz-v3.2-small|nagamochi-v1|FILE]" \
		"[directory]" >&2
	echo "       $0 --uninstall" >&2
	exit 2
}
port=
model=
uninstall=
while [ $# -gt 0 ]; do
	case $1 in
	-p | --port)
		[ $# -ge 2 ] || usage
		port=$2
		shift 2
		;;
	--port=*)
		port=${1#--port=}
		shift
		;;
	-m | --model)
		[ $# -ge 2 ] || usage
		model=$2
		shift 2
		;;
	--model=*)
		model=${1#--model=}
		shift
		;;
	--uninstall)
		uninstall=1
		shift
		;;
	-*) usage ;;
	*) break ;;
	esac
done
[ $# -le 1 ] || usage
case $port in
'' | *[!0-9]*) [ -z "$port" ] || usage ;;
esac

src=${1:-${XDG_CACHE_HOME:-$HOME/.cache}/goda-skk/llama.cpp}
data=${XDG_DATA_HOME:-$HOME/.local/share}/goda-skk/llama
name=goda-skk-llama
unit=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/$name.service

# --uninstall: stop the service and remove the unit and the binary; the
# source and the models stay.
if [ -n "$uninstall" ]; then
	[ -z "$port$model" ] || usage
	if command -v systemctl >/dev/null 2>&1 && [ -f "$unit" ]; then
		systemctl --user disable -q --now $name || true
		rm -f "$unit"
		systemctl --user daemon-reload || true
		systemctl --user reset-failed $name 2>/dev/null || true
		echo "Stopped the user service $name and removed $unit."
	fi
	if [ -e "$data/llama-server" ]; then
		rm -f "$data/llama-server"
		echo "Removed $data/llama-server."
	fi
	echo "Kept $src and the models in $data: remove them if you want."
	exit 0
fi

mkdir -p "$data"

# The model first: a wrong name is told before the build. The file "model"
# has the path of the one in use.
told=$model
if [ -z "$model" ]; then
	model=$(cat "$data/model" 2>/dev/null || true)
	[ -n "$model" ] && [ -f "$model" ] || model=zenz-v3.1-small
fi
hf=https://huggingface.co/Miwa-Keita
url=
case $model in
zenz-v3.1-small)
	url=$hf/zenz-v3.1-small-gguf/resolve/ddf6e44b2e05ab7ea9a3e31559c5e7948761365c/ggml-model-Q5_K_M.gguf
	sum=4de930c06bef8c263aa1aa40684af206db4ce1b96375b3b8ed0ea508e0b14f6c
	;;
zenz-v3.2-small)
	url=$hf/zenz-v3.2-small-gguf/resolve/ef3e66e3665fe6a19598e6578e9b88a994b647fd/ggml-model-Q5_K_M.gguf
	sum=29c223d4c23327b80fd13ebb5ab2555057a46317997d5da391584ffbef0db673
	;;
nagamochi-v1)
	url=$hf/nagamochi-v1-stage2-gguf/resolve/f8c94fb3efe4915b21dddf8bdeafd3a27682d8d4/model-Q5_K_M.gguf
	sum=bac5d6a0e9dd3a110c51b242eb9239f278e1bf8a5747a8611de8b0af9743c05c
	;;
*)
	if [ ! -f "$model" ]; then
		echo "No model named $model, nor such a file." >&2
		usage
	fi
	file=$(cd "$(dirname "$model")" && pwd)/$(basename "$model")
	;;
esac

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum <"$1" | cut -d ' ' -f 1
	else
		shasum -a 256 <"$1" | cut -d ' ' -f 1
	fi
}
if [ -n "$url" ]; then
	file=$data/$model.gguf
	if [ -f "$file" ] && [ "$(sha256 "$file")" = "$sum" ]; then
		echo "Kept the model $model."
	else
		echo "Downloading $model..."
		part=$file.part-$$
		trap 'rm -f "$part"' EXIT
		curl -fL --progress-bar --proto =https -o "$part" "$url"
		if [ "$(sha256 "$part")" != "$sum" ]; then
			echo "The SHA-256 of $url is not $sum." >&2
			exit 1
		fi
		mv -f "$part" "$file"
	fi
fi

bin=${LLAMA_SERVER:-$data/llama-server}
if [ -z "${LLAMA_SERVER:-}" ] && [ -n "$told" ] && [ $# -eq 0 ] && [ -x "$bin" ]; then
	echo "Kept $bin: run $0 without --model to update it."
elif [ -z "${LLAMA_SERVER:-}" ]; then
	if [ -d "$src/.git" ]; then
		echo "Updating $src..."
		git -C "$src" pull --ff-only -q
	else
		echo "Cloning llama.cpp into $src..."
		mkdir -p "$(dirname "$src")"
		git clone --depth 1 https://github.com/ggml-org/llama.cpp "$src"
	fi
	echo "Building llama-server (a few minutes the first time)..."
	jobs=$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 2)
	# One binary, without the chat page and HTTPS.
	cmake -S "$src" -B "$src/build" -DCMAKE_BUILD_TYPE=Release \
		-DBUILD_SHARED_LIBS=OFF -DLLAMA_BUILD_TESTS=OFF \
		-DLLAMA_BUILD_EXAMPLES=OFF -DLLAMA_BUILD_UI=OFF \
		-DLLAMA_USE_PREBUILT_UI=OFF -DLLAMA_OPENSSL=OFF
	cmake --build "$src/build" --config Release \
		--target llama-server -j "$jobs"
	# Not over the one running ("Text file busy").
	install -m 755 "$src/build/bin/llama-server" "$bin.new"
	mv -f "$bin.new" "$bin"
	echo "Installed $bin."
elif [ ! -x "$bin" ]; then
	echo "LLAMA_SERVER: $bin is not a program." >&2
	exit 1
fi

# One request at a time, of a line; no copies of the texts of before, which
# llama-server keeps by default, up to 8 GB; nor are they told (--no-slots), and
# no web page may ask it (--cors-origins localhost).
set -- --model "$file" --host 127.0.0.1 --port "${port:-8080}" \
	--parallel 1 --ctx-size 1024 --cache-ram 0 --ctx-checkpoints 2 \
	--no-slots --no-webui --cors-origins localhost --log-verbosity 2
# The GGUF files of zenz name a pre-tokenizer that llama.cpp does not know,
# and a wrong token of the end.
if head -c 1000000 "$file" | LC_ALL=C grep -a -q gpt2-small-japanese-char; then
	set -- "$@" --override-kv \
		tokenizer.ggml.pre=str:default,tokenizer.ggml.eos_token_id=int:3
fi

if ! command -v systemctl >/dev/null 2>&1; then
	echo "$file" >"$data/model"
	echo "No systemd: start it yourself:"
	printf '\t"%s"' "$bin"
	printf ' "%s"' "$@"
	echo
	exit 0
fi
mkdir -p "$(dirname "$unit")"
{
	cat <<EOF
[Unit]
Description=llama-server for goda-skk.vim (kana-kanji conversion)

[Service]
EOF
	# "%" begins a specifier in a unit, and "$" a variable.
	{
		printf 'ExecStart="%s"' "$bin"
		printf ' "%s"' "$@"
		echo
	} | sed 's/%/%%/g; s/[$]/$$/g'
	cat <<EOF
Restart=on-failure

[Install]
WantedBy=default.target
EOF
} >"$unit"
echo "Wrote $unit."
# A unit made before is enabled too, and one that failed too often
# (start-limit-hit) starts again.
systemctl --user daemon-reload
systemctl --user enable -q $name
systemctl --user reset-failed $name 2>/dev/null || true
systemctl --user restart $name
# It answers once the model is read (another server on the port may answer
# too, but ours is not active then).
n=0
while sleep 1; do
	if systemctl --user is-active -q $name &&
		curl -fs -o /dev/null "http://127.0.0.1:${port:-8080}/health"; then
		break
	fi
	n=$((n + 1))
	if [ $n -ge 20 ]; then
		journalctl --user -u $name -n 10 --no-pager >&2 || true
		echo "llama-server did not start: is its port" \
			"(${port:-8080}) used by another server?" >&2
		exit 1
	fi
done
echo "$file" >"$data/model"
echo "Started the user service $name with $(basename "$file")."
echo "Its log: journalctl --user -u $name"
