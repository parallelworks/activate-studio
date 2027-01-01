#!/bin/sh
# Dry run of the launch's check of the shared library's folder permissions
# (deploy/workflow.yaml, setup's .folder-permissions.sh; docs/DEPLOY.md,
# Folder permissions). It takes the check's text out of the workflow, as the
# launch writes it, and runs it over folders made here: no resource, no
# platform, no network. Each case says what is in INDEX_BASE, the versions
# coming in and in place, and whether the launch goes on.
#
#   scripts/launch-folder-permissions-dryrun.sh [deploy/workflow.yaml]
#
# Exits 0 when every case is as expected. internal/workflows runs it.
set -u
WF=${1:-$(dirname "$0")/../deploy/workflow.yaml}
T=$(mktemp -d)
trap 'chmod -R u+rwx "$T" 2>/dev/null; rm -rf "$T"' EXIT

# The script as the launch writes it: the heredoc's lines, the workflow's
# indentation taken off, the input put in as the form would.
check() { # $1 the input Folder Permissions Required (true or false), $2 FIRST, the first release with the setting ("" as before one was named)
	awk '/<< .FP_EOF.$/ { on = 1; next } /^ *FP_EOF$/ { on = 0 } on { sub(/^          /, ""); print }' "$WF" |
		sed "s/\${{ inputs.access_settings.folder_permissions }}/$1/; s/^FIRST=.*\$/FIRST=$2/" > "$T/fp.sh"
	[ -s "$T/fp.sh" ] || { echo "no check found in $WF"; exit 2; }
}

KB=$T/kb
mkdir -p "$KB" "$T/other" "$T/img-old/app/app" "$T/img-new/app/app"
ln -s "$KB" "$T/kb-link"
choice() { # $1 INDEX_BASE, $2 on (true or false), $3 the root it names
	mkdir -p "$1"
	printf '{\n  "on": %s,\n  "root": "%s",\n  "at": "2026-12-22T10:00:00Z"\n}\n' "$2" "$3" > "$1/index-access.json"
}

fail=0
n=0
expect() { # $1 what is expected (go or stop), $2 the case, then fp's arguments
	want=$1 name=$2
	shift 2
	out=$( (. "$T/fp.sh" && fp "$@") 2>&1) && got=go || got=stop
	n=$((n + 1))
	if [ "$got" != "$want" ]; then
		fail=$((fail + 1))
		echo "FAIL  $name: $got, expected $want${out:+ ($out)}"
	else
		echo "ok    $name: $got${out:+ ($out)}"
	fi
	case "$want:$out" in
	stop:*"which are required at launch"*"or launch without Folder Permissions Required.") ;;
	stop:*"which are required at launch"*)
		fail=$((fail + 1))
		echo "FAIL  $name: required, and the way out is not the launch's"
		;;
	stop:*"does not know the shared library's folder permissions"*"or turn them off first, under Settings, Indexing, Libraries.") ;;
	stop:*)
		fail=$((fail + 1))
		echo "FAIL  $name: stopped without the sentence"
		;;
	esac
}

check false ""
# Never turned on: the launch is as it is today, whatever comes in.
mkdir -p "$T/ib-none"
expect go "no choice, an older version" v1.230 v1.240 "$T/ib-none" "$KB"
expect go "no INDEX_BASE yet" v1.230 v1.240 "$T/ib-missing" "$KB"
choice "$T/ib-off" false "$KB"
expect go "turned off" v1.230 v1.240 "$T/ib-off" "$KB"
choice "$T/ib-other" true "$T/other"
expect go "on for another main folder" v1.230 v1.240 "$T/ib-other" "$KB"

# On for this library.
choice "$T/ib-on" true "$KB"
expect stop "on, an older version" v1.230 v1.240 "$T/ib-on" "$KB"
expect stop "on, an older patch" v1.240 v1.240.1 "$T/ib-on" "$KB"
expect stop "on, a build without a version" dev v1.240 "$T/ib-on" "$KB"
expect go "on, the same version" v1.240 v1.240 "$T/ib-on" "$KB"
expect go "on, a newer version" v1.241 v1.240 "$T/ib-on" "$KB"
expect go "on, a build after the release in place" v1.240-3-gabc1234 v1.240 "$T/ib-on" "$KB"
expect go "on, 10 after 9" v1.240.10 v1.240.9 "$T/ib-on" "$KB"
expect go "on, KB_ROOT given through a link" v1.241 v1.240 "$T/ib-on" "$T/kb-link"
expect stop "on, KB_ROOT given through a link, older" v1.230 v1.240 "$T/ib-on" "$T/kb-link"
expect go "on, nothing in place" v1.230 "" "$T/ib-on" "$KB"
expect go "on, the version coming in cannot be read" "" v1.240 "$T/ib-on" "$KB"

# A choice that cannot be read stops only an older version.
choice "$T/ib-garbled" true "$KB"
printf 'not a choice' > "$T/ib-garbled/index-access.json"
expect stop "a choice that says nothing, older" v1.230 v1.240 "$T/ib-garbled" "$KB"
expect go "a choice that says nothing, newer" v1.241 v1.240 "$T/ib-garbled" "$KB"
if [ "$(id -u)" != 0 ]; then
	choice "$T/ib-closed" false "$KB"
	chmod 000 "$T/ib-closed/index-access.json"
	expect stop "a choice that cannot be opened, older" v1.230 v1.240 "$T/ib-closed" "$KB"
	expect go "a choice that cannot be opened, newer" v1.241 v1.240 "$T/ib-closed" "$KB"
	choice "$T/ib-unlisted" true "$KB"
	chmod 000 "$T/ib-unlisted"
	expect stop "INDEX_BASE that cannot be listed, older" v1.230 v1.240 "$T/ib-unlisted" "$KB"
	expect go "INDEX_BASE that cannot be listed, the same" v1.240 v1.240 "$T/ib-unlisted" "$KB"
fi

# Required at launch: as on, whatever INDEX_BASE holds.
check true ""
expect stop "required, no choice, older" v1.230 v1.240 "$T/ib-none" "$KB"
expect stop "required, turned off, older" v1.230 v1.240 "$T/ib-off" "$KB"
expect go "required, newer" v1.241 v1.240 "$T/ib-none" "$KB"

# Once the first release with the setting is named in the workflow, it is
# the mark, nothing in place included.
check false v1.240
expect go "first release named, between it and the one in place" v1.245 v1.250 "$T/ib-on" "$KB"
expect stop "first release named, older than it" v1.239 v1.250 "$T/ib-on" "$KB"
expect stop "first release named, nothing in place, older" v1.239 "" "$T/ib-on" "$KB"
expect go "first release named, off" v1.100 v1.250 "$T/ib-off" "$KB"

# The one the workflow names, as it is there.
NAMED=$(sed -n 's/^ *FIRST=//p' "$WF")
if [ -n "$NAMED" ]; then
	check false "$NAMED"
	expect go "the release the workflow names, nothing in place" "$NAMED" "" "$T/ib-on" "$KB"
	expect stop "the Stable before it, nothing in place" "${NAMED%.*}" "" "$T/ib-on" "$KB"
fi

# The versions read: from a bundle, and from an image (a stand-in runtime).
printf '{\n "version": "v1.239",\n "commit": "0"\n}\n' > "$T/img-old/app/app/build-info.json"
printf '{\n "version": "v1.241",\n "commit": "0"\n}\n' > "$T/img-new/app/app/build-info.json"
mkdir -p "$T/bundle/activate-studio/app"
cp "$T/img-old/app/app/build-info.json" "$T/bundle/activate-studio/app/"
tar -czf "$T/incoming.tar.gz" -C "$T/bundle" activate-studio
printf '#!/bin/sh\n[ "$1" = exec ] && exec cat "$2$4"\n' > "$T/runtime"
chmod 755 "$T/runtime"
check false ""
got=$( (. "$T/fp.sh" && tar -xzOf "$T/incoming.tar.gz" activate-studio/app/build-info.json | fpb))
n=$((n + 1))
[ "$got" = v1.239 ] && echo "ok    the bundle's version: $got" || { fail=$((fail + 1)); echo "FAIL  the bundle's version: '$got'"; }
got=$( (RUNTIME=$T/runtime; . "$T/fp.sh" && fpv "$T/img-new"))
n=$((n + 1))
[ "$got" = v1.241 ] && echo "ok    the image's version: $got" || { fail=$((fail + 1)); echo "FAIL  the image's version: '$got'"; }
got=$( (RUNTIME=$T/runtime; . "$T/fp.sh" && fpv "$T/no-image"))
n=$((n + 1))
[ -z "$got" ] && echo "ok    no image: no version" || { fail=$((fail + 1)); echo "FAIL  no image: '$got'"; }

echo "$((n - fail)) of $n as expected"
[ "$fail" -eq 0 ]
