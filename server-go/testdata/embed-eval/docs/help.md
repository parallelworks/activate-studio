### Quick start

Files collect in many folders, drives and systems. Studio indexes your folders with GUFI, so you can find a file without remembering where it was saved. **Search** finds files by name, by the words inside them (PDFs and office documents, and text in images and scanned pages where OCR is available, as it is in the macOS app), and by meaning. **Query** answers questions about the files themselves, such as the largest, the newest, or the totals by type.<!-- ai --> **Assistant** answers questions from the files and links each source it used.<!-- /ai -->

Files stay where they are. Studio keeps its index in a folder of its own, reads each file in place, and follows the file system's permissions. Indexing, search, and query run where Studio runs and need no network connection.<!-- ai --> Assistant sends text only to the models you connect, which can be on the same computer.<!-- /ai --> The same index works for a folder on a laptop and for a cluster's file systems.

1. **Choose what to search.** On your own computer, setup asks which folder is **My library**. On a Studio you sign in to, the Shared library is already there; see the first day below.
2. **Search.** Type a word or phrase in **Search**, then click a result to open the file at the match.
3. <!-- ai -->**Ask.** Open **Assistant** and ask in plain language. The answer links the files it used.<!-- /ai -->
4. **Query.** Open **Query** and pick a preset, or build one, to list files by size, age, type, owner, or label.

### Your first day on a Studio you sign in to

Several people use this Studio, each signed in as themselves. The **Shared library** is the one everyone searches, and everyone who signs in can add, edit and delete files there unless its administrators limit that. **My library** is your own folder on a cluster, read and written as you.

1. **Sign in.** Open the Studio and sign in with your ACTIVATE account when it asks. This tells the Studio who you are. The checklist at the foot of the page then takes you through the first steps; see **Getting started**.
2. **Let the Studio act as you.** In **Settings**, **Accounts**, open **ACTIVATE**, click **Sign in with ACTIVATE**, and approve the code it shows on the platform. My library, buckets, the Code page, workflows and desktops run as you with that sign-in. It is yours alone and lasts until you sign out. Without it, browsing and searching the Shared library still work. Some Studios ask everyone to do this first; **Settings**, **Accounts** then says so<!-- ai -->, as a new chat does<!-- /ai -->.
3. **Add My library.** In **Library**, click the arrow beside **+ Add**, then **Add a library…** and choose the cluster this Studio runs on. The folder starts at `studio` in your home folder, or, on a cloud cluster with storage attached, in your folder on that storage; keep it, then click **Index** and **Create it and build**. That cluster is the account of the person who deployed the Studio, so you reach it only once they share it with you on ACTIVATE; until then the form says so.<!-- ai --> The chats you save and the assistant's files go there.<!-- /ai -->
4. **Add another folder or a bucket.** Use **Add a library…** again: choose a cluster and a folder, then **Index**; or choose one of your ACTIVATE buckets from the same list, then **List and index**. It is searched with the rest once it is built.
5. <!-- ai -->**Start a chat.** Open **Assistant**, click **New chat** and ask. At the top right, choose what answers: **pw code** runs a session of yours that works in files and runs the commands you approve; **Studio** answers from the libraries with the model under the message box.<!-- /ai -->
6. **Share a folder.** In My library, right-click a folder, then **Share…**. Choose a person or a group, choose **Read** or **Read and write**, and click **Share**. They get a notice of it with **Add to my libraries**, and find it in **Add a library…** too, once they choose the same cluster there.
7. **Send a link.** Right-click a file or folder, then **Copy link**. Whoever opens it signs in if they need to, then sees the file only if they already can open it. A link gives no access of its own, so share the folder first.
8. **Read Notices.** The sidebar's **Notices** lists what needs you, such as an approval<!-- ai --> in a chat<!-- /ai --> or a folder somebody shared with you, and what failed, such as a transfer or an index.

### On your own computer

A Studio of one needs no account. Setup chooses the folder that is **My library**, and you add, rename, move and delete its files in the **Library** page. <!-- ai -->For Assistant, connect a model under **Settings**, **Accounts**: an endpoint of your own, or a model on this computer. The Studio answers with it and its own tools. <!-- /ai -->Signing in with ACTIVATE is optional and adds pw code, workflows, desktops, ACTIVATE systems and their models.

Setup can run again at any time, starting from what is set now: **Run setup again** in **Settings**, **General**, or **Run Setup…** in the macOS app's menu.

