//go:build linux

package main

/*
#cgo pkg-config: gtk+-3.0
#include <stdlib.h>
#include <gtk/gtk.h>

// A message box for a launch that cannot open its window. Without a display
// GTK does not start, and the message stays on stderr alone.
static void startup_dialog(const char *title, const char *msg) {
  if (!gtk_init_check(NULL, NULL)) return;
  GtkWidget *d = gtk_message_dialog_new(NULL, 0, GTK_MESSAGE_ERROR, GTK_BUTTONS_CLOSE, "%s", msg);
  gtk_window_set_title(GTK_WINDOW(d), title);
  gtk_dialog_run(GTK_DIALOG(d));
  gtk_widget_destroy(d);
  while (gtk_events_pending()) gtk_main_iteration();
}
*/
import "C"

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// markClosing: the window has closed and the shell is ending, which takes
// seconds after it (the server's stop, the page's helpers). A launch in that
// time waits for it to end and opens its own window (instance.go), where it
// was told before that this window, already gone, had been brought forward.
func (a *App) markClosing() { a.inst.MarkClosing() }

// startupDialog shows why the window cannot open, for a launch from the
// desktop, which has no terminal to read stderr in. From a terminal, and in
// the shell's self test, stderr is enough.
func startupDialog(title, msg string) {
	if os.Getenv("STUDIO_SHELL_TEST") == "1" || isTerminal(os.Stderr) {
		return
	}
	t, m := C.CString(title), C.CString(msg)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(m))
	C.startup_dialog(t, m)
}

// isTerminal: f is a terminal (a launch from one, which reads its stderr).
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
