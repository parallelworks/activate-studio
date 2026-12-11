#!/usr/bin/env bash
# Scan width on a macOS runner's own APFS disk: one fresh tree of 500,000
# folders (eight to a parent) and 50,000 empty files, then the build's
# pre-index steps (ScanLatest, then surveyDirs) at widths 16, 64 and 256.
# Three warm rounds, then three cold ones (the file cache purged before
# each run), the order rotated per round. Run from the tree root.
set -uo pipefail
cd server-go
B="$RUNNER_TEMP/w500k"; rm -rf "$B"; mkdir -p "$B"
cp internal/index/support.go "$B/support.go.orig"
for w in 16 64 256; do
  sed "s/^func scanWorkers() int { return 64 }/func scanWorkers() int { return $w }/" "$B/support.go.orig" > internal/index/support.go
  grep -q "return $w }" internal/index/support.go || { echo "width $w not set"; exit 2; }
  go test -c -o "$B/scan-$w.test" ./internal/index/ || exit 3
done
cp "$B/support.go.orig" internal/index/support.go
echo "### runner: $(sysctl -n hw.ncpu) cpus, $(( $(sysctl -n hw.memsize) / 1073741824 )) GB, $(sysctl -n machdep.cpu.brand_string), $(df -h "$B" | tail -1)"
t0=$(date +%s)
STUDIO_BIGTREE=$B/tree STUDIO_BIGTREE_SIZE=500000,50000 "$B/scan-64.test" -test.run '^TestBigTreeMake$' -test.timeout 3h >/dev/null || exit 4
echo "### made the tree in $(( $(date +%s) - t0 ))s"
run() { # mode width
  [ "$1" = cold ] && { sync; sudo purge; }
  printf '%s w=%s load=%s ' "$1" "$2" "$(sysctl -n vm.loadavg | awk '{print $2}')"
  STUDIO_BIGTREE=$B/tree STUDIO_BIGTREE_STEP=pre "$B/scan-$2.test" -test.run '^TestBigTreeScan$' -test.timeout 3h | grep '^BIGTREE'
}
for mode in warm cold; do
  for order in "16 64 256" "64 256 16" "256 16 64"; do
    for w in $order; do run "$mode" "$w"; done
  done
done
rm -rf "$B"
