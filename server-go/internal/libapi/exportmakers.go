package libapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// An export kept on the server is a file in the shared export folder,
// named by its maker or by the time it was made, so a name is easy to
// guess. Who made each one is kept beside them, and where full exports are
// opened to everyone a person who is not an administrator may fetch only
// their own.

// makersFile holds, for each export's name, the key (viewerKey) of the
// person whose export wrote it last.
const makersFile = ".export-makers.json"

var makersMu sync.Mutex

func readMakers(dir string) map[string]string {
	m := map[string]string{}
	if b, err := os.ReadFile(filepath.Join(dir, makersFile)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// recordMakers notes who as the maker of each of files, in their folder.
func recordMakers(dir string, files []string, who string) error {
	makersMu.Lock()
	defer makersMu.Unlock()
	m := readMakers(dir)
	for _, f := range files {
		m[filepath.Base(f)] = who
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, makersFile+".*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, makersFile))
}

// madeBy is whether who made the export named name in dir.
func madeBy(dir, name, who string) bool {
	makersMu.Lock()
	defer makersMu.Unlock()
	w, ok := readMakers(dir)[name]
	return ok && w == who
}
