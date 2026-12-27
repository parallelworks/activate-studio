package main

import "github.com/parallelworks/activate-studio/desktop/wails/pikoterm"

// findTerminal: Open in a terminal is not on Windows yet (activate-studio
// piko is not either), so the page hides it.
func findTerminal() (name, path, launcher string) { return "", "", "" }

func openPikoTerminal(string) error { return pikoterm.ErrNoTerminal }
