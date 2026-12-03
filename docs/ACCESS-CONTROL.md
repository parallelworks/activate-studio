# Access control

The Studio's retrieval for its assistant reads the GUFI index itself. Text and vectors sit in SQLite databases inside the index tree, so there is no separate vector database to run, no copy of the documents to keep in sync, and the index carries the source's POSIX permissions. Who can find what is decided by those permissions, through GUFI. The Studio keeps no access list of its own. Every search, query and assistant tool runs `gufi_query` as the account the Studio runs under (or, for a library on another system, as the account ssh logs in to), and GUFI shows that account only what its permissions allow. This page describes how that works, what it covers today, and how to deploy for user and group level access.

## How GUFI enforces permissions

`gufi_dir2index` builds an index tree with the shape of the source: one index folder per source folder, each holding a `db.db` with the metadata of that folder's entries, including each entry's owner, group and mode. Each index folder takes the mode of its source folder. When an administrator builds the index, the index folders also take the source folder's owner and group, so the index tree carries the same access as the source. An index built by an ordinary user is owned by that user and serves that user.

`gufi_query` walks the tree as the user who runs it. A folder that user cannot open is not entered, and the walk continues elsewhere, so a query returns the folders the user could list in the source and nothing below a folder they could not. As with `ls`, the names and metadata of files in a folder the user can read are visible even when a file's own mode would refuse reading its contents.

Rollups keep this property. `gufi_rollup` merges a folder into its parent only when every child folder grants the same access as the parent (all world readable, or the same owner and group with matching modes), so a rolled up index answers each user as the unrolled one would. Labels are stored as extended attributes, and GUFI keeps an xattr that not every reader of the folder may see in a per-uid or per-gid database, which only that user or group can open.

The GUFI documentation describes the site deployment this assumes: indexes on an index server, the source system's users and groups present there, users connecting over ssh as themselves, and `gufi_jail` limiting their logins to GUFI's commands.

## Text and vectors

Search by words and by meaning reads extracted text and vectors, which can sit in two places, with different granularity.

| Where | Who can read it | Granularity |
|---|---|---|
| The Studio's own tables (`words`, `gchunks`, `gvec`) inside each folder's `db.db`, written when the Studio builds a library | anyone who can open that folder's `db.db` | folder |
| GUFI external databases beside `db.db` (`ext_*.db`), written by GUFI's extraction workflow (`gufi_spread_tree.sh`, `gufi_spread_to_extdb.sh`) | only users who could read the files whose text the database holds: the workflow sets each database's owner, group and mode to match | file |

With the Studio's own tables, a folder is the unit of access: whoever can read a folder's index can search its text. A Studio that runs as root, the administrator's build of an index others connect to, therefore writes a file's text only when everyone who can enter its folder can read the file, and indexes any other file by name only (`STUDIO_TEXT_ACCESS`, [`REFERENCE.md`](REFERENCE.md), Indexing). A Studio running as its own user writes the text of every file it can read, since its index serves that user. Where permissions are set by folder, which is how most shared drives are organized, every file keeps its text either way.

External databases give file level access. The Studio reads every database beside `db.db` whose name matches `STUDIO_EXTERNAL_DB_PATTERN` (default `\.db$`) in the same walk, with `gufi_query --external-copy` ([`REFERENCE.md`](REFERENCE.md), Search). A database the user cannot open is left out of that folder's answer, and the folder's other databases still answer. So a search by words or by meaning returns passages only from files the user can read. Measured with GUFI 0.8.0: of two databases in one folder, one readable and one not, the query returned the rows of the readable one and exited 0; an index folder of mode 000 was skipped with a "Permission denied" line, and the rest of the tree answered.

The assistant's file tools (`search_kb`, `read_kb_file`, `read_original`) run the same way, through `gufi_query` or the file system as the Studio's account, so a file that account cannot read never reaches the model through them.

## Deploying for user and group access

*One Studio per person.* The Mac app, the Linux app, and a Studio each person launches as their own ACTIVATE session all run as that person, so every search, query and assistant read runs with that person's uid and groups. User and group permissions are enforced today in this arrangement, in two ways:

- Each person adds the shared folders as a library and the Studio builds the index as them. The index holds only what that person could read, and stays in their own Studio's data folder. This needs nothing set up centrally, and each person's Studio indexes the drive again.
- An administrator builds one index of the shared drive as root, on an index server or on the drive itself, and each person connects it in **Other libraries**, as a folder on their own computer (an NFS mount of the index, say) or over ssh to the index server as themselves, where a login restricted by `gufi_jail` to `gufi_query` is enough. One index serves everyone, and each person sees their part of it. The section below describes the build and the hand-out.

## An administrator's index

The administrator builds the index as root in one of two ways:

- A Studio running as root adds the shared drive as a folder to index. The index keeps the source's owners, groups and modes, and text and meaning follow file permissions as described above. A Studio running as root reads every file on the system and answers anyone who reaches its port, so run it only where no one else can reach it (bound to the loopback address of a machine without other users, or in a network namespace of its own) and stop it when the build is done; the people searching never use it.
- GUFI alone: `gufi_dir2index` as root, with text and vectors, if wanted, from GUFI's extraction workflow as external databases, which carry each file's own permissions. Without them the index is searched by name. `gufi_dir2index` leaves the folder it creates for the index writable by everyone (mode 777); set it to 755.

