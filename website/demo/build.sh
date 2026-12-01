#!/bin/sh
# Builds the browser demo into website/public/demo/.
#
# Bubble Tea v2 and docker/go-connections don't build for GOOS=js yet, and
# textinput pulls in a clipboard package that has no js code. Until upstream
# does, this copies those modules from the module cache, applies three small
# patches and points a throwaway go.mod at the copies, leaving go.mod alone.
set -eu
cd "$(dirname "$0")/../.."
out=website/public/demo
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

go mod download charm.land/bubbletea/v2 github.com/docker/go-connections
copy() { cp -r "$(go list -m -f '{{.Dir}}' "$1")" "$work/$2"; chmod -R u+w "$work/$2"; }
copy charm.land/bubbletea/v2 bubbletea
copy github.com/docker/go-connections goconn
sed -i.bak 's#//go:build wasip1 || wasip2#//go:build wasip1 || wasip2 || js#' \
	"$work/bubbletea/tty_other.go" "$work/bubbletea/signals_other.go"
sed -i.bak -e 's#len(syscall.RawSockaddrUnix{}.Path)#108#' -e 's#^	"syscall"$#	_ "syscall"#' \
	"$work/goconn/sockets/sockets.go"
mkdir "$work/clipboard"
printf 'module github.com/atotto/clipboard\n\ngo 1.21\n' >"$work/clipboard/go.mod"
cat >"$work/clipboard/clipboard.go" <<'GO'
package clipboard

import "errors"

var Unsupported = true

func ReadAll() (string, error) { return "", errors.New("no clipboard") }
func WriteAll(string) error    { return errors.New("no clipboard") }
GO

cp go.mod "$work/go.mod"
cp go.sum "$work/go.sum"
cat >>"$work/go.mod" <<MOD
replace charm.land/bubbletea/v2 => $work/bubbletea
replace github.com/docker/go-connections => $work/goconn
replace github.com/atotto/clipboard => $work/clipboard
MOD

mkdir -p "$out"
GOOS=js GOARCH=wasm go build -modfile="$work/go.mod" -trimpath -ldflags='-s -w' -o "$out/dpad.wasm" ./website/demo
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" "$out/"
gzip -9c "$out/dpad.wasm" | wc -c | xargs printf "dpad.wasm: %s bytes gzipped\n"
ls -l "$out"
