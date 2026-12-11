# Terminal

The terminal is a panel pulled up from the bottom of any page, not a page of
its own. The terminal icon at the top of the navigation, beside the Studio's
mark, or Ctrl and the backquote key toggles it; it stays open as the person
moves between pages, its top edge drags to resize, and a tab holds the
shells of one place. Split puts a second shell beside the first in the tab;
**…**, unsplit, moves it into a tab of its own. Closing the panel ends every
shell, after a word if one is still running; a tab's **×** ends the shells of
that tab.

It has four targets:

- **This computer**: a login shell as the POSIX user the Studio runs as.
  Offered only when sign-in is off: with sign-in on that shell would act as
  the Studio's account, which no person may borrow (the rule
  `agentsites.LocalSiteAllowed` states for the Code page).
- **A host over ssh**: a login on an `ssh://` site, through the Studio user's
  own keys and `~/.ssh/config`. The sites come from the person's libraries:
  the Studio only offers a host it already reaches, so a host named solely in
  `~/.ssh/config` is not offered. If the connection still fails, the shell
  shows ssh's own message.
- **A cluster over pw ssh**: a login on a cluster, through the `pw` CLI,
  offered only while the cluster answers (its status is `active` or `on`); a
  stopped cluster would open a dead tab. It runs with the viewer's own
  ACTIVATE credential (`PW_API_KEY`), never the deployment's, so people
  sharing one Studio act as themselves on the cluster. A person who has not
  signed in with their own credential is refused.
- **A library**: a shell in the library's folder, on the system that holds
  it, by the same rules as that system's own target above. The page names
  the library (`kind=library&library=<id>`) and the server finds its system
  and folder from what it keeps (`kb.LibraryRoots`), so a page cannot name a
  folder of its own. Over ssh the login runs `cd` there, then the person's
  login shell; `pw ssh` gives a command no tty, so on a cluster the `cd` is
  typed into the shell once it starts. A library on this computer is offered
  only where this computer is. The chevron lists them
  (`GET /api/terminal/libraries`) above the hosts and clusters.

The toolbar follows ACTIVATE's: the title, the tabs, then **+** and the
chevron beside it (where a shell starts), split, **…** (split, unsplit, clear,
close), maximize and close. **+** opens a shell at once.

The panel asks before ending a shell that is still running.

## Identity

| Target | Runs as |
| --- | --- |
| This computer | the Studio's POSIX user, offered only with sign-in off |
| A host over ssh | the Studio user's ssh keys and config |
| A cluster over pw ssh | the viewer's ACTIVATE credential, passed in `PW_API_KEY` |

On a Studio with sign-in on, opening a remote terminal needs a signed-in
person, and this computer is not offered. Plain ssh cannot separate people at
the server: it uses the one user's keys. Give each person their own key there
if they must be distinct, or use pw ssh, which does.

The shell on this computer runs with this process's environment minus the
variables whose names mark a credential (`platform.WithoutSecrets`), so it
does not inherit the deployment's `PW_API_KEY` or model keys.

## The shared view

The component that draws the terminal is the one proposed for
`@parallelworks/ui` in
[parallelworks/foundation#859](https://github.com/parallelworks/foundation/issues/859):
xterm.js with the fit, unicode11, web-links, clipboard and WebGL addons, the
kitty keyboard handling Pwtty has, and a connection object the host supplies
(`write`, `resize`, `onData`, `onExit`). That change is not published yet, so
the Studio keeps its own copy in `web/src/terminal/`, matching the proposed
interface. When the package exports it, `web/src/terminal/connection.ts`
becomes a re-export and `Terminal.tsx` is deleted.

The Studio's transport is a WebSocket at `/api/terminal/socket`. Binary
frames carry one byte of type and the payload:

| Byte | Direction | Meaning |
| --- | --- | --- |
| `0x01` | page → server | resize, `{"cols":N,"rows":N}` |
| `0x02` | page → server | the bytes typed |
| `0x03` | server → page | the PTY's output |
| `0x04` | server → page | exit, `{"code":N}` |
| `0x05` | server → page | an error sentence, for a host that fails after the socket opens |

This server refuses a target before the socket opens (an HTTP answer, which
the page reads through `/api/terminal/ready`), so its own sockets never send
`0x05`; the view still handles it for a host that fails later.

The server owns the PTY (`internal/terminal`); a different host may replace
the transport without changing the view.