To hand the index out, the administrator exports it as a library list (Settings, Indexing, Libraries, **Export…**). An index connected as it is goes in the file as an index to connect. One the Studio built goes in as a folder to index, unless **Share the indexes built here** is ticked, which writes it as an index to connect. Over ssh, **Leave out the user name** stays on. Each person imports the file into their own Studio, from the Library's Add menu, in setup, or in Settings, which connects them as themselves ([`LIBRARIES.md`](LIBRARIES.md#library-lists)).

Tested with GUFI 0.8.0 and the Studio's own build as root: a share with an open folder, a group folder, a root only folder and another group's folder, and a root only file inside the open folder. Imported by a member of the first group, search, the Library and the file reader showed the open and group folders and nothing below the other two. The root only file in the open folder was found by name only, and opening it was refused with 403. Folder names are visible wherever their parent is, as with `ls`.

## Several people on one Studio

A Studio that several people use through the ACTIVATE session proxy or an OpenID Connect sign-in runs as one service account. Every query runs as that account, so every user sees what that account can read. Sign-in separates model keys and attribution, and does not separate file access. Conversations are each person's own unless an administrator turns on shared chat history ([`MULTI-USER.md`](MULTI-USER.md#what-administrators-set-and-see)), and then the others can read them. Point a shared Studio at material its whole audience may read, or run one per group.

On such a Studio each person who signs in may add, edit, replace, rename, move, label and delete in the main library, unless Settings leaves that to its administrators: `mainLibraryEditors` set to `admins` lets everyone else only add new files and folders, and `mainLibraryAdders` set to `admins` leaves it read only for them ([`MULTI-USER.md`](MULTI-USER.md)). What they write is written by the Studio's account and readable by everyone, and each change is a line in the app log with the account, the action and the path. Its administrators always change it: the deployment's owner (`PW_USER`) and the accounts `STUDIO_ADMINS` names (user names, ids, e-mail addresses, or `group:NAME`, separated by commas or spaces). Where a setting narrows it, the server refuses each change it rules out with 403 and a reason, including the assistant's file tools in that person's chat, and a request without a readable sign-in writes nothing. Chat attachments, `PUT /api/index/settings`, building or deleting the main library's index, its snapshots and the index settings of the deployment's libraries stay the administrators' either way. A Studio with sign-in off is unchanged: its one person writes in it.

The Studio's settings follow the same rule, since they apply to everyone and custom tools run commands as the service account: on a Studio with sign-in only its administrators change them (`PUT /api/settings`, skills and personas, the model endpoint), and anyone else gets 403 with the reason and nothing saved. A save that changes no setting is accepted, so the forms still work for them. A custom tool runs only as an administrator last saved it. Settings shows the Studio's settings read only to everyone else; a person's browser theme and sidebar width stay theirs, in their browser.

A custom tool reaches further than the settings it is saved in. It runs a command as the service account, so it reads what that account reads: every person's chats, the indexes of their buckets, and the ACTIVATE sign-ins and keys they keep with the Studio, with the secret that opens them. The Studio's secrets are removed from its environment (model keys, platform keys, the sign-in client's secret, cloud credentials); its files are not. Once saved, any signed-in person can make it run from a chat, and so can a caller of the grounded model's agent mode. An administrator who can save one therefore has the host account's reach. A deployment holding CUI should set `STUDIO_CUSTOM_TOOLS=0` unless it needs custom tools: Settings then hides them and the server neither runs them nor takes a change to them. The detail is in [`MULTI-USER.md`](MULTI-USER.md#what-administrators-set-and-see).

Personal spaces are the exception, in Preview. A person who signs in with ACTIVATE under Settings, Accounts, or in the Add a library form, can make a space, which the Studio calls My library, or index any other folder their account can open: a folder on the Studio's cluster, indexed, read and written as their own account over `pw ssh`, so the cluster's permissions decide what they can open there. Other people's searches never reach it, and being an administrator of the Studio gives no access to it. The service account still carries what a search returns and what the assistant reads, as [`MULTI-USER.md`](MULTI-USER.md) explains under Personal spaces and folder sharing, which also covers the steps that follow. An ACTIVATE bucket someone adds is the same: it is indexed for them alone, and opened with their own credential.

A link from Copy link grants nothing: it opens only for a person who can open the item themselves, checked as them each time. What an administrator sets, what they and the host's operator can see, and the link log are in [`MULTI-USER.md`](MULTI-USER.md#what-administrators-set-and-see) and [`DEPLOY.md`](DEPLOY.md#links-that-last).

## What the Studio does not do yet

- Build GUFI external databases itself. The Studio's own extraction writes its folder level tables, and a root build leaves a file narrower than its folder to its name; writing per-permission external databases, which would give such a file its text for the people who can read it, is step 3 of [`MULTI-USER.md`](MULTI-USER.md). Until then, that comes from GUFI's extraction workflow.
- Run a query as anyone other than the account it runs under, as described above for a shared Studio, outside a personal space.
- Change modes or groups of the main library's files from the Library. **Share…** does so for a folder of your own in a personal space, with POSIX ACLs, as its owner. In the main library, uploads, new folders and moves are made as the Studio's account, with that account's default mode; on a shared Studio only its administrators move or change them, and anyone else may at most add.
- Let a chosen group of people write in the main library through the Studio without making them administrators. A team that shares a writable folder does so through a folder shared from one person's space.
