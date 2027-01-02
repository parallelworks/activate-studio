package conversations

import (
	"slices"
	"strings"
)

// maxWrote is how many files a chat keeps as its own; the oldest go first
// past it.
const maxWrote = 500

// WroteFile is a file a chat's own tools wrote, by its library's id.
type WroteFile struct {
	Library string `json:"library"`
	Path    string `json:"path"`
}

// KeepWrote keeps, as a chat's own, the files open of a library, which its
// tools just wrote, and forgets closed: paths that now hold what the chat
// did not write.
func (s *Store) KeepWrote(conversationID, library string, open, closed []string) {
	s.changeWrote(conversationID, func(was []WroteFile) []WroteFile {
		out := slices.DeleteFunc(was, func(f WroteFile) bool {
			return f.Library == library && (slices.Contains(open, f.Path) || slices.Contains(closed, f.Path))
		})
		for _, p := range open {
			out = append(out, WroteFile{library, p})
		}
		return out
	})
}

// MoveWrote follows a move or a copy from from to to, a file or a folder:
// the chat's own files under from are its own under to, and no others
// there are, as what was at to is gone. A move leaves none at from.
func (s *Store) MoveWrote(conversationID, library, from, to string, copied bool) {
	under := func(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }
	s.changeWrote(conversationID, func(was []WroteFile) []WroteFile {
		var out []WroteFile
		for _, f := range was {
			in := f.Library == library
			if in && under(f.Path, from) {
				out = append(out, WroteFile{library, to + f.Path[len(from):]})
				if !copied {
					continue
				}
			} else if in && under(f.Path, to) {
				continue
			}
			out = append(out, f)
		}
		return out
	})
}

// changeWrote changes a chat's own files, and stores the chat where that
// changed them.
func (s *Store) changeWrote(conversationID string, change func([]WroteFile) []WroteFile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return
	}
	out := change(slices.Clone(c.Wrote))
	if len(out) > maxWrote {
		out = out[len(out)-maxWrote:]
	}
	if slices.Equal(out, c.Wrote) {
		return
	}
	c.Wrote = out
	s.persist()
}
