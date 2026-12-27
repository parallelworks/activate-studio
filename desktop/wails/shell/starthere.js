// A Restart or Reopen asked for in the window that takes longer than a
// moment shows the shell's start page, with what the stop waits for
// (App.showStartHere), keeping the Studio page's place (its hash). A page
// with text being edited and not saved stays where it is: leaving it would
// ask whether to, while saving is refused. So does a page that cannot say
// (one from before it could), as every page did before.
(function (u) {
  var unsaved = window.__studioUnsaved;
  if (typeof unsaved !== 'function' || unsaved()) return;
  location.replace(u + (window.__studioShell ? location.hash : ''));
})(__STUDIO_START__);
