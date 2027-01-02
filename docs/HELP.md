The Studio indexes folders so you can find a file without remembering where it was saved. **Search** finds files by name, by the words inside them and by meaning. **Query** answers questions about the files themselves, such as the largest, the newest or the totals by type.<!-- ai --> **Assistant** answers questions from the files and links each source it used.<!-- /ai -->

Files stay where they are. The Studio keeps its index in a folder of its own and reads each file in place. On your own computer, and in a library of yours on a cluster, it reads as you. The shared library of a Studio people sign in to shows the same files to everyone who signs in.

A folder on your own computer is indexed and searched there, with no network connection. A library on a cluster is indexed and searched on the cluster.<!-- ai --> The assistant sends text only to the models you connect, which can be on the same computer.<!-- /ai -->

### Where to start

- On a Studio that several people sign in to, read [Your first day on a Studio you sign in to](#view=help:your-first-day-on-a-studio-you-sign-in-to).
- On your own computer, read [Your first day on your own computer](#view=help:your-first-day-on-your-own-computer).
- The **Getting started** checklist at the foot of the page has a button for each first step.

<!-- kbLabel -->

# Start here

## Your first day on a Studio you sign in to

Several people use this Studio, each signed in as themselves. These steps take you from your first sign-in to a library of your own<!-- ai -->, a chat<!-- /ai --> and a folder shared with someone.

### Your two libraries

- **Shared library** is the one everyone on this Studio searches. A deployment can give it another name. Its administrators choose who may change files in it.
- **My library** is a folder of your own on a cluster. The Studio reads and writes it as your account there.<!-- ai --> Chats you save and files the assistant writes for you go there.<!-- /ai -->

### Steps

1. **Sign in.** Open the Studio's address and sign in with your organization's account when it asks. The **Getting started** checklist at the foot of the page lists the next steps, each with a button that opens the place to do it.
2. **Let the Studio act as you on ACTIVATE.** Open **Settings**, then **Accounts**, then **ACTIVATE**. Under **How you sign in**, choose **Sign in with ACTIVATE** and press the **Sign in with ACTIVATE** button below it.
3. **Approve the code.** The Studio shows **Approve the sign-in on the platform**, an address and a code. Open the address, sign in to ACTIVATE as yourself if it asks, and enter the code. The **ACTIVATE** row then reads **Signed in**.
4. **Make My library.** Open **Library**, click the arrow beside **+ Add** and choose **Add a library…**. Under **Choose a place**, choose the cluster marked **Where this Studio runs**.
5. **Keep the folder it suggests.** The Studio suggests a folder named `studio` in your folder in `/shared` where the cluster has one, else `~/studio`. A folder that is not there yet reads **New, made when you confirm**. Leave **Who sees it** at **Only me**.
6. **Build it.** Click **Make the folder and index**, then **Make it and build**. When the build finishes, the picker above the tree lists **My library** beside the Shared library.
7. **Add files.** With My library chosen, click **+ Add** and drop files on the box, or click it to choose them. See [Library](#view=help:library) for the rest of what you can do with files.
8. <!-- ai -->**Start a chat.** Open **Assistant** and click **New chat**. The button at the top, beside the chat's name, names what answers. **piko** works in a folder of yours and runs the commands you approve. **Studio** answers from the libraries with the model under the message box.<!-- /ai -->
9. **Share a folder.** In My library, right-click a folder and choose **Share…**. Choose **A person**, **A group** or **Every account**, name the person or group, choose **Read** or **Read and write**, and click **Share**.
10. **Send a link.** Right-click a file or folder and choose **Copy link**. The link opens the item for someone who can already open it. Share the folder first.

### What others see

- Everyone who signs in can read the files you add to the Shared library.
- My library and the libraries you add are yours. Nobody else sees them unless you share a folder.
- A person you share a folder with gets a notice with **Add to my libraries**. Once they add it, it is a library of theirs too.
- <!-- ai -->Your chats are yours alone unless an administrator turns sharing on.<!-- /ai -->
- Only administrators change the Studio's settings. Everyone else sees them as they are set. **Settings**, **Accounts** holds your own accounts, which you change yourself.

### Without the ACTIVATE sign-in

You can browse, search and read the Shared library. My library, buckets, piko, the **Code** page, workflows and desktops need the sign-in of step 2. Some Studios ask everyone to sign in first, and **Settings**, **Accounts** then says so.

### Messages

- **The sign-in did not finish.** Press **Try again**, and approve the code on the platform while you are signed in to it as yourself.
- **Your ACTIVATE sign-in stopped working.** The platform no longer accepts the sign-in. Press **Sign in again** and approve the new code.
- **… is the cluster this Studio runs on, and it belongs to … on ACTIVATE.** The cluster is not shared with your ACTIVATE account yet. Ask the person the message names to share it with you on ACTIVATE, then try again.
- <!-- ai -->**piko on … is not signed in to ACTIVATE.** Press **Sign piko in on** and the cluster's name, and approve the code it shows. **Or sign it in by hand** has the commands; then press **Check again**. See [Sign piko in on a machine](#view=help:sign-piko-in-on-a-machine).<!-- /ai -->

**Notices**, in the sidebar, lists what needs you<!-- ai -->, such as an approval in a chat<!-- /ai --> or a folder someone shared with you, and what failed, such as an index build.

## Your first day on your own computer

A Studio on your own computer needs no account. Setup opens the first time you start it and chooses the folder that is **My library**. Everything setup sets is also in **Settings**.

### Setup

Each step shows what is set now and changes nothing until you change it. **Finish later** closes setup.

1. **Your Studio**: the name and icon at the top of the sidebar and in the browser tab.
2. **Appearance**: the theme and the accent color.
3. **AI features**: on adds **Assistant** and **Agents**. Off sends nothing to a model; search, the library and query work without one.
4. **Sidebar**: the pages the sidebar shows. **Workflows** and **Code** need ACTIVATE.
5. **My library**: the folder, and how much of each file is indexed (**Index depth**). The index builds in the background while you go on.
6. **Other libraries**: another folder on this computer to search beside My library. You can skip it.
7. **Done**: what is now set, and what is still missing, such as a model for the assistant.

To run setup again, starting from what is set now, click **Run setup again** in **Settings**, **General**, or choose **Run Setup…** in the app's menu.

<!-- ai -->
### A model for the assistant

Open **Settings**, **Accounts**. **OpenAI-compatible endpoint** takes a service that speaks the OpenAI API or Anthropic's: a site AI portal, a provider, or a model server on this computer. **ACTIVATE** gives you the platform's models instead. See [Accounts](#view=help:accounts).
<!-- /ai -->

### ACTIVATE is optional

Signing in with ACTIVATE adds piko, workflows, desktops, and libraries and models on ACTIVATE systems. Without it the Studio works with the folders on this computer and remote computers over ssh. **Sign in with ACTIVATE** on the checklist opens the place to do it.

### The app on each system

- **macOS:** opened from its disk image, the app offers to install itself in `~/Applications`, where it updates itself. See [MACOS.md](https://github.com/parallelworks/activate-studio/blob/main/docs/MACOS.md).
- **Windows:** `ACTIVATE-Studio-Setup.exe`, from the [Windows release](https://github.com/parallelworks/activate-studio/releases/tag/windows), installs it for you alone, with no administrator rights. See [WINDOWS-NATIVE.md](https://github.com/parallelworks/activate-studio/blob/main/docs/WINDOWS-NATIVE.md), or [WINDOWS.md](https://github.com/parallelworks/activate-studio/blob/main/docs/WINDOWS.md) for the Linux app in WSL2.
- **Linux:** `install.sh`, in the archive on the [Linux release](https://github.com/parallelworks/activate-studio/releases/tag/linux), installs it for you alone. At a terminal it offers to put `activate-studio` on your PATH and an icon on the desktop; `activate-studio --path` or `--desktop-icon` adds either later. See [LINUX-APP.md](https://github.com/parallelworks/activate-studio/blob/main/docs/LINUX-APP.md).

On macOS, a folder in Desktop, Documents, Downloads or iCloud Drive, or on a removable or network disk, is read once you allow it in **System Settings**, **Privacy & Security**, **Files and Folders**. Until then the Studio indexes the rest and names what it could not read.

On macOS and Windows the Studio's server keeps running after you close the window, so it opens at once next time. **Stop Background Server**, in the app's menu, stops it until you open the app again. On Linux, `activate-studio --stop` stops it.

A save, rename, move, copy or delete under way when the server stops is finished first. One asked for after that is not done and says so, and the editor keeps your text. A copy cut off leaves nothing under its name.

Stopping can take up to 30 seconds while the server finishes what it was saving.

After 3 seconds, a Restart, a Reopen, or **Save and restart** with a new port shows what it is waiting for. On Linux, opening the app while its last window is still closing shows a small window that says the same, and the app opens once that window has closed.

With text not saved in the Library's editor, anything that restarts the Studio or reloads its page, such as an update, a new port or a sign-in, asks **Save your changes?** first. Nothing starts until you save or discard, and **Keep editing** goes back to your text.

On Windows, signing out or shutting down waits for that stop too, and Windows names ACTIVATE Studio as the app it waits for. Text you have not saved in the editor is named there; save it first, as it is not kept.

### The addresses it answers at

A Studio without sign-in answers only at its own addresses: `localhost`, this computer's IP addresses, its name and the name's first part, and the address set in `STUDIO_SELF_URL`. A Studio the workflow started also answers at its session's address. On the computer it runs on, it always opens at `http://localhost` and its port.

At any other address, such as a name the computer has elsewhere, a page says **This Studio answers only at its own addresses** and what to set: `STUDIO_SELF_URL` set to that address where the Studio is started, then a restart.

A Studio the workflow started, or one in a container, only logs for now: it answers at an address it does not know as its own too, and notes it in its log. Launching it again from the current workflow gives it its address.

## Getting started

The checklist at the foot of the page lists four first steps. Each has a button that opens the place to do it. A step ticks itself once the Studio sees it done; nothing is ticked by hand.

1. **Sign in with ACTIVATE.** **Sign in** opens **Settings**, **Accounts**, where you sign in. The Studio then reaches your clusters, buckets and piko as you. On your own computer this step is optional.
2. **Move your data.** **Upload files** opens **+ Add** in My library, or in the shared library where you have no My library. **Transfers** brings files from a cluster or a bucket instead. The step is done once you have added a file.
3. **Add a library.** Its button opens **Add a library…**, for a folder on a cluster or host, or one of your ACTIVATE buckets. The step is done once you have one.
4. **Use piko.** **New piko chat** opens a chat that piko answers, in My library where you have one. The step is done once a chat of yours has a piko session. Where piko is not ready yet, the button is the next step instead, such as **Install piko** or **Add an endpoint**; see [piko on your computer](#view=help:piko-on-your-computer).

### Steps that do not apply

A step that cannot apply here says why and does not hold up the rest. **Use piko** on a Studio that is not connected to ACTIVATE is one. The count beside the title leaves such steps out, and an optional step not yet done, and names them after it: **1 of 3 done, 1 optional**.

### Fold, close and bring it back

- Click **Getting started** to fold the checklist to one line. On a phone it starts folded.
- The **×** closes it. **Help**, beside it, opens this page.
- **Show the checklist**, below, brings it back.
- It goes away by itself once every step is done.

# Find and read

## Search

**Search**, in the sidebar or with Ctrl+K (⌘K on a Mac), finds files in your libraries.

1. Under **Searching**, choose the libraries, or leave **All libraries**.
2. Type in the box and press Enter. A plain question works: search also finds passages that say it in other words.
3. Click a result to open the file.

Each result names its library and how it was found: **name** (part of the file's name), **folder** (a folder it is in), **words** (whole words inside it, text in images included) or **meaning** (a passage that says it in other words). Results found more than one way come first. **How search works**, under the box, says more.

A folder added as a library of its own inside another library's folder gives each of its files once, under the inner library. A file the inner library has not read yet, such as one just made through the outer library, is found through the outer one meanwhile.

### Narrow a search

- `"wind tunnel"` finds the phrase, `pump OR valves` either word, and `calib*` finds words that start that way. These match words only, not meaning. `-draft` or `NOT draft` leaves out every file that holds the word or has it in its name, however it was found. A file whose text is not indexed is judged by its name alone.
- **Refine** splits the box in two: **Name or path** takes parts of names and patterns such as `*.docx`, and **Text or meaning** the words in files. **Search text and meaning only in files whose name or path matches** needs both.
- A label chip under the box searches only the files with that label, their own or a folder's, in every library. A library whose labels cannot be read is left out, and the page says so.

### Use the results

- Results come in order of how well they match by words and by meaning. A long document whose meaning is indexed only for its first passages, as at **Meaning on documents**, counts the searched words standing close together in it for its meaning too. A search of one word lists the files holding it, then those near in meaning.
- Tick results, or **Select all**, then **Labels…** to label them or **Transfer…** to copy or move them.
- **Export CSV** saves the results listed, and **Copy** copies them for a spreadsheet. **Load more matches (up to 1,000)** lists more.
- **GUFI commands** shows the commands that ran and where, ready to copy.

### When a file is not found

- A file added or changed in the Studio is found at once in the main library, and about 20 seconds after the last change in a library on a cluster.
- A file put in the main library's folder from outside (a terminal, a job, another program) is found at the next background sync, every 5 minutes by default. **Sync now**, at the foot of the sidebar, finds it at once; it shows to those who may change the main library.
- Another library built on this computer is synced on the same interval.
- In a library on a cluster, such a file is found at the next **Rebuild**, on the library's card in **Settings**, **Indexing**, **Libraries**. **Rebuild** also reads a library built on this computer at once.
- A library's **index depth**, on its card, sets how far it is read. Names alone find no words inside files. See [Indexing](#view=help:indexing).

### The line above the results

When a library is left out or searched only in part, a line names it and says why, such as **Left out: Shared library (not indexed yet).** Its name opens its card in Settings. The Search box of **One sidebar** says it under its results; click the line for the Search page.

A gray line is no fault: those folders are closed to the account.

When you leave the Search page and open it again, the line starts with the time of that search.

Where no file in a library was found with the word searched, its files found by meaning are still listed, and a line says they are the nearest to it. Not for Chinese, Japanese, Korean, Thai and other scripts written without spaces, whose words the index does not split.

`-40` leaves out the files holding 40, and a line says so. To search for the number, write `"-40"` in quotes: files holding it with its sign come first.

For a library on another computer, the line says what that computer refused. If it refused the sign-in over ssh, press **Check** on the library's card, or connect to it with ssh in a terminal, to see why. A folder its account there may not open is left out, and the rest is searched.

If its index was deleted or moved there, the line says so, and none of it is searched.

The card itself says what the last search was told, until a search or a **Check** goes through.

On Windows, if a library's search by meaning cannot be started, the library is searched by names and words, and the line says that meaning was left out and why.

Each library has 20 seconds to answer by default. **Settings**, **Indexing**, **Sync and search** sets 10 seconds to an hour, or **No limit**. **Stop**, beside **Search**, ends a search.

## Query

**Query** answers questions about the files themselves: the largest, the oldest, totals by type or owner. It reads the index, so it answers in moments.

1. Under **Querying**, choose the libraries.
2. Pick a preset under **Start from**, such as **Biggest files** or **Totals by extension**, or build your own: choose what to group and sort by, and **+ Add condition**.
3. Click **Run query**.

- Sizes take units (`10 MB`). Dates take a day (`2026-01-01`) or a time ago (`7 days`).
- **Scope** limits the query to one folder.
- **SQL** takes read-only SQL of your own. **Show SQL** shows the SQL a built query runs.
- With a label condition, a library whose labels cannot be read is not asked. The page names it and says why.
- **Save query** keeps it under **Saved queries…**.
- Tick rows with a path to label them or **Transfer…** them.
- Across libraries, a file in a library inside another's folder is one row, under the inner library. Totals by type or owner count it in both, and a line above the rows says which libraries.
- **GUFI command** shows what ran, ready to copy.
- After this computer sleeps or changes network, a query on another computer may wait on a dead connection. After 10 seconds without a word, the Studio checks that the computer answers. With no answer in 20 seconds more, the query stops and says so, and the next try connects again. A long query that works is not stopped.
- A large upload on a slow link can hold that answer back. The Studio counts what its own transfers and terminal send, and waits longer after slow answers, but on a very slow, busy link a query that works may still stop. Press again.

### Export

- **Export** saves the rows shown, up to 2,000, as a tab-separated (`.tsv`) file. **Copy** copies them for a spreadsheet.
- The arrow beside **Export** offers **Full query, kept on the server**, which writes every matching row where the query runs, and **Full query, downloaded**, which sends every row to your computer. Both can be large.
- Where people sign in, full exports are for administrators and each library's owner, unless an administrator lets everyone.

The column names of your own SQL, and where full exports are kept, are in [REFERENCE-LIBRARY.md](https://github.com/parallelworks/activate-studio/blob/main/docs/REFERENCE-LIBRARY.md#query).

## Open and read files

Click a file in the **Library**, or a search result, to open it. Tabs above the file show what it holds, and **Indexed text** shows the text search reads in it.

### What each kind shows

- **PDFs** open on their **Pages**.
- **Word and PowerPoint** files open on their pages where the Studio has LibreOffice, and otherwise on their text and pictures. A picture or sheet the document keeps in another file shows blank.
- **Excel workbooks** (`.xlsx`, `.xlsm`) open as a grid on **Sheets**, a tab for each sheet, with the selected cell's formula above. **Print view** shows the workbook as it prints, charts included.
- **CSV and TSV** files open as a table; **Source** shows the text. A long sheet is cut at 10,000 rows and says so.
- **Markdown** opens **Rendered**, with **Source** beside it. **Print**, on a web page, opens it in a new tab to print or save as PDF.
- **Images** open on **Preview**, and 3D models (`.stl`, `.step`) in a viewer you can turn.
- **Email** (`.eml`, `.emlx`) opens as its message.
- Other files show their text, or offer **Download**.

A file on another computer, opened over a dead connection, stops after about 30 seconds and says the computer did not answer, as a query does. A large file that is still arriving over a slow link is not stopped.

A search that reaches the search time limit with no answer at all from another computer names that computer and says it did not answer. A longer limit would not help there. A computer that answers slowly keeps its whole limit.

### Zoom and find

- **Zoom in** and **Zoom out** in the bar zoom a PDF, office file or image. So do Ctrl and scroll (⌘ on a Mac) or a pinch. Click the percentage to fit again.
- **Find** searches the open file.

### Indexed text

**Indexed text** shows the text read from the file for search, including text read from images and scanned pages. A file with none says why, such as **Not indexed yet** while the library is read, and what adds it. A scanned document read in part says which pages were not read.

If search does not find text shown here, the library's card in **Settings**, **Indexing**, **Libraries** says why.

### A file that does not open

An index connected without the folder of its files is searched as usual, but its files do not open. On your own computer, name that folder on the library's card, under **Originals via**, **Set**; the message links the card. On a Studio you sign in to, add your library again with its folder, or ask whoever runs the Studio.

`.doc`, `.xls` and `.ppt` files on a Studio people sign in to, and the other limits of each viewer, are in [REFERENCE-LIBRARY.md](https://github.com/parallelworks/activate-studio/blob/main/docs/REFERENCE-LIBRARY.md#viewing-and-editing-files).

## Labels

Labels group files without moving them. Label a folder and everything in it carries the label, files added later too.

1. Open a file and click **Labels**, or right-click a file or folder and choose **Labels…**.
2. Type a label under **New label** and click **Add**, or click a label already made.

- To label several items, tick them in the tree or in search results, then click **Labels…**.
- **Show applied labels in the tree**, above the tree, shows each item's labels.
- Search, Query<!-- ai --> and the chat's libraries<!-- /ai --> can keep only files with a label. In Search, click its chip under the box.
- In the main library, labels are saved on the files. In every other library, a folder on this computer that is **Read and write** included, the Studio keeps them and the panel says **Saved in the Studio, not on the files.** They go when the library is removed.
- Labels stay when a folder cannot be read for a while, such as on a disk that is not mounted.
<!-- ai -->- **Suggest labels…**, on a folder's right-click menu, asks the model for labels for the files in it that have none. Nothing is saved until you accept.<!-- /ai -->

## Stats and History

### Stats

**Stats** shows what your libraries hold: files, folders, size, file types, the largest files, recent changes and labels. **Statistics for** picks a library. Click a figure to see the files behind it.

- Across all libraries, files in a library inside another's folder are counted once in the totals and in recent changes. Each library's own line still counts them, so the lines can add up to more; a line under the totals says so.
- Across all libraries, each of the largest files and recent changes names its library.
- **Refresh** reads it all again.
- **Index runs** lists recent index builds and syncs and how long each took. **Update index** runs one now, and **View log** opens its log.
- **Corpus topology** draws folders by size. Click a folder to open it; the crumbs back out.
- The **Semantic map** places files by what they say, so files that read alike sit together. Click a cluster for its files, or a file for its five nearest; **Open in Library** opens it. **Show links** joins close clusters, and **3D** turns the map. It needs a library searched by meaning.

### History

**History** keeps a snapshot of the main library's file list, with sizes and dates, after each index pass. Each shows what was added, removed and changed, and who changed what in the Studio since the one before.

- Pick a snapshot to see the folders and files as they were. A file opens as it is today, since contents are not kept.
- A folder that **could not be read** when a snapshot was taken is not shown as deleted. Its files stay as last known, with the date, and the total says how many files were last read earlier. What changed in it is not known until it can be read again. More is in [REFERENCE-LIBRARY.md](https://github.com/parallelworks/activate-studio/blob/main/docs/REFERENCE-LIBRARY.md#a-folder-that-could-not-be-read-in-history).
- **Capture now** takes a snapshot at once. None is taken while the library's own folder cannot be read or its index is damaged; the page says which.
- Deleting a snapshot removes only its record.

# Assistant and piko

## Assistant

Ask in plain language. The assistant searches your libraries, reads the files that matter, and links each source it used, which opens in the Library.

### Start a chat

1. Open **Assistant**. An empty chat is open, or the chat you had open, after a reload, update or restart. **New chat**, in the list, opens another; a tab or window you open yourself starts with it.
2. Type a question and press Enter. The starters under the box are examples to click.

Chats are kept in the Studio, and go into a library only when you save one; see [The chat list](#view=help:the-chat-list).

### Around the message box

- **+**, then **Add files**, attaches files or images. On a Studio you sign in to they go to `uploads/chat` in My library, read by you alone. **Attachments**, in the chat list, lists them.
- **+**, then **Tools**, turns kinds of tools on or off, such as workflows, transfers or an MCP server. A dot on **+** means something is off.
- **@** points at a library file. The assistant gets its text with your question. A name with brackets, such as `@[notes [draft].txt]`, stays whole. Typed by hand, a bracket with no partner takes a backslash before it: `@[a\]b.txt]`.
- **/** lists the commands, skills, agents and personas the chat can run.
- The button at the right of the box names the model and its effort, such as **Coder, high**, and one menu sets both. **Effort** is how long the model reasons before it answers; **Default** leaves it to the model.

### The line under the box

- In a piko chat: the folder and the computer it works in, then what piko may do without asking. See [A piko chat](#view=help:a-piko-chat) and [What piko may do](#view=help:what-piko-may-do).
- In a chat the Studio answers: which libraries it searches, such as **Searches all libraries**. Click it to choose libraries and labels. In a piko chat that is **Scope** in the **…** menu, and a narrower choice shows at the top.
- When a piko conversation nears what its model can hold, the line says how full it is. Click it for the counts.

Which libraries and labels a chat keeps to, and from when a change counts, is under [What a chat can search and change](#view=help:what-a-chat-can-search-and-change).

### At the top

- The chat's name is at the left. Click it to rename.
- The button beside it names what answers, **piko** or **Studio**. What each does, and how to switch between them is under [Choose what answers: piko or the Studio](#view=help:choose-what-answers-piko-or-the-studio).
- **…**, at the right, has the rest: **Persona**, a standing way of working (see [Agents](#view=help:agents)); **Save chat**, which writes a copy to a library; and for a piko chat **Continue in a terminal** and **Open on the Code page**. A persona you choose shows beside the chat's name.
- The panel button beside **…** opens the status panel; see [Getting around](#view=help:getting-around).

### While a reply is written

- Thinking and tool calls fold to one line each; click to open.
- A tool call that failed has a red dot and the tool's own words for why; a command's exit code comes first, then the last lines it wrote.
- The line over the box says what it waits for. A model that is starting can take minutes.
- A message you send meanwhile is taken in at the reply's next step.
- Escape or **Stop** stops the reply.
- Closing the Studio while it writes keeps what the reply has so far, with a line under it; send a message to have it go on. A message it had not begun to answer is kept as not sent, with **Send again**.
- Ctrl+F (⌘F on a Mac) finds text in the whole conversation. Scrolling up in a long one reads back to its first message.

### In an answer

- **Copy** and the other actions show under a reply as you point at it. Its details, after them, say how long it took and when it ended. In a piko chat the last reply's stay in view.
- Equations are typeset. A picture, page or 3D model of a library file shows in place.
- When a reply ends, chips above the box suggest what to do next.

### Messages

- **Retry with** and a model's name: the reply had no answer, and the line says why. Nothing goes to another model until you click one.
- **The connection to the Studio was lost. Open this chat again to see the reply.** The reply may have finished meanwhile.
- A message the model failed on stays where you typed it, saying why, with **Retry**, which sends it once.
- **Sign in to chat**: this Studio asks you to sign in before your first chat. What you wrote stays in the box.

## Choose what answers: piko or the Studio

A chat is answered by the Studio or by piko. The button at the top of the chat, **piko** or **Studio**, names which. Press it to open **What answers this conversation** and choose. The difference:

- **Studio** answers the chat from the libraries with the Studio's own tools and the model under the message box. Unlike piko, it needs a model, not an ACTIVATE account; see [Accounts](#view=help:accounts).
- **piko** is ACTIVATE's AI agent, and open source. In a chat it works in files and runs the commands you approve, in a piko session of yours that also searches your libraries with the Studio's tools. On a Studio several people share, it runs as you once you sign in with ACTIVATE.
- **URSA**, a preview, is listed once it is turned on; see [Feature previews](#view=help:feature-previews).

How a piko chat works, from where it runs to its approvals, is under [A piko chat](#view=help:a-piko-chat). piko was called pw code before; `pw code` still starts it in a terminal.

### About switching

- A chat keeps what answered it last, in any browser, until you switch it.
- A new chat starts with your last choice, marked **default** in the menu. An administrator can make new chats start with the Studio.
- On a Studio only you use, that is the last choice in any window, so another browser or the app window starts with it too. **Install and use my endpoint** counts as choosing piko. On a Studio shared with others, it is your last choice in this browser.
- Switching keeps the conversation: piko is given the turns it did not see. In a chat both have answered, each reply names which one gave it.
- You cannot switch while a reply is being written.

### When piko is greyed out

With an ACTIVATE sign-in the menu always lists piko. Where it cannot answer, it is greyed out with the reason, and the next step is beside it, such as **Install piko**, **Add an endpoint** or **Sign in with ACTIVATE**.

Without a sign-in and without piko on this computer, the Studio answers and there may be no button. See [piko on your computer](#view=help:piko-on-your-computer) and [When piko does not answer](#view=help:when-piko-does-not-answer).

## A piko chat

A piko chat runs a session of yours on a machine, in a folder, as your account there. piko works in files, runs the commands you approve, and searches your libraries with the Studio's tools.

### Before the first message

Where the session runs shows under the message box: the machine and the folder. Choose them before you send; after the first message they stay.

- **The machine** starts at the one you chose last, else the Studio's own, marked **(this Studio)**. A mark beside each says whether piko there has the Studio's tools.
- **The folder** starts at your library's folder, or `~/studio-chat`. **Your libraries**, at the top of the list, has the folders of your libraries on that machine. Any folder your account can read will do.
- **The model** is under the box, starting with the one you chose last. The list is piko's own, so an endpoint you set up in piko before the Studio is in it; where piko lists just one model, it is chosen for you.
- **The permission mode**, in the line under the box, says [what piko may do](#view=help:what-piko-may-do). A chat starts at **Rarely asks**, or at the widest mode the machine allows below it. The list offers only what the machine allows, once piko has said it.
- **Plans only**, picked before the first message, or in an open chat on this computer, sets the session planning: piko changes nothing until you approve its plan.
- **A mode you pick** stays, even if piko is slow to answer for a moment. Only **Works without asking** waits for piko to allow it; without that, the chat starts as if nothing was picked.

To start in a folder of the Library, right-click it and choose **New piko chat here**. **Add to chat**, on the same menu, puts a file or folder in the chat you have open.

### While piko works

- **Approvals.** When piko asks to run a command, a bar over the message box shows it, with **Yes, allow this command** and **No, deny this command**. A plan shows with **Approve plan** and **Keep planning**. You can answer in piko on the web instead.
- **Steering.** A message you send waits over the box, **Queued · reaches the agent after its current step**. **Send now** has piko read it at once; **Edit** takes it back until piko reads it.
- **Pictures.** Paste or drop one, or add it with **+**, and piko's model sees it.
- Escape interrupts the turn. A turn runs on when the page reloads.

### The Studio's tools

piko searches with the index, reads files, writes reports into the library, applies labels, runs workflows and delegates work. Tools that only read run without asking; those that write ask first. Deletes, cluster changes and transfers stay with the Studio's own assistant.

Its rows read as in **Assistant**. A search says how many files it found; opened, it lists them, each opening in the viewer, then what the tool answered. A listing shows the folder, and a read or a query its summary. A call whose answer came from an older Studio shows that answer as it is.

### Elsewhere

- **Open in piko on the web**, in the **…** menu at the top right, opens the session in ACTIVATE. **Open on the Code page** opens it there.
- **Open in the Studio's terminal**, the terminal button beside **Send**, opens the chat in piko in one press, in a tab of the [Terminal](#view=help:terminal) panel named after it, in the app or a browser tab. Pressed again, it goes back to that tab.
- **Continue in a terminal**, in the **…** menu, gives the command for piko in any terminal. In the Linux app it is `activate-studio piko -r ID`; on a Mac, the app's own command. Under **Details** is pw's own command, for a terminal that does not find it. Copy it whole.
- The page and that terminal follow the same session: a message or an approval in one shows in the other. Closing the tab leaves the chat going.
- A chat on a cluster opens there, over your own ACTIVATE sign-in, also where people sign in. Where it cannot yet, the button opens **Continue in a terminal**, which says why: piko not installed here, no answer from piko yet, or a chat it does not reach, such as one through ACTIVATE's relay.
- Where it never can (the terminal off, a chat on this computer where people sign in, or Windows), there is no terminal button, and **Continue in a terminal** in the **…** menu has the command.
- In the app's own window, **Open in a terminal** opens that command in this computer's terminal, and **Copy command** copies it. A browser tab shows the command only. Where piko cannot open the chat, the terminal says why and waits for Enter. Settings, piko names where chats on your endpoint are kept.
- Where no terminal program on this computer opens, the dialog says what each one said. **Copy command** gives the command to run in a terminal of your own.
- **/accounts** opens the AI accounts piko can use on that machine.
- **Not sent** over the message box lists a message that did not reach piko, with **Retry** and **Dismiss**. See [When piko does not answer](#view=help:when-piko-does-not-answer).

## What piko may do

The line under a piko chat's message box says what piko may do without asking you. Click it to change it. Settings and piko in a terminal use piko's own names:

- **Reads only** (Read only): piko reads files and changes nothing.
- **Plans only** (Plan): piko writes a plan and changes nothing until you approve it. Where it is greyed out, type `/plan`.
- **Edits files without asking** (Accept edits): commands ask first.
- **Rarely asks** (Auto): files are changed without asking, and an automatic reviewer answers most of what would ask you.
- **Works without asking** (Bypass permissions): nothing asks first, commands that change the system included.

A step piko did not run because of this line, such as writing a file in **Reads only**, says so under the step. **Change what piko may do** there opens the same list; nothing changes until you pick. For a shell command, open its line to see it.

Each step piko takes has a dot: green when it went through, red when it failed, with piko's own words for why. A file write or edit that failed shows those words, not the change, which was not made. A command whose output begins with Error is green when it went through.

A search by piko on a computer that refused the sign-in tries it once in a turn your message starts, as a search you send does, and a refusal then holds for the rest of the turn. What piko does on its own, such as a scheduled task, tries at most once in ten minutes, as the assistant's tools do.

The widest mode offered on this computer is set under [Permissions](#view=help:piko-on-your-computer).

## Sign piko in on a machine

piko on a cluster reaches its models through ACTIVATE, with the pw CLI's sign-in on that machine. A machine whose piko is not signed in, or whose sign-in expired, is marked **!** in the machine list with **piko not signed in to ACTIVATE**.

Choose such a machine for a chat and the sign-in shows over the message box. A message waits until piko is signed in, and your words stay in the box.

### Sign it in

1. Press **Sign piko in on** and the machine's name.
2. Press **Open**, or **Copy code** and open the link yourself.
3. Sign in to ACTIVATE as yourself if it asks, and approve the code.

The Studio checks that the sign-in is yours and marks the machine signed in. **Cancel** ends it; a code nobody approves expires after about fifteen minutes.

### Or sign it in by hand

1. Open a terminal on that machine.
2. Run `pw auth` with this Studio's ACTIVATE host, as the steps name it, and enter the code in a browser. Or run `pw auth --with-api-key` and paste a key.
3. Press **Check again**.

If a session already open there still cannot reach a model, run `pw code daemon stop` there while no reply is running, then send again.

Where pw on that machine is signed in only to another ACTIVATE platform, or cannot list its sign-ins, nothing starts there, and the message says why and what to run.

### Where the sign-in is kept

It is the pw CLI's own sign-in, in `~/.config/pw/credentials` on that machine, readable only by your account (and by root). It renews itself while it is used, and lapses after 30 days unused or 90 days at most. Sign in again then. Nothing of the Studio's own sign-in goes to the machine.

## piko on your computer

On a Studio of your own, the Studio can install piko for you and give it a model. It is not offered on a Studio people sign in to, nor where an administrator turned it off.

### Install

1. Press **Install piko**, beside piko in the chat's menu of what answers, or on the checklist.
2. The dialog says what goes where before anything happens: pw, which carries piko, from your ACTIVATE platform, checked against the platform's signed list, in `~/.local/bin`.
3. Tick **Also use piko in a terminal** to add one line to your shell's start file. Without it, nothing of your shell changes.
4. Press **Install**.

Without an ACTIVATE sign-in, **Install and use my endpoint** gives piko the endpoint the Studio already uses, and piko sends those chats to it and nowhere else. With a sign-in, piko answers with ACTIVATE's models.

Signed in, with an endpoint of the Studio's own, piko's model picker lists ACTIVATE's models and your endpoint's in two groups, whatever the assistant uses.

**Give it to piko**, in **Settings**, **piko**, gives piko an endpoint added later, without changing what answers your chats, or says why piko cannot take it.

### Choose which pw is used

**Settings**, **piko** and **Settings**, **Accounts** show the **Program** piko runs from: its path, versions, and how it was found. **Change…** lists each pw on this computer, or takes the full path of another of any name, such as a development build. The Studio runs it first, and says why it refuses one.

**Use the usual one** goes back to the first pw on your PATH or in the usual folders. Where `PW_CLI` names the program, it is changed where the Studio starts.

A running piko keeps its program until it starts again. The Studio's own start again once idle; piko for your sign-in, shared with your terminal, starts again with **Start it again**. **Update** never replaces a development build.

### A model's context size

**Settings**, **piko** lists each model of your endpoint with its context size: how much of a chat piko keeps before it compacts it. A llama.cpp server's size is the one it was started with. Where the endpoint reports none, it says piko uses 128k. **Set size** gives the real one, and a new chat has it.

A size you set wins over the endpoint's; one in piko's own file stays as you put it. Where piko's file has settings for a model the endpoint does not list, it says so. Set no more than the model takes: a chat that outgrows it is refused by the endpoint, and piko may then go on without its tools.

### Permissions

**Settings**, **piko**, under **Permissions**, has two settings. **New chats start in** is the mode a new chat starts in: **Auto** unless you pick another. **piko's limit on this computer** is the widest mode a chat here offers, and piko holds sessions from ACTIVATE to it. piko you type in a terminal is not held to it.

**Bypass permissions** is allowed only after a confirm, since piko then runs every command without asking. No chat starts in it unless you pick it in that chat. Where this computer's administrator sets the limit, it is shown and not changed.

An open chat takes up a change at once. Where piko is not running yet, **Start piko** starts it. Where a new chat's list stops below **Auto**, **Allow Auto** beside it raises the limit.

The limit is read from piko again when a chat, or a session on the Code page, starts or changes mode, so a limit lowered in piko's own settings holds at once. A wider mode is refused with the limit, and the list narrows to it. Where piko does not answer, **Auto** and **Bypass permissions** are refused until it does.

Where piko gives no limit as a new chat starts, the chat starts in **Read only** unless **New chats start in** was picked.

piko in a terminal starts in the mode last picked in any chat, here or there, but never in **Bypass permissions**.

### Update and remove

- **Settings**, **piko** names a newer pw when there is one. **Update** never cuts a reply short.
- **Remove piko**, in the same place, takes away what the Studio installed and the line it added. Your sessions stay saved.
- After piko is gone, a piko chat says so in one line, with **Install piko**. To go on without it, choose **Studio** at the top.

### In a terminal

`activate-studio piko` opens piko in a terminal on this Studio's chats, starting with their list. `activate-studio piko -r ID` opens one chat, and the rest of the line goes to piko. ID is the chat's, the end of the page's address after `#chat=`, or piko's own session ID; the whole address pasted works too.

The Studio need not be open, though its tools need it; where it is, both show every reply, and a chat's terminal button, **Open in the Studio's terminal**, opens it in the Studio's [Terminal](#view=help:terminal). On a Mac, see [Running on a Mac](https://github.com/parallelworks/activate-studio/blob/main/docs/MACOS.md).

### On Windows

Where pw is not on this computer, the checklist's step is **Install pw yourself**. It gives one PowerShell command to paste, which installs pw from your platform and adds it to your own Path. piko on Windows needs bash, which comes with Git for Windows. Then sign in with ACTIVATE.

## What a chat can search and change

A chat searches all your libraries until you choose fewer. In a chat the Studio answers, click the line under the box, such as **Searches all libraries**. In a piko chat, open **Scope** in the **…** menu. Tick libraries, labels or both.

The Studio's tools keep to the libraries ticked and to files with a label ticked; one you name, link with **@** or had written is read without it.

A chat's labels hold for the tools that change files too. The Studio's assistant asks you before a file without the label gets it; piko says what it left out and why.

In a piko chat, a change of Scope counts from piko's next search or read, in a running answer too; piko is told of it once, then or with your next message. **+**, **Tools** changes count from your next message.

Another tab or browser keeps its own Scope until it sends. A message typed in piko in a terminal has the chat's last Scope. Scope does not hold piko's own shell and file tools, nor a chat through ACTIVATE's relay. piko and the assistant call a library by the name you see.

## The chat list

The list beside the chat holds your conversations by their last turn, the latest first: when you last sent a message or a reply came. A piko chat used elsewhere, as in a terminal, moves too: at once while open here, else within half a minute (on another machine, once opened). Renames, notes and settings do not move it.

Chats that are working or waiting for you are at the top, under **Active**, and go back to their day when the turn ends. While the pointer is over the list, a row has the keyboard's focus or its menu is open, rows keep their places and move when you leave.

### What the marks mean

- A spinning ring: a reply is being written, or its session works.
- An amber dot, **Waiting on you**: an approval or a question.
- A blue dot, **New reply** or **New note**.
- A green dot: its piko session is idle. A gray dot: that session has ended.

**Assistant**, in the sidebar, counts the chats that need you.

### Find, rename, download, delete

- **Search conversations** (Ctrl+Shift+F, ⌘ on a Mac) finds chats.
- A chat's menu (**⋯**) has **Rename**, **Download**, which saves it as a Markdown file, and **Delete**.
- **Select chats**, above **New chat**, deletes several.

### Save a chat to a library

**Save chat**, in the **…** menu at the top right of an open chat, writes a copy to `chat-sessions/` in a library you choose.

The dialog says who can read it there: in My library only you; in the shared library everyone who uses the Studio.

### Who sees your chats

On a Studio you sign in to, your chats are yours alone unless an administrator turns sharing on. Then **My chats** and **All chats** show over the list, and other people's chats are marked **Not your chat**. They open read only: **You can read this chat but not add to it**.

### Messages

- **This chat is no longer on the Studio. Your message is kept in a new chat, without the earlier messages.** The chat was deleted, in another tab say. Your message waits in a new chat with **Retry**, as does each one sent after it from that page. Its box gets the cursor, and, if empty, what was typed meanwhile.
- **This chat is no longer on the Studio.** It was deleted; nothing more can be done with it.

## Ask for files and reports

The assistant writes files into your libraries, moves and deletes them, and starts work on your clusters, each when you ask.

### Write a file

Ask for a note, a script, a PDF or Word report, or a table as an Excel workbook. The assistant writes the file, indexes it and links it. It replaces a file that exists only when you say so.

- **Reports.** Ask for a cover page, landscape pages, a font, margins, page breaks, or a line at the top or bottom of every page. Images from the library go where the report names them.

### Quotes from each file

Ask for several passages from each file, up to five, such as "the top 5 phrases in each file". Each is a quote of the file's own words, in whole sentences where it can. Each file comes with its library and, where known, its full path. The answer holds at most ten files and says when it leaves some out.

The first passage is the part nearest the question in meaning, where it holds at least half of the question's words or no part holds that many. Then come the places holding the most of its words, anywhere in the file, before parts that hold fewer. Where some place holds them, one part at most holds none.

Words such as "the" do not count. Two places with the same words give one passage. A library searched by words only gives the places with its words.

Where a file brings fewer passages than asked, the answer says whether it has no more near the search or may have more. It also says when the index holds only the first part of a file's text, or the meaning of only its first part.

Open the search's step to see the files: each shows its first passage, and **more passages** under it opens the rest.

### Where it writes

On a Studio with My library, the assistant writes to the library you name ("save it to my library", or a path that starts with its name).

When you name none, it uses the library the chat has been working in, or asks **Where should this be saved?** with a button for each place. It writes to the shared library only when you ask for it there.

The assistant writes in libraries only. Asked for a file in a folder on your computer, such as your desktop, it says so, writes nothing there and makes no folder for it. It can save the file in a library with a link to download it. Where the Studio runs on that computer, piko can write there after asking you.

A path inside a library's own folder on the computer the Studio runs on is written in that library.

A path such as /home/you/out is a place on the computer even where a library is named home or has a folder named home at its top: to name that library or folder, leave out the slash in front, as in home/you/out.

A path with a slash in front makes no new folder at the top of a library: asked for /data/proj/w.csv where neither the library nor the computer has a folder data, the assistant writes nothing and says so. To make the folder in the library, leave out the slash in front, as in data/proj/w.csv.

Asked to write or copy into a library you may only read, such as a folder left **Read only**, it says so and writes nothing anywhere. It names the library that stops it: for a copy, the one it would write in, since copying out of a library you may only read is allowed; for a move, either side.

### Move, copy and delete

- Moves, renames and copies inside one library run at once and never replace a file.
- A delete asks first and cannot be undone. Only files are deleted, never folders.
- Copying to another library or system is a transfer: the chat shows the plan, the transfer then shows on **Transfers**, and a note in the chat says how it ended.

### Run work

- Ask to run a workflow on a cluster. The assistant follows the run and explains a failure.
- Ask what storage you have, or to start, stop or destroy a cluster, or to cancel a run.

### Approvals

Each change on the platform, and each transfer, shows the exact call and waits for **Yes, allow this call** or **No, deny this call**. Only the person who asked can answer, and it runs with their own sign-in. Switch kinds of tools off under **+**, **Tools**.

# Files and libraries

## Library

The **Library** page shows your libraries as a folder tree beside the open file.

### Choose a library

- The picker above the tree lists each library with what you may do in it, such as **Read and write** or **Read only**, and the system it is on. **All libraries** shows them all in one tree.
- On a Studio you sign in to, the library everyone searches is marked **(shared)**. **My library** and the libraries you add (see [Add libraries](#view=help:add-libraries)) are yours.

### Find a file

- To find a file by name or contents, use **Search** in the sidebar, or press Ctrl+K (⌘K on a Mac).
- The eye button above the tree, **Show hidden files and folders**, shows names that start with a dot.

### Open a file

Click a file to open it beside the tree. Text, tables, images, PDFs, office documents, email and 3D models open in place; see [Open and read files](#view=help:open-and-read-files) for what each kind shows.

- The bar above the file has **Find**, which searches it, **Edit** on a text file you may change, and **Copy link**, **Labels**, **Download** and **Delete**.
- Tabs show what the file holds, such as **Rendered** and **Source** for Markdown, or **Pages** and **Indexed text** for a PDF. **Indexed text** is what search reads.

### Add files and folders

1. To add or upload files, click the folder for them, then **+ Add**.
2. Drop files or folders on the box, or click it to choose files. **Choose a folder** adds a whole folder.
3. Progress shows below the tree.

Folders keep their structure; names that start with a dot are left out.

The same box makes a folder (**Create**) or a text file (**New file…**), and adds a web page or a PDF from its address (**Add**). You can also drop files onto a folder in the tree, or right-click it and choose **Upload files…** or **Upload a folder…**.

### Change a text file

1. Open the file and click **Edit**.
2. Type. **Find** (Ctrl+F) finds and replaces. **Wrap** turns line wrapping on or off.
3. Click **Save**, or press Ctrl+S, which saves and keeps editing. **Close** leaves the editor.

Leaving with changes that are not saved asks **Save your changes?** first. A CSV or TSV file opens in a grid to edit; see [Tables and task lists](#view=help:tables-and-task-lists).

### Rename, move, copy and delete

Right-click a file or folder for these:

- **Rename…** changes its name.
- **Cut** or **Copy**, then right-click a folder and choose **Paste 1 item** (or the number chosen), moves or copies it there. You can also drag it onto a folder to move it.
- **Copy to another library…** copies it there, keeping the original.
- **New folder** and **New file…**, on a folder, make one inside it.
- **Delete…** asks first. A deleted file cannot be restored.

If the Studio restarts during a move, copy or delete, its progress row names the folder to check.

### Download

- **Download**, above an open file or on its right-click menu, downloads the file.
- **Download as zip**, on a folder's right-click menu, downloads the folder.
- For several items, click **Select multiple items to download, label, move or delete** above the tree, tick them, and click **Download** in the bar that opens.

### What others see

- In the shared library, everyone who signs in sees your changes, and a delete removes the file for everyone.
- An open file follows changes made elsewhere. **Reload** reads it again.
- Search finds a change made in the Studio at once in the main library, and about 20 seconds after the last change in a library on a cluster.
- A file put in a folder from outside (a terminal, a job, another program) is found at the next background sync, every 5 minutes by default, in the main library and others built on this computer. **Sync now**, at the foot of the sidebar, finds it at once; it shows to those who may change the main library.
- In a library on a cluster, such a file is found at the next **Rebuild**, on its card in **Settings**, **Indexing**, **Libraries**. See [Search](#view=help:search).

### When you cannot change a file

What you may not do shows greyed out, with the reason when you point at it. The shared library's administrators choose who may change its files, and the picker says what that means for you.

### Messages

- **This file changed after you opened it.** Someone saved it while you edited. Nothing of yours is saved yet. **Keep theirs** drops your changes. **Overwrite** replaces their version with yours. **Save mine as a copy** saves yours beside it. **Keep editing** goes back.
- **This file was moved or deleted after you opened it.** **Make it again** saves your text where the file was. **Save mine as a copy** saves it beside. **Discard mine** drops it.
- **… is larger than 1 MB, the most a file edited here may hold.** Download the file and change it on your computer, then add it again.
- **Could not download …: this folder is over 50,000 files or 8 GB, too large to download as a zip; download the folders inside it one at a time.**
- **not enough free space: it needs … and … is free.** Free space there, or add the files to another library.

## Transfers

**Transfers** copies, moves and syncs files between libraries, folders on this computer, your clusters and saved locations.

A transfer runs on its own while the Studio runs, and the page lists each one with its progress.

### Start a transfer

1. Click **New transfer**. Two locations show side by side.
2. Choose **Copy**, **Move** or **Sync** at the top.
3. Tick files or folders on one side, open the folder they go to on the other, and press **Start** on the arrow pointing that way.
4. Read the plan and press its button, such as **Copy 1 file**. **Cancel** changes nothing.

- **Copy** puts what you ticked in the open folder on the other side.
- **Move** copies, checks the copy, and only then removes the originals.
- **Sync** makes the other side match one folder by sending new and changed files. It deletes nothing unless you tick **Delete files at the destination that are not in the source**. A sync with that tick from a folder with no files is refused, since it would empty the destination; most often the folder's drive is not connected.

**Transfer options** holds **Replace files that already exist at the destination**, **Compare by checksum**, **Keep modification times** and the **Mover**, which **Automatic** chooses for you.

You can also tick results in **Search** or **Query** and press **Transfer…**.

### From the Library

**Copy to another library…** on a right-click, dragging an item to another library, and **Paste** into another library all copy through Transfers: choose the folder, check the plan, then start. A download that is too large offers **Copy with Transfers**.

A library of a folder on this computer is a place to copy to only when its card in **Settings**, **Indexing**, **Libraries** says **Read and write**.

### The plan

Every transfer is confirmed. The plan says what goes where, how many files and how large, what is replaced or deleted, the free space there, and how the files move. A name already at the destination stops the plan unless **Replace files that already exist at the destination** is ticked.

### Files left on the destination

A transfer writes into a folder named `.studio-transfer-` and its id, and removes it at the end. If the other computer did not answer then, its details say **Files left on the destination**, with the path to copy. If the folder could not be made, they say it may be there.

The Studio removes that folder when it next reaches that place over a connection already open, never signing in for it. You can also remove it yourself. A folder left by an older Studio stays until you do.

### Locations

- A library you may write to can be a destination. A read-only location is a source only.
- An ACTIVATE bucket added as a library is not a place to transfer to or from. To copy files from a cluster to a bucket, use the ACTIVATE command `pw buckets cp`, or ACTIVATE itself. On your own computer, a bucket set up as an rclone remote is a location.
- **Add a location**, here or in **Settings**, **Transfers**, takes a name, a host and a folder, and tests the connection before saving it.
- If a saved location refuses the sign-in, the plan and the location's pane say so and what to do: add this computer's public key to the account there, or name a key in the location's ssh options, then make the plan again, press **Try again** in the pane, or press **Test** on the location in **Settings**, **Transfers**.
- The list of locations asks each computer it has no answer from, but not one that refused the sign-in: its locations keep what they were told until you choose one or press **Test**. A location whose computer has not answered yet says **Not checked yet**; choosing it asks that computer.
- A location on another computer can always be chosen, even one marked **Unavailable**. Choosing it asks its computer once, and the pane says **Asking its computer…** meanwhile. If it is refused again, or does not answer in 10 seconds, the pane says so and has **Try again**, which asks once more.
- After this computer sleeps and wakes, or changes network, its connection to another computer can be dead while that computer is there. The first **Try again** after the pane says it did not answer checks for that and lists over a new connection within a few seconds. A transfer still on the dead connection then fails.
- A folder that cannot be listed, such as a file typed as the path or a folder your account there may not read, says so in the pane and offers **Go to the top**. The location stays as it is, also when that folder is its own: type the path of a folder in it you may read.
- Where two places have one name, each says after it what it is and where, as in **Lab seals (library on this computer)**.
- On a Studio you sign in to, each person sees only their own transfers and reaches clusters with their own sign-in. Saved locations are not offered there.

### What others see

A transfer into the main library is searchable when it finishes. Another library shows the change when its index is next updated; the plan says when.

## Tables and task lists

Where you may change a file, a CSV or TSV file is edited as a table, and the task boxes of a Markdown file are ticked in place. Excel workbooks are read only.

### Edit a table

1. Open the file and click **Edit** on its **Table** tab.
2. Type to replace the selected cell. Double-click it, or press Enter or F2, to change it in place. Enter keeps the change and moves down, Tab moves right, and Escape drops the change.
3. Click **Save**, or press Ctrl+S, which saves and keeps editing.

- **Rows** and **Columns**, or a right-click, insert and delete rows and columns. **Rename column** changes a name in the first row.
- Delete clears the selected cells. A block copied from a spreadsheet pastes over them.
- Ctrl+Z undoes and Ctrl+Shift+Z redoes (⌘ on a Mac).
- **Edit as text** opens the file in the text editor. A file of more than 10,000 rows, 256 columns or 300,000 values is edited as text, and its table says so.

A save never writes over a change someone made since you opened the file.

### Make a table

In **+ Add** or a folder's right-click menu, choose **New file…**, then **Table (CSV)**. Type the column names separated by commas, such as `Date, Issue, Status`. The file opens in the table editor.

### Task lists

On a Markdown file's **Rendered** tab, click a box (`- [ ]` or `- [x]`) to tick or untick it. The click saves that one line.

## Share a folder or send a link

On a Studio you sign in to, you can share a folder of yours with other people, and send anyone a link to a file or folder they may already open.

### Share a folder

1. In My library, or another library of yours on a cluster, right-click a folder and choose **Share…**.
2. Under **Share with**, choose **A person**, **A group** or **Every account**.
3. Pick the account or group from the list, or type its name. The list shows the cluster's accounts and your groups there.
4. Choose **Read** or **Read and write**. Every account can only read.
5. Click **Share**.

The Studio sets the access on the cluster as you, with the cluster's own permissions. The dialog then lists who has access, with **Stop sharing** beside each.

- A group marked **ACTIVATE** is one of your ACTIVATE groups. Groups the cluster does not have are listed under **Your ACTIVATE groups not available here**, with the reason, and cannot be chosen.
- **Access** on the library's card in **Settings**, **Indexing**, **Libraries** lists every folder you shared.

### What the other person sees

They get a notice, **… shared … with you**, with **Add to my libraries**. They also find the folder under **Shared with me** in **Add a library…** once they choose the same cluster. It is indexed and read as them.

### Send a link

Right-click a file, folder or library and choose **Copy link**, or click **Copy link** above an open file. The link opens the file in the viewer, or the folder in the tree.

- **A link gives no access.** Whoever opens it signs in and needs their own access to the item. Share the folder first.
- The link holds no file name or path, so it can go in an email or a ticket.
- It follows the item when it is renamed or moved in the Studio. If the item was deleted or replaced, the link says so.
- If signing in lands on the Studio's first page, open the link again.

## Add libraries

A library is a folder that the Studio indexes and searches with the rest. Add a folder on a cluster or host, or on your own computer, as a library of its own. A bucket has its own page: [Add an ACTIVATE bucket](#view=help:add-an-activate-bucket).

### Add a folder

1. To add a folder on a cluster as a library, open **Library**, click the arrow beside **+ Add** and choose **Add a library…**.
2. **Choose a place**, such as the cluster. On a Studio you sign in to, it lists your clusters, with the one marked **Where this Studio runs**, and **Another cluster…**. On your own computer it lists **This computer**, the hosts in your `~/.ssh/config`, **Another host…** and **A bucket (rclone remote)**.
3. **Choose a folder** on that cluster or host. The list shows its folders as your account there sees them. Type a path or open a folder, and press Enter to use it.
4. Read the card the Studio shows under the folder, then press **Index** to add the folder as a library, or **Make the folder and index** for a folder that is not there yet.

The library joins the Library's picker, Search and the chat's scope when its build finishes.

### The card under the folder

The folder is checked as soon as you choose it, as you.

- A red line stops and says what to do. **Check again** repeats the check.
- An amber line, such as a folder another account could change, does not stop you.
- A folder that is not there yet reads **New, made when you confirm**.
- On a cloud cluster, a folder on the cluster's own disks can be lost when its nodes are replaced or it is destroyed. The card says so and offers a folder on storage attached to it, where there is some.

### Before you index

- **Name** is the library's name, the folder's to begin with.
- **Index depth** says how much of each file is indexed; see [Indexing](#view=help:indexing).
- **Who sees it** is **Only me** or **Shared**, for a folder you own.
- **Access**, for a folder on this computer, is **Read and write** or **Read only**, as below.

### A folder on this computer

On your own computer, a folder you add can be changed in the Studio. **Read and write** is chosen to begin with where the Studio's account may write there. Uploads, new folders, renames, moves, copies, deletes and edits then work as in the main library, and the index follows each change.

A folder added before this was offered stays **Read only** until you choose **Read and write** on its card in **Settings**, **Indexing**, **Libraries**.

The library's own folder, and a folder in it that holds another library, are not renamed, moved or deleted. The same holds in the main library: a folder that is another library's, or holds one, stays where it is until you remove that library in **Settings**, **Indexing**, **Libraries**.

A folder the Studio's account cannot write, or one where an app keeps its own data, such as Mail, is **Read only**, with the reason.

A folder that is in a library already, such as the main one, says so before you press **Index**, with **Open in** to go to it there. Its card says so too, and names any folder in it the Studio could not read, as Search does.

If the folder is moved, renamed or deleted, or its drive is not connected, its card, **Details** and **Status** say **Folder not found**, with the folder. Put it back or connect the drive, or remove the library. Until then it is not synced, nothing is written in it, and search finds its files as they were.

If a sync finds the folder empty and it is not the folder that was indexed, its card and **Status** say **Folder empty**. Most often the drive is not connected. The index is kept, and nothing is written in the folder. Once the drive is back, the next sync goes on by itself.

A folder you emptied yourself is the same folder, so the index follows it. If the drive is not coming back, **Rebuild** uses the folder as it is, after asking. The main library does this with **Update index**, and says **Folder not found** when its folder is gone.

A drive mounted inside a library is treated the same way when it is not connected: the card stays **Ready** and names the folder, search keeps its files, and nothing is written in it. A folder there that you move aside, or delete and make again, is followed as usual.

### An index that is already built

**Connect an existing index**, under the place and folder, connects an index built elsewhere. The Studio searches it and changes neither it nor its files itself. On a remote computer, Transfers can still copy files there, where your account can write.

### Folders shared with you

After you choose a cluster, folders others shared with you there are listed under **Shared with me**, each with **Add**. Where the cluster could not be checked, **Try again** tries it once more.

### What others see

A folder on a cluster is indexed, read and written as your account there, never as the Studio's. On a Studio you sign in to, a library you add is yours alone unless you share it.

## Add an ACTIVATE bucket

An ACTIVATE bucket can be a library. The Studio lists its objects, so search, Stats and the tree work on their names, sizes and times. Nothing is copied and no key is entered.

### Add one

1. Click the arrow beside **+ Add** and choose **Add a library…**.
2. Under **Choose a place**, choose the bucket from **ACTIVATE buckets**.
3. Choose a folder of it, or the whole bucket.
4. Press **List and index**.

It needs your ACTIVATE sign-in, under **Settings**, **Accounts**. On a Studio you sign in to, the library is yours alone.

### Listing and reading

- The card shows how many objects the bucket holds, what a listing costs, and **List again**. It is listed **Once a day** to begin with; you can choose **Every hour**, **Every 6 hours** or **Only when I ask**.
- **Read text** is off until you choose **After each listing**. The Studio then reads the words of files up to 100 MB each, after saying how much data that is and what it costs. **Stop reading** stops it.
- Opening a file reads that object alone.

### What you can do in it

What the platform lets you do in that bucket, done with your own ACTIVATE sign-in:

- **New folder**, **Upload files…**, **Upload a folder…** and **New file…** add to it. A text file opens to edit and save.
- **Rename** and **Move** copy each object and then delete the old one. **Delete** asks first and says how many objects go.
- Labels stay with the Studio and are never written to the bucket.
- Transfers and **Copy to another library…** do not write to a bucket library. To copy files from a cluster into the bucket, use the ACTIVATE command `pw buckets cp`, or ACTIVATE itself.

### Limits

- Where the bucket refuses a change, the action says so in one line, and the library is read only here until **List again**.
- Removing the library deletes its index, never the objects.

## Your libraries in Settings

**Settings**, **Indexing**, **Libraries** shows each library as a card: what you may do in it, its state and counts, its folder and index, and the button that keeps its index current, such as **Update index**, **Rebuild** or **List again**.

A library on a host over ssh is named by the host as you added it, such as a name from your `~/.ssh/config` and its port, on its card, in the Library, in Status and in **Transfers**. Point at the host's icon for the account and address ssh reaches.

### Read only or Read and write

On your own computer, the card of a folder you added has **Access**: **Read only** or **Read and write**. It is saved as soon as you choose. A library added before this was offered stays **Read only** until you change it here. Another tab or window of the Studio shows the change when you go back to it.

In a **Read only** folder the Studio and its assistant do not change files. Read only does not bind piko: it works with your own account's rights, in any folder, as its permission mode allows.

### Rename a library

Point at its name on the card and click the pencil, or right-click the library in the tree and choose **Rename library…**. The name is a label only: files, links, saved queries and chats that name it keep working. Clear the name to go back to the old one.

### Remove a library

Open **More** (**⋯**) on the card and choose **Remove**. It asks first.

- **Remove** never deletes the folder that was indexed.
- For a library built on a cluster, **Remove** keeps the index there. **Remove and delete index** deletes it too, after naming its folder.
- On a Studio you sign in to, you remove your own libraries only.

### A library on a cloud cluster's home

A cloud cluster's home is on its own disks, and can be lost when its nodes are replaced or it is destroyed. A card whose folder or index is there says so.

- Where the cluster has a `/shared`, **Move to /shared** copies the index, and the folder when it is under home, to your folder there. Search goes on meanwhile. The old folder stays until you delete it.
- A library whose folder or index is gone says so on its card, with **Rebuild** and **Remove**.
- One that is there but that your account cannot read, for its permissions or a mount that does not open, says **Cannot be read**, with the folder that keeps your account out. Fix that on the computer, then press **Check**.

### A computer that refuses the sign-in

Every card of a library on another computer has **Check**. It asks that computer again whether the library's folder and index are there, and changes nothing.

When the computer refuses the sign-in, its cards say **Sign-in refused**; when it does not answer, **Not reachable**. In the Library tree, its folders say **Not listed:** and why.

**Status** says the same beside the library and its computer, and **Settings**, **Transfers** names the places not usable now. Neither signs in to find out. After a restart, a library says **not checked yet** until something has looked at its index.

A copy library whose last pass failed says so in **Status** beside its count: its files are here and searched as they were.

After a refused sign-in the Studio does not sign in there by itself, as some computers lock an account after a few refused tries. It tries once each time you press **Check**, **Update now** or **Rebuild**, send a search with Enter, or open a file there.

Once one of these, or a **Terminal** sign-in, gets through, your libraries there are all looked at, without another sign-in.

What the page reads by itself does not try: results shown as you type, the **@** list, a file still selected when you come back to the Library, a new chat's folder shortcuts, the folders a new transfer opens on, and the files and pictures a chat's replies name. The **@** list says which libraries it left out.

A file a reply names on a computer that was not asked shows as plain text until that computer is reached again.

A computer that does not answer is tried again at most once a minute.

Two things you set going try now and then. A copy library's timed look tries a computer that refused at most once an hour after its last try, however many copies come from it, and its card says what to press. The assistant's tools try at most once in ten minutes; in between, a search says the sign-in was refused.

Fix the sign-in or start the computer, then press **Check**. A **Check** that goes through clears **Last search failed** on the other cards for that computer, and the Library tree lists again the folders it could not list there.

A copy's **Update now** that goes through clears **Ready; the last pass failed** left by a **Rebuild** that could not copy. A **Rebuild** that fails says so.

### Export and import

- **Export…** saves the libraries you tick as a file to share: where each one is and how it is built, with no keys or settings.
- **Import…** reads such a file, or one dropped on the page, and adds the libraries you tick.

# Run work

## Code

**Code** lists your piko sessions, as piko on the web does. It shows in the sidebar once you sign in with ACTIVATE under **Settings**, **Accounts**. It lists your sessions on the platform's machines, with your own sign-in, never the Studio's account.

### The list

Sessions are grouped: what needs you, pinned, your own groups, active and inactive, then archived. Each row has its state, its machine and its pull requests, and **in a chat** or **delegated** where the Studio uses it.

A row's **⋯** menu has **Open**, **Continue in Assistant**, **Open in ACTIVATE**, **Rename**, **Pin**, **Fork**, **Stop**, **Archive**, **Move to group** and **Delete**. **Move to group**, and **Fork** while a turn runs, are offered where pw on the session's machine takes them; otherwise they are greyed, with why.

### Start a session

1. Click **New session**.
2. Choose the machine (the Studio's own, marked **(this Studio)**, comes first), the folder, the permission mode, the model and the effort.
3. Describe the task. It may start with `/goal` or `/plan`, and may hold pictures.
4. When the session waits on you, as for a command to approve, answer it in the session's view on this page.<!-- ai --> See [A piko chat](#view=help:a-piko-chat).<!-- /ai -->

Where no machine allows remote start, **Allow remote start on this computer** turns it on for the Studio's own computer.

<!-- ai -->
### Continue in Assistant

**Continue in Assistant** carries a session on in a chat, with its whole transcript and each turn as it runs. A session on another machine stays there, and your messages go to it as you. Where people sign in, only you see such a chat. See [A piko chat](#view=help:a-piko-chat) for what the chat does.
<!-- /ai -->

### The Studio's tools on another machine

A session on another machine can search your libraries once its piko has this Studio's tools.

- Where they can be added, the first session or chat there offers **Add the Studio's tools to** the machine, ticked, and the machine menu on the Code page has **Add**, **Check** and **Remove**.
- A computer that connected itself to ACTIVATE shows a one-line command to run there instead.

When a session there cannot reach the Studio, piko says why. How the tools reach a machine, and each message, are in [REFERENCE-WORK.md](https://github.com/parallelworks/activate-studio/blob/main/docs/REFERENCE-WORK.md#code).

### From other tools

piko and other MCP clients can search this Studio's libraries, and any OpenAI-compatible client can use it as a model that answers from them. **Settings**, **External access** has the addresses and the commands.

## Agents

### Delegate work

Ask the assistant to delegate a piece of work, such as "delegate the Q3 pump test summary to the reviewer". It starts a piko session in a folder under `agents/`, with the instructions you chose in its `AGENTS.md` and a goal it works toward.

The session shows on **Code**, marked **delegated**. When it finishes, the Studio indexes what it wrote, and the assistant gives you a link.

It reads the library and writes in its folder without asking. Any other shell command waits for you. An administrator turns delegation on under **Settings**, **External access**.

You can also ask for a piko agent on one of your clusters, such as "start an agent on my cluster in ~/project to fix the failing tests". Ask how it is doing, give it direction, or pause it.

### The Agents page

- **Instructions and skills**: write once how agents should work. **Apply to a folder** puts it in that folder's `AGENTS.md`, or `.agents/skills` for a skill. The list shows where each is applied, with **take off**. **Persona**, in a chat's **…** menu, uses the same instructions.
- **Fleet**: standing agents that wake on a schedule or when something changes. What one asks shows above the list, with **Approve** and **Deny**. Each has **Wake now**, **Pause** and **Retire**. They need a Studio of one signed in to ACTIVATE; where people sign in, none run.
- **Earlier tasks**: the tasks of the earlier engine, kept to read.

## Workflows

**Workflows** runs ACTIVATE workflows from the Studio, with your own account. Administrators choose which show, under **Settings**, **Workflows**.

1. Open a tile.
2. Fill in the form, or pick a saved preset at its top. **Validate** checks the inputs without running anything.
3. Click **Run**.

A workflow from GitHub that asks for your account variables waits until you tick the approval.

- **Sessions** lists the apps your runs open, such as a notebook, and your ACTIVATE desktops. Click one to show it beside the list, or click **Window** or **New tab**. Click a run's id for its form, graph and session.
- A workflow file opened in the Library has a **Workflow** tab that draws its jobs. Its **Form** tab previews the form a run shows, and submits nothing. A field that breaks ACTIVATE's rules for workflows is named above them, with what it needs.
- In a **desktop**, click to type. The bar above it has **Fit**, the picture quality, **Clipboard**, **Ctrl+Alt+Del** and **Logs**.

Without ACTIVATE, run workflow files of your own with [Meridian](https://github.com/parallelworks/meridian), the open-source workflow engine.

## Terminal

The terminal is a page of its own, **Terminal** in the sidebar after **Assistant** (on a phone, under **More**). It is also a drawer over the foot of any other page: open it with the terminal button at the top of the sidebar, or Ctrl+`. Both are one terminal, with the same tabs, shells and output.

The drawer stays open as you move between pages. Drag its top edge to resize it, with a finger too; a double click or double tap there gives it its usual height.

- **+** opens a shell. The arrow beside it picks where: **This computer**, **Your workspace** on ACTIVATE, a library's folder, a host the Studio reaches over ssh, or a cluster that is up.
- **piko**, on the same list, opens piko on this computer with its list of chats. A chat's terminal button, **Open in the Studio's terminal** beside **Send**, opens that chat in a tab named after it. When piko ends, the tab says so, with **Open piko again**; the chat goes on in the Studio.
- piko's header names the ACTIVATE platform a chat on ACTIVATE runs on. Where piko runs on a saved key alone, it names the one the pw CLI is set to.
- **Open as a page** in the drawer's bar, or a double click on the bar, shows it as the page. **Show as a drawer** on the page goes back to the page you came from with the drawer open. Leaving the page from the sidebar leaves the drawer open or closed, as it was.
- **Split** puts a second shell beside the first, and **Hide terminal** puts the drawer away. Shown again, each shell has its output, scrollback and size as before, with what it printed meanwhile. Each tab's **×** ends its shells.
- On a touch screen a row of keys sits under the terminal: **esc**, **tab**, **ctrl**, the arrows, **/**, **~**, **|** and **-**. **ctrl** is down for the next key; press it twice to keep it down. Held, an arrow repeats. With a keyboard attached, **×** puts the row away; **…**, **Show the row of keys** brings it back.
- Switching **Terminal** off under **Settings**, **General**, **Sidebar** while shells run asks first. **Switch off and end** ends them; **Keep it on** leaves the terminal on.
- A restart of the Studio, for an update or a setting, ends every shell, and what ran in it is not started again. The pane says **The Studio restarted, so this shell ended.** **Reconnect** there, and the first shell after the page reloads or **Reopen now** opens the window again, say it is a new one.
- Closing the Linux app's window stops the Studio and ends every shell. Where a program runs in one, it asks first, as an update does; with only idle shells it closes at once. On a Mac and on Windows the window closes without asking.
- **…**, **Terminal settings** picks the theme. **Match Studio**, the default, follows the Studio's light or dark; **Dark** and **Light** keep one. A switch recolors open terminals in place, shells and output kept, and piko redraws in the new colors. A **Dark** picked before **Match Studio** came reads as **Match Studio**: pick **Dark** again to keep it.
- Shells on this computer are told the terminal draws full color. Over ssh or on a cluster they usually are not, as ssh does not pass it on unless both ends allow it, so piko there draws the band behind your messages in a plain grey.

On a Studio people sign in to, **+** opens a shell on your own ACTIVATE workspace, as you, after your ACTIVATE sign-in. Shells on the Studio's own computer are not offered there, since they would run as the Studio's account. A cluster login always uses your own ACTIVATE sign-in.

A sign-in over ssh in the terminal that goes through tells the Studio that computer takes you again: your libraries there stop saying **Sign-in refused** without a **Check**.

# Your account and the app

## Accounts

**Settings**, **Accounts** holds the accounts the Studio uses for you. Click a row to open it.

- On your own computer the Studio works without any<!-- ai -->, with a model of your own for the assistant<!-- /ai -->.
- On a Studio you sign in to, browsing and searching the shared library need none. My library, buckets, piko, workflows and desktops need your own ACTIVATE sign-in.

### ACTIVATE

**What it turns on in this Studio** lists each part with its state: piko and the Code page, libraries on ACTIVATE systems, workflows, desktops<!-- ai -->, the assistant's platform tools<!-- /ai --> and models. A part without a sign-in says **Sign in to use**.

Choose how you sign in:

- **Sign in with ACTIVATE**: a code to approve on the platform; see [Your first day on a Studio you sign in to](#view=help:your-first-day-on-a-studio-you-sign-in-to). The Studio keeps it for you alone and renews it until **Sign out**. If the platform stops taking it, click **Sign in again** and approve a new code.
- **ACTIVATE API key**: a key from your ACTIVATE account. Where it is what turns piko on, piko starts again with it once nothing of piko's is running; until then a new chat says what it waits for.
- **pw CLI on this computer**, on your own computer: the platforms the pw CLI is signed in to. **Use** picks one. **Stop using the pw CLI** makes the Studio read none of them; it never signs the CLI out.

On a Studio several people use, every ACTIVATE part runs as you. Without your sign-in none runs.

Signing in to the Studio itself tells it who you are; acting for you on the platform takes **Sign in with ACTIVATE**. Your name at the foot of the sidebar has **Sign out**, which ends your session here, not your organization's.

On a Studio people sign in to, what you typed and did not send, the **Code** page's session groups and messages waiting for piko are kept for you alone on that browser; the next person there does not see them. They go after 30 days away from it. Choices such as the theme stay shared.
<!-- ai -->
### Your own model endpoint

**OpenAI-compatible endpoint** takes models from any service that speaks the OpenAI API, such as a site's portal, a provider, or a model server on this computer.

1. Type the base URL, which usually ends in `/v1`, and the key.
2. Click **Test**: it lists the models and says whether the model calls tools, which search needs.
3. Click **Save and use**.

### Where models come from

**Settings**, **Model access** says where the assistant's models come from, with the models found or what failed; **Re-check** asks again. The assistant uses your endpoint while one is saved, then your ACTIVATE sign-in, then your ACTIVATE API key.

A model whose provider refused a test request is marked **[unavailable]** in the picker, or **[locked]** where the provider says the key is locked, and a note in the chat says why. Unlock the key, or wait until the provider answers, then **Re-check**.

Where piko runs for you here, a row lists the accounts it signs in with and how much of each one's limits is used.
<!-- /ai -->
Keys are stored encrypted and never shown again. On a Studio several people use, a key is kept for you alone.

Subscriptions through ACTIVATE, models an organization shares, and the rest of each option are in [REFERENCE-ACCOUNTS.md](https://github.com/parallelworks/activate-studio/blob/main/docs/REFERENCE-ACCOUNTS.md#accounts-and-model-access).

## Getting around

### The sidebar

- The pages are under **Knowledge** and **Run**. Click a group's name to fold it.
- **Search**, or Ctrl+K (⌘K on a Mac), opens Search from any page. While you type in the terminal those keys are the terminal's: Ctrl+K cuts to the end of the line, and ⌘K clears the screen. Search is then a click away in the sidebar.
- Drag the sidebar's edge to size it, and the edge between the Library's tree and a file to size the tree. A double click or double tap gives the sidebar its usual width, and fits the tree to its names. On a touch screen a mark on each edge shows where to take hold.
- The foot of the sidebar shows who you are signed in as, whether models can be reached, the library's file count and the last background sync. Click any of them for more.

### Notices

**Notices**, the bell in the sidebar, lists what needs you:
<!-- ai -->
- chats and sessions that wait on you or have a reply you have not seen, and delegated work that ended;<!-- /ai -->
- transfers that failed in the last day, and libraries whose index could not be built;
- folders shared with you, with who shared them and whether you may write there;
- for administrators, files the Studio keeps that it could not read.

Each opens where it is dealt with. **Dismiss** takes one off until something else happens there.<!-- ai --> Assistant, Code and Agents in the sidebar count what waits on you in amber, show the spinning ring while something works there, and a blue dot for what ended unseen; hover for which.<!-- /ai --> Where people sign in, each person sees their own.

### The status panel

The panel button at the top right of each page opens the status panel: **Details** of what you last clicked, **Activity** (what is running), **Libraries**<!-- ai -->, **Model** (the model the open chat runs on)<!-- /ai --> and **Connections** (each machine reached over ssh). It starts closed, and stays as you leave it.

What needs you shows without it: the foot of the sidebar says when models cannot be reached or a sync failed, and **Notices** lists libraries that could not be built<!-- ai --> and chats that wait on you<!-- /ai -->.

### Lamps

A blue pulsing lamp is work under way, green is done or ready, red a failure, amber needs a look or an answer, and an unlit ring is idle.

### Text size, zoom and phones

- **Settings**, **General**, **Appearance**, **Text size** has **Small**, **Standard**, **Large** and **Larger**, for this browser alone. The terminal has a font size of its own, in its settings.
- On a phone or a tablet, text and buttons are larger than on a computer with a mouse, also with a keyboard attached to the tablet.
- In the desktop app, Ctrl+= and Ctrl+- (⌘ on a Mac) zoom, and Ctrl+0 goes back.
- **Install app**, in the sidebar, installs the Studio as an app in its own window. It has no address bar, so its sidebar has **Reload**.
- On a window 760 pixels wide or narrower, as on a phone, the sidebar is a bar along the bottom, with the rest under **More**, which scrolls where the window is short.
- On an iPad or iPhone, Safari's **Share**, **Add to Home Screen** puts the Studio there with its icon, and it opens without the address bar. The icon is kept as it was when you added it: to change it, remove it and add it again.

### Offline and behind a proxy

- With no network, browsing, search, query, statistics and adding files keep working<!-- ai -->, and the assistant too with a model on this computer<!-- /ai -->. What needs the network says so in one line, such as **offline**.
- Left to itself, the Studio contacts only GitHub, to look for updates, which **Settings**, **General**, **Updates** can turn off.
- A network that inspects HTTPS works once its certificate authority is installed on this computer. Behind a proxy the Studio uses `HTTPS_PROXY` and `NO_PROXY`.

## Updates

When a newer version is out, the version at the foot of the sidebar says **Update available**. Click it for the **Build** panel, where **What's new** lists the changes.

- The macOS app, the Windows app and the Linux app in your home folder offer **Update now**. It downloads the release, checks its signature, installs it and restarts.
- A Linux package updates with `apt` or `dnf`, and a copy run from the repository shows its commands.
- On a Studio people sign in to, or one ACTIVATE launched, updates are for its administrators; see [Updates for everyone](#view=help:updates-for-everyone).

**Settings**, **General**, **Updates** has:

- **Check now**, and **Check for updates automatically**;
- **Install updates automatically when idle**, which waits while a chat replies, a library indexes, a file transfers or a program runs in an open terminal, and says what it waits for;
- **Channel**: **Stable**, or **Preview**, which gets new versions first;
- **Roll back**, which downloads the earlier version again, so it needs the network.

An app first installed from a Preview starts on **Preview**, and gets each newer version, Stable ones too, until you choose **Stable**. Any other Studio starts on **Stable**.

An update restarts the Studio, which ends every open terminal and what runs in it. Where a terminal is open, **Update now**, **Roll back** and the other buttons that restart the Studio say so first, and where a program runs in one they ask, naming how many.

Your settings, chats and keys are saved before each change of version. If a new version fails to start three times, the app puts the earlier one back.

A roll back to a version before v1.237.11 shows your folder libraries as **Read only**. A **Rebuild** there forgets **Read and write**, so choose it again on the library's card after you update.

A window left open while the Studio updates keeps working. A part that cannot load says so with **Reload**, and what you typed in a chat is kept.

When an update changes the app's window, the app reopens, or offers **Reopen now**. It opens again on the chat or library file you had open; a chat deleted since, or one you cannot see, opens **New chat** instead. After an update from v1.237.10 or older, it opens as a launch does.

On Windows, an update waits while the app's window has changes not saved, and goes on once they are saved or discarded.

To remove the macOS app, choose **Uninstall ACTIVATE Studio…** in its app menu. On Windows, use **Settings**, **Apps**, **Installed apps**. Neither removes your files.

## Feature previews

**Settings**, **Feature previews** lists parts that work but are still being shaped. Each is off until switched on there. On a Studio people sign in to, administrators set them, except **One sidebar**, which is each person's own.

### One sidebar

Puts the menu<!-- ai --> and your chats<!-- /ai --> in one sidebar, the same on every page. It is your choice for this browser and applies at once; nothing you typed is lost.

- **Library** and **Terminal** have their own rows. **More** opens the other pages, and stays as you leave it. To keep a page out of it, use the page's **⋯** button, then **Keep in the sidebar**.<!-- ai -->
- The **⋯** button beside **Chats** has **Select chats**, **Attachments** and **Model access**, and **My chats** or **All chats** where chats are shared.<!-- /ai -->
- The foot, with your name, or **Settings** where nobody signs in, opens **Settings**, **Notices**, **Help**, the theme, the index and the version. The line under it says the first thing that needs you.
- In Settings and Help the sidebar shows their sections. **Back to Studio** returns to the page you came from.
- **Search**, or Ctrl+K (⌘K on a Mac), finds<!-- ai --> chats by title, up to 30,<!-- /ai --> pages and files by name, and goes on to the Search page for what is inside files. **New chat** and **Search** stay in view as the chats scroll.
- A chat's row says how long ago it was used: 3h, 2w, 5mo, 1y. The day is beside the row while the pointer or the keyboard is on it. On a touch screen the title has that room.
- The buttons at the top right of each page open the terminal's drawer and the status panel. On the Terminal page, the terminal's own bar is the header.
- In a window under 900 pixels wide, as on a phone or a tablet held upright, the sidebar opens over the page from the button at the top left. The Library then shows the tree or a file, one at a time.
<!-- ai -->
### URSA in chat

URSA plans scientific work, writes and runs code, and proposes and tests explanations. It runs commands on the Studio's computer without asking first, as the Studio's own account. Where people sign in, only the person who runs the Studio can use it.

1. Run the two install commands shown under **URSA in chat**. It needs Python 3.11 or newer, and `bubblewrap` on Linux.
2. Switch on **URSA in chat**, click **Save settings**, then **Check**.
3. In a chat, click the button at the top that names what answers, and choose **URSA**.
4. Under the message box, choose the model and the agent, such as **Execute**, **Plan and execute** or **Research**, then ask.

It reads the libraries named in the line under the message box. Its answer comes at the end, with links to the files it made, in the `ursa` folder of My library. **Stop** ends a run.

### Voice conversations

Adds a **Voice** button beside send, to talk in a chat in place of typing. The assistant answers in the chat and speaks the gist. **End** goes back to typing. It needs a voice service: **Set up voice** installs one on a computer that can run it, and Feature previews says what yours lacks.
<!-- /ai -->
### Embedding models from an endpoint

Lets search by meaning use a model served by an OpenAI-compatible endpoint, set under **Settings**, **Indexing**, **Embedding model**. [EMBEDDING-MODELS.md](https://github.com/parallelworks/activate-studio/blob/main/docs/EMBEDDING-MODELS.md) has how each library chooses its model and where the vectors are kept.

### GUFI common external database schema

Writes each library's text in the schema GUFI's own tools read, so `gufi_query` and `gufi_vt` can search it. [EXTDB-PREVIEW.md](https://github.com/parallelworks/activate-studio/blob/main/docs/EXTDB-PREVIEW.md) has what it writes and its risks.

# For administrators

## A new Studio: what to decide first

Administrators of a Studio people sign in to are the deployment's owner and the accounts it names. Everyone else sees the settings read only. Decide these first:

1. **Who may change files** in the shared library: everyone who signs in, everyone adds but only administrators change, or administrators only. It is on the shared library's card in **Settings**, **Indexing**, **Libraries**, under **Access**. See [Who may change files](#view=help:who-may-change-files).
2. **Index depth** of the shared library: how far it is read, from names alone to search by meaning. It is under **Settings**, **Indexing**, **Building**. Deeper takes longer to build. See [Indexing](#view=help:indexing).
<!-- ai -->3. **Shared chats**: whether people may read each other's chats. It is off until you turn it on, in **Settings**, **General**, **AI features**. Answers can quote files from people's own libraries, so sharing chats shares those quotes.<!-- /ai -->
4. **Updates**: who installs them and when. Installing one restarts the Studio for everyone. See [Updates for everyone](#view=help:updates-for-everyone).

Then see [Settings for everyone](#view=help:settings-for-everyone) for the sidebar, AI features and workflows.

## Who may change files

On a Studio people sign in to, each library's card under **Settings**, **Indexing**, **Libraries** has **Access**, which says who can open the library and who changes its files. The Library's picker says the same under each library's name.

For the shared library, administrators choose **Who may change files**:

- **Everyone who signs in**, the default: add, edit, rename, move, label and delete.
- **Everyone adds; administrators change**: others only add new files and folders. A name already taken is refused, never replaced.
- **Administrators only**: read only for everyone else.

Administrators always may. What people add or change is written by the Studio's account, and everyone who signs in can read it. Each change is in the app log with the account that made it.

For My library and other folders of your own on a cluster, **Access** lists the folders you shared and with whom, each with **Stop sharing**, and **Share…** shares the whole library. If it could not be read, **Try again** asks again. See [Share a folder or send a link](#view=help:share-a-folder-or-send-a-link).

## Folder permissions (preview)

This is a preview. **Who can open it**, on the shared library's card, is off until an administrator turns it on. **Only people the folder permissions allow** has each person open only the folders their own account on the cluster may open, in the Studio and in search.

My library, buckets and shared folders are as before. It needs Linux.

### Turn it on

1. Make a folder for the index, such as `/shared/studio-index`, on a disk that outlives the machine. It must be owned by the Studio's account and be outside the library and the Studio's data.
2. On the shared library's card, under **Access**, set **Who can open it** to **Only people the folder permissions allow**.
3. Read **What happens**, type the folder, and click **Check**. It says which folders close to whom, and anything that stops it.
4. Click **Turn it on**. The card says **Being turned on** while the index is built. Then the Studio restarts by itself, or the card says how to restart it. Until then everything is as before.
5. Each person needs login access to the cluster and their own ACTIVATE sign-in.

### What closes while it is on

For everyone, administrators included, each saying why: the shared library to the assistant, its tools, attachments and personas; label suggestions; piko on the library; the meaning map; Query's runs and saved queries; transfers, AGENTS.md and agents. Only administrators change files. Search, the Library, My library and other libraries stay open.

The assistant and piko go on with the shared library left out: with **All libraries** they read your other libraries; with no other library they answer without one, the chat **Searches no library**, and piko works in your own folder. Each tool call on the shared library is refused by itself. A message about the shared library alone is refused.

### What each person sees

Only the folders their account may open, in the tree, in search and in label counts. A file closed to someone who may open its folder still shows its name and size, as `ls` does, but its contents do not open and its words are not found.

So a name that must be hidden belongs in a closed folder. New files get the access of the folder they are put in.

The groups that count are the person's groups on the cluster. Their ACTIVATE groups count where the cluster has them.

A change of someone's groups on the cluster reaches the Studio within about seven minutes. On an existing cluster connected by the ACTIVATE agent, it reaches it only once that person's agent there is started again. So an administrator who takes someone out of a group ends that person's processes on the cluster, the agent among them.

### Turn it off

Choose **Everyone who signs in**. The index is built again as it was, and everything is as before from the next start. While it is on, Updates installs no version older than v1.237.1, the first with this setting.

Where the card says something else, as after a move or when the index's folder is missing, it names the case and what to do; each case is in [REFERENCE-ACCOUNTS.md](https://github.com/parallelworks/activate-studio/blob/main/docs/REFERENCE-ACCOUNTS.md#access-and-who-can-open-it), with the rest of what closes.

## Settings for everyone

On a Studio people sign in to, the settings belong to its administrators: the deployment's owner and the accounts it names. Everyone else sees them read only, with the reason at the top. Each person's theme, text size, sidebar width, accounts, keys and own libraries stay theirs.

Most settings save as they change; where a **Save** button shows, click it. A number box holding text it can't read as a number, such as `12,5`, is outlined in red, and **Save** keeps nothing until it holds a number.

- **Settings**, **General**, **Appearance**: the product name, the icon, the accent color, and a classification banner.
- **Sidebar**: which pages show. Workflows starts hidden on a new install.
- **AI features**: off until turned on. Off, Assistant and Agents leave the sidebar and nothing is sent to a model; search, the Library, Query and Stats work the same. Here too are the endpoint for everyone<!-- ai -->, **Require each user to add their own model credential**, and whether people may see each other's chats<!-- /ai -->.
- **Settings**, **Workflows**: which ACTIVATE workflows the Workflows page offers.
- **Settings**, **Indexing**: the libraries, sync and search, how indexes are built, and full query exports. See [Indexing](#view=help:indexing).
- **Settings**, **External access**: MCP access, the grounded model<!-- ai -->, delegation to piko agents<!-- /ai --> and attached MCP servers.
- **Settings**, **Feature previews**: see [Feature previews](#view=help:feature-previews).

## Indexing

The Studio is built on GUFI, the Grand Unified File Index: a tree of small databases, one per folder, holding each file's details, its text and its search vectors. A change re-indexes only the folder it touched.

### Index depth

A library's **index depth** is how far its index goes, each stop adding to the one before and taking longer:

- **Names**;
- **Text**, the words inside files;
- **Text + OCR**, text in images and scanned pages;
- **Meaning on documents**, search by meaning over the first passages of documents and images, where libraries the Studio builds start;
- **Meaning on all files**, about three times the indexing time;
- **Meaning on whole files**, every passage of every file, which can take much longer.

Change it on each library's card in **Settings**, **Indexing**, **Libraries**, or for the main library under **Building**. A library built here takes a new depth in the background at once. One on another computer offers **Rebuild now** or **Later**, and answers from its current index until then.

### Builds

A build runs in four phases: **names**, **documents** (PDFs and Office files read as text), **text** and **meaning**. The index line at the foot of the sidebar, Settings and Stats show its progress; click the line for **Stop** and **View log**.

An update redoes only what changed. A build cut off, as by closing or updating the app, goes on by itself at the next start and keeps what it had finished. After three cut-offs in a row with no progress, the library waits under **Index incomplete** for **Update index**. After **Stop**, the next sync finishes the index.

Documents that could not be read, such as ones with a password, are counted on the card; click the line for each and why. Where a rebuild says **Ready; some files were not read**, **Rebuild** reads only those.

A build reads up to 30 scanned pages of a file. The card counts scanned documents read in part and their pages not read; click the line for each. Their **Indexed text** and the assistant say which pages were not read.

**Read the remaining pages**, under its **Indexed text**, reads the rest: one file at a time, a few pages at once, at a low priority, waiting on battery or while the library builds. **Stop** keeps what was read. Added pages are found by their words, and by meaning only with **Meaning on whole files**.

A page that could not be read is tried once more at the next press. Where people sign in, only those who may have the library indexed can press it.

### What is left out

**Settings**, **Indexing**, **Building**, **What is left out** has two lists. A folder with a listed name, such as `.git` or `node_modules`, is not indexed at all. A file of a listed type, such as `.iso`, keeps its name in the index, but its text is not read.

A library's card has **Left out**, where **Change…** gives it lists of its own. A change applies at the next sync.

The lock files that LibreOffice and Office keep beside a file open in them, such as `.~lock.report.odt#` and `~$report.docx`, are never listed, indexed or counted.

### Threads on another computer

**Threads** on the card of a library on another computer, in **Settings**, **Indexing**, **Libraries**, says how many threads a search or a build there runs with, and why: its processors up to 16, a count set for all computers, or one set for this computer.

**Change** keeps a count from 1 to 256 for the computer, so every library on it takes it, from the next search on. An empty field takes it back. On a Studio you sign in to, only administrators change it.

### Building

**Building** also has the threads, how documents are read, **What this computer can read** with the command that installs each missing reader, and the **Memory limit**. **View log** on a library's card shows its own lines of the index log, and **Copy for support…** gathers what support needs, with no keys.

## Files the Studio cannot read

The Studio keeps its settings, lists of libraries, labels, saved queries, saved keys, chats and smaller records in files of its own. Where it finds one and cannot read it (its permissions, another owner, a disk error, or a file that is not JSON), it never writes over it.

- **Notices** tells administrators which file, why and what to do. Others are told in one sentence where it touches them, such as that chats from before could not be read.
- A change that needs the file is refused and names it.
- While the settings file cannot be read, what an administrator may have closed stays closed, such as AI features, the terminal and full query exports.
- A file that is not JSON is first kept in the `unread` folder of the Studio's data folder, and a new one written. **Notices** says where the copy is and how to bring it back.

Put the file right, such as its permissions, and it is read again; its notice goes by itself. The sign-in files are read again when the Studio restarts. Each file and what holds while it is out is in [REFERENCE-APP.md](https://github.com/parallelworks/activate-studio/blob/main/docs/REFERENCE-APP.md#files-the-studio-cannot-read).

## Updates for everyone

On a hosted Studio, one people sign in to or one the ACTIVATE workflow launched, updates are its administrators', since installing one restarts the Studio for everyone. They see the version running and the newest one, with **Update now** where the Studio can replace itself.

Where it cannot, **Settings**, **General**, **Updates** says why and what to do, such as launching it again from the current copy of its workflow. Everyone else sees the version and who installs updates.

**Settings**, **General**, **Updates** also has:

- **Check for updates automatically**, and **Install updates automatically when idle**, which waits for chat replies, indexing, transfers and programs running in open terminals. A terminal on another computer, with piko or on Windows counts while it is open. **Updates** says what it waits for, and **Update now** installs at once;
- **Channel**: **Stable** or **Preview**;
- **Roll back**, which downloads the earlier version again. Where it cannot download it, it says so and nothing changes. The version rolled back from is not installed automatically; **Update now** still installs it, and the page says so.

A version you pick, or **Roll back**, does not start while another update runs. The page says so beside it.

Before every change of version the Studio saves its settings, chats and keys, and puts them back if an older version cannot read them.

Before a restart, an administrator is told how many terminals are open on the Studio, everyone's, and asked where a program runs in one. It gives a number only: not whose, where or what runs. Others see nothing of it.

# If something goes wrong

## When piko does not answer

Each line below is what a piko chat says, and what to do. piko's sign-in on a cluster has its own page, [Sign piko in on a machine](#view=help:sign-piko-in-on-a-machine).

### piko is not there or cannot start

- **piko is not installed**, or piko is not on this computer any more: press **Install piko** in the notice. Once piko is back, the first **Send** from the chat's box sends what is in it. To go on without piko, choose **Studio** at the top.
- **pw** named with its path and what is wrong with it, such as too old: where the Studio installed it, **Settings**, **piko** mends it with **Update**, or **Remove piko** and install it again.
- piko cannot use your endpoint here: the line says why, such as an administrator turned it off, or the Studio runs as a system account or in a container. Use the Studio instead.
- **piko is starting**: a message on a Studio of your own waits up to 45 seconds for piko to start, then goes once. **Do not send** ends the wait and puts the message back in the box. Its notice goes once a message from that box goes.

### piko does not answer

- While piko on this computer does not answer, each message says so, with **Retry**. The menu greys piko out and asks again every few seconds; **Check again** asks at once.
- **piko on this computer is not answering, so this is the copy the Studio kept, and its newest turns may be missing.** It is read again, and its notices go, once piko answers.
- If piko cannot reach the Studio's tools, the Studio answers that message, and new chats start with the Studio for the next ten minutes.
- If the machine drops the connection, the Studio tries again for about ten seconds, then says your message was not sent.

### A message or reply that did not finish

- **Not sent. Retry sends it at the end of this session.** The message did not reach piko. **Retry** sends it after the running turn; **Dismiss** puts it away.
- **Kept. It is sent when piko answers.** piko on this computer did not answer your message: it is stopped, or busy. The message goes once when piko answers, however long that takes, on your endpoint too. Do not send it again. Where the chat cannot show its session, the line holds your words. **Stop** puts them back.
- **piko answers again, and its session has these words already, so it is not known whether it took this message.** The words are back in the box. The chat could not show its session as you sent them, so cannot tell them from the same words sent before. Send them again only if piko lacks them.
- **piko stopped while answering this and kept nothing of it. Retry sends it again at the end of this session.** piko had the message and began a reply, then stopped (its daemon ended, for example), and its session holds nothing of that turn. **Retry** and **Dismiss** work as for **Not sent**.
- **Stopped.** under a message: you stopped the turn before piko's first word. Send the message again to have piko answer it.
- piko stopped during a reply (it was upgraded, or the computer restarted): a line says why the reply did not finish, with **Retry**, which sends the message once.
- **The endpoint cannot be reached. piko tries again by itself. Stop ends the turn.** Wait, or press **Stop**.

### Your endpoint and its models

- A key your endpoint refused shows in a notice above the message box. It opens **Settings**, **Accounts**: put the right key there, and piko is given it as you save. **Retry** sends the refused message once.
- A model marked **not offered now**: the endpoint no longer lists it. **Pick another model**, then **Retry**.
- **ACTIVATE's models are not available now**: piko for your ACTIVATE account does not answer, and your endpoint's models still do. Chats on your endpoint go on, and new ones start there. A chat begun on ACTIVATE waits. The model list asks again as it opens, and says so in its ACTIVATE group. ACTIVATE's models come back by themselves.
- **Use** *model* **on your endpoint**, under a new chat on an ACTIVATE model at such a time, sets the picker to your endpoint's model and keeps what you typed, for you to send.
- **piko on this computer is not answering.** over a new chat's machine and folder, with **Chats on your endpoint go on.** where your endpoint's piko answers; it goes within half a minute of piko answering. With no machine, nothing is sent: your first message stays in the box; **Send** asks again, or choose **Studio** under **What answers this conversation**.

### Another piko, another platform

- A note that another piko has the session open on that host: run `pw code daemon status` there to name it, and `pw code daemon stop` to close it when no turn of yours runs there. The chat goes on from your next message.
- piko on a different ACTIVATE platform from the Studio's: the menu and the chat name both. On your own computer the Studio runs a piko of its own beside yours, with nothing to press. Elsewhere, press **Restart piko on** and the Studio's platform.
