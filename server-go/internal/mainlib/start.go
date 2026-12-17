package mainlib

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
	"github.com/parallelworks/activate-studio/server-go/internal/state"
)

// StartAccess is who may change files in the main library of a new Studio
// that people sign in to, where MAIN_LIBRARY_START does not say: "admins",
// "add" (everyone adds, administrators change) or "everyone".
const StartAccess = "admins"

// startRules are the settings of each choice (web/src/mainLibraryAccess.ts).
var startRules = map[string]Rule{
	"everyone": {AddersEveryone, EditorsEveryone},
	"add":      {AddersEveryone, EditorsAdmins},
	"admins":   {AddersAdmins, EditorsAdmins},
}

// Start saves who may change files in the main library of a new Studio that
// people sign in to, before anything else is written in its state. A Studio
// that ran before keeps what it has, saved or not. So does one with no
// administrator named, where nobody could change files or this setting, and
// one whose environment sets the rule (MAIN_LIBRARY_ADDERS,
// MAIN_LIBRARY_EDITORS).
func Start(cfg config.Config, log *slog.Logger) {
	if !cfg.AuthEnabled() || Getenv("MAIN_LIBRARY_ADDERS") != "" || Getenv("MAIN_LIBRARY_EDITORS") != "" {
		return
	}
	if !(state.Dir{Base: cfg.IndexBase}).New() {
		return
	}
	// An index kept apart from the rest is a Studio's too.
	if _, err := os.Lstat(cfg.GufiIndex); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	if RunsAs() == "" && strings.TrimSpace(Getenv("STUDIO_ADMINS")) == "" {
		log.Warn("main library: no administrator is named (STUDIO_ADMINS), so everyone who signs in can change its files")
		return
	}
	want := strings.TrimSpace(Getenv("MAIN_LIBRARY_START"))
	rule, ok := startRules[want]
	if !ok {
		if want != "" {
			log.Warn("main library: MAIN_LIBRARY_START is everyone, add or admins", "value", want)
		}
		want, rule = StartAccess, startRules[StartAccess]
	}
	s := settings.Open(cfg.IndexBase, cfg.KBRoot, true, nil)
	if err := s.Update(map[string]any{"mainLibraryAdders": rule.Adders, "mainLibraryEditors": rule.Editors}); err != nil {
		log.Warn("main library: who may change files could not be saved: " + err.Error())
		return
	}
	log.Info("main library: a new Studio", "mayChangeFiles", want)
}
