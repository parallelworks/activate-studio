//go:build !windows

package main

import "log/slog"

// shutDownLast: only Windows orders the programs it ends at sign-out.
func shutDownLast(*slog.Logger) {}
