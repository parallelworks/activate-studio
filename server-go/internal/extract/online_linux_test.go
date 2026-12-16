package extract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/dataless"
	"golang.org/x/sys/unix"
)

// Files that are online only (here the Linux stand-in, an extended
// attribute) are passed by and counted, text files included, and a pass
// that is to download them reads them.
func TestOnlineOnlyFilesAreCountedNotRead(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(kb, "here.docx"), docx(t, "on this computer"))
	put(t, filepath.Join(kb, "cloud.docx"), docx(t, "in the cloud"))
	put(t, filepath.Join(kb, "cloud.md"), []byte("cloud notes"))
	put(t, filepath.Join(kb, "here.md"), []byte("local notes"))
	for _, f := range []string{"cloud.docx", "cloud.md"} {
		if err := unix.Setxattr(filepath.Join(kb, f), "user.studio.test-dataless", []byte("1"), 0); err != nil {
			t.Skipf("no user extended attributes here: %v", err)
		}
	}
	t.Setenv(dataless.MarkEnv, "user.studio.test-dataless")
	x := newX(t, Options{Jobs: 2})
	s, err := x.Run(context.Background(), PassOptions{KBRoot: kb, CacheRoot: cache})
	if err != nil {
		t.Fatal(err)
	}
	if s.OnlineOnly != 2 || s.Written != 1 || s.Files != 1 {
		t.Fatalf("%+v", s)
	}
	if _, err := os.Stat(CacheFile(cache, "cloud.docx")); err == nil {
		t.Fatal("an online only file was read")
	}
	// Nothing else to read: the pass need not start, and says the count.
	if reused, online, ok, err := x.UnchangedOnline(context.Background(), PassOptions{KBRoot: kb, CacheRoot: cache}); err != nil || !ok || online != 2 || reused != 1 {
		t.Fatalf("unchanged: %d %d %v %v", reused, online, ok, err)
	}
	// Downloading them, the pass reads them.
	x.SetDownload(true)
	if _, _, ok, _ := x.UnchangedOnline(context.Background(), PassOptions{KBRoot: kb, CacheRoot: cache}); ok {
		t.Fatal("with downloads on, the online only document is still to read")
	}
	s, err = x.Run(context.Background(), PassOptions{KBRoot: kb, CacheRoot: cache})
	if err != nil {
		t.Fatal(err)
	}
	if s.OnlineOnly != 0 || s.Written != 1 || !strings.Contains(read(t, CacheFile(cache, "cloud.docx")), "in the cloud") {
		t.Fatalf("%+v", s)
	}
}

// A document online only whose download fails, with downloads on, is
// named with that reason; the others are read.
func TestFailedDownloadIsNamed(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(kb, "gone.docx"), docx(t, "never here"))
	put(t, filepath.Join(kb, "came.docx"), docx(t, "downloaded"))
	for f, v := range map[string]string{"gone.docx": dataless.Unavailable, "came.docx": "1"} {
		if err := unix.Setxattr(filepath.Join(kb, f), "user.studio.test-dataless", []byte(v), 0); err != nil {
			t.Skipf("no user extended attributes here: %v", err)
		}
	}
	t.Setenv(dataless.MarkEnv, "user.studio.test-dataless")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	x := newX(t, Options{Jobs: 2, Download: true})
	s, err := x.Run(context.Background(), PassOptions{KBRoot: kb, CacheRoot: cache})
	if err != nil {
		t.Fatal(err)
	}
	if s.Written != 1 || s.UnreadCount != 1 || s.Unread[0] != (Unread{"gone.docx", ReasonDownload}) {
		t.Fatalf("%+v", s)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, "studio-stage-*")); len(left) != 0 {
		t.Fatalf("copies left behind: %v", left)
	}
}
