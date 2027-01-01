package extdb

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// sameInode gives the file named name in folder dir of the index tree the
// inode of the file named like in folder from, in its entries, its words
// and its rows of GUFI's tables, as a library whose folders are on two
// disks has them: inodes are counted on each disk on its own.
func sameInode(t *testing.T, bin, tree, from, like, dir, name string) {
	t.Helper()
	inode := func(dir, name string) string {
		out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), filepath.Join(tree, dir, "db.db"), "SELECT inode FROM entries WHERE name = "+quote(name)+";").Output()
		ino := strings.TrimSpace(string(out))
		if err != nil || ino == "" {
			t.Fatalf("inode of %s: %v %q", name, err, out)
		}
		return ino
	}
	ino, was := inode(from, like), inode(dir, name)
	run := func(db, stmt string) {
		if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), db, stmt).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%s: %v %s", db, err, out)
		}
	}
	run(filepath.Join(tree, dir, "db.db"), "UPDATE entries SET inode = "+ino+" WHERE name = "+quote(name)+";")
	shards, _ := filepath.Glob(filepath.Join(tree, dir, "ext_*.db"))
	if len(shards) == 0 {
		run(filepath.Join(tree, dir, "db.db"), "UPDATE words SET tinode = "+quote(ino)+" WHERE fname = "+quote(name)+";")
	}
	for _, db := range shards {
		run(db, "UPDATE ext_assets SET inode = "+quote(ino)+" WHERE CAST(inode AS TEXT) = "+quote(was)+"; UPDATE ext_bm25 SET inode = "+quote(ino)+" WHERE CAST(inode AS TEXT) = "+quote(was)+";")
	}
}

// What an excluded word leaves out is of one folder. A walk thread reads
// a folder whose file holds "alarm", then a folder on another disk whose
// file without it has the same inode: before, the second file was left
// out as well, as the list of the files left out was kept by inode alone
// and the first folder's row stayed. Both orders, in one thread, in the
// Studio's tables (read in -E, and through --internal-copy) and in GUFI's.
func TestAFileLeftOutInOneFolderIsNotLeftOutInAnother(t *testing.T) {
	bin := convertBin(t)
	for _, alarmFirst := range []bool{true, false} {
		alarm, clean := "logs/alarm-note.txt", "logs/later/clean.txt"
		if !alarmFirst {
			alarm, clean = "logs/later/alarm-note.txt", "logs/clean.txt"
		}
		for _, c := range []struct{ convert, guard bool }{{false, false}, {false, true}, {true, false}} {
			convert := c.convert
			src, tree := studioTree(t, bin, map[string]string{alarm: "The compressor alarm sounded twice.", clean: "The compressor ran quietly all night."}, nil, nil)
			lim := gufi.WalkLimits{Names: 5, Paths: 5, Words: 30, WordsPerDir: 10, StudioText: true, Guard: c.guard}
			if convert {
				if _, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin}); err != nil {
					t.Fatal(err)
				}
				ext := `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`
				lim = gufi.WalkLimits{Names: 5, Paths: 5, Words: 30, WordsPerDir: 10, External: &ext, CommonOnly: true}
			}
			sameInode(t, bin, tree, filepath.Dir(alarm), "alarm-note.txt", filepath.Dir(clean), "clean.txt")
			stages := gufi.OnePassStages("compressor -alarm", lim, []string{tree}, nil, nil)
			args := append([]string{"-n", "1", "-d", "\x1e", "-a", "1", "--no-print-sql-on-err"}, stages...)
			out, err := exec.Command(filepath.Join(bin, "gufi_query"), append(args, tree)...).Output()
			if err != nil {
				t.Fatalf("gufi_query: %v", err)
			}
			var got []string
			for _, r := range gufi.WalkRows(string(out), []string{tree}, []string{tree}) {
				got = append(got, filepath.Base(r.Path))
			}
			if !slices.Contains(got, "clean.txt") || slices.Contains(got, "alarm-note.txt") {
				t.Errorf("alarm first %v, GUFI's tables %v, guarded %v: %v", alarmFirst, convert, c.guard, got)
			}
		}
	}
}
