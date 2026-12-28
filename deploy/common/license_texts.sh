# The license texts the apps ship that are not in a source tree the build
# unpacks: kept in deploy/common/licenses (its README says where each comes
# from) and copied from there, so a build needs no other host for them.
# Source it after lib.sh; its gcc_licenses replaces lib.sh's, which
# downloads the texts.

LICENSES="$(cd "$(dirname "${BASH_SOURCE[0]}")/licenses" && pwd)"

# copy_license SRC DST SHA256: a license text, checked against its pin.
copy_license() {
  local src="$1" dst="$2" sum="$3" got
  [ -f "$src" ] || die "$src is missing"
  got="$(sha256_of "$src")"
  [ "$got" = "$sum" ] || die "$src has SHA-256 $got, expected $sum"
  cp "$src" "$dst"
}

# gcc_licenses DIR PREFIX: the GPL 3 and the GCC Runtime Library Exception
# into DIR, as PREFIX-COPYING3.txt and PREFIX-COPYING.RUNTIME.txt (needs the
# pins).
gcc_licenses() {
  copy_license "$LICENSES/gcc-COPYING3.txt" "$1/$2-COPYING3.txt" "$GCC_COPYING3_SHA256"
  copy_license "$LICENSES/gcc-COPYING.RUNTIME.txt" "$1/$2-COPYING.RUNTIME.txt" "$GCC_RUNTIME_EXCEPTION_SHA256"
}
