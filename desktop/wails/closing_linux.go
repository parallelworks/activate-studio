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

// Sends what GTK has queued for the display. Wails destroys the window
// after its main loop has ended, so the request that takes it off the
// screen waits in the queue until something sends it.
static void flush_display(void) {
  GdkDisplay *d = gdk_display_get_default();
  if (d) gdk_display_flush(d);
}

// The small window a launch shows while it waits for the last window's
// shell to end (stopnotice.go). Made hidden, shown without taking the focus
// (it opens by itself, after a wait, while the person may be typing in
// another program), and taken away with its events sent at once.
static GtkWidget *notice_win = NULL;
static GtkWidget *notice_label = NULL;

static int notice_open(const char *prg, const char *title, const char *msg) {
  // The name Wails gives (its ProgramName), set before GTK starts, as GTK
  // takes the windows' class from it then (Activate-studio): the small window
  // and the main window after it carry the class the main window has without
  // the small window (titlebar_linux.go).
  g_set_prgname(prg);
  if (!gtk_init_check(NULL, NULL)) return 0;
  GtkWidget *w = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  gtk_window_set_title(GTK_WINDOW(w), title);
  gtk_window_set_resizable(GTK_WINDOW(w), FALSE);
  gtk_window_set_focus_on_map(GTK_WINDOW(w), FALSE);
  gtk_window_set_position(GTK_WINDOW(w), GTK_WIN_POS_CENTER);
  GtkWidget *l = gtk_label_new(msg);
  gtk_label_set_line_wrap(GTK_LABEL(l), TRUE);
  gtk_label_set_max_width_chars(GTK_LABEL(l), 46);
  gtk_label_set_xalign(GTK_LABEL(l), 0);
  gtk_widget_set_margin_start(l, 20);
  gtk_widget_set_margin_end(l, 20);
  gtk_widget_set_margin_top(l, 16);
  gtk_widget_set_margin_bottom(l, 16);
  gtk_container_add(GTK_CONTAINER(w), l);
  // Closing it hides it; the launch goes on waiting.
  g_signal_connect(w, "delete-event", G_CALLBACK(gtk_widget_hide_on_delete), NULL);
  notice_win = w;
  notice_label = l;
  return 1;
}

static void notice_show(void) { if (notice_win) gtk_widget_show_all(notice_win); }

static void notice_set(const char *msg) {
  if (notice_label) gtk_label_set_text(GTK_LABEL(notice_label), msg);
}

static void notice_pump(void) {
  while (gtk_events_pending()) gtk_main_iteration_do(FALSE);
}

static void notice_close(void) {
  if (notice_win) gtk_widget_destroy(notice_win);
  notice_win = NULL;
  notice_label = NULL;
  GdkDisplay *d = gdk_display_get_default();
  if (d) gdk_display_flush(d);
  while (gtk_events_pending()) gtk_main_iteration_do(FALSE);
}
*/
import "C"

import (
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// markClosing: the window has closed and the shell is ending, which takes
// seconds after it (the server's stop, the page's helpers). A launch in that
// time waits for it to end and opens its own window (instance.go), where it
// was told before that this window, already gone, had been brought forward.
func (a *App) markClosing() { a.inst.MarkClosing() }

// windowGone takes the closed window off the screen now, on GTK's thread
// (OnShutdown runs there, after Wails destroyed the window). It stayed on
// the screen, its page drawn, until the process ended.
func windowGone() { C.flush_display() }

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

// GTK keeps to the thread it started on. The launch's small window starts
// it before Wails does, so the main goroutine stays on the main thread from
// the start, as Wails puts it there itself later.
func init() { runtime.LockOSThread() }

// gtkNotice is the small window, through GTK.
type gtkNotice struct{}

// newNoticeWindow is the small window; without a display it does not open.
func newNoticeWindow() noticeWindow {
	if os.Getenv("STUDIO_SHELL_TEST") == "1" {
		return nil
	}
	return gtkNotice{}
}

func (gtkNotice) open(title, text string) bool {
	gdkBackendAsWails()
	p, t, m := C.CString(programName), C.CString(title), C.CString(text)
	defer C.free(unsafe.Pointer(p))
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(m))
	return C.notice_open(p, t, m) != 0
}

func (gtkNotice) show() { C.notice_show() }

func (gtkNotice) set(text string) {
	m := C.CString(text)
	defer C.free(unsafe.Pointer(m))
	C.notice_set(m)
}

func (gtkNotice) pump()  { C.notice_pump() }
func (gtkNotice) close() { C.notice_close() }
