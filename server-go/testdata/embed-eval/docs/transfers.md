# Transfers: the server side

Transfers copy, move and sync files between the places Studio can reach. The server side is the Go package `server-go/internal/transfers`, registered as the `transfers` track (`internal/server/tracks_transfers.go`). This page describes how it works; the page and its help are documented with the web app.

## Locations

A location is a place files live, by id `<kind>:<name>`.

| Kind | What it is | Offered |
| --- | --- | --- |
| `library` | A library's files: the main folder, a folder on this computer, a library's own host, or the host its originals are read through (sign-in off only) | Always; writable as the next section says |
| `computer` | Downloads, Desktop and Documents (those present and switched on), `STUDIO_TRANSFER_FOLDERS`, and folders added in Settings | Sign-in off; with sign-in on, `STUDIO_TRANSFER_FOLDERS` only |
| `cluster` | The viewer's active ACTIVATE clusters, rooted at `/`, browsing from the home folder, over `pw ssh` with the viewer's key | When the viewer has a platform key |
| `saved` | A host and folder saved in Settings, Transfers | Sign-in off only |
| `host` | The home folder of each host a remote library is reached on, found with no setup; one per account and host ssh lands on (`ssh -G`), named `user@host`, however the libraries were typed; switched off or hidden per host in Settings | Sign-in off only |
| `rclone` | A remote of the user's rclone configuration (an S3 bucket, a cloud drive, an SFTP server), one location per remote, rooted at the remote's top | Sign-in off, when rclone is switched on and found |
| `conduit` | Paths in a CONDUIT service's namespace, typed by hand | Sign-in off, when CONDUIT is switched on |

### When a library is writable

The library registry marks only the main library writable. That flag means Studio edits the library through its own file operations and index. Transfers do not use it alone. A transfer writes files, so a library location is writable when Studio can reach its files with write access, and the file system's permissions decide (`LibraryWritable` in `access.go`):

| Files reached through | Sign-in off | Sign-in on |
| --- | --- | --- |
| The main folder | Writable | Writable |
| A folder on this computer (`SourceRoot`) | Writable | Read only: the account the Studio runs as is not the viewer |
| The library's own host, with the viewer's platform key | Writable | Writable: the viewer's own permissions apply there |
| The library's own host over ssh, with the server account's keys | Writable | Not offered |
| The host its originals are read through | Writable | Not offered |
| Nothing (an index only) | Not a source or a destination | Not a source or a destination |

A read-only library can still be copied from. Its location's `detail` and `readOnly` say why it is read only.

### A saved location for a library's files

A library location that is not writable (read only, or its files not reachable) carries one of two more fields. With sign-in off it has `suggest: { label, host?, root?, port?, sshOptions? }`, a saved location for its files with what Studio knows of them: the label is `<library> files`; the host, port and ssh options come from the library's own ssh host, or else the host its originals are read through; the folder is the library's folder on that host. A field Studio does not know is left out, and a host reached through `pw ssh` (a platform cluster) is not given, since a saved location takes an ssh destination. The Transfers page and the assistant use it to offer saving a location where the person has ssh access to that folder. With sign-in on, saved locations are off, and the location has `hint` instead, which names what can be written: the viewer's clusters, reached with their own key, or adding that key in Settings, Accounts when the viewer has none.

`LibraryLoc.Site` and `LibraryLoc.Folder` carry where the files are, whether or not Studio reaches them (`libraryLocs` in `of.go`); `suggestFor` and `signedInHint` in `locations.go` build the two fields.

Paths are relative to the location's root. `""`, `"."` and `"/"` all mean the root. Hidden entries (a name starting with `.`) and symbolic links are never offered or moved; a plan counts them.

### Hosts that take SFTP only

