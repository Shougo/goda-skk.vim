#!/bin/sh
# Downloads the tables of dictionary/stats (see |goda-skk-stats|): the
# statistics of the Japanese Wikipedia made for fcitx5-dll
# (https://github.com/ikegam/dll-models), 18 MB, checked by their SHA-256.
#
#	sh tools/stats-tables.sh [directory]
#
# The directory is ~/.local/share/goda-skk/stats by default, where
# stats.New finds them. It needs curl and sha256sum or shasum.
#
# starts.bin and links.bin are under CC BY-SA 4.0; words.bin is made of the
# dictionary of Mozc, under its conditions and those of IPAdic. They are
# not a part of goda-skk.vim.
set -eu

[ $# -le 1 ] || {
	echo "usage: $0 [directory]" >&2
	exit 2
}
tag=tables-2026.12.08.2
url=https://github.com/ikegam/dll-models/releases/download/$tag
dir=${1:-${XDG_DATA_HOME:-$HOME/.local/share}/goda-skk/stats}

sum() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum <"$1" | cut -d ' ' -f 1
	else
		shasum -a 256 <"$1" | cut -d ' ' -f 1
	fi
}

mkdir -p "$dir"
part=$dir/.part-$$
trap 'rm -f "$part"' EXIT INT TERM
while read -r want name; do
	if [ -f "$dir/$name" ] && [ "$(sum "$dir/$name")" = "$want" ]; then
		echo "Kept $dir/$name."
		continue
	fi
	echo "Downloading $name..."
	curl -fsSL --proto =https -o "$part" "$url/$name"
	if [ "$(sum "$part")" != "$want" ]; then
		echo "The SHA-256 of $url/$name is not $want." >&2
		exit 1
	fi
	mv -f "$part" "$dir/$name"
done <<EOF
bf56370d151df39e8402250af1da0df0285c7466ca6d908fad32fbd4f5fddffa words.bin
4d1cf93d21a93d79927ad4b5e47e8baa18a5f73a726eb095d67cbd93ed46d2d9 starts.bin
9c792553084d56882d7898918cb8cd9a1053690047a53b7dc67b56d4ae21aaa5 links.bin
EOF
echo "The tables $tag are in $dir."
