package gufi

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// LibDir is gufiLibDir: GUFI's lib directory beside its bin directory.
func LibDir(bin string) string { return filepath.Join(filepath.Dir(bin), "lib") }

// LibraryPathVar is the variable that puts GUFI's lib directory on the
// platform's loader path. On macOS it is the fallback path: with
// DYLD_LIBRARY_PATH set, every GUFI process took about 40 ms longer to
// start (a third of a search), and the fallback path finds the same
// libraries for a package that needs them. The app's own copy needs none
// (deploy/mac/check_gufi.sh).
func LibraryPathVar(goos string) string {
	if goos == "darwin" {
		return "DYLD_FALLBACK_LIBRARY_PATH"
	}
	return "LD_LIBRARY_PATH"
}

// darwinFallback is dyld's fallback path when DYLD_FALLBACK_LIBRARY_PATH
// is unset, kept after GUFI's lib directory when it is set.
const darwinFallback = "/usr/local/lib:/usr/lib"

// EnvOptions are gufiEnvFor's options.
type EnvOptions struct {
	// NoLibraries is libraries: false, for the indexer scripts: GUFI_BIN
	// alone, no PATH or loader path.
	NoLibraries bool
	// GOOS is the platform; "" is this one.
	GOOS string
}

// EnvFor is config.ts's gufiEnvFor: base and extra, GUFI_BIN, bin first
// on PATH, and GUFI's lib directory first on the loader's path unless it
// is a system directory or absent. base is os.Environ's form; the result
// is too, sorted.
func EnvFor(bin string, base []string, extra map[string]string, o EnvOptions) []string {
	env := map[string]string{}
	for _, kv := range base {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	orig := func(k string) string { return env[k] }
	join := func(parts ...string) string {
		var keep []string
		for _, p := range parts {
			if p != "" {
				keep = append(keep, p)
			}
		}
		return strings.Join(keep, string(os.PathListSeparator))
	}
	basePath := orig("PATH")
	goos := o.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	v := LibraryPathVar(goos)
	baseLib := orig(v)
	if goos == "darwin" && baseLib == "" {
		baseLib = darwinFallback
	}
	for k, x := range extra {
		env[k] = x
	}
	env["GUFI_BIN"] = bin
	if !o.NoLibraries {
		env["PATH"] = join(bin, basePath)
		lib := LibDir(bin)
		if lib != "/lib" && lib != "/usr/lib" {
			if _, err := os.Stat(lib); err == nil {
				env[v] = join(lib, baseLib)
			}
		}
	}
	out := make([]string, 0, len(env))
	for k, x := range env {
		out = append(out, k+"="+x)
	}
	sort.Strings(out)
	return out
}

// ExternalPattern is EXTERNAL_DB_PATTERN || null: the basename pattern of
// the external databases a walk attaches in each directory
// (STUDIO_EXTERNAL_DB_PATTERN, default `\.db$`; empty turns them off).
func ExternalPattern() *string {
	v, ok := os.LookupEnv("STUDIO_EXTERNAL_DB_PATTERN")
	if !ok {
		v = `\.db$`
	}
	if v == "" {
		return nil
	}
	return &v
}
