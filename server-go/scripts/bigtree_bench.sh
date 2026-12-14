#!/usr/bin/env bash
# Times the scans a build of a big folder runs before gufi_dir2index starts
# (ScanLatest, then surveyDirs: internal/index/bigtree_test.go) on a
# synthetic tree, for this checkout and any other revisions named, each run
# in a process of its own, and prints one JSON line per run.
#
#   scripts/bigtree_bench.sh [-d folders] [-f files] [-r rounds] [-w workdir]
#       [-t tree] [-m warm,cold] [-s scan,survey] [-p] [-R label=rev]...
#
#   -d, -f  the tree made, once, in workdir (10000 folders, 66000 files;
#           workdir $TMPDIR/studio-bigtree)
#   -t      time the scans of this tree instead (the one made, on NFS, say)
#   -m      warm: every entry stat'd just before; cold: the page cache
#           dropped first (Linux, sudo -n), or BIGTREE_COLD run when set
#   -s      the steps: scan (ScanLatest), survey (surveyDirs), pre (the two
#           in turn, as a build runs them)
#   -R      also time revision rev of this repository, as label, with this
#           checkout's bigtree_test.go; this checkout is "here"
#   -p      then take a CPU profile of one run of each revision and mode of
#           the step pre, in workdir/prof: the top functions, and what calls
#           into the kernel
#
# Each round runs every revision, the order reversed every other round. A
# run the Go runtime kills, at its thread limit say, prints its exit and
# fatal error instead of its numbers.
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
folders=10000 files=66000 rounds=3 work=${TMPDIR:-/tmp}/studio-bigtree tree= modes=warm,cold steps=scan,survey,pre profile=0
revs=()
while getopts d:f:r:w:t:m:s:pR: opt; do
	case $opt in
	d) folders=$OPTARG ;;
	f) files=$OPTARG ;;
	r) rounds=$OPTARG ;;
	w) work=$OPTARG ;;
	t) tree=$OPTARG ;;
	m) modes=$OPTARG ;;
	s) steps=$OPTARG ;;
	p) profile=1 ;;
	R) revs+=("$OPTARG") ;;
	*)
		sed -n '2,26p' "$0" >&2
		exit 2
		;;
	esac
done
mkdir -p "$work/bin" "$work/prof"

build() { # label rev ("." for this checkout)
	local src=$here
	if [ "$2" != . ]; then
		src=$work/src-$1
		git -C "$here" worktree remove --force "$src" 2>/dev/null || rm -rf "$src"
		git -C "$here" worktree add -q --detach "$src" "$2"
		src=$src/server-go
		cp "$here/internal/index/bigtree_test.go" "$src/internal/index/"
	fi
	(cd "$src" && go test -c -o "$work/bin/$1.test" ./internal/index)
}
labels=(here)
build here .
for r in "${revs[@]}"; do
	build "${r%%=*}" "${r#*=}"
	labels+=("${r%%=*}")
done

made=$work/tree-$folders-$files
if [ ! -e "$made.done" ]; then
	rm -rf "$made"
	start=$SECONDS
	STUDIO_BIGTREE=$made STUDIO_BIGTREE_SIZE=$folders,$files "$work/bin/here.test" -test.run '^TestBigTreeMake$' -test.count=1 >/dev/null
	touch "$made.done"
	echo "made $folders folders and $files files in $made in $((SECONDS - start))s" >&2
fi
tree=${tree:-$made}
echo "tree $tree on $(stat -f -c %T "$tree"), $(nproc) cpus, uid $(id -u), $(uname -r)" >&2

warm() { find "$tree" -printf '%T@\n' >/dev/null; }
cold() {
	if [ -n "${BIGTREE_COLD:-}" ]; then
		bash -c "$BIGTREE_COLD"
	else
		sync
		sudo -n sh -c 'echo 3 > /proc/sys/vm/drop_caches'
	fi
}
one() { # label step mode round [test flags...]
	local label=$1 step=$2 mode=$3 round=$4 out rc=0 line fatal
	shift 4
	"$mode"
	out=$(STUDIO_BIGTREE=$tree STUDIO_BIGTREE_STEP=$step "$work/bin/$label.test" -test.run '^TestBigTreeScan$' -test.count=1 -test.v "$@" 2>&1) || rc=$?
	line=$(grep -m1 '^BIGTREE ' <<<"$out" || true)
	if [ $rc = 0 ] && [ -n "$line" ]; then
		printf '{"rev":"%s","mode":"%s","round":"%s",%s\n' "$label" "$mode" "$round" "${line#BIGTREE \{}"
		return
	fi
	fatal=$(grep -m2 -E '^(runtime: |fatal error|panic|--- FAIL)' <<<"$out" | tr '\n' ' ' | sed 's/\\/\\\\/g; s/"/\\"/g')
	printf '{"rev":"%s","mode":"%s","round":"%s","step":"%s","exit":%d,"fatal":"%s"}\n' "$label" "$mode" "$round" "$step" "$rc" "$fatal"
}

for round in $(seq 1 "$rounds"); do
	order=("${labels[@]}")
	if [ $((round % 2)) = 0 ]; then
		order=()
		for ((i = ${#labels[@]} - 1; i >= 0; i--)); do order+=("${labels[i]}"); done
	fi
	for mode in ${modes//,/ }; do
		for step in ${steps//,/ }; do
			for label in "${order[@]}"; do
				one "$label" "$step" "$mode" "$round"
			done
		done
	done
done

if [ $profile = 1 ]; then
	for mode in ${modes//,/ }; do
		for label in "${labels[@]}"; do
			p=$work/prof/$label-pre-$mode
			one "$label" pre "$mode" profile -test.cpuprofile "$p.pprof"
			if [ -s "$p.pprof" ]; then
				go tool pprof -top -nodecount=25 "$work/bin/$label.test" "$p.pprof" >"$p.txt" 2>/dev/null || true
				go tool pprof -peek 'syscall/linux\.Syscall6$' "$work/bin/$label.test" "$p.pprof" >"$p.syscalls.txt" 2>/dev/null || true
			fi
		done
	done
fi
