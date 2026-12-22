#!/bin/sh
# Builds sweet-server of Sweet IME (see |goda-skk-sweet|) with its system
# dictionary, installs them with a zenz model, and starts the server as a
# user service of systemd, or restarts it: run it again to update Sweet IME.
#
#	sh tools/sweet-server.sh --uninstall
#	sh tools/sweet-server.sh [--port PORT] [--zenz MODEL]
#		[--context-stats | --no-context-stats] [directory]
#
# The sweet-ime repository is cloned into the directory, or pulled there
# (default ~/.cache/goda-skk/sweet-ime), with the dictionary of Mozc
# (only src/data/dictionary_oss) in its third_party/mozc-data. It needs
# git, Rust, bash, curl, unzip and a C compiler; Linux only (on macOS the
# Sweet IME app has the server). It is built for this CPU
# (-C target-cpu=native, much faster); set RUSTFLAGS to build otherwise
# (RUSTFLAGS= for any CPU).
#
# The system dictionary (Mozc and SudachiDict, as Sweet IME's Linux
# packages build it) is built again only when its sources changed. It and
# the model go in ~/.local/share/sweet-ime, where sweet-server finds them.
# MODEL is small (zenz-v3.1-small: the default, more accurate), xsmall
# (zenz-v3.1-xsmall: about 4 times faster) or none (the dictionary only);
# without --zenz the model installed (or none) is kept, and its name is
# told.
#
# --context-stats installs the context statistics of Sweet IME
# (system.ctx, about 120 MB, CC BY-SA 4.0, not in its sources): the table
# of the release that its settings app downloads, checked by the SHA-256
# that its source pins. sweet-server ranks the homophones better with it.
# Once installed, it is updated when Sweet IME pins another table;
# --no-context-stats removes it.
#
# The service listens on 127.0.0.1:PORT (default 3000, that of
# sweet.DefaultURL and karukan-server: give another one to run both): its
# unit is written again each time.
set -eu

usage() {
	echo "usage: $0 [--port PORT] [--zenz small|xsmall|none]" \
		"[--context-stats | --no-context-stats] [directory]" >&2
	echo "       $0 --uninstall" >&2
	exit 2
}
port=
uninstall=
zenz=
stats=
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
	--zenz)
		[ $# -ge 2 ] || usage
		zenz=$2
		shift 2
		;;
	--zenz=*)
		zenz=${1#--zenz=}
		shift
		;;
	--context-stats)
		stats=yes
		shift
		;;
	--no-context-stats)
		stats=no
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
case $zenz in
'' | small | xsmall | none) ;;
*) usage ;;
esac
if [ "$(uname -s)" != Linux ]; then
	echo "Only for Linux: the Sweet IME app has sweet-server." >&2
	exit 1
fi

src=${1:-${XDG_CACHE_HOME:-$HOME/.cache}/goda-skk/sweet-ime}
bin=$HOME/.local/bin/sweet-server
data=${XDG_DATA_HOME:-$HOME/.local/share}/sweet-ime
unit=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/sweet-server.service

# --uninstall: stop the service and remove the unit and the binary; the
# source, the dictionary and the model stay.
if [ -n "$uninstall" ]; then
	[ -z "$port" ] && [ -z "$zenz" ] && [ -z "$stats" ] || usage
	if command -v systemctl >/dev/null 2>&1 && [ -f "$unit" ]; then
		systemctl --user disable -q --now sweet-server || true
		rm -f "$unit"
		systemctl --user daemon-reload || true
		systemctl --user reset-failed sweet-server 2>/dev/null || true
		echo "Stopped the user service sweet-server and removed $unit."
	fi
	if [ -e "$bin" ]; then
		rm -f "$bin"
		echo "Removed $bin."
	fi
	echo "Kept $src and $data (Sweet IME uses it too): remove them if you want."
	exit 0
fi

if [ -d "$src/.git" ]; then
	echo "Updating $src..."
	git -C "$src" pull --ff-only -q
else
	echo "Cloning sweet-ime into $src..."
	mkdir -p "$(dirname "$src")"
	git clone -q https://github.com/frost-1256/sweet-ime "$src"
fi

# The version of Mozc that Sweet IME's CI builds with.
mozc_ref=$(sed -n 's/^ *MOZC_REF: *\([0-9a-f]*\).*/\1/p' \
	"$src/.github/workflows/macos.yml" | head -n 1)
[ -n "$mozc_ref" ] || {
	echo "MOZC_REF not found in .github/workflows/macos.yml." >&2
	exit 1
}
mozc=$src/third_party/mozc-data
if [ "$(git -C "$mozc" rev-parse HEAD 2>/dev/null || true)" != "$mozc_ref" ]; then
	echo "Fetching the dictionary of Mozc ($mozc_ref)..."
	if [ ! -d "$mozc/.git" ]; then
		git clone -q --filter=blob:none --no-checkout --sparse \
			https://github.com/google/mozc "$mozc"
		git -C "$mozc" sparse-checkout set src/data/dictionary_oss
	fi
	git -C "$mozc" fetch -q --filter=blob:none origin "$mozc_ref"
	git -C "$mozc" -c advice.detachedHead=false checkout -q "$mozc_ref"
fi

echo "Building sweet-server..."
# The dictionary below is built with them too.
export CARGO_TARGET_DIR="$src/target"
export RUSTFLAGS="${RUSTFLAGS-"-C target-cpu=native"}"
(cd "$src" && cargo build --release --locked -q \
	--bin sweet-server --bin sweet-dictc --bin sweet-zenz-pack)
