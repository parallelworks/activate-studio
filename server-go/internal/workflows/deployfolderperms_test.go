package workflows

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/updates"
)

// The launch's check of the shared library's folder permissions, run by its
// dry run over folders made for it: with no choice and none required the
// launch is as it was, and a choice on, one that cannot be read, or one
// required stops only a version older than the mark.
func TestTheLaunchChecksFolderPermissions(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the launch runs on Linux")
	}
	for _, c := range []string{"sh", "timeout", "sort", "tar", "readlink"} {
		if _, err := exec.LookPath(c); err != nil {
			t.Skip(err)
		}
	}
	out, err := exec.Command("sh", "../../../scripts/launch-folder-permissions-dryrun.sh", "../../../deploy/workflow.yaml").CombinedOutput()
	if err != nil || !strings.Contains(string(out), " as expected") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// The mark is the updater's: the first release that knows the setting, the
// same in the workflow as in versions.go, both empty until one is out.
func TestTheLaunchsFirstFolderPermissionsReleaseIsTheUpdaters(t *testing.T) {
	b, err := os.ReadFile("../../../deploy/workflow.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\s*FIRST=(\S*)$`).FindAllSubmatch(b, -1)
	if len(m) != 1 {
		t.Fatalf("%d FIRST= lines in the check", len(m))
	}
	if got := string(m[0][1]); got != updates.FirstFolderPermissionsRelease {
		t.Errorf("the launch's FIRST=%q, versions.go's %q", got, updates.FirstFolderPermissionsRelease)
	}
}

// Every placement calls the check, and the setting reaches the server.
func TestEveryLaunchCallsTheCheck(t *testing.T) {
	b, err := os.ReadFile("../../../deploy/workflow.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if n := regexp.MustCompile(`(?m)^\s*fp "`).FindAllStringIndex(s, -1); len(n) != 3 {
		t.Errorf("fp is called %d times, not at the bundle, the image and the scheduler's image", len(n))
	}
	if strings.Count(s, "fp() {") != 1 {
		t.Error("the check is not defined once")
	}
	for _, w := range []string{
		`echo "export STUDIO_FOLDER_PERMISSIONS=required" >> ${SCRIPT}`,
		`${STUDIO_FOLDER_PERMISSIONS:+--env STUDIO_FOLDER_PERMISSIONS=required}`,
		`${FOLDER_PERMS:+--env STUDIO_FOLDER_PERMISSIONS=required}`,
	} {
		if !strings.Contains(s, w) {
			t.Errorf("missing: %s", w)
		}
	}
}

// The check reads the choice as the Studio writes it: Go's JSON escapes a
// main folder's &, <, >, quotes, backslashes and line separators, and the
// choice for such a folder still stops an older version.
func TestTheLaunchReadsAChoiceAsTheStudioWritesIt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the launch runs on Linux")
	}
	for _, c := range []string{"sh", "timeout", "sort", "readlink", "sed", "awk"} {
		if _, err := exec.LookPath(c); err != nil {
			t.Skip(err)
		}
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fp.sh")
	ex := exec.Command("sh", "-c", `awk '/<< .FP_EOF.$/ { on = 1; next } /^ *FP_EOF$/ { on = 0 } on { sub(/^          /, ""); print }' "$1" | sed 's/${{ inputs.access_settings.folder_permissions }}/false/' > "$2"`, "_", "../../../deploy/workflow.yaml", script)
	if out, err := ex.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, name := range []string{"R&D", "a<b>c", `say "hi"`, `back\slash`, "line\u2028sep\u2029", "plain"} {
		t.Run(name, func(t *testing.T) {
			kb, base := filepath.Join(dir, "lib-"+name, "kb"), filepath.Join(dir, "base-"+name)
			if err := os.MkdirAll(kb, 0o755); err != nil {
				t.Fatal(err)
			}
			os.MkdirAll(base, 0o700)
			if err := config.SaveIndexAccess(base, config.IndexAccess{On: true, Root: config.RootOf(kb), KBRoot: kb}); err != nil {
				t.Fatal(err)
			}
			run := func(in, was string) (string, bool) {
				out, err := exec.Command("sh", "-c", `. "$1" && fp "$2" "$3" "$4" "$5"`, "_", script, in, was, base, kb).CombinedOutput()
				return string(out), err == nil
			}
			if out, went := run("v1.230", "v1.240"); went || !strings.Contains(out, "are on") {
				t.Errorf("on for %q, an older version: launched (%s)", kb, out)
			}
			if out, went := run("v1.241", "v1.240"); !went {
				t.Errorf("on for %q, a newer version: stopped (%s)", kb, out)
			}
			off := filepath.Join(dir, "other-"+name)
			os.MkdirAll(off, 0o755)
			config.SaveIndexAccess(base, config.IndexAccess{On: true, Root: config.RootOf(off), KBRoot: off})
			if out, went := run("v1.230", "v1.240"); !went {
				t.Errorf("on for another folder than %q: stopped (%s)", kb, out)
			}
		})
	}
}
