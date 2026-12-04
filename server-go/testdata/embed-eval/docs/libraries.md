# Libraries

A library is an index the Studio has mounted. The knowledge base the server
builds and owns is the first library; it is the only one the Studio writes
to, and every request that does not name a library means it, so nothing
that existed before libraries has changed. Any other library is read only
(a site's index built by root on a schedule, an index someone handed over
on a drive, or an index the Studio builds itself of a folder on this
computer), except those written as the person: My library, a folder
shared with them for writing, and an index they built on one of their
own systems ([Indexes built on a remote computer](#indexes-built-on-a-remote-computer)).

## What the libraries are called

The names follow whether people sign in, so each mode has one My library.

- Sign-in off (the Mac and Linux apps, a Studio one person uses): the main
  library is the person's own folder, read and written as them, and its
  default name is **My library** (`settings.MainLabelPersonal`). A folder of
  their own on a remote computer (Add a library, the computer, the
  folder) is another library, named by its folder and shown with "(on <system>)". A
  folder made that way before this rule, stored under the name My library,
  keeps its record and files and is shown by its folder's name
  (`libraries.UserDef.ShownLabel`); nothing stored changes.
- Sign-in on: the main library is the one people share, read only for all
  but its administrators, and its default name is **Shared library**
  (`settings.MainLabelShared`). **My library** is each person's own folder
  on a remote computer (Add a library, a cluster, the folder, with **Use as
  My library** on), where their chats are saved. Any other folder
  they index is named by its folder.

A name set in Settings, General (`kbLabel`) or by `KB_LABEL` is used in
either mode. `/api/config` answers `signIn`, and the web app's
`libraryNames()` (`web/src/libraryNames.ts`) gives the names the pages use.

### Names

Any library can be renamed: from its menu in the Library's tree, and in
Settings, Indexing, Libraries (the pencil by its name). `PUT /api/libraries/{id}/name` takes `{"name": "..."}`, or an empty
name or `null` to clear it. A name is a label only. The library's id,
index root, `kb.StateKey`, and everything kept under them (labels, index
settings, saved queries, links, chats) stay. What a name is kept in
(`server-go/internal/libraries/names.go`):

- The main library: the `kbLabel` setting, when its administrators (or
  the one person of a Studio without sign-in) rename it.
- A deployment library, pinned or added: `INDEX_BASE/library-names.json`,
  by id, set by the same people.
- Every other name: the person's own `INDEX_BASE/users/<hash>/library-names.json`
  (mode 600 in a 700 folder), by the library's StateKey. That is their name for a
  library of theirs, and their private name for one that is someone
  else's: the main library, a deployment library, or a folder shared with
  them. Two people's libraries never share a name, even with one id.

A folder shared whole is shown to the people who added it by its owner's
name for it, with the owner's account, unless they keep a name of their
own. Each library listed says `defaultLabel` (its name with none given),
`ownerLabel` (what everyone else sees, where the person's own name hides
it), `nameBase` (what clearing the name brings back) and `nameSeenBy`
(`everyone`, `shared` or `you`). Search, the chat tools and `@[name:path]`
links find a library by its id or any of its names; a name two libraries
share finds neither. Removing a library drops its names.

## What a library carries

| Field | Decides |
|---|---|
| `id`, `label` | what the user picks in the Library switcher, and which library a path belongs to |
| `indexRoot` | the GUFI tree: a directory with a `db.db` at its root |
| `sourceRoot`, optional | whether files can be opened, or only searched and described |
| writable | whether the Studio may add files, index, and enrich; the primary only |
| `access` | what the library is, in the terms Add a library uses (below) |

`access` is worked out from the library's record each time it is listed
(`server-go/internal/libraries/access.go`), so a library added before it,
and a library list exported from one, reads the same as one added now;
nothing is stored or migrated. It has four parts:

- `where`: `here` (this computer), `system` (a cluster or host, with
  `system` its name and `via` one of `pw`, `ssh` or `workflow`), or
  `bucket`.
- `readAs`: `you`, the viewer's own sign-in or ssh keys, for every library
  a person adds on one of their systems and for their ACTIVATE buckets, or
  `studio`, the account the Studio runs as, for the libraries on this
  computer and in buckets of rclone remotes, which on a shared Studio are
  the deployment's.
- `write`: whether the viewer may change its files from the Library. Only
  libraries read as the viewer can be: My library, a folder shared with
  them for writing, and an index they built on one of their systems, unless
  another account could change its folder (`readOnlyWhy` then says how;
  [Folders another account could change](#folders-another-account-could-change)).
- `index`: `built` by the Studio, or `connected` as it was, which is always
  read only, and `sharedFrom`, the account that shared a folder.

The switcher, the scope pickers and Settings name a library by these:
Read/write, Read only or Shared, then "(on" its system")".

When a library is added the Studio probes it once and records what it
found: whether it is a GUFI index, whether the Studio's full-text tables
are present, whether vector tables are present, and whether the source is
readable. Nothing is asked of GUFI and nothing is written into the index.

The probe also reads the columns of the index's top summary table, which say which GUFI wrote it (`format` in `library-caps.json`; see GUFI versions in [`REFERENCE.md`](REFERENCE.md#indexing)). An index written by an earlier GUFI is read as it was, and nothing is said of it, with one exception: an index from before GUFI 0.8.0's `rollupscore` rename that was rolled up is searched in part, named so in the omissions line and in this page (`formatNote`), since 0.8.0 lists the files of a rolled-up folder more than once. A library on another system gets the same answer from the `gufi_query` there, at its connection test.

## What works on a read-only library

Browsing, filename and metadata search, statistics, and opening files
when a source root is set. Full-text and semantic search need the
Studio's enrichment tables, which are written into the primary index and
into the indexes the Studio builds (below); on any other library those
modes are skipped and search still answers from names and metadata. Upload, move, rename, delete, labels on
files, and re-indexing are refused with a 403 that says the library is
read only, and the interface does not offer them.

A library without a source root can be searched and described but not
opened: the file routes answer 409, and the viewer says the file is not
reachable from this host. That is the normal shape for an index of a
filesystem the Studio's machine cannot see. The assistant can still read
the text the index holds for its files (`read_kb_file`), and a library
can name another host that has the files, which the viewer and the
assistant's `read_original` then try (see "Reading originals through
another host").

## Adding libraries

*By the deployment:* the ACTIVATE deploy form has an Additional Libraries
field under Knowledge Base, a JSON list, and a Visible Sections field. The
same two settings are the environment variables `STUDIO_LIBRARIES` and
`STUDIO_SECTIONS` when running standalone:

```
STUDIO_LIBRARIES='[{"id":"scratch","label":"Scratch","indexRoot":"/gufi/scratch","sourceRoot":"/lustre/scratch"}]'
STUDIO_SECTIONS='library,search,overview'
```

With sign-in on, the libraries on this computer are the deployment's:
they are read with the Studio's own account for everyone who signs in, so
nobody signed in adds or removes one from the Studio (`POST
/api/libraries` and `DELETE /api/libraries/{id}` answer 403, and Add a
library does not offer this computer). A person adds libraries of their
own on their remote computers instead, read as them.

Libraries set this way are pinned: they appear for every user and cannot
be removed from Settings.

*In Settings, Indexing, Libraries:* see the next section. Libraries added there are
kept in `libraries.json` under the index base, or, for those over ssh or
built on a cluster, in the user's own list (below).

*From a library list:* a file exported from another Studio, imported in
Settings, Indexing, Libraries, in Add a library, from the Library's Add
menu, or in setup (see "Library lists").

*From the Library page:* the arrow beside **+ Add** opens a menu of **Add
files…**, **Add a library…** and **Import a library list…**. The last two
open the Settings components (`AddLibrary`, `LibraryImport`) in dialogs
over the page (`web/src/components/LibraryAddDialogs.tsx`), so they work
with Settings out of view. The arrow is shown when the viewer may add a
library, from the same answers the forms use: `canBuild` in `GET
/api/libraries` (sign-in off) offers everything; with sign-in on, a
viewer who has a list of their own (`available`) and can use pw ssh
(`pwOffered`) or the platform's workflow (`workflow` with the client
config's `platform`). Otherwise **+ Add** is the button alone. An import
that adds every ticked library closes its dialog and reloads the client
config, so the libraries join the switcher; one with a failure stays open
on each entry's result.

## The Libraries page

Settings, Indexing, Libraries is one list of every library the Studio searches, and
one **Add a library** control. Each library is a card, laid out the same
for every kind. Its head gives the library's name with its access as the
Library switcher names it (Read/write, Read only or Shared, and the
computer it is on), its kind in plain words, its state with its counts and
when it was last indexed, and at the right the action that keeps its
index current (**Update index**, **Rebuild**, **List again**, **Check** or
**Refresh**, in the same place for every kind) with the kind's other
everyday actions. What removes it, **Delete index** for the main folder
and **Remove** for the others, is under **More**, and each asks first.
Under the head are its notes (errors, gaps, what a listing costs), then
its details: the folder and the index directory, each on one line,
shortened in the middle where the card is narrow, whole on hover and in
**Copy**, and the kind's settings. For a library
the Studio builds (the main folder, and one built here or on a remote
computer) its **Depth** is its index depth, Names, Text, Text + OCR,
Meaning on documents or Meaning on all files, changed in place (`PUT
/api/libraries/:id/depth`). A library built here or on a remote computer
starts at Meaning on documents (both below). A new depth on a library
built on a remote computer is stored and applies at its next build, so the
card offers **Rebuild now** or **Later**, or, with a build running, says the
change waits for the next one. The library records the depth of its last
build that finished with what that depth makes (`builtDepth`), and until
that matches its depth its notes say **Depth changed, Rebuild to
apply**. A failed rebuild changes nothing there, nor does one that made no
vectors at a Meaning depth; a library last built by an earlier version has
no record and shows no note.
The depth is stored with the library when it is added, so a later change
of the default leaves it as it was built, and a library added by an
earlier version, with no depth stored, keeps what it had: Text + OCR, or
what its settings said. For an index the Studio only reads, it says what
the index has, as built: names, text, or text and meaning: