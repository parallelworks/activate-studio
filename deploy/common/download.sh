# Downloads for the build scripts and the workflows: download, fetch and
# gh_download. A script that uses fetch sources this after lib.sh, whose die
# and sha256_of it needs, and whose own fetch it replaces. Not an input of
# the native trees' keys (native_key.sh): every file is checked against its
# pinned SHA-256, so how it is fetched does not change what is built.
#
# Downloads try again where the server or the network fails for a moment:
# an answer of 5xx or 429, or a connection that fails (its name not found,
# refused, reset, timed out, stalled, cut off, a TLS or HTTP/2 error on the
# way). A 404 or any other answer, a certificate not trusted and a wrong
# checksum fail at once. DOWNLOAD_WAITS are the waits between the tries, in
# seconds: about four minutes in all.
DOWNLOAD_WAITS="${DOWNLOAD_WAITS:-5 10 20 40 80 80}"

# download_once URL OUT [curl options]: one try at URL, into OUT. Returns 0
# when it arrived, 75 for a failure of the moment, which a later try may not
# meet, and 1 for any other. A transfer under 1 kB/s for a minute is stalled;
# a large file at a steady speed takes the time it takes.
download_once() {
  local url="$1" out="$2" code rc=0
  shift 2
  code="$(curl -fsSL --connect-timeout 10 --speed-limit 1024 --speed-time 60 "$@" -o "$out" -w '%{http_code}' "$url")" || rc=$?
  case "$rc" in
    0) return 0 ;;
    5 | 6 | 7 | 16 | 18 | 28 | 35 | 52 | 55 | 56 | 92) return 75 ;;
    22) case "$code" in 5[0-9][0-9] | 429) return 75 ;; esac ;;
  esac
  return 1
}

# download URL OUT [curl options]: URL into OUT, tried again after each of
# DOWNLOAD_WAITS while it fails for a moment. OUT is left only when it
# arrived; the caller checks its checksum.
download() {
  local url="$1" out="$2" rc w
  shift 2
  for w in $DOWNLOAD_WAITS ''; do
    rc=0
    download_once "$url" "$out" "$@" || rc=$?
    [ "$rc" = 0 ] && return 0
    [ "$rc" = 75 ] && [ -n "$w" ] || break
    echo "  $url failed for now; trying again in $w s" >&2
    sleep "$w"
  done
  rm -f "$out"
  return 1
}

