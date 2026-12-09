package cloudhome

import (
	"os"
	"os/user"
	"path"
	"strings"
)

// Move is a folder of the Studio's under home, the workflow's input that
// says where it is, and where to move it ("" where there is nowhere).
type Move struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// Note is what Settings says where the Studio's own data is under home on
// the cloud cluster it was started on: Storage is the account's folder on
// shared storage there, "" for none.
type Note struct {
	Storage string `json:"storage"`
	Moves   []Move `json:"moves"`
}

// StudioNote is the note for a Studio that keeps its settings, chats and
// libraries in index (INDEX_BASE) and its knowledge base in kb; nil where
// neither is under home on a cloud cluster, or home there is itself on
// shared storage.
func StudioNote(index, kb string) *Note {
	if !IsCloud(StudioProvider(), "") {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	b, _ := os.ReadFile("/proc/mounts")
	account := os.Getenv("USER")
	if u, err := user.Current(); err == nil {
		account = u.Username
	}
	return studioNote(index, kb, home, account, Parse(string(b)))
}

func studioNote(index, kb, home, account string, all []Mount) *Note {
	if HomeShared(all, home) {
		return nil
	}
	n := &Note{Storage: studioStorage(all, home, account)}
	add := func(field, from string) {
		if from == "" || !Under(from, home) {
			return
		}
		to := ""
		if n.Storage != "" {
			to = n.Storage + "/" + path.Base(from)
		}
		n.Moves = append(n.Moves, Move{field, from, to})
	}
	field, from := studioFolder(index, home)
	add(field, from)
	add("Knowledge Base Directory", kb)
	if len(n.Moves) == 0 {
		return nil
	}
	return n
}

// studioFolder is the workflow's input that places index, and the folder
// it names: the Work Directory, where index is the workflow's own place in
// it (data/index, or studio-index in a scheduler job), else the Index
// Directory.
func studioFolder(index, home string) (field, folder string) {
	for _, in := range []string{"/data/index", "/studio-index"} {
		if w := strings.TrimSuffix(index, in); w != index && w != home && Under(w, home) {
			return "Work Directory", w
		}
	}
	return "Index Directory", index
}

// studioStorage is the account's own folder, there or that it can make, on
// the first shared storage it can write to. A bucket is not one: the
// Studio's databases cannot be kept there (deploy/workflow.yaml's setup
// chooses the same way).
func studioStorage(all []Mount, home, account string) string {
	if account == "" {
		return ""
	}
	for _, m := range Shared(all, home) {
		if m.Kind == "bucket" {
			continue
		}
		own := path.Join(m.Path, account)
		check := m.Path
		if st, err := os.Stat(own); err == nil && st.IsDir() {
			check = own
		}
		if writable(check) {
			return own
		}
	}
	return ""
}
