# Shell helpers the desktop apps' build scripts share; source it after
# setting NAME, the script's name for messages (build_app, build_ocr, ...).

die() { echo "${NAME:-build}: $*" >&2; exit 1; }

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | awk '{print $1}'
}

# mac_arch: the architecture this Mac builds for, as the macOS archives'
# names spell it: arm64 (Apple silicon) or x86_64 (Intel).
mac_arch() {
  [ "$(uname -s)" = Darwin ] || die "runs on a Mac"
  case "$(uname -m)" in
    arm64 | x86_64) uname -m ;;
    *) die "runs on a Mac with Apple silicon or an Intel processor, not $(uname -m)" ;;
  esac
}

# fetch URL FILE SHA256 [curl options]: download into the cache once, and
# check the file against its checksum on every run, so a corrupt or
# replaced cache entry is caught too.
# release_asset_via_api URL FILE [CURL ARGS]: a github.com release download
# (https://github.com/OWNER/REPO/releases/download/TAG/NAME) fetched the
# second way, through the release API's asset address, which GitHub serves
# apart from the download host; a tag archive (.../archive/refs/tags/TAG.tar.gz)
# from codeload.github.com; a repository file (.../raw/TAG/PATH) from the
# contents API. GH_TOKEN or GITHUB_TOKEN, when set, lifts the
# API's rate limit. Fails for any other URL; the caller checks the hash.
release_asset_via_api() {
  local url="$1" out="$2" rest repo tag name api
  shift 2
  rest="${url#https://github.com/}"
  case "$rest" in
    */*/archive/refs/tags/*.tar.gz)
      # A tag's source archive: github.com redirects it to codeload, which
      # serves the same bytes.
      local r="${rest%%/archive/refs/tags/*}" t="${rest#*/archive/refs/tags/}"
      echo "  the download failed; trying codeload for $r ${t%.tar.gz}"
      curl -fsSL --retry 3 "$@" -o "$out" "https://codeload.github.com/$r/tar.gz/refs/tags/${t%.tar.gz}"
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
      curl -fsSL --retry 3 "$@" ${a2[@]+"${a2[@]}"} -H 'Accept: application/vnd.github.raw' -o "$out" \
        "https://api.github.com/repos/$r2/contents/$file?ref=$ref"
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
  # The asset's API address is the last .../releases/assets/ID "url" before
  # its "name".
  api="$(curl -fsSL --retry 3 ${auth[@]+"${auth[@]}"} -H 'Accept: application/vnd.github+json' \
      "https://api.github.com/repos/$repo/releases/tags/$tag" |
    grep -oE '"(url|name)": *"[^"]*"' |
    awk -v want="$name" '
      /^"url"/ { v = $0; sub(/^"url": *"/, "", v); sub(/"$/, "", v); if (v ~ /\/releases\/assets\/[0-9]+$/) last = v; next }
      { v = $0; sub(/^"name": *"/, "", v); sub(/"$/, "", v); if (v == want && last != "") { print last; exit } }')" || return 1
  [ -n "$api" ] || return 1
  curl -fsSL --retry 3 "$@" ${auth[@]+"${auth[@]}"} -H 'Accept: application/octet-stream' -o "$out" "$api"
}

# URL may list mirrors separated by spaces, tried in order. A mirror's file
# is kept only when it has the SHA-256, so one that answers with other bytes
# (an error page, a repacked archive) hands over to the next.
fetch() {
  local url="$1" file="$2" sum="$3" u got urls
  shift 3
  if [ -f "$file" ] && [ "$(sha256_of "$file")" = "$sum" ]; then return 0; fi
  read -r -a urls <<<"$url"
  for u in ${urls[@]+"${urls[@]}"}; do
    echo "  fetching $u"
    # Without a connect timeout, a host that drops connections holds each
    # of the four tries for the system's own timeout, minutes in all.
    if curl -fsSL --connect-timeout 10 --retry 3 "$@" -o "$file.part" "$u" || release_asset_via_api "$u" "$file.part" "$@"; then
      got="$(sha256_of "$file.part")"
      if [ "$got" = "$sum" ]; then
        mv "$file.part" "$file"
        return 0
      fi
      echo "  $u gave SHA-256 $got, expected $sum"
    fi
  done
  rm -f "$file.part"
  die "could not fetch $file with SHA-256 $sum from $url"
}

# el8_tools: on RHEL 8 and its rebuilds, a compiler and a Python new enough
# for GUFI and tesseract, which GCC 8 and Python 3.6 are not, first on the
# PATH. gcc-toolset's GCC links what it adds to the C++ runtime statically, so
# the binaries still need only the system's libstdc++. Does nothing elsewhere.
el8_tools() {
  [ "$(rpm -E '%{?rhel}' 2>/dev/null)" = 8 ] || return 0
  dnf install -y -q --setopt=install_weak_deps=False gcc-toolset-13-gcc-c++ gcc-toolset-13-binutils python3.11 >/dev/null
  set +u
  # shellcheck disable=SC1091  # a file of the package just installed
  . /opt/rh/gcc-toolset-13/enable
  set -u
  ln -sf /usr/bin/python3.11 /usr/local/bin/python3
}

# gcc_licenses DIR PREFIX: the GPL 3 and the GCC Runtime Library Exception
# into DIR, as PREFIX-COPYING3.txt and PREFIX-COPYING.RUNTIME.txt (needs
# CACHE_DIR and the pins).
gcc_licenses() {
  local dir="$1" prefix="$2" base="https://raw.githubusercontent.com/gcc-mirror/gcc/$GCC_LICENSE_TAG"
  fetch "$base/COPYING3" "$CACHE_DIR/gcc-COPYING3" "$GCC_COPYING3_SHA256"
  fetch "$base/COPYING.RUNTIME" "$CACHE_DIR/gcc-COPYING.RUNTIME" "$GCC_RUNTIME_EXCEPTION_SHA256"
  cp "$CACHE_DIR/gcc-COPYING3" "$dir/$prefix-COPYING3.txt"
  cp "$CACHE_DIR/gcc-COPYING.RUNTIME" "$dir/$prefix-COPYING.RUNTIME.txt"
}
