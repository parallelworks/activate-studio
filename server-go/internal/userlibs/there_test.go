package userlibs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/cloudhome"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

func TestThereLooksForEachFolder(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "studio"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", thereSh, "_", "~/studio", "~/gone", filepath.Join(home, "studio"), "/no/such/folder", "~")
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got := strings.Fields(string(out)); strings.Join(got, " ") != "1 0 1 0 1" {
		t.Fatalf("got %q", got)
	}
}

func TestGoneLineSaysWhatIsGoneAndWhatToDo(t *testing.T) {
	yes := true
	idx := "/home/ann/.activate-studio/indexes/papers-1/papers"
	built := &libraries.UserDef{Label: "Papers", IndexRoot: &idx, Build: &libraries.RemoteBuild{IndexDir: "/home/ann/.activate-studio/indexes/papers-1"}}
	connected := &libraries.UserDef{Label: "Old", IndexRoot: &idx, Existing: &yes}
	w := &cloudhome.Where{Cluster: "c1", Cloud: true, Home: "/home/ann"}
	for _, c := range []struct {
		d             *libraries.UserDef
		folder, index string
		fGone, iGone  bool
		w             *cloudhome.Where
		want          string
	}{
		{built, "/home/ann/papers", idx, true, true, w, "/home/ann/papers on c1 is gone, and so is its index. c1 is a cloud cluster: home there is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed. Remove it from the list, or rebuild it once the folder is back."},
		{built, "/shared/papers", idx, false, true, w, "Its index " + idx + " on c1 is gone. c1 is a cloud cluster: home there is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed. Rebuild makes it again from the folder."},
		{built, "/data/papers", "/data/idx", true, false, nil, "/data/papers on c1 is gone. Search finds what its index still holds. Remove it from the list, or rebuild it once the folder is back."},
		{connected, "", idx, false, true, nil, "Its index " + idx + " on c1 is gone. Remove it from the list, or connect the index again where it is now."},
	} {
		if got := goneLine(c.d, "c1", c.folder, c.index, c.fGone, c.iGone, c.w); got != c.want {
			t.Errorf("got  %q\nwant %q", got, c.want)
		}
	}
}

func TestLibFolders(t *testing.T) {
	yes := true
	idx, root := "/x/idx/papers", "/home/ann/papers"
	if f, i := libFolders(&libraries.UserDef{SourceRoot: &root, IndexRoot: &idx}); f != root || i != idx {
		t.Errorf("built: %q %q", f, i)
	}
	if f, i := libFolders(&libraries.UserDef{SourceRoot: &root, IndexRoot: &idx, Existing: &yes}); f != "" || i != idx {
		t.Errorf("connected: %q %q", f, i)
	}
	if f, _ := libFolders(&libraries.UserDef{SourceDir: "/data"}); f != "/data" {
		t.Errorf("source dir: %q", f)
	}
}