- **macOS:** the app needs no administrator rights. Opened from its disk image, it offers to install itself in Applications in your home folder (`~/Applications`), where it updates itself. An administrator can put it in `/Applications` instead; that copy updates itself only for users who can write there. On a Mac that does not allow the app's background item (a LaunchAgent), the app starts its server when it opens, instead of at login.
- **Linux:** the app installs for one user with no administrator rights (`install.sh` from the unpacked archive), or for everyone with a `.deb` or `.rpm` package. It opens in its own window where WebKitGTK is installed, and in the default browser where it is not; then `activate-studio --stop` stops it. `activate-studio --uninstall` removes a per-user install and never your documents. See `docs/LINUX-APP.md`.
- **Windows:** the Linux app runs inside WSL2 (Windows Subsystem for Linux), in its own window on the Windows desktop, or with `activate-studio --browser` in a Windows browser. Windows folders are under `/mnt/c`, and a Windows path such as `C:\Users\me\Documents` can be typed wherever a folder is asked for. Labels on files in Windows folders are kept by Studio, and changes made in Windows are found by the background sync. See `docs/WINDOWS.md`.

# Basics

## Getting started

A checklist at the foot of the page lists four first steps, each with a button that opens the place to do it. A step ticks itself once the Studio sees it done; nothing is ticked by hand.

1. **Sign in with ACTIVATE.** **Sign in** opens **Settings**, **Accounts**. The Studio then reaches your clusters, buckets and pw code as you. On your own computer this step is optional.
2. **Move your data.** **Upload files** opens **+ Add** in My library, or in the Shared library where you have no My library. You can also bring files from a cluster or bucket with **Transfers**, or copy them from another library. Done once you have added a file.
3. **Add an index.** **Add a library** opens **Add a library…**: a folder on a cluster or host, or one of your ACTIVATE buckets. Done once you have one.
4. **Use pw code.** **New pw code chat** opens a chat that pw code answers, in My library's folder where you have one. Done once a chat of yours has a pw code session.

A step that cannot apply here, such as pw code on a Studio that is not connected to ACTIVATE, says why and does not hold up the rest. Click its title to fold it to one line (on a phone it starts that way), and **×** to close it. **Show the checklist**, below, brings it back. It goes away by itself once every step is done.

## Assistant

Ask in plain language. The assistant searches your libraries, reads the files that matter, and links each source; a link opens the file in the Library, in the library it came from. A file a reply only names, such as `reports/plan.docx` or its full path, opens the same way when it is in one of your libraries. Conversations are kept in the Studio. A chat goes into a library only when you save it, and is then searchable like any other file.

### Start a chat

**New chat** opens an empty one; the starters under the box are examples to click.

- **+**, then **Add files**, attaches files or images. They are kept in the main library under `uploads/chat` and indexed. On a Studio you sign in to, where everyone could read them, they are refused unless you administer it: put the file in My library and name it with **@** instead. **Attachments**, in the chat list, lists what was attached.
- **@** points at a library file. The list starts at the top folder of the chat's library and narrows as you type; choosing a file writes `@[path]`, and the assistant gets its text with your question.
- **+**, then **Tools**, switches kinds of tools on or off: the knowledge base, platform workflows, platform changes, agents, editing the library, transfers, extensions, and each attached MCP server. A dot on **+** means something is off. The choice is kept in this browser. Without ACTIVATE the platform switches are not shown.
- **Scope**, at the top right, chooses which libraries the chat searches, and limits answers to the labels you choose. It starts at **All libraries**; at least one stays ticked.
- **Persona**, at the top right, gives the conversation a standing way of working; see **Agents**.
- **Effort**, beside the model, sets how long the model reasons before it answers. **Default** leaves it to the model; **Low**, **Medium**, **High**, **Extra high** and **Max** ask for less or more. Each conversation keeps its own, and a new chat starts with the last one you chose. A model that takes no effort setting answers as it always does. In a chat pw code answers it is pw code's own slider, from **Low** to **Max**: until you choose, the session starts at pw code's own default, **High** unless pw code on that machine is set otherwise.

### Choose what answers: pw code or the Studio

The button at the top right, **pw code** or **Studio**, names what answers the chat and changes it. Without an ACTIVATE sign-in the Studio always answers and there is no button.

- **Studio** answers from the libraries with the Studio's own tools and the model under the message box. It needs no ACTIVATE account, only a model (see **Accounts**).
- **pw code** is the ACTIVATE agent harness. It answers in a pw code session of yours that searches and reads the libraries with the Studio's tools, works in files, and runs the commands you approve. It is the default where the Studio runs under ACTIVATE and pw code can be reached. On a Studio several people share it runs as you, once you sign in with ACTIVATE, and works in your own space.

A conversation keeps what answered it last, in any browser, until you switch it. A new chat starts with your last choice, marked **default** in the menu.

**About switching.** Switching keeps the conversation: pw code is given the turns it did not see, and the Studio reads them all. In a chat both have answered, each reply names which one gave it. You cannot switch while a reply is being written.

**When pw code cannot answer.** If you are no longer signed in with ACTIVATE, the Studio answers, with one line under the reply saying why and linking **Settings**, **Accounts**. The chat stays with the Studio until you sign in and switch back. If pw code cannot reach the Studio's tools, the Studio answers that message and is the default for the next ten minutes. If pw code is down or failing, the chat says so and does not answer another way.