mkdir -p "$(dirname "$bin")" "$data"
install -m 755 "$CARGO_TARGET_DIR/release/sweet-server" "$bin"
echo "Installed sweet-server in $bin."

# The last commit of the sources of the dictionary, and Mozc's version.
stamp="$mozc_ref $(git -C "$src" log -1 --format=%H -- \
	crates/dictc crates/engine/src scripts/lib-package-linux.sh)"
if [ ! -f "$data/system.dict" ] ||
	[ "$(cat "$data/system.dict.version" 2>/dev/null || true)" != "$stamp" ]; then
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	# Build it as Sweet IME's Linux packages do (the version and the
	# SHA-256 of SudachiDict are there).
	rm -f "$src/data/system.dict"
	(cd "$src" && bash -c '. scripts/lib-package-linux.sh &&
		sweet_ensure_system_dict "$1"' sh "$tmp")
	install -m 644 "$src/data/system.dict" "$data/system.dict"
	echo "$stamp" >"$data/system.dict.version"
	echo "Installed the system dictionary in $data/system.dict."
fi

# The first time, zenz-v3.1-small; after --zenz none, none still.
[ -n "$zenz" ] || [ -f "$data/zenz.swz" ] ||
	[ "$(cat "$data/zenz.swz.model" 2>/dev/null || true)" = none ] ||
	zenz=small
case $zenz in
small | xsmall)
	sh "$src/scripts/get-zenz.sh" "Miwa-Keita/zenz-v3.1-$zenz" "$data/zenz.swz"
	echo "zenz-v3.1-$zenz" >"$data/zenz.swz.model"
	;;
none)
	rm -f "$data/zenz.swz"
	echo none >"$data/zenz.swz.model"
	echo "Removed the model: sweet-server converts by the dictionary only."
	;;
'')
	# The name of the model kept, which the script wrote when it
	# installed it: one installed otherwise (get-zenz.sh of Sweet IME
	# installs zenz-v3.1-xsmall by default) has only its size.
	if [ -f "$data/zenz.swz" ]; then
		model=$(cat "$data/zenz.swz.model" 2>/dev/null || true)
		size=$(($(wc -c <"$data/zenz.swz") / 1000000))
		if [ -n "$model" ]; then
			echo "Kept the model $model ($data/zenz.swz, $size MB)."
		else
			echo "Kept a model not installed by this script" \
				"($data/zenz.swz, $size MB; zenz-v3.1-small" \
				"is 380 MB): --zenz small replaces it."
		fi
	else
		echo "No model (--zenz none): sweet-server converts by the" \
			"dictionary only."
	fi
	;;
esac

# The context statistics: a table installed is kept up to date.
ctx=$data/system.ctx
if [ -z "$stats" ] && [ -f "$ctx" ]; then
	stats=yes
fi
case $stats in
yes)
	# The release and the SHA-256 that the settings app downloads.
	pin=$src/crates/settings/src/context_stats.rs
	tag=$(sed -n 's/^const TAG: &str = "\([A-Za-z0-9.-]*\)";.*/\1/p' "$pin")
	sum=$(sed -n 's/^const SHA256: &str = "\([0-9a-f]*\)";.*/\1/p' "$pin")
	if [ -z "$tag" ] || [ -z "$sum" ]; then
		echo "The table of the context statistics not found in $pin." >&2
		exit 1
	fi
	if [ -f "$ctx" ] && [ "$(sha256sum <"$ctx" | cut -d ' ' -f 1)" = "$sum" ]; then
		echo "Kept the context statistics $tag ($ctx)."
	else
		echo "Downloading the context statistics $tag (about 120 MB)..."
		part=$ctx.part-$$
		if ! curl -fL --progress-bar --proto =https -o "$part" \
			"https://github.com/frost-1256/sweet-ime/releases/download/$tag/system.ctx" ||
			[ "$(sha256sum <"$part" | cut -d ' ' -f 1)" != "$sum" ]; then
			rm -f "$part"
			echo "Could not download the context statistics $tag" \
				"(or its SHA-256 is not $sum)." >&2
			exit 1
		fi
		# A sweet-server running keeps the table it read until the
		# service restarts below.
		mv -f "$part" "$ctx"
		echo "Installed the context statistics $tag in $ctx."
	fi
	# The record of the settings app of Sweet IME.
	echo "$sum" >"$ctx.sha256"
	;;
no)
	if [ -f "$ctx" ]; then
		rm -f "$ctx" "$ctx.sha256"
		echo "Removed the context statistics ($ctx)."
	fi
	;;
esac

if ! command -v systemctl >/dev/null 2>&1; then
	echo "No systemd: start $bin yourself."
	exit 0
fi
mkdir -p "$(dirname "$unit")"
cat >"$unit" <<EOF
[Unit]
Description=sweet-server (Sweet IME over HTTP)

[Service]
ExecStart=%h/.local/bin/sweet-server --listen 127.0.0.1:${port:-3000}
Restart=on-failure

[Install]
WantedBy=default.target
EOF
echo "Wrote $unit."
# A unit made before is enabled too, and one that failed too often
# (start-limit-hit) starts again.
systemctl --user daemon-reload
systemctl --user enable -q sweet-server
systemctl --user reset-failed sweet-server 2>/dev/null || true
systemctl --user restart sweet-server
sleep 2
if ! systemctl --user is-active -q sweet-server; then
	journalctl --user -u sweet-server -n 10 --no-pager >&2 || true
	echo "sweet-server did not start: is its port (${port:-3000})" \
		"used by another server?" >&2
	exit 1
fi
echo "Started the user service sweet-server."
echo "Its log: journalctl --user -u sweet-server"
