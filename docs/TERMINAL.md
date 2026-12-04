# Terminal

The Terminal page opens a shell in the Studio. It has three targets:

- **This computer**: a login shell as the POSIX user the Studio runs as.
- **A host over ssh**: a login on an `ssh://` site, through the Studio user's
  own keys and `~/.ssh/config`. The sites come from the person's libraries,
  the hosts in `~/.ssh/config`, or a `user@host` typed in.
- **A cluster over pw ssh**: a login on a cluster, through the `pw` CLI. It
  runs with the viewer's own ACTIVATE credential (`PW_API_KEY`), never the
  deployment's, so people sharing one Studio act as themselves on the cluster.
  A person who has not signed in with their own credential is refused.

Leaving the page, or pressing Close, ends the shell.

## Identity

| Target | Runs as |
| --- | --- |
| This computer | the Studio's POSIX user |
| A host over ssh | the Studio user's ssh keys and config |
| A cluster over pw ssh | the viewer's ACTIVATE credential, passed in `PW_API_KEY` |

On a Studio with sign-in on, opening any terminal needs a signed-in person.
Plain ssh cannot separate people at the server: it uses the one user's keys.
Give each person their own key there if they must be distinct, or use pw ssh,
which does.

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
| `0x05` | server → page | an error sentence |

The server owns the PTY (`internal/terminal`); a different host may replace
the transport without changing the view.