A `saved` or `host` location usually runs a small bash helper on the host for each call (`fs_remote.go`). An account set up for SFTP only (OpenSSH's `ForceCommand internal-sftp`, often with a chroot) answers every command with `This service allows sftp connections only.` and status 1. On first use of a plain ssh site, Studio runs `true` there once; that answer marks the site as SFTP only for 10 minutes, and a shell answer marks it as a shell host for the same time. A helper call that gets the SFTP-only answer marks the site too and asks for a retry. Clusters reached through `pw ssh` are never probed.

For an SFTP-only site, every call opens an SFTP session with `ssh -s <destination> sftp` (`remote.Pool.Subsystem`), with the site's ssh options, port, BatchMode and connection sharing, and closes it when the call ends. The calls keep the helper's rules: hidden entries are left out of listings, links are never followed, every path's real folder must be inside the root's real folder (found by looking up each name, since some SFTP servers do not resolve links), a write never replaces a file (`O_EXCL`), landing never replaces a name the plan did not list (a hard link with `hardlink@openssh.com`, else SFTP's rename, which does not overwrite), and a staging folder is removed without following links. Free space comes from `statvfs@openssh.com` when the server offers it.

No program runs on such a host, so rsync is not offered for it and `studio-copy` carries every transfer, over SFTP. A checksum (a move, or the `checksum` option) reads each file over the session and hashes it in Studio, so the data crosses the network a second time.

### Copies of a location

A copy library (docs/LIBRARIES.md, Copies of a location) is kept in step by `Service.Pull`: a sync with `deleteExtra` from the location's folder into the library's folder in the Studio's data, planned and run as any transfer and waited on. The destination is the copy's folder itself (`Request.into`, which no request body can set). For every other transfer the library's location is read only, with the reason "it is a copy of <location> that Studio keeps in step, so put files there instead", since the next pull would delete what landed. A pull whose plan has nothing to send or delete is dropped and leaves no record. One that runs is recorded with `startedBy: "library"`, which the list's `startedBy` filter takes, and the page shows as Studio. Its index note says the change shows as soon as the update ends, because the library's sync runs right after. `OwnerViewer` is the viewer a pull acts as with no request: the single owner, with sign-in off only.

### rclone remotes

Studio uses the rclone installed on this computer and never bundles it. It looks for the program in this order: the path set in Settings, Transfers (default `rclone`); on macOS, Homebrew's `/opt/homebrew/bin/rclone` and `/usr/local/bin/rclone`; then `PATH`. It never writes rclone's configuration. It reads the remotes with `rclone listremotes --long`, which gives names and types and no secrets, and names them in rclone's own commands, so they are used as configured (`RCLONE_CONFIG` applies as usual). The remotes are read again after 30 seconds. When rclone is missing or has no remotes, Settings, Transfers and its Ready line say so, and nothing else changes.

rclone remotes are for a single-user Studio. With sign-in on there are no `rclone` locations and the rclone mover is off, since every viewer would act with the rclone credentials of the account the server runs as.

The location is `RcloneFS` (`fs_rclone.go`). Each call is an rclone subcommand run on this computer, each name its own argument after `--`, never through a shell:

| FS call | rclone |
| --- | --- |
| List, Walk | `lsjson`, `lsjson -R` (streamed, stopped at the file limit), always with `--no-mimetype --use-server-modtime` |
| Stat | `lsjson --stat` for a few paths, a listing of their folders for many |
| Read, Write | `cat`; `rcat`, with the modification time set as metadata in the same upload, after checking the name is free |
| Mkdir, Free | `mkdir`; `about --json` where the backend reports space |
| Sha256 | `lsjson --hash --hash-type sha256` where the backend has sha256, else the file read through `cat` and hashed here |
| Land | one `move --files-from-raw` of exactly the staged files, after checking each name (only a listed replacement may be written over) |
| Remove | one `delete --files-from-raw` with `--max-delete` set to the number of files, then `rmdir` of each listed folder, deepest first |
| RemoveStaging | `purge` of a folder whose name is a staging folder's |

Paths are relative to the remote's top and checked like every other location's, so no path names a place above it. On rclone's local backend links are skipped, as rclone does without `-L`. A remote's features (`rclone backend features`) are read once and kept ten minutes: its hashes, whether it renames on the server, whether it reports free space, and whether it can hold an empty folder.

The listing flags matter on object stores. Without `--no-mimetype` and `--use-server-modtime`, rclone makes one request per object to read its type and stored time, and a listing of 20,000 S3 objects takes minutes; with them it takes about two seconds. With `--use-server-modtime` an object's time is when it was uploaded, not the file's own modification time.

Object stores (S3, GCS, Azure Blob and others) have no folders: a folder is the common start of object names. There `Mkdir` makes nothing below a bucket, a path that holds no objects lists as empty and can be a destination, a folder disappears with its last object, so `Remove` has no folders to remove, and empty folders are never transferred.

## Plan, confirm, run

A plan checks that the account can write in the destination folder, and for a move in the folders the originals leave: the folder holding each item named and each folder named, at most 8. It makes a folder named `.studio-transfer-probe-<id>` there and removes it, as the Settings connection test does. This works the same on this computer, over a shell on a host, and over SFTP. On an rclone remote with no real folders (an object store), making a folder writes nothing, so the check writes a zero-byte object named `.studio-transfer-probe-<id>` there and deletes it. A bucket read with read-only or anonymous credentials is then refused at the plan, not when the transfer runs. If the probe cannot be removed, a warning is logged and the plan goes ahead. Error messages name a folder on a remote as rclone does, such as `archive:bucket/reports`. When the folder cannot be made, the plan is refused with a 400 such as `you cannot write in /data/ref/reports on files.example.com (Reference), so nothing can be put there`. Folders deeper in a move are not checked. If one of them cannot be written, the originals there stay in place, the copy at the destination is kept, and the transfer fails with the count of originals not removed.