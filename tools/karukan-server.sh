#!/bin/sh
# Builds karukan-server of karukan (see |goda-skk-karukan|), installs it in
# ~/.local/bin, and starts it as a user service of systemd, or restarts it:
# run it again to update karukan.
#
#	sh tools/karukan-server.sh --uninstall
#	sh tools/karukan-server.sh [--port PORT] [directory]
#
# The karukan repository is cloned into the directory, or pulled there
# (default ~/.cache/goda-skk/karukan). It needs git, Rust 1.95 or later,
# cmake, a C/C++ compiler and clang. It is built for this CPU
# (-C target-cpu=native, much faster); set RUSTFLAGS to build otherwise
# (RUSTFLAGS= for any CPU). The service listens on PORT (default 3000,
# that of karukan.DefaultURL): its unit is written again each time.
# Without systemd (macOS), it only installs.
set -eu

usage() {
	echo "usage: $0 [--port PORT] [directory]" >&2
	echo "       $0 --uninstall" >&2
	exit 2
}
port=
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

src=${1:-${XDG_CACHE_HOME:-$HOME/.cache}/goda-skk/karukan}
bin=$HOME/.local/bin/karukan-server
unit=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/karukan-server.service

# --uninstall: stop the service and remove the unit and the binary; the
# source and the models stay.
if [ -n "$uninstall" ]; then
	[ -z "$port" ] || usage
	if command -v systemctl >/dev/null 2>&1 && [ -f "$unit" ]; then
		systemctl --user disable -q --now karukan-server || true
		rm -f "$unit"
		systemctl --user daemon-reload || true
		systemctl --user reset-failed karukan-server 2>/dev/null || true
		echo "Stopped the user service karukan-server and removed $unit."
	fi
	if [ -e "$bin" ]; then
		rm -f "$bin"
		echo "Removed $bin."
	fi
	echo "Kept $src and the models of karukan: remove them if you want."
	exit 0
fi

if [ -d "$src/.git" ]; then
	echo "Updating $src..."
	git -C "$src" pull --ff-only -q
else
	echo "Cloning karukan into $src..."
	mkdir -p "$(dirname "$src")"
	git clone -q https://github.com/togatoga/karukan "$src"
fi

echo "Building karukan-server..."
# Only karukan-server: the whole workspace builds the input method too,
# which needs fcitx5.
(cd "$src" && RUSTFLAGS=${RUSTFLAGS-"-C target-cpu=native"} \
	cargo build --release -q -p karukan-cli --bin karukan-server)
mkdir -p "$(dirname "$bin")"
install -m 755 "$src/target/release/karukan-server" "$bin"
echo "Installed $("$bin" --version) in $bin."

if ! command -v systemctl >/dev/null 2>&1; then
	echo "No systemd: start $bin yourself."
	exit 0
fi
mkdir -p "$(dirname "$unit")"
cat >"$unit" <<EOF
[Unit]
Description=karukan-server (neural kana-kanji conversion)

[Service]
ExecStart=%h/.local/bin/karukan-server${port:+ --port $port}
Restart=on-failure

[Install]
WantedBy=default.target
EOF
echo "Wrote $unit."
# A unit made before is enabled too, and one that failed too often
# (start-limit-hit) starts again.
systemctl --user daemon-reload
systemctl --user enable -q karukan-server
systemctl --user reset-failed karukan-server 2>/dev/null || true
systemctl --user restart karukan-server
sleep 2
if ! systemctl --user is-active -q karukan-server; then
	journalctl --user -u karukan-server -n 10 --no-pager >&2 || true
	echo "karukan-server did not start: is its port (${port:-3000})" \
		"used by another server?" >&2
	exit 1
fi
echo "Started the user service karukan-server."
echo "Its log: journalctl --user -u karukan-server"
