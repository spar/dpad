#!/usr/bin/env bash
# Compares two git refs on this machine: binary size for each release target
# and the hot-path benchmarks, run alternately so machine drift hits both.
# Both sides build with HEAD's Go toolchain, so only code differences show.
#
#   scripts/perf/compare.sh BASE [HEAD] [OUTDIR]
#
# COUNT (default 10) runs per benchmark, BENCHTIME (300ms) per run, BENCH to
# pick other benchmarks, IDLE=1 to also run idle.py against the daemon in
# DOCKER_HOST (start one with make demo-up first). OUTDIR gets the raw
# results and summary.md.
set -euo pipefail
base=${1:?usage: scripts/perf/compare.sh BASE [HEAD] [OUTDIR]}
head=${2:-HEAD}
out=${3:-$(mktemp -d)}
count=${COUNT:-10}
benchtime=${BENCHTIME:-300ms}
bench=${BENCH:-'^(BenchmarkNavigationFrame|BenchmarkNavigationRefresh|BenchmarkContainersUsage|BenchmarkContainersView|BenchmarkStatsUpdateAndView|BenchmarkStatsRateSortAndView|BenchmarkComposeStatsUpdateAndView|BenchmarkEventsUpdateAndView|BenchmarkLogsBatchAndView|BenchmarkLogsFilterKeystroke|BenchmarkNetworksUsageAndView|BenchmarkVolumesUsageAndView|BenchmarkTableWindow|BenchmarkStatsHistoryAdd|BenchmarkRatesUpdate)$'}
pkgs=(internal/tui internal/render internal/docker)
targets=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64)

root=$(git rev-parse --show-toplevel)
work=$(mktemp -d)
cleanup() {
  git -C "$root" worktree remove --force "$work/base" 2>/dev/null || true
  git -C "$root" worktree remove --force "$work/head" 2>/dev/null || true
  rm -rf -- "$work"
}
trap cleanup EXIT
mkdir -p "$out"
git -C "$root" worktree add -q --detach "$work/base" "$base"
git -C "$root" worktree add -q --detach "$work/head" "$head"
GOTOOLCHAIN=$(cd "$work/head" && go env GOVERSION)
export GOTOOLCHAIN
echo "Comparing $base ($(git -C "$work/base" rev-parse --short HEAD)) with $head ($(git -C "$work/head" rev-parse --short HEAD)), $GOTOOLCHAIN" >&2

: > "$out/sizes.txt"
for side in base head; do
  for t in "${targets[@]}"; do
    bin="$work/bin/$side-${t/\//-}"
    (cd "$work/$side" && CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go build -trimpath -ldflags '-s -w' -o "$bin" .)
    echo "$side $t $(wc -c < "$bin")" >> "$out/sizes.txt"
  done
done

for side in base head; do
  for p in "${pkgs[@]}"; do
    (cd "$work/$side" && go test -c -o "$work/bin/$side-${p//\//-}.test" "./$p")
  done
done
: > "$out/base.txt"
: > "$out/head.txt"
for i in $(seq "$count"); do
  echo "benchmark round $i of $count" >&2
  order=(base head)
  if (( i % 2 == 0 )); then order=(head base); fi
  for side in "${order[@]}"; do
    for p in "${pkgs[@]}"; do
      (cd "$work/$side/$p" && "$work/bin/$side-${p//\//-}.test" -test.run '^$' -test.bench "$bench" \
        -test.benchmem -test.count 1 -test.benchtime "$benchtime") | grep '^Benchmark' >> "$out/$side.txt" || true
    done
  done
done

if [[ ${IDLE:-} == 1 || ${IDLE:-} == true ]]; then
  host=$(go env GOOS)-$(go env GOARCH)
  python3 "$root/scripts/perf/idle.py" "$work/bin/base-$host" "$work/bin/head-$host" > "$out/idle.md"
fi

(cd "$root" && go run ./scripts/perf/benchcmp -sizes "$out/sizes.txt" "$out/base.txt" "$out/head.txt") > "$out/summary.md"
if [[ -s $out/idle.md ]]; then
  cat "$out/idle.md" >> "$out/summary.md"
fi
cpu=$( (grep -m1 'model name' /proc/cpuinfo 2>/dev/null || sysctl -n machdep.cpu.brand_string 2>/dev/null || true) | sed 's/^model name[[:space:]]*: //')
{
  echo
  echo "Base: $base · head: $head · $GOTOOLCHAIN · $(go env GOOS)/$(go env GOARCH) · ${cpu:-unknown CPU}"
} >> "$out/summary.md"
cat "$out/summary.md"
echo "Raw results in $out" >&2
