### Quick start

Files collect in many folders, drives and systems. Studio indexes your folders with GUFI, so you can find a file without remembering where it was saved. **Search** finds files by name, by the words inside them (PDFs and office documents, and text in images and scanned pages where OCR is available, as it is in the desktop apps), and by meaning. **Query** answers questions about the files themselves, such as the largest, the newest, or the totals by type.<!-- ai --> **Assistant** answers questions from the files and links each source it used.<!-- /ai -->

Files stay where they are. Studio keeps its index in a folder of its own, reads each file in place, and follows the file system's permissions. Indexing, search, and query run where Studio runs and need no network connection.<!-- ai --> Assistant sends text only to the models you connect, which can be on the same computer.<!-- /ai --> The same index works for a folder on a laptop and for a cluster's file systems.

1. **Choose what to search.** On your own computer, setup asks which folder is **My library**. On a Studio you sign in to, the Shared library is already there; see the first day below.
2. **Search.** Type a word or phrase in **Search**, then click a result to open the file at the match.
3. <!-- ai -->**Ask.** Open **Assistant** and ask in plain language. The answer links the files it used.<!-- /ai -->
4. **Query.** Open **Query** and pick a preset, or build one, to list files by size, age, type, owner, or label.

### Your first day on a Studio you sign in to

Several people use this Studio, each signed in as themselves. The **Shared library** is the one everyone searches, and everyone who signs in can add, edit and delete files there unless its administrators limit that. **My library** is your own folder on a cluster, read and written as you.

1. **Sign in.** Open the Studio and sign in with your ACTIVATE account when it asks. This tells the Studio who you are. The checklist at the foot of the page then takes you through the first steps; see **Getting started**.
2. **Let the Studio act as you.** In **Settings**, **Accounts**, open **ACTIVATE**, click **Sign in with ACTIVATE**, and approve the code it shows on the platform. My library, buckets, the Code page, workflows and desktops run as you with that sign-in. It is yours alone and lasts until you sign out. Without it, browsing and searching the Shared library still work. Some Studios ask everyone to do this first; **Settings**, **Accounts** then says so<!-- ai -->, as a new chat does<!-- /ai -->.
3. **Add My library.** In **Library**, click the arrow beside **+ Add**, then **Add a library…** and choose the cluster this Studio runs on. The folder starts at `/shared/<you>/studio` where the cluster has a `/shared`, else at `studio` in your home folder; keep it, then click **Index** and **Create it and build**. That cluster is the account of the person who deployed the Studio, so you reach it only once they share it with you on ACTIVATE; until then the form says so.<!-- ai --> The chats you save and the assistant's files go there.<!-- /ai -->
4. **Add another folder or a bucket.** Use **Add a library…** again: choose a cluster and a folder, then **Index**; or choose one of your ACTIVATE buckets from the same list, then **List and index**. It is searched with the rest once it is built.
5. <!-- ai -->**Start a chat.** Open **Assistant**, click **New chat** and ask. At the top right, choose what answers: **piko** runs a session of yours that works in files and runs the commands you approve; **Studio** answers from the libraries with the model under the message box.<!-- /ai -->
6. **Share a folder.** In My library, right-click a folder, then **Share…**. Choose a person or a group, choose **Read** or **Read and write**, and click **Share**. They get a notice of it with **Add to my libraries**, and find it in **Add a library…** too, once they choose the same cluster there.
7. **Send a link.** Right-click a file or folder, then **Copy link**. Whoever opens it signs in if they need to, then sees the file only if they already can open it. A link gives no access of its own, so share the folder first.
8. **Read Notices.** The sidebar's **Notices** lists what needs you, such as an approval<!-- ai --> in a chat<!-- /ai --> or a folder somebody shared with you, and what failed, such as a transfer or an index.

### On your own computer

A Studio of one needs no account. Setup chooses the folder that is **My library**, and you add, rename, move and delete its files in the **Library** page. <!-- ai -->For Assistant, connect a model under **Settings**, **Accounts**: an endpoint of your own, or a model on this computer. The Studio answers with it and its own tools. <!-- /ai -->Signing in with ACTIVATE is optional and adds piko, workflows, desktops, ACTIVATE systems and their models.

Setup can run again at any time, starting from what is set now: **Run setup again** in **Settings**, **General**, or **Run Setup…** in the macOS app's menu (on Windows, **File**, **Run Setup…**).

