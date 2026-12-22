#!/bin/sh
# Downloads the documents named in pins.txt into a directory and checks them.
# usage: ./fetch.sh DIR
set -eu
pins="$(cd "$(dirname "$0")" && pwd)/pins.txt"
mkdir -p "$1"
cd "$1"
grep -v '^#' "$pins" | while read -r sum name url; do
	[ -f "$name" ] || curl -sSfL --retry 3 -o "$name" "$url"
	echo "$sum  $name" | sha256sum -c -
done