# release_asset_via_api URL FILE [CURL ARGS]: a github.com release download
# (https://github.com/OWNER/REPO/releases/download/TAG/NAME) fetched the
# second way, through the release API's asset address, which GitHub serves
# apart from the download host; a tag archive (.../archive/refs/tags/TAG.tar.gz)
# from codeload.github.com; a repository file (.../raw/TAG/PATH) from the
# contents API. GH_TOKEN or GITHUB_TOKEN, when set, lifts the
# API's rate limit. One try, returning as download_once does; 1 for any other
# URL. The caller checks the hash.
release_asset_via_api() {
  local url="$1" out="$2" rest repo tag name api rc=0
  shift 2
  rest="${url#https://github.com/}"
  case "$rest" in
    */*/archive/refs/tags/*.tar.gz)
      # A tag's source archive: github.com redirects it to codeload, which
      # serves the same bytes.
      local r="${rest%%/archive/refs/tags/*}" t="${rest#*/archive/refs/tags/}"
      echo "  the download failed; trying codeload for $r ${t%.tar.gz}"
      download_once "https://codeload.github.com/$r/tar.gz/refs/tags/${t%.tar.gz}" "$out" "$@"
      return
      ;;
    */*/raw/*/*)
      # A file in a repository at a tag (.../raw/TAG/PATH): the contents API
      # serves the same bytes.
      local r2="${rest%%/raw/*}" p="${rest#*/raw/}"
      local ref="${p%%/*}" file="${p#*/}" a2=()
      local tok="${GH_TOKEN:-${GITHUB_TOKEN:-}}"
      [ -n "$tok" ] && a2=(-H "Authorization: Bearer $tok")
      echo "  the download failed; trying the contents API for $r2 $ref $file"
      download_once "https://api.github.com/repos/$r2/contents/$file?ref=$ref" "$out" "$@" ${a2[@]+"${a2[@]}"} \
        -H 'Accept: application/vnd.github.raw'
      return
      ;;
    */*/releases/download/*/*) ;;
    *) return 1 ;;
  esac
  repo="${rest%%/releases/download/*}"
  rest="${rest#*/releases/download/}"
  tag="${rest%%/*}"
  name="${rest#*/}"
  case "$name" in */*) return 1 ;; esac
  local auth=()
  local token="${GH_TOKEN:-${GITHUB_TOKEN:-}}"
  [ -n "$token" ] && auth=(-H "Authorization: Bearer $token")
  echo "  the download failed; trying the release API for $repo $tag $name"
  download_once "https://api.github.com/repos/$repo/releases/tags/$tag" "$out.release" ${auth[@]+"${auth[@]}"} \
    -H 'Accept: application/vnd.github+json' || rc=$?
  if [ "$rc" != 0 ]; then
    rm -f "$out.release"
    return "$rc"
  fi
  # The asset's API address is the last .../releases/assets/ID "url" before
  # its "name".
  api="$(grep -oE '"(url|name)": *"[^"]*"' "$out.release" |
    awk -v want="$name" '
      /^"url"/ { v = $0; sub(/^"url": *"/, "", v); sub(/"$/, "", v); if (v ~ /\/releases\/assets\/[0-9]+$/) last = v; next }
      { v = $0; sub(/^"name": *"/, "", v); sub(/"$/, "", v); if (v == want && last != "") { print last; exit } }')" || api=''
  rm -f "$out.release"
  [ -n "$api" ] || return 1
  download_once "$api" "$out" "$@" ${auth[@]+"${auth[@]}"} -H 'Accept: application/octet-stream'
}

# fetch URL FILE SHA256 [curl options]: download into the cache once, and
# check the file against its checksum on every run, so a corrupt or
# replaced cache entry is caught too.
#
# URL may list mirrors separated by spaces. Each round tries each address
# once, in order, and a github.com one the second way too
# (release_asset_via_api); a file is kept only when it has the SHA-256, so a
# mirror that answers with other bytes (an error page, a repacked archive)
# hands over to the next. An address that failed for a moment is tried again
# in the next round, after the next of DOWNLOAD_WAITS; one that answered
# otherwise, or with other bytes, is not.
fetch() {
  local url="$1" file="$2" sum="$3" u got rc rc2 w live next
  shift 3
  if [ -f "$file" ] && [ "$(sha256_of "$file")" = "$sum" ]; then return 0; fi
  read -r -a live <<<"$url"
  for w in $DOWNLOAD_WAITS ''; do
    next=()
    for u in ${live[@]+"${live[@]}"}; do
      echo "  fetching $u"
      rc=0
      download_once "$u" "$file.part" "$@" || rc=$?
      if [ "$rc" != 0 ]; then
        rc2=0
        release_asset_via_api "$u" "$file.part" "$@" || rc2=$?
        case "$rc2" in 0 | 75) rc="$rc2" ;; esac
      fi
      if [ "$rc" = 0 ]; then
        got="$(sha256_of "$file.part")"
        if [ "$got" = "$sum" ]; then
          mv "$file.part" "$file"
          return 0
        fi
        echo "  $u gave SHA-256 $got, expected $sum"
      elif [ "$rc" = 75 ]; then
        next+=("$u")
      fi
    done
    live=(${next[@]+"${next[@]}"})
    [ "${#live[@]}" -gt 0 ] && [ -n "$w" ] || break
    echo "  trying again in $w s"
    sleep "$w"
  done
  rm -f "$file.part"
  die "could not fetch $file with SHA-256 $sum from $url"
}

# gh_download ARGS...: gh ARGS, a release or run download that the job
# cannot go on without, tried again after each of DOWNLOAD_WAITS while gh's
# error is one of the moment: HTTP 5xx or 429, or the connection (reset,
# refused, timed out, its name not found, cut off). Any other error, a 404
# or a release or file not found among them, fails at once, as gh does. A
# release download tried again overwrites what a cut-off try left
# (--clobber). GH_TRY_SECONDS, when set, limits each try (timeout(1)); a try
# it ends is one of the moment. The caller checks the checksum.
gh_download() {
  local err rc w again=() lim=()
  [ -n "${GH_TRY_SECONDS:-}" ] && lim=(timeout "$GH_TRY_SECONDS")
  err="$(mktemp)"
  for w in $DOWNLOAD_WAITS ''; do
    rc=0
    ${lim[@]+"${lim[@]}"} gh "$@" ${again[@]+"${again[@]}"} 2>"$err" || rc=$?
    cat "$err" >&2
    [ "$rc" != 0 ] && [ -n "$w" ] || break
    [ "$rc" = 124 ] && [ -n "${GH_TRY_SECONDS:-}" ] ||
      grep -Eqi 'HTTP (5[0-9][0-9]|429)|connection reset|connection refused|i/o timeout|TLS handshake timeout|timeout awaiting response headers|context deadline exceeded|no such host|unexpected EOF|server sent GOAWAY|stream error' "$err" ||
      break
    echo "gh $1 $2 failed for now; trying again in $w s" >&2
    [ "$1 $2" = "release download" ] && again=(--clobber)
    sleep "$w"
  done
  rm -f "$err"
  return "$rc"
}
