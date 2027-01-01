// A Restart or Reopen asked for in the window that takes longer than a
// moment shows the shell's start page, with what the stop waits for
// (App.showStartHere), keeping the Studio page's place (its hash). A page
// with text being edited and not saved stays where it is: leaving it would
// ask whether to, while saving is refused. So does a page that cannot say
// (one from before it could), as every page did before. During a move to
// another port the place is the one the move asked for (hash), which the
// shell opens too once the server answers: the start page and the shell
// then open the same address, whichever goes last.
(function (u, hash) {
  var unsaved = window.__studioUnsaved;
  if (typeof unsaved !== 'function' || unsaved()) return;
  location.replace(u + (hash || (window.__studioShell ? location.hash : '')));
})(__STUDIO_START__, __STUDIO_HASH__);
