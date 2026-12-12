#!/bin/sh
# Builds karukan-server of karukan (see |goda-skk-karukan|), installs it in
# ~/.local/bin, and starts it as a user service of systemd, or restarts it:
# run it again to update karukan.
#
#	sh tools/karukan-server.sh [directory]
#
# The karukan repository is cloned into the directory, or pulled there
# (default ~/.cache/goda-skk/karukan). It needs git, Rust 1.95 or later,
# cmake, a C/C++ compiler and clang. It is built for this CPU
# (-C target-cpu=native, much faster); set RUSTFLAGS to build otherwise
# (RUSTFLAGS= for any CPU). Without systemd (macOS), it only installs.
set -eu

src=${1:-${XDG_CACHE_HOME:-$HOME/.cache}/goda-skk/karukan}
bin=$HOME/.local/bin/karukan-server
unit=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/karukan-server.service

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
if [ ! -f "$unit" ]; then
	mkdir -p "$(dirname "$unit")"
	cat >"$unit" <<'EOF'
[Unit]
Description=karukan-server (neural kana-kanji conversion)

[Service]
ExecStart=%h/.local/bin/karukan-server
Restart=on-failure

[Install]
WantedBy=default.target
EOF
	systemctl --user daemon-reload
	systemctl --user enable --now karukan-server
	echo "Started the user service karukan-server ($unit)."
else
	systemctl --user restart karukan-server
	echo "Restarted the user service karukan-server."
fi
echo "Its log: journalctl --user -u karukan-server"
