#!/usr/bin/env bash
# fuzz.sh <minutes per target> <shard> <shards>: fuzzes every shards-th target
# of the module, four at a time, one core each. The list is made from the code.
# A target that ran fewer than 100 inputs counts as a failure. With LIST=1 it
# only prints the targets of the shard.
set -euo pipefail
cd "$(dirname "$0")/.."
for n in "$@"; do
  [[ $n =~ ^[0-9]+$ ]] || { echo "arguments must be numbers" >&2; exit 2; }
done
MINUTES=$1 shard=$2 shards=$3
OUT=$(mktemp -d)
export MINUTES OUT

# bench and internal/schemagen are modules of their own, without targets.
grep -rE '^func Fuzz[A-Za-z0-9_]*\(' --include='*_test.go' . |
  sed -E 's|^\./(.*/)?[^/]*_test\.go:func (Fuzz[A-Za-z0-9_]*).*|./\1 \2|' |
  grep -vE '^\./(bench|internal/schemagen)/' | sort -u >"$OUT/all"
awk -v s="$shard" -v n="$shards" 'NR % n == s % n' "$OUT/all" >"$OUT/list"
echo "$(wc -l <"$OUT/all") targets, $(wc -l <"$OUT/list") in this shard"
[ -s "$OUT/list" ]
if [ -n "${LIST:-}" ]; then cat "$OUT/list"; exit 0; fi

fuzz() { # package target
  local log result=ok execs
  log=$(mktemp "$OUT/$2.XXXXXX")
  # Go shortens every new interesting input for up to a minute by default,
  # which leaves no time for fuzzing where the inputs are whole files.
  go test -run '^$' -fuzz "^$2\$" -fuzztime "${MINUTES}m" -fuzzminimizetime 1s -parallel 1 -timeout 0 "$1" >"$log" 2>&1 || result=FAIL
  execs=$(grep -oE 'execs: [0-9]+' "$log" | tail -n 1 | grep -oE '[0-9]+' || true)
  if [ "$result" = ok ] && [ "${execs:-0}" -lt 100 ]; then result=TOO-FEW; fi
  echo "$result $1 $2 execs=${execs:-0}" | tee -a "$OUT/summary"
  if [ "$result" != ok ]; then tail -n 60 "$log"; fi
}
export -f fuzz
xargs -P 4 -L 1 bash -c 'fuzz "$@"' _ <"$OUT/list"

# Inputs that failed, to be added as seeds. Binary ones are readable too,
# because Go writes them as quoted strings.
git status --short --untracked-files=all | awk '/testdata\/fuzz\// { print $2 }' | while read -r f; do
  echo "== $f"; head -c 4000 "$f"
done
[ "$(grep -c '^ok' "$OUT/summary")" = "$(wc -l <"$OUT/list")" ]
