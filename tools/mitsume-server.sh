#!/bin/sh
# Builds mitsume-server (tools/mitsume-server, see |goda-skk-mitsume|),
# downloads the medium model of Mitsume v1, and starts the server with it as
# a user service of systemd, or restarts it: run it again after an update of
# goda-skk.vim.
#
#	sh tools/mitsume-server.sh --uninstall
#	sh tools/mitsume-server.sh [--port PORT] [--threads THREADS]
#
# The engine, mitsume-engine (https://github.com/sizumita/mitsume-engine,
# Apache-2.0), is cloned into ~/.cache/goda-skk/mitsume-engine at the commit
# below, which score_texts.patch is for. It needs git, Rust, cmake, a C++
# compiler and curl, and is built for this CPU.
#
# The model is sizumita/mitsume-v1-medium on Hugging Face (Apache-2.0, 610
# MB), checked by its SHA-256. The server takes about 600 MB of memory. Both
# go in ~/.local/share/goda-skk/mitsume.
#
# The service, goda-skk-mitsume, listens on 127.0.0.1:PORT (default 3100),
# and runs the model on THREADS threads (default 4, or one less than the CPUs
# when there are 4 or fewer): its unit is written again each time. Without
# systemd (macOS), it only installs, and tells the command to start.
set -eu

commit=2eb502377e1b4fcb04fdd3fa20f801dca2b86772
revision=45bda2ec1a10bc71b407940744a03b692f7b5fe8

usage() {
	echo "usage: $0 [--port PORT] [--threads THREADS]" >&2
	echo "       $0 --uninstall" >&2
	exit 2
}
port=3100
threads=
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
	--threads)
		[ $# -ge 2 ] || usage
		threads=$2
		shift 2
		;;
	--threads=*)
		threads=${1#--threads=}
		shift
		;;
	--uninstall)
		uninstall=1
		shift
		;;
	*) usage ;;
	esac
done
case $port in
'' | *[!0-9]*) usage ;;
esac
case $threads in
*[!0-9]*) usage ;;
esac

src=${XDG_CACHE_HOME:-$HOME/.cache}/goda-skk/mitsume-engine
data=${XDG_DATA_HOME:-$HOME/.local/share}/goda-skk/mitsume
bin=$data/mitsume-server
name=goda-skk-mitsume
unit=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/$name.service

# --uninstall: stop the service and remove the unit and the binary; the
# source and the model stay.
if [ -n "$uninstall" ]; then
	if command -v systemctl >/dev/null 2>&1 && [ -f "$unit" ]; then
		systemctl --user disable -q --now $name || true
		rm -f "$unit"
		systemctl --user daemon-reload || true
		systemctl --user reset-failed $name 2>/dev/null || true
		echo "Stopped the user service $name and removed $unit."
	fi
	if [ -e "$bin" ]; then
		rm -f "$bin"
		echo "Removed $bin."
	fi
	echo "Kept $src and the model in $data: remove them if you want."
	exit 0
fi

here=$(cd "$(dirname "$0")" && pwd)/mitsume-server
for c in git cargo cmake curl; do
	command -v $c >/dev/null 2>&1 || {
		echo "It needs $c." >&2
		exit 1
	}
done

# The engine, with the patch, which a run before may have applied.
if [ ! -d "$src/.git" ]; then
	echo "Cloning mitsume-engine into $src..."
	mkdir -p "$src"
	git -C "$src" init -q
	git -C "$src" remote add origin https://github.com/sizumita/mitsume-engine
fi
if [ "$(git -C "$src" rev-parse -q --verify HEAD || true)" != $commit ]; then
	git -C "$src" fetch --depth 1 origin $commit
fi
git -C "$src" checkout -q -f $commit
git -C "$src" submodule update --init --depth 1
git -C "$src" apply "$here/score_texts.patch"
echo "Building mitsume-server (a minute or a few the first time)..."
mkdir -p "$src/goda-skk-server/src" "$data/medium"
cp "$here/Cargo.toml" "$here/Cargo.lock" "$src/goda-skk-server/"
cp "$here/src/main.rs" "$src/goda-skk-server/src/"
(cd "$src/goda-skk-server" &&
	cargo build --release --locked --target-dir "$src/goda-skk-server/target")
# Not over the one running ("Text file busy").
install -m 755 "$src/goda-skk-server/target/release/mitsume-server" "$bin.new"
mv -f "$bin.new" "$bin"
echo "Installed $bin."

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum <"$1" | cut -d ' ' -f 1
	else
		shasum -a 256 <"$1" | cut -d ' ' -f 1
	fi
}
part=$data/medium/part-$$
trap 'rm -f "$part"' EXIT
download() {
	if [ -f "$data/medium/$1" ] && [ "$(sha256 "$data/medium/$1")" = "$2" ]; then
		echo "Kept $1 of the model."
		return
	fi
	echo "Downloading $1 of the model..."
	url=https://huggingface.co/sizumita/mitsume-v1-medium/resolve/$revision/$1
	curl -fL --progress-bar --proto =https -o "$part" "$url"
	if [ "$(sha256 "$part")" != "$2" ]; then
		echo "The SHA-256 of $url is not $2." >&2
		exit 1
	fi
	mv -f "$part" "$data/medium/$1"
}
download config.json f01c1af6daf9289586228464d5ac788912e57901ae71af11856d1b3ec7d75aec
download vocab.json 14cc2904402d95ee037070133d0964663d34145d189dbc9997950d4d8c577bb7
download english.dat 53247a324f0baeb0da71999aabc991f364fc407209b1587fc9ab28263114e7e3
download lexicon.dict d4bc2913c05dc6ef3133aea5f803853003175331b14c408ed58cc01d8feec583
download model.safetensors 672ab473614efece38238f03e98df313440d09c7c424b7c693aba9372316f85b

set -- --port "$port"
[ -z "$threads" ] || set -- "$@" --threads "$threads"
set -- "$@" "$data/medium"

if ! command -v systemctl >/dev/null 2>&1; then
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
Description=mitsume-server for goda-skk.vim (kana-kanji conversion)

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
		curl -fs -m 5 -o /dev/null "http://127.0.0.1:$port/health"; then
		break
	fi
	n=$((n + 1))
	if [ $n -ge 20 ]; then
		journalctl --user -u $name -n 10 --no-pager >&2 || true
		echo "mitsume-server did not start: is its port" \
			"($port) used by another server?" >&2
		exit 1
	fi
done
echo "Started the user service $name."
echo "Its log: journalctl --user -u $name"