- **macOS:** the app needs no administrator rights. Opened from its disk image, it offers to install itself in Applications in your home folder (`~/Applications`), where it updates itself. An administrator can put it in `/Applications` instead; that copy updates itself only for users who can write there. On a Mac that does not allow the app's background item (a LaunchAgent), the app starts its server when it opens, instead of at login.
- **Linux:** the app installs for one user with no administrator rights (`install.sh` from the unpacked archive), or for everyone with a `.deb` or `.rpm` package. It opens in its own window where WebKitGTK is installed, and in the default browser where it is not; then `activate-studio --stop` stops it. `activate-studio --uninstall` removes a per-user install and never your documents. See `docs/LINUX-APP.md` ("Use" has the workaround if an older version hangs when opened from a terminal).
- **Windows:** download `ACTIVATE-Studio-Setup.exe` (or `ACTIVATE-Studio-Setup-arm64.exe` on ARM64) from the [Windows release](https://github.com/parallelworks/activate-studio/releases/tag/windows) and run it; it installs for one user with no administrator rights. As on a Mac, its server keeps running after you close the window, so the next open is immediate, and starts when you sign in; **File**, **Stop Background Server** stops it until you open the app again. The app updates itself from the Stable or Preview channel (**Settings**, **Updates**), and **Settings**, **Apps**, **Installed apps** uninstalls it, keeping your documents and data. See `docs/WINDOWS-NATIVE.md`. Running the Linux app inside WSL2 instead is in `docs/WINDOWS.md`.

# Basics

## Getting started

A checklist at the foot of the page lists four first steps, each with a button that opens the place to do it. A step ticks itself once the Studio sees it done; nothing is ticked by hand.

1. **Sign in with ACTIVATE.** **Sign in** opens **Settings**, **Accounts**. The Studio then reaches your clusters, buckets and piko as you. On your own computer this step is optional.
2. **Move your data.** **Upload files** opens **+ Add** in My library, or in the Shared library where you have no My library. You can also bring files from a cluster or bucket with **Transfers**, or copy them from another library. Done once you have added a file.
3. **Add an index.** **Add a library** opens **Add a library…**: a folder on a cluster or host, or one of your ACTIVATE buckets. Done once you have one.
4. **Use piko.** **New piko chat** opens a chat that piko answers, in My library's folder where you have one. Done once a chat of yours has a piko session.

A step that cannot apply here, such as piko on a Studio that is not connected to ACTIVATE, says why and does not hold up the rest. Click its title to fold it to one line (on a phone it starts that way), and **×** to close it. **Show the checklist**, below, brings it back. It goes away by itself once every step is done.

## Assistant

Ask in plain language. The assistant searches your libraries, reads the files that matter, and links each source; a link opens the file in the Library, in the library it came from. A file a reply only names, such as `reports/plan.docx` or its full path, opens the same way when it is in one of your libraries. Conversations are kept in the Studio. A chat goes into a library only when you save it, and is then searchable like any other file.

Equations in an answer are typeset, whether the model writes them as `\( \)` and `\[ \]`, `$$ $$`, or single dollars such as `$x^2$`. Prices such as $5 and $10, shell variables such as `$HOME`, and code are left as written. A formula that cannot be read shows its source, dimmed; hold the pointer over it for the reason. A saved chat, and any Markdown file in the Library, shows its equations too.

An image in an answer, a task's text or a Markdown file whose address is the Studio's own, written out or relative (`/api/…`, `pic.png`), reads **[Image blocked: …]** and is not asked for, whether the Studio or piko answers. A picture or page of a library file the assistant shows, and a live viewer such as a 3D model, still show.

### Start a chat

**New chat** opens an empty one; the starters under the box are examples to click.

- **+**, then **Add files**, attaches files or images. They are kept under `uploads/chat` and indexed: on a Studio you sign in to, in your My library, written as you and read by you alone; elsewhere in the main library. Without a My library there, add one first (the arrow beside **+ Add**, then **Add a library…**); an administrator with none attaches in the main library, where everyone who signs in reads it. **Attachments**, in the chat list, lists what was attached.
- **@** points at a library file. The list starts at the top folder of the chat's library and narrows as you type; choosing a file writes `@[path]`, and the assistant gets its text with your question.
- **+**, then **Tools**, switches kinds of tools on or off: the knowledge base, platform workflows, platform changes, agents, editing the library, transfers, extensions, and each attached MCP server. A dot on **+** means something is off. The choice is kept in this browser. Without ACTIVATE the platform switches are not shown.
- **Scope**, at the top right, chooses which libraries the chat searches, and limits answers to the labels you choose. It starts at **All libraries**; at least one stays ticked. The libraries you tick are a limit for every tool in the chat, also in a piko chat: the assistant searches, reads and lists only those, and a step that asks for another library says it was not searched. Each search step says how many libraries it searched.
- **Persona**, at the top right, gives the conversation a standing way of working; see **Agents**.
- **Allocation**, beside a model your organization shares, is what it bills, with what that has spent; you can choose another.
- **Effort**, beside the model, sets how long the model reasons before it answers. **Default** leaves it to the model; **Low**, **Medium**, **High**, **Extra high** and **Max** ask for less or more. Each conversation keeps its own, and a new chat starts with the last one you chose. A model without the setting answers as always. In a piko chat it is piko's own, from **Low** to **Max**, starting at piko's default: **High** unless that machine sets another.

### Choose what answers: piko or the Studio

The button at the top right, **piko** or **Studio**, names what answers the chat and changes it. Without an ACTIVATE sign-in, and with no other harness switched on, the Studio always answers and there is no button. With an ACTIVATE sign-in the menu always lists piko, greyed out with the reason where it cannot answer.

- **Studio** answers from the libraries with the Studio's own tools and the model under the message box. It needs no ACTIVATE account, only a model (see **Accounts**).
- **piko** is the ACTIVATE agent harness. It answers in a piko session of yours that searches and reads the libraries with the Studio's tools, works in files, and runs the commands you approve. It is the default where the Studio runs under ACTIVATE and piko can be reached. On a Studio several people share it runs as you, once you sign in with ACTIVATE, and works in your own space. It was called pw code before. Its commands in a terminal still start with `pw code`, which every version of pw takes; from pw 8.3.0, `pw piko` does the same.
- **URSA** is an open source agent harness for scientific work, in preview. It is listed once someone switches it on in **Settings**, **Feature previews**, (see **Use URSA** below). On a Studio with sign-in only the person the Studio runs as can choose it.

A conversation keeps what answered it last, in any browser, until you switch it. A new chat starts with your last choice, marked **default** in the menu.

**About switching.** Switching keeps the conversation: piko is given the turns it did not see, and the Studio reads them all. In a chat both have answered, each reply names which one gave it. You cannot switch while a reply is being written.

**When piko cannot answer.** If you are no longer signed in with ACTIVATE, the Studio answers, with one line under the reply saying why and linking **Settings**, **Accounts**. The chat stays with the Studio until you sign in and switch back. If piko cannot reach the Studio's tools, the Studio answers that message and is the default for the next ten minutes. If piko is down or failing, the chat says so and does not answer another way. If the machine drops the connection, the Studio tries again for about ten seconds, then says that your message was not sent, with what `ssh` said under **Details of the message that was not sent**. A message that may have arrived is never sent again by itself.

**When piko is on another ACTIVATE platform.** The Studio sends nothing to piko that runs on a different ACTIVATE platform from its own, or that does not say which; the menu and the chat name both platforms. On your own computer the Studio then runs a piko of its own beside yours, with nothing to press, and yours stays as it is; a chat whose session was in yours goes on in a new one. piko that names no platform is taken to be on the Studio's where pw on that machine is signed in to the Studio's platform only. Where the Studio cannot run its own, and on a cluster, press **Restart piko on** and the Studio's platform, in the chat, to switch it; if sessions are running, it says how many would end and asks first.

**When piko on a machine is not signed in to ACTIVATE**, see **Sign piko in on a machine**, after this page. How a piko chat works, from where it runs to its approvals, is under **A piko chat**.

### Use URSA

URSA plans scientific work, writes and runs code, and proposes and tests explanations. It is a preview, off until you switch it on, and it writes files and runs commands on this computer without asking first. Those commands run as the Studio's own account, so where people sign in only the person the Studio runs as (who launched it) can use URSA, and the files it makes are in the shared library, where everyone reads them.

1. Install it: run the two commands that **Settings**, **Feature previews**, **URSA in chat** shows. It needs Python 3.11 or newer, and on Linux the `bubblewrap` package to run commands. The code it writes runs in the same Python, so install what that code should have there too, such as `numpy` and `matplotlib`.
2. Switch on **URSA in chat**, press **Save settings**, then **Check**.
3. In a chat, press the button at the top right and choose **URSA**.
4. Under the message box, choose the model and, beside it, the agent: plain chat, which it starts with, **Execute** (writes and runs code until its own review passes), **Plan and execute**, **Research** (also searches the web, arXiv and OSTI), **Hypothesize** or **Hypothesis symposium**. Then ask. The chat keeps its agent; change it between messages, and the next message uses it.

URSA searches and reads the libraries the chat's **Scope** chooses, with the Studio's tools. Each tool it calls shows as it runs. Its answer comes whole at the end, with links to the files it made, which are in the `ursa` folder of **My library**. **Stop** ends the run. The next message goes on in the same folder, and you can switch to the Studio or piko and back as in any chat.

### Type / for commands

**/** lists what the chat can run, and narrows as you type.

- With the Studio answering: skills, tools, personas, and `/help`, which lists them all.
- With piko: piko's own commands, and the skills, custom commands and prompts of the session's folder. In a new chat they are those of the machine and folder chosen over the box.
- Some piko commands are not sent from here: those that work only in a terminal, and those that manage the session (rename, fork, archive, resume, remote control), which the Code page's menu has. A line piko does not know comes back to the box with the reason.

### The chat list

- Each chat shows its state: a spinning ring while a reply is written or its session works, an amber dot with **Waiting on you**, a blue dot with **New reply** or **New note**, a green dot while its piko session is idle, and a gray dot when that session has ended. A piko chat names the machine its session is on, with the machine's icon. Chats that are working or waiting are first, under **Active**. **Assistant** in the menu counts the chats that need you.
- On a Studio people sign in to, your chats are yours alone unless an administrator turns sharing on. Where it is on, **My chats** and **All chats** show over the list, and **All chats** lists everyone's, with a mark, **Not your chat**, on other people's. Others open a chat read only: its message box says **You can read this chat but not add to it**, and its menu has only **Download**. Only its owner sends to it, renames or deletes it. They read yours too, with what its answers quote from your own libraries, except a chat that continues a piko session on another of your machines.
- Where signing in is optional, you sign in before your first chat: a notice at the top of the chat says **Sign in to chat**, with **Sign in**, and what you wrote is still in the box after.
- **Search conversations** (⌘/Ctrl+Shift+F) finds chats. **Select chats**, above New chat, deletes several.
- A chat's menu has **Rename**, **Download** (a Markdown file; a notice says where it went) and **Delete**.
- **Save**, at the top right of an open chat, writes a copy to `chat-sessions/` in a library you choose: My library, where only you read it (the default), the shared main library, which everyone who uses the Studio can read, or another library you may write in. Each choice says who can read the copy there. Saving again replaces the copy, except in the main library when you are not one of its administrators, where the first copy stays; deleting the chat leaves it. You can also ask the assistant to save or remember a chat, and name the library; it saves to My library unless you ask for another, and to the shared library only when you ask for it there.
- The button at the foot of the list folds it to a rail of marks. The arrow keys, Home and End move between them. On a phone, and on a touch screen such as an iPad where the chat would be too narrow beside it, the list opens over the page from the button at the top left of the chat, as the Code page's **Sessions** list does.
- **Model access**, at the foot of the list, opens the settings that say where models come from.

### Ask for files and reports

- **Write a file.** Ask for a note, a script, a PDF or Word report, or a table as an Excel workbook. It writes the file, indexes it and links it, and replaces a file that exists only when you say so. A large file is written in parts.
- **Reports:** ask for a cover page, landscape, a font, text size, margins, line spacing, page breaks, or a line at the top or bottom of every page. Images from the library are placed where the report names them. Pages are numbered, footnotes are listed under Notes, and tables are fitted to the page. Slides are not made; ask for a PDF or Word document with a heading per slide.
- **Several formats:** ask for Markdown, PDF and Word together and it writes the Markdown once and makes the others from it. Ask for a change and it edits the Markdown and remakes them in seconds. A PDF or Word document you replaced with your own is left alone. A text file in the library is edited in place too.
- **Move, rename, copy and delete** in the library. Moves, renames and copies run at once, inside one library, and never replace a file. A delete asks first and cannot be undone; only files are deleted, never folders. Copying or moving to another library or system is a transfer (see **Transfers**).
- When a reply ends, chips above the box suggest what to do next, and one for each file the reply wrote opens it in the Library.

### Run work from a chat

- Ask to run work on a connected HPC system. The assistant follows the run and explains a failure. A side view shows the run's form, the live graph of its jobs, each step's log, and the web session it opens. **Beside chat** adds a session as a tab there, **Full screen** shows it over the Studio, and **Pop out** opens it in a window.
- Ask to see your sessions or your desktop. Each comes back as a card that opens it and keeps its state current. The assistant does not see what is on a desktop's screen.
- Ask what storage you have, or to start, resume, stop or destroy a cluster, cancel a run, launch a Status Monitor, or start piko on a cluster. Each change shows the exact call and waits: **Yes, allow this call** or **No, deny this call**. A request left for 30 minutes expires. Only the person who asked can answer, and it runs with their own sign-in.

### While a reply is written

- A message sent while it runs steers it: the reply takes it in at its next step and shows "You added", several in the order sent. One the reply does not take in (sent as its final answer is written, with attachments, or to piko or an outside harness) goes after it, with those sent after it, in their order and with their attachments; piko and an outside harness get them as one message. If that fails, they go with your next. The same holds for messages sent while a new chat is made. Escape stops the reply while the chat is shown. A Stop that does not stop the reply (the Studio, piko or an outside harness did not take it) says so, with what refused it: the reply may still be running, and **Stop** stays there to press again. A Stop that comes just as the reply ends says nothing.
- Thinking and tool calls stay folded to one line each; click one to open it. Finished calls fold into a row such as "Ran 3 searches, read 2 files". A folder listing's row lists its folders and files, up to 200 and then "and N more", and a search's row lists the files it found, each opening in the viewer (with the searched words in the find bar when found by them). A search's row also has **GUFI command**, the commands it ran, as Search does. Only you see the commands, the listing and the files found.
- A reply with no answer says why and offers **Retry with** links to the other models. Nothing goes to another model until you click one. A provider that rate limits is retried twice. A message whose reply was cut off offers **Retry**.
- Ctrl+F (⌘F on a Mac) finds text in the open conversation; Enter and Shift+Enter step through matches, Escape closes the bar.
- Where the chat is narrow, the buttons at the top right show only icons; hover one for its name.

## A piko chat

- **Where it runs** shows over the message box: the machine and the folder. They start at the machine you chose last in this browser while it takes new sessions, else at the Studio's own, named with **(this Studio)** and listed first, where piko runs as you; and your library's folder, or `~/studio-chat`. Choose others before the first message; after it they stay.
- **After the first message** the message box keeps the cursor as the session starts, with what you typed meanwhile. Where you clicked elsewhere first, the cursor stays there, and what you typed still goes in the box.
- **From the Library:** right-click a folder or file and choose **New piko chat here** (see **Library**). The machine and folder are set already.
- **Another folder:** the list shows the folders your own account can read. The session has the Studio's tools as always, and the Studio writes nothing of its own into a folder you chose.
- **Your libraries:** at the top of the folder list, under **Your libraries**, are the folders of your libraries on the machine you chose: the main library where it is on that machine, My library, the libraries you added on that cluster or host, and folders shared with you there, each by the name you see it by and its path. Pick one to start there. Bucket libraries are not listed, since a bucket has no folder on a machine. The folders are listed while the Studio looks, and the heading is not shown when none of your libraries is on that machine. Enter still uses the folder shown above the list; the up arrow reaches the libraries.
- **Another machine:** one of yours that is connected to ACTIVATE and takes new sessions from it. The Studio's own machine can be chosen at once; your other machines are listed as ACTIVATE returns them, and until then the list says **Loading clusters…**. If ACTIVATE does not list them, the list says why and has **Retry**; **No clusters** means it listed none that take new sessions. A mark beside it says whether piko there has the Studio's tools, and **Add the Studio's tools to cluster-a** (the machine's name), ticked on your first message, adds them where it can. Its models and its widest permission mode are that machine's own. A persona does not go to another machine. A cluster whose login host already runs a piko of yours that connected to ACTIVATE by itself is listed once, by the cluster's name, and a session there starts in that piko. A chat that started on the cluster before then and finds its session open in that piko moves to it.
- **Open in another piko:** piko lets one process run a session at a time. Where another piko has the chat's session open on a host the Studio cannot move the chat to, a note above the message box says so, with the commands to run in a terminal on that host: `pw code daemon status` names it and its pid, and `pw code daemon stop` closes it when no turn of yours is running there. The session stays saved, and the chat goes on from your next message. The Studio does not stop anything there for you.
- **Model:** pick one under the message box. A new chat offers piko's models, starting with the one you chose last, else the one set under **Settings**, **External access**, **piko model**. If there is only one, the chat uses it. If it says "Choose a model to start", choose one with **Select a model** in the message box; its **Choose a model** button opens that list. Models under **Claude Code on** a machine run on its own Claude Code sign-in. If the model piko is set to use is not enabled for you, the chat moves to one that is and says so.
- **Permission mode:** beside the effort, before the first message, choose what the agent may do: **Read only**, **Plan**, **Accept edits**, **Auto** or **Bypass permissions**. A new chat starts at **Auto**, or at the widest mode below it the machine takes, such as **Accept edits** where its ceiling is accept-edits. Where an administrator chose a mode under **Settings**, **External access**, **piko permissions**, a new chat starts there instead, still within the machine's ceiling. It never starts at **Bypass permissions**; pick it yourself where the machine allows it. The list offers only the modes the chosen machine's piko takes, up to its remote permission ceiling, which `pw code daemon status` names; **Plan** shows unavailable, with why, where the machine rules it out. Once the chat has a session, the picker in its message box changes the mode of the running session, as piko allows.
- **Images:** paste one, drop it on the chat or add it with **+**, and piko's model sees it; a large picture is scaled down to fit. Files attached to the first message go too: a picture as a picture, any other file by its place in the library. Click a picture in the chat to see it larger.
- **Tokens:** the status panel's **Tokens** card shows what the session has used, as piko in a terminal counts it: the context in use against the model's window, and the input and output tokens of the session, its main conversation and each subagent. It updates as each reply is written. A session that ran before the Studio opened shows its totals at once, and its context at once where piko on its machine reports it, else after its next reply. piko does not report cache reads and writes, so the card has none. On a phone, the chip after the folder over the message box opens the same counts. A session on the Code page shows them too.
- **Approvals:** when piko asks to run a command, a bar over the message box shows it with **Allow** and **Deny**. A plan shows with **Approve** and **Reject**; what you type under it goes back with **Reject**. Hidden characters in it show as marks, and the bar counts them. You can also answer in piko on the web, and the bar leaves when either answers. Escape interrupts the turn. A turn runs on when the page reloads.
- **While it works:** a message you send steers the turn. It waits over the message box with **reaches the agent after its current step**, and **Send now** there has piko read it at once, as Ctrl+Enter does in piko in a terminal: a reply being written is cut short and asked again with your message, a running shell command or subagent moves to the background, and any other step finishes first. **Edit** takes it back until piko reads it. Where piko on the machine is too old for Send now, pressing it says so, and it is not offered there again until the page reloads; the message is read after the current step all the same. One sent while a new chat's session is being made waits until the session is there. **/accounts** opens the AI accounts piko can use on that machine, with their usage, where you can switch.
- **Open this chat in piko on the web**, in the menu at the top right, opens the session in ACTIVATE to follow or continue it there. **Open in Code**, in that menu, in the chat's own menu and beside the button where there is room, opens it on the Code page, where the Studio knows the session's machine.
- **The Studio's tools:** piko searches with the index, reads files, writes reports and other files into the library, applies labels, runs workflows, and starts delegated work. Tools that only read, and delegating, run without asking; those that write ask first, and kinds you switched off under **+**, **Tools** stay off. The menu says whether the session has them. Deletes, cluster changes and transfers stay with the Studio.
- **Instructions:** in a folder of the Studio's, such as My library, the Studio keeps a section in that folder's `AGENTS.md` that tells piko to search with the index first. Your own text in the file stays.

## Sign piko in on a machine

**When piko on a machine is not signed in to ACTIVATE.** piko on a cluster reaches its models through ACTIVATE with the pw CLI's sign-in on that machine. A machine whose piko is not signed in, or whose sign-in expired or was revoked, is marked **!** in the machine list, with **piko not signed in to ACTIVATE**, and listed under **piko sign-in to ACTIVATE** in the status panel's **Connections**. Choose it for a new chat and the sign-in shows over the message box. A message is held until piko is signed in, with your words kept in the box; sending again checks once more. Where the Studio cannot reach the machine, it says that instead.

When you sign in to ACTIVATE in the Studio with a code, and piko on the Studio's own machine is not signed in, that follows in the same place as **Step 2 of 2**. **Not now** leaves it for later.

Press **Sign piko in on** and the machine's name. The Studio shows a link and a code: press **Open** (or **Copy code** and open the link yourself), sign in to ACTIVATE in your browser as yourself if asked, and approve the code. The Studio then checks that the sign-in is yours, has the sessions you already have open there use it, and marks the machine signed in. Until you approve, nothing is saved; **Cancel** ends the sign-in, and a code nobody approves expires after about fifteen minutes (start again for a new one). One sign-in runs at a time for you and a machine; another tab of the Studio, or the page after a reload, shows the same one with its code.

The sign-in is the pw CLI's own, saved on that machine in your home folder, in `~/.config/pw/credentials`, readable only by your account there (mode 600), and also by root and anyone with sudo on that machine. It renews itself while it is used, and lapses after 30 days unused, or 90 days at most; sign in again then. Nothing of the Studio's own sign-in goes to the machine. ACTIVATE is to sign piko in on cloud clusters itself, as it does for workspaces; once it does, this step will not be needed.

To sign it in by hand instead (under **Or sign it in by hand**):

1. Open a terminal on that machine.
2. Run `pw auth` with this Studio's ACTIVATE host, as the steps name it (for example `pw auth platform.example`), and enter the code it shows in a browser. Or save an API key instead: run `pw auth --with-api-key` and paste the key.
3. Press **Check again**.

piko there uses that sign-in from then on: a session it starts afterwards has it with nothing restarted, and **Check again** has the chat's session on the Studio's own machine read it too. If a session already open there still cannot reach a model, run `pw code daemon stop` there while no reply is running, then send again: piko starts again with the sign-in. A reply that fails for want of a sign-in shows the same steps in its place, with what piko said under the reply's details. A reply stopped in the session's own view, in piko on the web, says **Stopped.**

## Library

The folder tree beside a viewer. Markdown, code, CSV and TSV tables, images, PDFs, office documents, and STL and STEP models open in place.

A name too long for the tree shows whole when the pointer rests on it or the arrow keys reach it. Drag the edge between the tree and the file to widen the tree, or double-click it to fit the widest name. Tab reaches the tree: the arrow keys move between rows and open and close folders, and Enter opens.

To add a folder on a cluster or an ACTIVATE bucket as a library, see **Add libraries**.

### Which libraries you see

- **On your own computer**, the main library is your folder, read and written as you, called **My library** or the name you give it in **Settings**, **General**. Other libraries are named by their folder.
- **On a Studio you sign in to**, the main library is the one everyone searches, called **Shared library** unless the deployment names it. **My library** is your own folder on a cluster, read and written as you, and your other libraries are yours too: folders on clusters, ACTIVATE buckets, and folders shared with you.
- The picker above the tree names each library with what you may do in it, **Read/write**, **Read only** or **Shared**, and the system it is on, such as "Runs · Read only (on cluster-a)". Wherever a library's name is shown, on a Studio you sign in to the main library is marked **(shared)**, as in "Team Knowledge Base (shared)", and a bucket library is marked **(bucket)**; a library on another system, where nothing beside its name says which, is marked with it, as in "Runs (on cluster-a)". A Studio one person uses has no **(shared)** mark. **All libraries** shows them as one tree, a folder each. Each browser tab remembers its choice.
- The Shared library is **Read only** for you unless you administer the Studio. Upload, New folder, New file, Edit, Rename, Cut, Paste, Delete and Labels are shown disabled, with the reason on hover. You can read, search, download and copy from it. Keep your own files in My library.

### Rename a library

Right-click a library in the tree (its row in **All libraries**, or the top of the tree), then **Rename library…**. In **Settings**, **Indexing**, **Libraries**, click the pencil beside its name, type, and press Enter (Escape keeps the name). The name is a label only: files, index, settings, saved queries, links and chats that name it keep working, and the assistant knows it by both names. Clear the name, or click **Use** with the old one, to go back.

On a Studio you sign in to, the dialog says who sees the name. A name you give your own library is yours; the people you shared all of it with see it too. An administrator's name for the Shared library or another library of the Studio's is everyone's. Anyone else's name for those, or for a folder shared with them, is theirs alone.

### Share a folder

Right-click a folder you own in My library or a library of yours on a cluster, then **Share…**. Choose **A person**, **A group** you are in, or **Every account**. The name field lists the people of the cluster the folder is on, as your account there sees them, or your groups there; type to narrow it, or type any name it does not list. A group marked **ACTIVATE** is one of your ACTIVATE groups, with what it is for and how many members it has. Your ACTIVATE groups that the cluster does not have are listed under **Your ACTIVATE groups not available here**, each with the reason, and cannot be chosen: the cluster's permissions name only its own groups. Where the cluster does not list its accounts, the field says so and takes a typed name. Choose **Read** or **Read and write** (everyone only reads) and click **Share**. The Studio sets the access as you with the cluster's own permissions. **Stop sharing**, in the same dialog, takes it back.

The people you share with, by name or through a group, get a notice with **Add to my libraries**, and find it in **Add a library…**, once they choose the same cluster, under **Shared with me**. The notice shows once they sign in with ACTIVATE, and goes if you stop sharing. A folder shared with every account sends none. On a host over ssh **Share…** is not offered. Details are in `docs/MULTI-USER.md`.

### Copy a link

**Copy link**, on a right-click of a file, folder or library and in the viewer's header, copies a link to that item. It opens the file in the viewer, or the folder in the tree.

- **A link gives no access.** Whoever opens it signs in and needs their own access to the item, checked as them each time; being an administrator of the Studio is not access. Share the folder first. Someone without access and someone with a made-up link get the same answer.
- The link holds no file name or path, so it can go in an email or a ticket. The Studio keeps a log of links made and opened, with who and when, and no path or name.
- It follows the item when it is renamed or moved in the Studio. If the item was deleted, moved outside the Studio, or replaced by another file, the link says so.
- Opened while signed out, it asks for sign-in and then opens the item. If ACTIVATE itself asked you to sign in, the Studio may open its first page instead: **open the link again**.
- Someone you shared a folder with opens links into it once they have added that folder.
- A link lasts as long as the Studio's address. A hosted Studio needs a fixed subdomain for that; ask its administrator. In the app on your own computer the menu reads **Copy link (this computer only)**, since nobody else reaches that Studio.

### Add, edit and move files

- **+ Add** takes files or a folder, by dropping them or with **Choose a folder**. Folders keep their structure; names that start with a dot are left out. A file over 16 MB goes up in parts and appears only when all of it has arrived. The free space is checked first. Progress is below the tree, and you can leave the page.
- **New file…**, on a right-click of a folder or the arrow beside **+ Add**, makes a text file; `.md` and `.txt` are common. The file opens in the viewer, ready to type.
- **Edit**, in the viewer's header, changes a text file up to 1 MB in an editor with line numbers and colors for the file's kind (Markdown, JSON, YAML, Python, shell, Go, JavaScript, TypeScript, HTML, CSS, SQL, TOML, INI). **Ctrl+S** (Cmd+S) saves and keeps editing. **Ctrl+F** (Cmd+F) or **Find** opens find and replace; Enter goes to the next match. **Ctrl+Z** (Cmd+Z) undoes and **Ctrl+Shift+Z** (Cmd+Shift+Z) redoes. **Wrap** turns line wrapping on or off; it starts on for Markdown and plain text. Leaving with unsaved changes asks first. A save never writes over a change made since you opened the file: the Studio offers **Keep theirs**, **Save mine as a copy**, **Overwrite** or **Keep editing**.
- **Right-click** a file or folder to label it, rename it, add a folder, copy it, download it or delete it. A delete asks first; in the shared main library it removes the file for everyone, and it cannot be restored. **Download as zip**, on a folder, leaves out names that start with a dot and refuses a folder of more than 50,000 files or 8 GB (500 files or 1 GB in a library on another system). A download that cannot finish, such as an object over 50 MB in a bucket, says why in a notice and leaves you on the page; where Transfers is on, the notice offers **Copy with Transfers**.
- To download several files and folders at once, turn on selection (the check mark beside **+ Add**), tick them, and click **Download** in the bar above the tree, or right-click one of them for **Download N items as zip**. One file downloads as itself; anything else comes down as one zip, named for the folder they are in, under the same limits as a folder's zip. Each item is read as you read it: a file in My library or a folder shared with you through your own account, never one you could not open yourself. Two items with the same name both go in, the second as `name (2)`. Items over the limits are refused with a notice that offers **Copy with Transfers**.
<!-- ai -->- **New piko chat here**, on a right-click of a folder, file or library, opens a new piko chat whose session works in that folder, as you, on the machine that holds it. On a file it uses the file's folder and puts a link to the file in the message. Nothing starts until you send, and the choice is for that chat alone. It shows to people with ACTIVATE. Where a chat cannot start there, it is greyed out and says why, such as a bucket, a folder you cannot write in, or a machine with no piko connected; it is never started elsewhere instead. Where piko stops answering, the menu says so within a few seconds of being opened again, and offers it again as soon as it answers. **Add to chat** puts the file in the chat you have open as a link, or a folder's path, with the library's name.<!-- /ai -->
- **Copy to another library…** copies through **Transfers** when that page is on: choose the folder, check the plan, then start. Dragging between libraries, and **Paste** into another library, copy the same way. Copies leave the originals and are written as you.
- A change in the main library is indexed at once. The index of a library of yours on a cluster catches up about 20 seconds after the last change.
<!-- ai -->- **Where the assistant writes** on a Studio with My library: the library you name ("save it to my library", or a path that starts with its name, such as `My library/notes/plan.md`). When you name none, it uses the library the chat has been working in, or asks **Where should this be saved?** with a button for each place. A file the assistant may not change is refused with the reason. A delete shows the files and waits for **Yes, allow this call**.<!-- /ai -->

### View files

- **Find**, in the viewer's header, searches the open file. **Print** opens an HTML page in a tab of its own.
- **Indexed text** shows the text read from a file to index it, including text read from images; for a library on another system, the text its index holds. A file with none says why, such as **Not indexed yet** or **Added or changed**, and names what adds it. If search does not find text shown there, the library's card and the index log say why.
- **Excel workbooks** (`.xlsx`, `.xlsm`) open as a grid with a tab for each sheet, values as the file formats them, and the formula of the selected cell above. Filter rows, wrap text, and copy a selection. **Print view** shows the workbook as LibreOffice prints it, charts included. `.xls` and `.ods` open on their print view, an `.xls` on a Studio people sign in to on its text.
- **CSV and TSV** open in the same grid with the first row as the header; **Source** shows the text. Very long sheets are cut at 10,000 rows, 256 columns or 300,000 values, and say so.
- **PDFs** open on their pages. **Word and PowerPoint** files are drawn by LibreOffice where it is installed, and otherwise show the text and pictures read from them. The pages show what is in the document itself: a picture, sheet or section it keeps in another file, or on a web page, is left blank. Charts and equations are drawn; fonts embedded in the file are not used. An RTF file, or a web page saved under an Office name, shows its text and not its pages. So does a `.doc`, `.xls` or `.ppt` file on a Studio people sign in to: save it as `.docx`, `.xlsx` or `.pptx` to see its pages.
- **Zoom** a PDF, Office file or image with **+** and **-** in the header, Ctrl (Cmd on a Mac) and scroll, or a pinch. Click the percentage to fit again.
- **Email** (`.emlx`, `.eml`) opens as its message.
- The eye above the tree shows hidden files and folders. The open file and its folder follow changes made elsewhere; **Reload** reads it again. A file moved or deleted says so, as does one changed as you edit, keeping your text.
- **Details**, in the status panel, describes what you last clicked: size, files, latest change, kinds, labels, and the library it comes from.

### Your libraries in Settings

On a Studio people sign in to, each library's card under **Settings**, **Indexing**, **Libraries** has **Access**, which says who can open the library and who changes its files. The Library's picker says the same under each library's name. For the shared library its administrators choose **Who may change files** there: **Everyone who signs in** (the default: add, edit, rename, move, label and delete), **Everyone adds; administrators change** (others only add new files and folders), or **Administrators only** (read only for others). Files a person adds or changes are written by the Studio's account and everyone who signs in can read them. Each change is recorded in the app log with the account that made it. For My library, and other folders of your own on a cluster, **Access** lists the folders you shared and with whom, each with **Stop sharing**, and **Share…** shares the whole library.

**Settings**, **Indexing**, **Libraries** shows each library as a card: what you may do in it, its state and counts, and the action that keeps its index current (**Update index**, **Rebuild**, **List again**, **Check** or **Refresh**). **Delete index** and **Remove** are under **More** (**⋯**) and ask first.

- **Remove** takes a library off the list. It never deletes the folder that was indexed. For a library the Studio built on a remote computer, **Remove** keeps the index there, and **Remove and delete index** deletes it too, as you, after a question that names its folder; only what the build wrote goes. An index connected as it is is only taken off the list. A library the Studio built on this computer, a bucket and a kept copy delete their index, which the Studio keeps in a folder of its own. Where people sign in, you remove your own libraries and nobody else's; the deployment's are removed by its administrators, and **Remove** says so.
- **Home on a cloud cluster.** A cloud cluster's home is on its own disks, and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed. A card whose folder or index is under home on one says so. Where the cluster has a `/shared`, the card also has **Move to /shared**, and says where it goes: your library's index, and its folder too when that is under home, are copied into your folder there and checked, and the library is searched in the old place until that is done. The old index is then deleted. The old folder stays, since it holds your files, until you delete it. My library and new indexes go in `/shared/<you>` from the start where you can write there; home stays allowed. piko's folders go there too when there is such storage: chats work in `<storage>/<you>/studio-chat` and agents in `<storage>/<you>/studio-agents`, closed to other accounts, and **What answers in Assistant** says which folders are used and why. Without it they are `~/studio-chat` and `~/studio-agents`, and the note says what becomes of them. **Storage and logs** says the same of the Studio's own settings, chats and libraries when they are in the work directory under home.
- **Gone with a cluster.** piko keeps its sessions under home, so a cloud cluster whose home was lost has none of them, nor the folders they worked in. The Studio remembers the sessions and folders it opened, so it says what is gone in one line rather than showing an empty list. A chat whose session is gone says so when you open it, and your next message starts a new session with its earlier messages, in the same folder, or in your own when that is gone too. A folder you chose that is gone is named, and nothing is made in its place. The Code page names sessions the Studio opened that the cluster no longer has, and the folder picker says when a folder is gone. A library whose folder or index is gone says so on its card, with Rebuild or Remove.

- **Originals via**, on a library whose files are not on the host that holds its index, names another host over ssh that has them. The viewer, download and **read_original** then try both. A PDF, Office file or image opened that way still shows the library's index text under **Indexed text**.
- **Transfers**, **Keep a local copy and index it…** keeps a copy of a folder from a Transfers location, such as an SFTP host, and indexes the copy. Open the folder to copy first, or choose **Copy this whole folder**: browsing often starts at a whole home folder. **Update now** looks for changes at once. Offered only on a Studio without sign-in.
- **Export…** saves ticked libraries as a `.studio-libraries.json` file: where each one is and how it is built, and no keys or settings. **Leave out the user name**, on by default, lets each person connect with their own login, and **Connect as** takes it when the file names none. **Import…** (or a file dropped on the page where you may add libraries) lists what is in such a file, and adds what you tick.
- A folder on your own computer also offers suggested folders, such as Documents, Desktop and Downloads, and on macOS Apple Mail's folder and your cloud storage folders.


## Transfers

Transfers copies, moves and syncs files between the places Studio can reach, and lists every transfer with its progress. A transfer runs on its own while Studio is running, so you can use other pages. **Transfers** in the navigation shows how many are under way, and a red dot for a failure in the last day you have not seen.

### Start a transfer

**New transfer** shows two locations side by side. Select files or folders on one side and press the **Start** button pointing to the other. **Back to activity** returns to the list.

- **Copy** puts the selection in the destination folder. A name already there stops the plan unless **Replace files that already exist at the destination** is ticked.
- **Move** copies, checks the copy, and only then removes the originals.
- **Sync** makes the destination match one source folder by sending new and changed files. It deletes nothing unless **Delete files at the destination that are not in the source** is ticked, and the plan then lists every deletion.

Every transfer is confirmed. **Start** shows the plan: what goes where, the count and size, what is replaced or deleted, and how the files move. Files land in a staging folder and take their names only after Studio checks the count and sizes. On an object store rclone writes each file straight to its name, so a transfer that fails leaves the files already sent there. Choosing **Automatic** for how files move uses rsync where both ends have it, rclone where one end is an rclone remote, otherwise Studio's own copy over ssh or SFTP, or CONDUIT where a site runs it.

A transfer into the main library is indexed when it finishes, and the tree, Stats and the counts follow within about 15 seconds. Another library's index shows the change when it is next refreshed; the plan says when.

You can also start one from Search or Query: tick results and press **Transfer…**, then choose **Copy** or **Move** and a destination. A selection in several libraries makes one transfer per library, confirmed one at a time.

### Locations

A location is a library (marked **Indexed** when it has an index), a folder on this computer, one of your clusters on ACTIVATE, a folder on another computer over ssh, or a remote of your rclone configuration, such as an S3 bucket. A read-only location can be a source and not a destination.

- A library can be written when Studio reaches its files with write access: the main folder, a library folder on this computer, or one on another computer reached with your own key or login. With sign-in on, the main folder is written by those **Settings** lets change it, and other folders on this computer are read only. Before a transfer, Studio checks that it can write in the destination, and on an object store writes and deletes an empty test object.
- **Settings**, **Transfers** shows what is ready. **Add a location** there takes a name, a host and a folder, and tests the connection before saving. An account that allows SFTP only works, with Studio's own copy. With sign-in off, a side whose library is read only offers **Save a location for its files…**.
- With sign-in on, saved locations and rclone are off, each person sees only their own transfers and reaches clusters with their own sign-in, and the operator sets these settings in the Studio's environment.
- Studio uses the rsync and rclone installed on each end and never changes them or their configuration. Copies here and sends work with rsync 2.6.9 and later. Pulling from a host needs rsync 3.2.5 or later on this computer, or a build with the fix for CVE-2022-29154; without it Studio's own copy is used and the plan says so. On a Mac, Homebrew's rsync is used when it can do more.

<!-- ai -->### Ask the assistant for one

Ask for a transfer, such as "copy the reports/2026 folder from the library to my cluster". The chat shows the plan and waits for **Yes, allow this call**; **No** cancels it. The transfer is then listed here, and a note in the chat says how it ended. The assistant can report on transfers and cancel one, which asks first. With sign-in off it can propose a saved location, tested before it is saved. Switch these tools off in the chat's Tools menu.<!-- /ai -->

## Search

One box searches four ways, and each result says how it was found: **name** (any part of a file's name), **folder** (its folder has the search in its name), **words** (whole words inside files: PDFs, office documents, notes, code, and text in images), and **meaning** (passages that say the same thing in other words). Hover the label to see every way a result was found. **How search works**, under the results, explains each kind.

- **Searching**, above the box, picks the libraries: tick any of them, or **All libraries**. Each result says which library it is in when more than one is ticked.
- **Refine** splits the box in two. **Name or path** takes words and patterns, such as `*.docx`, with OR and -word. **Text or meaning** takes words inside files in full-text syntax (`AND`, `OR`, `NOT`, `"phrase"`, `prefix*`). **Search text and meaning only in files whose name or path matches** lists only files that match both.
- Use "quotes" for a phrase, OR between alternatives, -word to leave a word out, and word* for words that start the same way. A search with quotes, a short word, or a code such as ABC-12 matches words only.
- Results found more than one way come first, then the best of each kind. Label chips under the box narrow them.
- Tick results to label them together, or press **Transfer…** to copy or move them.
- **Export CSV** saves the results listed (with **Load more** for up to 1,000), and **Copy** puts them on the clipboard for a spreadsheet. The address carries the search, so it can be bookmarked.
- **GUFI commands**, under the results, shows the commands that found them, ready to copy and run, with their time, exit status and **Error output**. Error output leaves out the expected "no such table" lines for the text or vector tables, from folders without text or vectors.

When a search leaves a library out, or searches it only in part, a line above the results names it and says why, such as that its text is not read yet, it did not answer within the time limit, or it could not be reached over ssh. Its name opens the library's card in Settings. Each library's search has a time limit, 20 seconds by default; **Settings**, **Indexing**, **Sync and search** sets 10 seconds to an hour, or **No limit**. **Stop**, beside **Search**, ends one that is running.

### How deep a library is searched

A library's **index depth** is how far its index goes, each stop adding to the one before and taking longer: **Names**; **Text** (the words inside files); **Text + OCR** (text in images and scanned pages); **Meaning on documents** (search by meaning over the first few passages of documents and images); **Meaning on all files**, about three times the indexing time; and **Meaning on whole files**, every passage of every file rather than the first twelve. Indexing whole files can take much longer. If you have many long files, use **Meaning on all files** unless you need to search beyond the first twelve passages. Libraries Studio builds start at Meaning on documents. Change it in **Settings**, **Indexing**, **Libraries**, in each card.

Search by name works first, then text, then meaning in the background; the line above the results says when meaning is still being computed. Should a folder's meaning fail to save (a full disk, say), the folder is left out of search by meaning, with the error in that sync's log, until a file in it changes or the library is rebuilt. A library built on this computer takes a new depth at once. One on a remote computer offers **Rebuild now** or **Later**, and keeps answering from its current index until then. Where a rebuild says **Ready; some files were not read**, its card names the reason and **Rebuild** reads only those.

## Adding material

Drag files or folders onto the tree in the **Library**, or use **+ Add**, which also takes a web address to save a page or PDF. On a Studio you sign in to, you can add, edit, rename, move, label and delete files in the main library, unless its administrators limit you to adding or to reading. What you write there is written by the Studio's own account, and everyone who uses the Studio can read and change it, so keep private files in My library. Where you may only add, a name already taken is refused, never replaced. New material in the main library is searchable in about a second. Files copied in outside Studio are picked up within minutes by the background sync, or at once with **Sync now**, at the bottom of the navigation, for those who may change the main library.

## Add libraries

Add a folder on a cluster or host, or an ACTIVATE bucket, as a library of its own.

### Add a library

Click the arrow beside **+ Add**, then **Add a library…**; **Settings**, **Indexing**, **Libraries**, **Add a library** opens the same form. The arrow shows to those who may add libraries.

1. **Choose a computer.** It lists your clusters, then your ACTIVATE buckets, and on a Studio only you use also **This computer**, the hosts in your `~/.ssh/config`, **Another host…** and **Another bucket (rclone remote)**. Without ACTIVATE only this computer, hosts over ssh and rclone remotes are listed. A cluster that is off is greyed; start it on ACTIVATE first. A cluster someone shared with you is listed under its full name, `pw://<owner>/<name>`, and is read as you. **Another cluster…** takes a name, or the full name of one shared with you.
2. **Choose a folder.** The list shows that computer's folders as you; type a path or open one. **New folder** takes one that is not there yet, which is made, closed to other accounts, once you confirm. A remote folder is indexed, read and written there as you, never as the Studio's account. Your login shell there may be sh, bash, zsh, csh or tcsh. The folder is checked as soon as you choose it, and one card says what it found. A red line stops and says what to do; **Check again** repeats it. An amber line, such as a folder another account could change, does not.
   - **A folder that is not there yet.** The card says so in one line, and the button reads **Make the folder and index**. Where your account cannot write in the folder above it but has sudo there without a password, the line says the Studio makes it with sudo, owned by you and closed to other accounts, and the button reads **Make the folder with sudo and index**. Under sudo the Studio runs only `mkdir -p` of the missing folders and `chown` and `chmod 700` of the new one; every check after runs as you. It does not use sudo where another account could change a folder above.
   - **A folder that cannot be made** says why in one line: your account cannot write in the folder above it, and has no sudo there.
   - **Did you mean.** Where a part of the path is one or two letters off a folder that is there, such as `/sharde` for `/shared`, the card offers that folder as one click.
   - **On a cloud cluster**, a folder under home or on the cluster's own disks can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed. The card says so in the same line and offers a folder of yours on storage attached to the cluster, where there is some, as one click.
3. **Review and Index.** **Name** is the folder's. **Index folder** is where its index goes: your folder in `/shared` where that computer has one, else your home folder there. Type another or **Browse** before you index. **Who sees it** is **Only me** or **Shared**, offered for a folder you own. **Index depth** says what it adds: names, text, text in images, meaning. **More options** holds **Use as My library** (chosen already for your first folder) and the rest. Then **Index**.

A library joins the Library list, the pickers and the chat scope when its build finishes, without a restart, whichever form added it. It is searched with the rest. **Settings**, **Indexing**, **Libraries** lists it at once, with its progress: the phase and its counts, such as "Extracting text, 12 of 340 documents".

- **A folder on a network share** (SMB, NFS, AFP or WebDAV, or an sshfs or rclone mount) is indexed like any other folder: names first, then text and meaning. Each document is copied to this computer in one read from start to end, then read and the copy removed, since a reader that jumps around in a file waits on the network at every jump. A large share takes a while; the card shows how far it has got.
- **A cloud storage folder** (OneDrive, Google Drive, Dropbox or Box on a Mac, in `~/Library/CloudStorage`) is offered among the suggested folders. Every file is indexed by name; text is read from the files already on the computer, and the card counts those kept online only. Its card always has **Download and read them**, which downloads and reads them at every pass, and **Stop downloading**. A file you open later is read at the next **Rebuild**.
- **Documents that could not be read** are counted on the card. Click the line to see each one and why, such as password protected, no permission to open it, or could not be downloaded from the provider. The index log names them all; on a Studio with sign-in, its administrators read it. Documents read whose text did not reach the index get one line on the card; the index log says why, and **Rebuild** reads them again.

- **Connect an existing index**, under the row, takes the path of an index that is there already, read only. An index built with GUFI's own tools that keeps its text and vectors in GUFI's common external databases is searched from there, by words, by meaning and on the Query page; the connection test says so, and the Studio sends nothing to tables such an index does not have. On a large index, where counting takes over a minute, the test says what the top levels hold and that the count goes on. The library is searched by words and by meaning at once, and Settings shows "counting the whole index" until the count is done.
- **A GUFI server whose login runs only `gufi_query`** (a forced command, a restricted shell): choose it and type the absolute path of the index tree in the folder box, the folder that holds its top `db.db`. The dialog says the server runs only `gufi_query` and shows the folder as an existing index, with its folders, files and whether it is searched by words and meaning (text and vectors in GUFI's external databases included); press **Connect**. Nothing can be indexed there, and files are not opened from there. The folder list shows only folders inside an index tree; elsewhere type the path, and Enter or a click outside the box keeps it. `~` cannot be used there. A folder that is not the top of an index gets one line saying so. The Studio's first session there is refused by the login; it remembers that, also after a restart, and from then on sends the server only `gufi_query` commands.
- **Folders another account could change**, such as a project folder its group writes in, are indexed, read and written as you, and the card says who else can change them. The Studio makes each change with a small helper of its own in your `~/.activate-studio`, which works from the folder itself and follows no link. Where the helper cannot run, the folder is read only here and the warning says why. If someone moves or replaces the folder, the Library stops writing and says so; add it again to go on. To keep a folder to yourself, run the `chmod` the check names, then **Rebuild**.
- **A folder under one every account can write**, such as storage attached to a cloud cluster, is not warned of, and can be My library: the helper writes only in the folder you added, so if someone moves or replaces it, the Library stops writing and says so. Where the helper cannot run, the folder is read only here, and the card says why in one line.
- **A folder somebody shared with you** is listed under the form once you choose its cluster, under **Shared with me**, with **Add**. It is indexed and read as you.
- **Import a library list…** in the same menu adds the libraries of a file exported from another Studio; see the end of this section.

### Add an ACTIVATE bucket

In **Add a library…** (Preview), choose the bucket from the same list as the computers. Choose a folder of it, or the whole bucket, and tick others under **Add as well** to add several. **List and index** lists it; nothing is copied and no key is entered.

- It needs only your ACTIVATE sign-in: your own under **Settings**, **Accounts** on a Studio people sign in to. There it is yours alone, and it is listed again while the Studio keeps your sign-in, otherwise when you next open the Studio.
- Listing takes about one request per 1,000 objects, and search, Stats and the tree then work on names, sizes and times. Opening a file reads that object alone, the first 512 KB of a text file, or up to 50 MB for a download or preview. The card shows how many objects it holds, what a listing costs on AWS, and **List again**; it is listed once a day to begin with, or hourly, every 6 hours, or only when you ask.
- **Read text** is off until you choose **After each listing**. Then it reads the text of files and documents up to 100 MB each, so search finds their words, after saying how many objects, how much data and what it costs. **Stop reading** stops it, and later listings read only what is new or changed. Images are not read for text.
- Buckets on AWS and Google Cloud are asked directly, those in Azure through the pw CLI, and one in Oracle Cloud cannot be read. If the Studio reaches the store only through a VPC endpoint, choose it under **More options**, **Endpoint**; where people sign in it is chosen from those the administrator lists.
- Removing a bucket library deletes its index and never the objects. An rclone remote (**Another bucket (rclone remote)**, on a Studio without sign-in) works the same way for any S3 compatible store.

What you can do in it, in the Library, is what the platform lets you do in that bucket, done with your own ACTIVATE sign-in:

- **New folder** makes an empty folder as ACTIVATE's file explorer does. **Upload files…** and **Upload a folder…** add to it, a large file in parts. **New file…** makes a text file, and a text file opens to edit and save.
- **Rename** and **Move** copy each object and then delete the old one. **Delete** asks first, and for a folder or several items it says how many objects go.
- A save checks that the file is as you opened it. If someone changed it since, it says so and keeps their version.
- The tree and search show each change at once, with no new listing. Labels stay with the Studio and are never written to the bucket.
- Where the bucket refuses a change, such as a grant to read only or a bucket policy, the action says so in one line. The library is then read only here until **List again**.
- In Azure every change goes through the pw CLI, which makes no empty folder: add a file to a new folder instead. A library of an rclone remote stays read only.
<!-- ai -->- The assistant's file tools work there too, as you, within the chat's scope: writing, editing, moving, copying and deleting files, and saving a chat to it.<!-- /ai -->

# Organize and analyze

## Labels

Labels organize files without moving them. Label a folder and everything in it carries the label, including files added later. Apply labels from the tree, the viewer, search results<!-- ai -->, or by asking the assistant<!-- /ai -->; filter by them in Search, Query<!-- ai --> and the chat's Scope<!-- /ai -->.

- With several items selected, the Labels panel lists a label only some of them carry under **On some of these items**: click it to add it to the rest, or its X to remove it. The tag button at the top of the tree shows or hides each item's own labels.
- In the main library on this computer, labels are saved on the files; elsewhere, including read-only folders, Studio keeps them itself and never changes the files. They are removed with the library. The Labels panel says which.
- <!-- ai -->**Suggest labels…**, on a folder's right-click menu, asks the model to propose labels for the files under it that have none. Nothing is saved until you accept.<!-- /ai -->

## Tables and task lists

Where you may edit a file, CSV and TSV files are edited as tables and Markdown task boxes are ticked in place. Excel workbooks are read only.

- **Edit** on a CSV or TSV file's **Table** tab edits it in the grid. Type to replace the selected cell's value; double-click it, or press Enter or F2, to change it in place. Enter keeps the change and moves down, Tab moves right (Shift goes back), Escape drops it, and Alt+Enter puts a line break in a value. On a phone or tablet, tap a cell twice, or tap the bar above the grid.
- **Delete** clears the selected cells, and a block copied from a spreadsheet pastes over them, adding rows past the last. **Rows** and **Columns**, or a right-click, insert rows above or below and columns left or right and delete them; **Rename column** changes a name in the first row. **Ctrl+Z** (Cmd+Z) undoes and **Ctrl+Shift+Z** (Cmd+Shift+Z) redoes.
- It saves as the text editor does: **Ctrl+S** (Cmd+S) saves and keeps editing, leaving with unsaved changes asks first, and a save never writes over a change made since you opened the file. Rows you did not change are written back exactly as they were; a changed value is quoted only where it holds the separator, a quote or a line break, and the file keeps its separator, line endings, byte order mark and final newline.
- **Edit as text** opens the same file in the text editor, and **Edit as table** comes back; **Edit** on the **Source** tab opens the text editor too. A file of more than 10,000 rows, 256 columns or 300,000 values is edited as text, and its table says so.
- **New file…** with **Table (CSV)** makes a CSV file whose first row is the column names you type, separated by commas (such as `Date, Issue, Reported by, Status, Fixed in`). It opens in the table editor, ready for rows.
- **Markdown task lists** (`- [ ]` and `- [x]`) can be ticked and unticked on the **Rendered** tab. A click changes that one line and saves it; if the file changed after it was shown, nothing is saved and it is shown as it is now. Where you may not edit the file, the boxes are shown as they are.

## Query

Structured questions about the files themselves (largest, oldest, totals by type or owner), answered in milliseconds in the libraries ticked under **Querying**.

- Pick a preset under **Start from** and change it, add conditions, or use **SQL** for read-only SQL of your own; **Save query** keeps one to reuse. Sizes take units (`10 MB`), and dates take a day (`2026-01-01`) or a time ago (`7 days`).
- **GUFI commands** shows what ran, and **Show SQL** or a saved query's code button shows the SQL it runs.
- Columns of your own SQL are named as SQLite names them: `SELECT name AS file, size AS bytes` heads the columns **file** and **bytes**, and a column named `bytes` shows sizes in units. With `*` columns are named col1, col2 and so on.
- Rows with a **path** or **directory** column can be ticked to label or **Transfer…**. A row totalled over libraries can be labeled but not transferred.
- **Export** saves the rows shown, at most 2,000, as a tab-separated (`.tsv`) file on your computer. The full exports are the same file with every row: a first line naming the columns, each path as the page shows it, and a tab or line break inside a name written as a space. The arrow beside it opens the full-query choices: **Full query, kept on the server** writes every row the query matches where the query runs, in the folder `STUDIO_EXPORT_DIR` names on Studio's computer (a mount, for one, that Studio's account owns) or in an `exports` folder beside the index on a library's own computer, and names the file; **Full query, downloaded** sends every row to your computer and keeps nothing on the server. Both can be large, and a download can be slow. **Copy** takes the rows returned, up to 2,000, as tab-separated text. Where people sign in, full exports are its administrators' and each library owner's; **Settings → Indexing → Libraries** can let everyone who signs in. A folder other accounts can write in is used, with a warning naming it.

## Stats

What your libraries hold: size, file types, labels, and recent changes. **Statistics for** picks a library. Click any figure to see the files behind it. **Refresh** reads everything again, and **Index runs** lists recent builds and how long each phase took; **View log** opens one.

Two maps each show one library, picked beside the map or in its full screen:

- **Corpus topology** shows folders by size. Click a folder to open it; the crumbs back out. A library with files but no folders has nothing to draw, and the card says so.
- The **semantic map** places files by what they say. Click a cluster for its files, or a file for its nearest files by meaning; **Open in Library**, a double-click or Enter opens it. **Show links** draws the closest clusters, and **3D** turns it. It needs a library with search by meaning; on a remote computer the map is fetched, with a sample of up to 3,000 files, and **Refresh** fetches it again.

## History

Snapshots of the main library's file list, with sizes and dates, taken after each index pass, each with what it added, removed and changed, and **Who changed what** in the Studio since the snapshot before: the account, what they did and the path. Pick one to see the folders and files as they were; opening a file shows it as it is today, since contents are not kept. **Capture now** takes one at once. Deleting a snapshot removes only the record.

# Run work

## Workflows

On the ACTIVATE platform, Workflows shows the workflows chosen for Studio; administrators choose them under **Settings**, **Workflows**. Open a tile, fill in the form, and press **Run**. **Validate** checks the inputs without running anything. Runs use your own account.

- Saved configurations appear as presets at the top of the form. The form says where the workflow comes from, and one kept in a repository shows its README beside it; **Hide README** puts it away. A workflow from GitHub that asks for your account variables waits until you tick the approval.
- **Sessions** lists the apps your runs open, such as a notebook, and your ACTIVATE desktops. Click one to show it in a side view, or press **Window** or **New tab**. Click a run's id for its form, graph and session. A session started from a chat also shows in that conversation.
- **Desktops** are drawn by the Studio. Click in one to type. The bar above it has **Fit**, **Scale** or **Actual size**, the picture quality, **Clipboard**, **Ctrl+Alt+Del** and **Logs**; **Pan** moves around a desktop larger than its view. A dropped connection is tried again by itself.
- Without ACTIVATE, run workflow YAML files of your own with [Meridian](https://github.com/parallelworks/meridian), the open-source workflow engine.

## Agents

Ask the assistant to delegate a piece of work, such as "delegate the Q3 pump test summary to the reviewer". It starts a piko session in a new folder under `agents/<instructions>/`, or the folder you name, with the instructions you chose in that folder's `AGENTS.md` and a goal it works toward until it is met. The session is on the **Code** page, marked delegated, with a **Delegated** filter. When it finishes, the Studio indexes what it wrote, and the assistant gives you a link and can say how it is going. It reads the library and writes in its folder without asking; a shell command beyond listing its folder waits for you. Delegation is turned on under **Settings**, **External access**.

You can also ask the assistant to run a piko agent on one of your clusters ("start an agent on my cluster in ~/project to fix the failing tests, and keep going until they pass"). It starts there with your key and its goal; ask how it is doing, give it direction, or pause, resume or clear its goal. `pw code attach <cluster>/<session>` opens it in a terminal. When it runs where your library is, what it writes is indexed and linked when it finishes. To pick up a session you have, name it or say what it was about.

The **Agents** page has three tabs:

- **Earlier tasks**: tasks of the earlier engine, kept to read, with their results under `tasks/`. Work you delegate now is on the Code page.
- **Fleet**: standing agents that wake on a schedule or when something changes, each a piko session working in `agents/fleet/<name>`. What an agent asks is named above the list, with **Approve** and **Deny**; its detail has its conversation, **Wake now**, **Pause**, **Retire**, and its session on the Code page. They run as the account this computer's piko is signed in to, so they need a Studio of one with ACTIVATE; on a Studio where people sign in, none run. Without ACTIVATE, **Fleet** shows only where there are agents already, to read or retire.
- **Instructions and skills**: write how agents should work once, and **Apply to a folder** puts it in that folder's `AGENTS.md` (or `.agents/skills` for a skill). Pick a library you may write, then a folder. The list below shows where each is applied, with **take off**. piko uses a folder's skills once you have opened that folder in piko and approved it.

## Code

Code shows your piko sessions as piko on the web does. It is in the menu once you sign in with ACTIVATE under **Settings**, **Accounts**, and can be shown or hidden in Setup's **Sidebar**. It lists your sessions on the platform's machines, with your own sign-in or key and never the Studio's account. Its entry in the menu counts the sessions waiting on you, which **Notices** lists too. On a Studio of one with the pw CLI signed in, it lists this computer's own sessions.

### The list

Sessions are grouped: what needs you, pinned, your own groups, then active and inactive, and archived last. Each row has its state, its machine, its pull requests, and **in a chat** (a link that opens that chat) or **delegated** where the Studio uses it. **Delegated** shows only delegated work. A row's **⋯** menu has **Open**, **Continue in Assistant**, **Open in ACTIVATE**, **Rename**, **Pin**, **Fork**, **Stop**, **Archive** or **Restore**, **Move to group**, **Leave worktree** and **Delete**. Archiving or deleting a session in a worktree asks what to do with the worktree. **New session**, **Open in ACTIVATE** and **How sessions appear** are at the right of the header. To list a session you run in a terminal, run `/rc` in it, or start it with `pw code --remote`.

### Start a session

Choose the machine (the Studio's own, marked **(this Studio)**, is first and is the default until you pick another), the folder (type a path, Tab opens a folder, Enter uses it), the permission mode, the model and the effort, then describe the task. The first message may have images and may start with `/goal` or `/plan`. While it starts you can open other sessions; if it does not start, your message is back in its box with the reason. On the Studio's own machine a session always has the Studio's tools; on another machine, where piko there has them, which a mark beside the machine shows. Below, what waits on you is answered in place.

### Continue in Assistant

**Continue in Assistant** carries a session on in a chat, which shows its whole transcript and each turn live as it runs, whoever started it. A session on another machine stays there; your messages, answers and **Stop** go to it through ACTIVATE as you, and it takes at most what its machine allows from ACTIVATE. On a Studio where people sign in only you see such a chat, even where chats are shared with everyone, since it holds your session's turns. The chat asks first and says where it runs. The chat and the session have one name, and the last rename wins.

- **/** lists the session's commands (`/clear` starts a new session in the same folder). **!** runs a shell command on its machine. **+** or a paste adds an image. **Ctrl+B** moves a shell command it waits on to the background. Tasks, goal, subagents and pull requests sit over the message box. The session's terminal button gives the command that picks it up in a terminal.
- A question shows its choices and a box for your own answer; **Add notes** (or **N**) on a choice sends a note with it, which piko 7.142.0 or later passes on. A plan waits for **Approve plan** or **Keep planning**. A subagent can be read, steered, stopped or dismissed.
- A session the Studio cannot show for you has its card with why, and what it waits on to answer; an archived one is restored from its menu.

### The Studio's tools on another machine

A session on another machine has the Studio's search tools once its piko has this Studio added. It works where MCP access is on and you are signed in to ACTIVATE. There are two ways, and the Studio picks:

- **A Studio on your computer (the desktop app), or one you sign in to at its own address:** the Studio opens a connection to the machine over pw ssh, on the ACTIVATE platform this Studio uses, and the tools go through it. The machine opens no connection to your computer, so there is no command to run there and no key to make. The tools work while the Studio is open: the connection opens again by itself after it drops, after your computer sleeps and after the Studio restarts, and before a message you send there from the Studio. With the Studio closed, a tool call there says to open it. The entry in piko is named `studio-relay`, apart from that of a Studio you open through ACTIVATE.
- **A Studio opened through ACTIVATE:** the machine reaches the Studio over HTTPS, with a `studio` entry that asks pw on that machine for its own access token, so nothing secret is written there. Where the machine cannot (a firewall, or an old curl), the Studio uses the connection above instead.

How the tools are added depends on the machine:

- **A cluster of yours, or your user workspace:** the first session or chat you start there has **Add the Studio's tools to cluster-a** (the machine's name), ticked; continuing a session there asks the same; and **Add** is in the Code page's machine menu. It reaches your machine with your own sign-in over pw ssh, checks pw is signed in as you where the tools go over HTTPS, and adds the entry. A workspace that has shut down says so: start it, then add them. It leaves the entry for another Studio alone until you say so. **Check** and **Remove**, at the end of the machine menu, look again and take it out.
- **A computer that connected itself to ACTIVATE:** the Studio cannot open a terminal on it, so a Studio on your own computer cannot give it the tools. In a Studio opened through ACTIVATE, the mark beside the machine shows a one-line command to run there, with **Copy**, and a chat's card has it too. It fetches the setup from this Studio with that computer's own pw sign-in, and pastes into csh and tcsh as into bash or zsh. It needs curl; without it, **No curl there? Use an ACTIVATE API key** has another.
- **Whether the machine reaches this Studio:** where the tools are offered on a cluster or your workspace, the Studio checks over pw ssh that the machine reaches this Studio's address over HTTPS, and says so, or says why not with **Check again**. **Set up for me** checks the same first, uses its own connection where the machine does not reach it, and writes nothing where neither works. It also stops with the steps above when pw there is not signed in, and says so when pw or curl is not installed there.
- **When the command fails:** the one-line command says why in a line starting `studio:`: pw there is missing or not signed in (with the `pw auth` command to run), curl is not installed, the machine cannot open a secure connection to the Studio's host (with the curl it used and that curl's TLS library), or ACTIVATE refused pw's sign-in there (HTTP 401 or 403: sign in again as yourself with `pw auth`). Where the Studio itself refuses (HTTP 409), the line is its reason, such as MCP access being off.
- **Which curl is used:** the command, Set up for me, the reach check and the tools in a session use the system's curl, `/usr/bin/curl`, where the machine has one, even when another curl comes first on your PATH (an Anaconda or environment module curl, often with an older OpenSSL, set up in a `.cshrc` or `.bashrc`). Without `/usr/bin/curl` they use the first curl on the PATH. When curl fails, the message names the curl used and its TLS library (for example `/usr/bin/curl, OpenSSL/3.5.8`), and the curl first on the PATH that was passed over, or that there is no `/usr/bin/curl`.
- **When a session there cannot reach the Studio:** piko there says why. The machine may be unable to resolve the address you open the Studio at (DNS), its connection may be refused or time out (a firewall, or a proxy the machine needs), or the machine may not complete TLS with the Studio's host (curl there does not trust its certificate, its curl or OpenSSL is too old, or the host asks for a client certificate), which `openssl s_client -connect` with that host and port shows. The message ends with curl's own error and exit code and the curl used, and piko's log has the same line. The machine must reach that address over HTTPS, as your browser does. Where the tools go over the Studio's own connection, it says the Studio is closed or the connection dropped; the mark beside the machine says whether it is up.
- The tools that only read run without asking on that machine in turns you type; a turn sent from a chat or piko on the web asks, and in read-only or plan mode does not run them. **Remove** takes out the entry and these rules and leaves the rest. A project with its own `.mcp.json` needs the Studio added there too.
- **An account several people share:** where several people log in to a machine as the same Linux account, they share that account's piko, its entry and the Studio's connection to it, so a session of anyone's there can use the tools of whoever set them up last. Set them up only on an account that is yours.

## Terminal

The terminal is a panel pulled up from the bottom of whatever page you are on, not a page of its own. Open it with the terminal icon at the top of the navigation, beside the Studio's mark, or press Ctrl and the backquote key from anywhere, and it stays open as you move between pages. Drag its top edge to make it taller or shorter.

The toolbar works as ACTIVATE's does: **+** opens a shell, the chevron beside it picks where one runs, **split** puts a second shell beside the first, **…** holds the terminal actions (split, unsplit, clear, close), **maximize** fills the window with the terminal, and **close** ends its shells after asking if one is still running. A double-click on the toolbar also maximizes it. Each tab holds its shells and a tab's **×** ends them.

Pick a target: **This computer** (PowerShell on Windows), **Your workspace** (your ACTIVATE workspace, reached with your ACTIVATE sign-in), a library, a host the Studio already reaches over ssh, or a cluster over `pw ssh`. A workspace that is off is started first, and the shell says so while it waits. A library opens a shell in its folder, on the machine that holds it; a library on this computer is offered only where **This computer** is. Only clusters that are up are offered; one that is stopped or still being made waits until it answers. A cluster login uses your own ACTIVATE credential, never the Studio's, so on a Studio several people use you act as yourself there. Plain ssh logs in with the Studio user's own keys and cannot separate people, so it is offered only with sign-in off. Only sites the Studio already has are offered; if a connection still fails, the shell shows ssh's own message.

With sign-in on, **+** opens a shell on your own ACTIVATE workspace, with your own credential; it needs your ACTIVATE sign-in under **Settings**, **Accounts**. The Studio asks for your workspace to start as its page loads, as ACTIVATE does when you sign in, so it is usually up by the time you open a shell. **This computer**, ssh hosts and libraries on either are not offered then: those shells would run as the Studio's own account, which no person may borrow. Clusters and libraries on them are. The shell on this computer does not inherit the Studio's secret-named environment variables, such as its `PW_API_KEY`.

# More

## Getting around

The address bar follows what you are looking at, so back and forward work.

- **Notices**, the bell in the navigation, lists what needs you across the Studio: chats and sessions waiting on you or with a reply you have not seen, delegated work that ended (for people with ACTIVATE), transfers that failed in the last day, libraries whose index could not be built, and folders shared with you. A shared folder's notice says who shared it, on which machine and whether you may write in it. Each opens where it is dealt with, and **Dismiss** takes one off until something else happens there. Assistant, Code and Agents in the menu count from the same list, amber where something waits on you and blue where there is only something to read. Where people sign in, each person sees only their own.
- **Search**, in the navigation, or Ctrl+K (⌘K on a Mac), opens Search from anywhere.
- In the desktop app, Ctrl+= and Ctrl+- (⌘= and ⌘- on a Mac) make everything larger or smaller, and Ctrl+0 returns to actual size. In a browser, its own zoom does this.
- The pages are under **Knowledge** and **Run**; click a group's name to fold it away. On a window 760 pixels wide or narrower, as on a phone, the navigation is a bar along the bottom, and in the Library the tree fills the page until you open a file.
- **Install app**, in the navigation, installs Studio as a desktop app in its own window, with Studio's icon or the one this Studio was given. An app installed before the icon changed keeps the old one: in Chrome, open it, click **App update available** in its title bar, then **Review app update** and **Update**. In another browser, or if it was added from Safari, remove the app and install it again. An installed app has no address bar, so its sidebar has **Reload**, under **Dark mode**, and on a phone it is in **More**. Reload keeps you on the page you were on and picks up a newer version of the Studio if one was deployed. The Studio, and an installed app, opens in your theme from its first frame: the one you chose with **Dark mode**, else your device's when it is set to dark, else the Studio's default.
- The bottom of the navigation shows who you are signed in as, whether the models are reachable, the index's file count for the library selected, and when the background sync last ran, with **Sync now** for those who may change the main library. Click any of them for details.
- A machine or cluster of yours shows its icon and name wherever the Studio names one; point at it for its host name.
- A search in a picker, such as the model picker's, ignores case: "served" finds **Served here**. It does in the Linux app run with `LANG=C.UTF-8` too, as on many clusters.
- A status reads the same everywhere: a blue pulsing lamp is work under way, green is done or ready, red is a failure, amber needs a look or an answer, and an unlit ring is idle.
- The **status panel** at the right shows what is running, your libraries, the model in use and **Connections**. The panel button at the top right of each page opens it, and a card's header opens its detail. **Model** names the model the open chat runs on: the one chosen in the message box, or, where piko answers, its session's, marked **piko**. With no chat on screen it is the one chosen in the message box. Connections lists each machine once, named by the account and host ssh reaches, whether its libraries were added as `host`, `user@host` or a Host alias.
- **About**, at the foot of Help's list, shows the version and license. ACTIVATE Studio is built and maintained by Parallel Works.

## Setup and the sidebar

On a computer of its own, Studio opens with a short setup. **Skip this step** moves past one without changing it, and **Finish later** closes setup; everything in it is also in Settings. On a Studio people sign in to there is no setup, since the settings are the deployment's.

- **Your Studio**: the name and icon. **Appearance**: Light, Dark or System, and the accent color.
- **AI features**: off on a new install until turned on. Set an OpenAI-compatible endpoint, its key and a default model; **Test** lists its models and whether the model calls tools. Off, Assistant and Agents leave the sidebar, the settings only they use are hidden, and nothing is sent to a model. Search, the library, query and statistics work the same. Turn it on in **Settings**, **General**, **AI features**.
- **Sidebar**: which pages show. Workflows starts hidden on a new install; it needs an ACTIVATE credential.
- **My library**: the folder to index. Choosing another folder restarts Studio on it in the macOS and Windows apps; elsewhere set `KB_ROOT` and restart. **Index depth** sets how far its index goes, and **Build the index** runs in the background.
- **Other libraries**: another folder on this computer to index, or under **Other kinds** an existing GUFI index here, over ssh, or on one of your running clusters. A machine behind a jump host works with its Host alias, or `-J you@jumphost` in **SSH options**. A machine whose login runs only `gufi_query` can be browsed, searched and queried, but not opened or indexed. **Import a library list from your administrator** adds the libraries in a file.

**Settings**, **General** has tabs for **Appearance**, **Sidebar**, **AI features**, **Updates** and **Server**. **Settings**, **Indexing** has **Libraries**, **Sync and search**, **Building** and **Storage and logs**. Each setting saves as it changes, except where a **Save** shows. The tab icon, and the icon of Studio added to an iPhone or iPad Home Screen, are the Studio's brand icon where it has one. When the icon this Studio was given cannot be shown (a missing file, a file the server cannot read, an address that fails), **Appearance** says why under **Branding**, and the Studio mark is shown instead. **Width**, on the Sidebar tab, sets how wide the sidebar is, and dragging its edge does the same.

On a Studio with sign-in, settings belong to the administrators: the deployment's owner and the accounts they name. Everyone else sees them read only, with that reason at the top. The theme you pick, your sidebar width, your own accounts and keys, and your own libraries stay yours.

## Signing in

A Studio may ask you to sign in with your organization's account, and then takes you to the page you were on. Your name at the bottom of the navigation shows what the sign-in says, with **Sign out**, which ends your session here and not your organization's. Inside ACTIVATE's session view, **Sign in** opens a new tab; keep using Studio there.

Signing in tells Studio who you are. It does not let Studio act for you on the platform: that takes your own **Sign in with ACTIVATE** under **Settings**, **Accounts**.

When a change goes through ACTIVATE's session view and the Studio takes too long to answer, the page says the Studio did not answer in time and the change may have been made, and reads the folder again. A delete that went anyway is done: **Delete** again closes the dialog.

## Accounts

**Settings**, **Accounts** holds the accounts Studio uses for you. A Studio of one works without any: libraries on this computer, remote computers over ssh, and chat with a model of your own. On a Studio people sign in to, browsing and searching the main library need none. Where its administrator requires everyone to use an account of their own, sign in with ACTIVATE first; its row starts open. Click a row to open or close it.

- **OpenAI-compatible endpoint**: models from any service that speaks the OpenAI API, such as a site's portal or Ollama on this computer. The base URL usually ends in `/v1`. **Advanced** is for portals that differ, such as the header the key goes in. **Test** checks the endpoint and whether the model calls tools, which search needs. It covers models only, never the platform. **Anthropic Messages API** is for Anthropic's API (the Anthropic preset, `https://api.anthropic.com/v1`, where it turns on by itself) or a proxy that speaks it: the Studio then talks to it in Anthropic's own format, so prompts are cached between turns and the model's thinking is kept through its tool calls. Off, the endpoint is sent OpenAI chat completions. The setup wizard has the same switch. A Studio started with `OPENAI_BASE_URL` and `OPENAI_API_KEY` for a service that is not an ACTIVATE platform shows that endpoint here as **In the Studio's environment**: its key is a model key, so ACTIVATE stays **Not signed in**.
- **ACTIVATE**: turns on piko and the Code page, libraries on ACTIVATE systems, workflows, desktops, the assistant's platform tools and models. **What it turns on in this Studio** lists each with its state; a part that has no sign-in says **Sign in to use** there, and **Sign in with ACTIVATE to use this** on its own page. The Code page and the choice of piko show once you sign in.
- **Claude Code accounts**: the accounts piko signs in with where it runs for you here, with how much of each one's limits is used. They are on for a Studio of your own; where people sign in, or ACTIVATE deployed the Studio, they are off unless you already had some, here or on another of your machines, and the administrator chooses under **Settings**, **External access**, **Claude Code accounts**.

For ACTIVATE, choose how you sign in:

- **Sign in with ACTIVATE** (a Studio several people use): a code to approve on the platform. Studio keeps it for you alone and renews it until **Sign out**. If the platform stops accepting it, or it cannot be renewed, **ACTIVATE** says **Sign in again**, and so does each page that needs it; click **Sign in again** and approve a new code.
- **pw CLI on this computer** (a Studio of one): the platforms the pw CLI is signed in to; **Use** picks one, and **Follow the pw CLI's current context** follows it. **Stop using the pw CLI** makes Studio read none of this computer's ACTIVATE sign-ins and never signs the CLI out; **Use it again** turns it back on.
- **ACTIVATE API key**: a token or key from your account, for models and the platform. The host is the platform's own, such as `platform.example.com`; an address with a path is an endpoint, and **Use as an endpoint** moves it there.

On a Studio several people use, every ACTIVATE part runs as you, so workflows never run under someone else's account. Without a sign-in no part runs; only models set by the administrator for everyone are shared, shown as **From the administrator's endpoint**. **Subscriptions through ACTIVATE** connects a ChatGPT plan or GitHub Copilot.

Assistant uses your endpoint while one is saved, then your ACTIVATE sign-in, then your ACTIVATE API key. The platform uses only your ACTIVATE sign-in or key. Keys are sealed, for you alone, in this browser on a Studio several people use (untick **Remember in this browser** to keep them only in the server's memory).

## Model access

**Settings**, **Model access** says where models come from, with the models available or what failed; **Re-check** asks again. **Where models come from** chooses between ACTIVATE and an OpenAI-compatible endpoint; choosing ACTIVATE removes a stored endpoint only on **Remove the endpoint and use ACTIVATE**.

## Working offline

With no network, browsing, search, query, statistics and adding material keep working, and chat does too with a model on this computer. Anything that needs the network says so in one line, such as **offline** in the model banner. A new Studio starts with AI off; turn it on in setup or Settings and point it at a model server on this computer. Left to itself, the Studio contacts only GitHub, to check for updates, and that check can be turned off in Settings, Updates. The search-by-meaning library's usage reports to Microsoft are switched off.

## Networks that inspect HTTPS, and proxies

Studio trusts the certificate authorities this computer trusts as well as its own, so a network that inspects HTTPS works once its authority is installed; on a Mac, in Keychain Access. Behind a proxy it uses `HTTPS_PROXY` and `NO_PROXY`, and the macOS app takes the proxy from System Settings, and the Windows app from Internet Options, unless a PAC file sets it.

## Using it from other tools

piko and other MCP clients can search this knowledge base, and any OpenAI-compatible client can use it as a model that answers from it. **Settings**, **External access** has the addresses and the exact commands.

## Updates

When a newer version is available, the version at the bottom of the navigation says **Update available**; click it for the **Build** panel, where **What's new** lists the changes. The macOS app, the Linux app installed in your home folder, and the Windows app offer **Update now**: it downloads the release, checks its signature, installs it and restarts, and on Windows the app quits and opens again on the new version. A Linux package copy updates with `apt` or `dnf`, and a clone shows its commands.

On a hosted Studio, one people sign in to or that the ACTIVATE workflow launched, updates are its administrators' (the person who runs it and the others it names), since installing one restarts the Studio for everyone. They see the version running and the newest one, with **Update now** where the Studio can replace itself. Where it cannot, **Settings**, **General**, **Updates** says why in one line and what to do, such as launching it again from the current copy of its workflow. Anyone else sees the version there, and who installs updates.

**Settings**, **General**, **Updates** also has **Roll back**, **Check for updates automatically**, and **Install updates automatically when idle**. Before every change of version Studio saves your settings, conversations and credentials, and puts them back if an older version cannot read them. **Channel** is **Stable** or **Preview**, which gets new versions first. If a new version fails to start three times, the app puts the earlier one back.

To remove the macOS app, choose **Uninstall ACTIVATE Studio…** in its app menu; on Windows, uninstall it from **Settings**, **Apps**, **Installed apps**. Neither removes your documents.

## The index

Studio is built on GUFI, the Grand Unified File Index from Los Alamos National Laboratory: a tree of small databases, one per folder, holding each file's details, its text, and search vectors. Access follows the file system's permissions, and a change re-indexes only the folder it touched.

A build runs in four phases, each with its count: **names**, **documents** (PDFs and Office files converted to text), **text** (images, other formats and full-text tables) and **meaning**. The index line at the bottom of the navigation, Settings and Stats show its progress; click the line for **Stop** and **View log**. Text and vectors are kept between builds, so an update redoes only what changed. A cut-off build is taken up at the next start.

Studio uses GUFI 0.8.1. An index built by an earlier version keeps working. One from GUFI 0.7.0 or earlier with rolled-up folders lists some files more than once, so its library says to rebuild it.

On macOS, a folder in Desktop, Documents or Downloads, in iCloud Drive, or on a removable or network volume can be read only once macOS allows it, in **System Settings**, **Privacy & Security**, **Files and Folders** (or Full Disk Access). Until then Studio indexes the rest and names what it could not read.

**Settings**, **Indexing**, **Building** has the threads, how documents are read, and **What this computer can read**, with the command that installs each reader this computer lacks. Its **Memory limit** is the most memory the Studio and everything it starts may hold, as a share (`50%`) or an amount (`6G`), or `off`. It applies at once, and an empty field goes back to the deployment's. Under it the field shows what the Studio holds now and what was last stopped to stay within it; on Linux, indexing slows or pauses first, then other work stops. Only an administrator can change it, and a deployment can lock it. **Storage and logs** says where the index is and has **Log GUFI commands**. Where the Studio's own data is under home on a cloud cluster, which can lose it, it gives the steps to move it to shared storage. A format Studio does not read can be given a reader of your own, listed in `extractors.json`; CUSTOMIZATION.md has the details.

**Settings**, **Indexing**, **Building**, **What is left out** has two lists for every index Studio builds on this computer. A folder with a listed name is not indexed at all. By default that is `.git`, `node_modules`, `.venv`, `venv`, `__pycache__`, `dist`, `build`, `.cache`, `.pytest_cache`, `screenshots`, `.ipynb_checkpoints`, `.claude` and `.github`, and the folders file servers keep snapshots in: `.snapshot`, `~snapshot`, `.zfs`, `.snapshots` and `#snapshot`, each a copy of the files around it. A file of a listed type, such as `.iso` or `.vmdk`, keeps its name in the index, but its text and meaning are not read, so it costs no reading time. A library's card shows what it leaves out under **Left out**: **Change…** gives it lists of its own, and **Use the lists for all libraries** goes back. The Add a library forms that build here take more to leave out. A change applies at the next sync: folders newly left out are taken out of the index, and text is read or dropped for a file type. A folder no longer left out comes back at the next sync, dot folders too. The lists do not apply to an index connected as it is, or one built on another system. Each is a plain text file, one name a line: `skip-dirs.txt` and `skip-types.txt` beside Studio's settings, and a library's own in its folder; CUSTOMIZATION.md has the details.

A library built on this computer has **View log** on its card: its own lines of the index log, from its recent builds and syncs. **Copy the log** copies them. **Copy for support…** shows one block to read before you copy it into an email: Studio's version and this computer's system, what the library is and how it is built, what it leaves out, how its last build went, and its log lines. It has no keys, tokens or passwords.

**Settings**, **Feature previews**, **GUFI common external database schema** writes each library's text in the schema GUFI's own tools read, so `gufi_query` and `gufi_vt` can search it. It is a preview and off by default: a library is converted after its next index update, or with **Write now**, and stays converted if you turn it off again. Once converted, a library keeps its text and vectors only in the new format: the Studio's own copies in its index are removed after the new files are read back, and each later update writes only the folders it changed. Search by words and by meaning, passage previews, the meaning map and the Query page read the new format. If this computer's GUFI cannot read it back, the library keeps both copies and Feature previews says why. Each library's vectors for search by meaning are written with its text, so **Write now** on a large bucket library takes a while: its text is embedded then. A write stopped partway, by a restart or a crash, is finished by the next one, even when no file changed; the first write of each converted library after updating to this version puts all of its text into the new format's files again once, so it takes longer than the ones after it, and needs room on the disk for a second copy of the library's spread tree meanwhile (where there is not that room, it takes longer still). Search answers throughout. While it is on, the section shows where each library's files are, with copy buttons. Your libraries built on a cluster or another computer are listed too, with the system's name: **Write now** converts one there, as you, from what its index holds, and a build there with the preview on writes the new format. On this computer a write leaves the index files of every folder no index update touched as they are, so one changed by hand stays so until its folder is indexed again or the library is rebuilt. Such a library also keeps its text and vectors only in the new format; if that system's GUFI cannot read it, the library stays as it was and its Details card says why. A library converted by an earlier Studio, which kept both copies, is written in the new format alone when the Studio next starts, with the preview on or off. Files with very large inode numbers, as on a Samba share mounted on macOS, are written in the new format with the rest; a library whose earlier conversion kept their text in its index is written again once at start. Folders whose names hold %, ? or # are converted like any other. Going back to v1.235 or earlier (**Roll back**, or a move from Preview to Stable) is safe for a converted library: that version keeps it up to date in a file of its own, and this one takes what it read when it next starts. After going back, press **Rebuild** on a converted library before you change its embedding model; otherwise the files in folders not indexed since going back lose search by meaning. A site that writes its own databases with `index-extract` uses one version of it for every step: the `spread` of v1.235 and earlier skips the records a later `files` wrote, and says nothing. Where people sign in, only administrators see it. EXTDB-PREVIEW.md has what it writes, the commands for GUFI's tools, and the risks.

**Settings**, **Feature previews**, **Voice conversations** adds a **Voice** button to the chat's composer, beside send, so you can talk in a chat in place of typing. Press it in an open chat or a new one; your browser asks once for the microphone. What you say becomes your message in the chat, and the chat's assistant answers it as it answers a typed message, with the same model, tools, libraries and history. The answer shows in the chat, and the voice tells you the gist in a sentence or three: tables, code and links stay on screen, and a long answer ends with a note that the rest is in the chat. The voice acknowledges a request at once and keeps talking with you while the chat works on it, which can take minutes when the assistant runs tools. A bar above the composer shows whether the voice is listening, thinking or speaking, a level meter, what it heard and said, and the request it is working on in the chat. Talk over the voice and it stops to listen; **Stop talking** stops it too, and **Mute** holds your microphone. **End**, the **Voice** button again, or opening another chat ends voice and leaves an ordinary chat; a reply still being written finishes there, and the chat's stop button stops it. It needs a Speakrail voice service, set up as below. The service holds one conversation at a time. The Linux app's window cannot use a microphone yet, so on Linux open the Studio in a browser to talk with it; on a computer with no microphone the bar says none was found. Where people sign in, everyone who signs in gets the Voice button, since your words go into your own chat and are answered with your own access; what you say and the open chat's recent turns go to the voice service the administrator set up.

To set the voice service up on your own computer, in the Mac or Linux app or a Studio you run yourself, open **Settings**, **Feature previews** and press **Set up voice**. The Studio picks the voice models that fit, downloads them (about 15 GB, and on Linux up to 12 GB of container images), turns voice on, and starts the service; you can leave the page meanwhile, and **Cancel** keeps what came down so far. After that the service starts when you press **Voice**, which on Linux can take three or four minutes while the models load (the first time, about seven), and gives its memory back when nobody has talked for a while. **Stop** ends it now, **Update** brings the version a newer Studio expects, and **Remove** deletes it and turns voice off. It needs:

- Mac: Apple silicon, 16 GB of memory, and Apple's command line tools (`xcode-select --install`).
- Linux: an NVIDIA GPU with 12 GB of memory or more, 16 GB of computer memory, and Docker with the NVIDIA Container Toolkit.

Where your computer cannot run it, Feature previews says why. You can then use a Speakrail service elsewhere. On a Studio started from ACTIVATE, an administrator presses the same **Set up voice**: the Studio starts ACTIVATE's speakrail workflow on its own host, and Feature previews shows when the service runs, with **Stop**, **Start** and **Remove**. The first time, ACTIVATE may ask you to approve the workflow's access to your account variables. Where the deployment names who started the Studio, only they can do this. The service holds the host's GPU memory until it is stopped. If a service already runs on the host, switching the preview on is the only step.

To use a voice service on another computer, set **Voice service address** to the service's ACTIVATE address (the https address its endpoint opens at): the Studio opens it with your ACTIVATE sign-in or API key, and there is no token to copy. With neither, the check and the voice bar offer **Connect ACTIVATE**, which shows a code to approve on ACTIVATE; then the check runs again, or press **Start again**. Such a service answers only the person who started it. For an https service that is not on ACTIVATE and asks for a token, store it under **Access token**; it is kept for that address and not shown again. **Check** says what the service took, or what is missing.

<!-- kbLabel -->
