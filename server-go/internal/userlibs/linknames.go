package userlibs

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
)

// linkNamesSh goes down from the folder $1 by inode numbers ($3...), as
// the account it runs as may: in each folder it may list, it takes every
// entry with the next number (stat's, so a mount point gives the mounted
// folder's), goes into folders only (never through a link), and prints
// each name it took as "depth name\0", the last as "depth kind open
// name\0": kind f a file, d a folder, o anything else; open 1 where the
// account may read the file, or list and enter the folder, else 0. The
// Studio judges. With no number, "T\0" where it may list and enter the top
// folder. It is told no name, and nothing of what the Studio found. Where
// find has no -printf, stat gives the numbers (-c on GNU and busybox, -f
// on BSD). Folders are entered as ./name with CDPATH unset, so a folder
// named "-", or one CDPATH also holds, is the library's own.
const linkNamesSh = `unset CDPATH; cd -- "$1" 2>/dev/null || exit 0
shift
nums=("$@"); last=$((${#nums[@]} - 1))
listable() { [ -d "$1" ] && [ ! -L "$1" ] && [ -r "$1" ] && [ -x "$1" ]; }
if find . -maxdepth 0 -printf '' >/dev/null 2>&1; then
  ents() { find . -mindepth 1 -maxdepth 1 -printf '%i/%f\0' 2>/dev/null | LC_ALL=C grep -a -z -e "^$1/"; }
else
  ents() { local e i; for e in * .[!.]* ..?*; do { [ -e "$e" ] || [ -L "$e" ]; } || continue; i=$(stat -c %i -- "$e" 2>/dev/null || stat -f %i -- "$e" 2>/dev/null) || continue; [ "$i" = "$1" ] && printf '%s/%s\0' "$i" "$e"; done; }
fi
if [ ${#nums[@]} -eq 0 ]; then listable . && printf 'T\0'; exit 0; fi
walk() {
  local d=$1 rec name k o
  [ -r . ] && [ -x . ] || return 0
  while IFS= read -r -d '' rec; do
    [ "${rec%%/*}" = "${nums[$d]}" ] || continue
    name=${rec#*/}
    [ -n "$name" ] && [ ! -L "$name" ] || continue
    if [ "$d" -eq "$last" ]; then
      o=0
      if [ -d "$name" ]; then k=d; listable "$name" && o=1
      elif [ -f "$name" ]; then k=f; [ -r "$name" ] && o=1
      else k=o; fi
      printf '%d %s %s %s\0' "$d" "$k" "$o" "$name"
    elif [ -d "$name" ]; then
      printf '%d %s\0' "$d" "$name"
      ( cd -- "./$name" 2>/dev/null && walk $((d + 1)) )
    fi
  done < <(ents "${nums[$d]}")
}
walk 0
`

// linkWaysMax is the most ways down a link's answer may give: an honest
// one gives one, or a few where the item has hard links. Past it the link
// opens nothing, so an account answering for itself cannot send many
// guessed paths at once and learn which is the record's.
const linkWaysMax = 100

// parseLinkNames is linkNamesSh's answer for n numbers: each way down it
// found, as the names it took one for one and what it says the last is,
// and whether the top folder opens (n 0). None past linkWaysMax.
func parseLinkNames(raw []byte, n int) (ways []kb.LinkWay, top bool) {
	var stack []string
	for _, rec := range bytes.Split(raw, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		if string(rec) == "T" {
			top = n == 0
			continue
		}
		ds, name, ok := strings.Cut(string(rec), " ")
		d, err := strconv.Atoi(ds)
		if !ok || err != nil || d < 0 || d >= n || d > len(stack) {
			return nil, false
		}
		var w kb.LinkWay
		if d == n-1 {
			// "kind open name"
			if len(name) < 4 || !strings.Contains("fdo", name[:1]) || name[1] != ' ' || (name[2] != '0' && name[2] != '1') || name[3] != ' ' {
				return nil, false
			}
			w.Kind, w.Open, name = name[0], name[2] == '1', name[4:]
		}
		if name == "" || strings.Contains(name, "/") {
			return nil, false
		}
		stack = append(stack[:d], name)
		if d == n-1 {
			if len(ways) == linkWaysMax {
				return nil, false
			}
			w.Names = append([]string(nil), stack...)
			ways = append(ways, w)
		}
	}
	return ways, top
}

// NamesAsPerson is kb.LinkPlaces': the ways down lib's top folder by inos
// that the person's account finds itself.
func (s spaceFiles) NamesAsPerson(r *http.Request, lib kb.Library, inos []string) ([]kb.LinkWay, bool, error) {
	m := s.m
	t, err := m.engine().Target(lib.IndexRoot)
	if err != nil {
		return nil, false, m.personUnreached(r, lib, err)
	}
	if t == nil || !t.AsPerson || !strings.HasPrefix(t.SourceRoot, "/") {
		return nil, false, nil
	}
	argv := append([]string{"bash", "-c", linkNamesSh, "_", t.SourceRoot}, inos...)
	res, err := transfers.PoolRunner{P: m.Pool}.Run(remote.AsPersonReading(r.Context()), t.Site, t.Key, argv, lookWait)
	if err != nil {
		return nil, false, m.personUnreached(r, lib, err)
	}
	ways, top := parseLinkNames(res.Raw, len(inos))
	return ways, top, nil
}
