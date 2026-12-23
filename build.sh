#!/bin/bash
# Build the Otogakure plugin package (otogakure-<version>.txz): the Go program plus the Unraid page.
# Usage: build.sh [output-dir]      (version is read from otogakure.plg)
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
out=${1:-"$here/dist"}
ver=$(sed -n 's/^<!ENTITY version *"\([^"]*\)">/\1/p' "$here/otogakure.plg")
[ -n "$ver" ] || { echo "no version in otogakure.plg" >&2; exit 1; }
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
dst="$tmp/usr/local/emhttp/plugins/otogakure"
mkdir -p "$dst/bin" "$out"
cp -r "$here/plugin/." "$dst/"
(cd "$here" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=$ver" -o "$dst/bin/otogakure" .)
find "$tmp" -type d -exec chmod 755 {} +
find "$tmp" -type f -exec chmod 644 {} +
chmod 755 "$dst/bin/otogakure" "$dst/scripts/rc.otogakure" "$dst"/event/*
tar --owner=0 --group=0 --numeric-owner --sort=name --mtime="@0" -C "$tmp" -cJf "$out/otogakure-$ver.txz" usr
( cd "$out" && sha256sum "otogakure-$ver.txz" | tee "otogakure-$ver.txz.sha256" )
