#!/bin/sh
# Turns a mod list into the Windows and Mac installers.
# Usage: ./build.sh [-pack FOLDER] [-out FOLDER] [-published]
set -eu
here=$(cd "$(dirname "$0")" && pwd)
PACK= OUT= PUBLISHED=false
while [ $# -gt 0 ]; do
	case "$1" in
	-pack | --pack) PACK=$2; shift 2 ;;
	-out | --out) OUT=$2; shift 2 ;;
	-published | --published) PUBLISHED=true; shift ;;
	*) echo "Usage: $0 [-pack FOLDER] [-out FOLDER] [-published]" >&2; exit 2 ;;
	esac
done
full() { case "$1" in /*) echo "$1" ;; *) echo "$PWD/$1" ;; esac; }
PACK=$(full "${PACK:-$here/pack}")
OUT=$(full "${OUT:-$here/dist}")
command -v go >/dev/null || PATH="$PATH:/usr/local/go/bin:/snap/bin"
command -v go >/dev/null || { echo "Go is missing. Get it from https://go.dev/dl/" >&2; exit 1; }
cd "$here"
exec go run ./cmd/build -pack "$PACK" -out "$OUT" -published="$PUBLISHED"
