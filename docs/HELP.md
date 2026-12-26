The Studio indexes folders so you can find a file without remembering where it was saved. **Search** finds files by name, by the words inside them and by meaning. **Query** answers questions about the files themselves, such as the largest, the newest or the totals by type.<!-- ai --> **Assistant** answers questions from the files and links each source it used.<!-- /ai -->

Files stay where they are. The Studio keeps its index in a folder of its own and reads each file in place. On your own computer, and in a library of yours on a cluster, it reads as you. The shared library of a Studio people sign in to shows the same files to everyone who signs in.

A folder on your own computer is indexed and searched there, with no network connection. A library on a cluster is indexed and searched on the cluster.<!-- ai --> The assistant sends text only to the models you connect, which can be on the same computer.<!-- /ai -->

### Where to start

- On a Studio that several people sign in to, read **Your first day on a Studio you sign in to**.
- On your own computer, read **Your first day on your own computer**.
- The **Getting started** checklist at the foot of the page has a button for each first step.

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
7. **Add files.** With My library chosen, click **+ Add** and drop files on the box, or click it to choose them. See **Library** for the rest of what you can do with files.
8. <!-- ai -->**Start a chat.** Open **Assistant** and click **New chat**. The button at the top right names what answers. **piko** works in a folder of yours and runs the commands you approve. **Studio** answers from the libraries with the model under the message box.<!-- /ai -->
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
- <!-- ai -->**piko on … is not signed in to ACTIVATE.** Press **Sign piko in on** and the cluster's name, and approve the code it shows. **Or sign it in by hand** has the commands; then press **Check again**. See **Sign piko in on a machine**.<!-- /ai -->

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

Open **Settings**, **Accounts**. **OpenAI-compatible endpoint** takes a service that speaks the OpenAI API or Anthropic's: a site AI portal, a provider, or a model server on this computer. **ACTIVATE** gives you the platform's models instead. See **Accounts**.
<!-- /ai -->

### ACTIVATE is optional

Signing in with ACTIVATE adds piko, workflows, desktops, and libraries and models on ACTIVATE systems. Without it the Studio works with the folders on this computer and remote computers over ssh. **Sign in with ACTIVATE** on the checklist opens the place to do it.

### The app on each system

- **macOS:** opened from its disk image, the app offers to install itself in `~/Applications`, where it updates itself. See [MACOS.md](https://github.com/parallelworks/activate-studio/blob/main/docs/MACOS.md).
- **Windows:** `ACTIVATE-Studio-Setup.exe`, from the [Windows release](https://github.com/parallelworks/activate-studio/releases/tag/windows), installs it for you alone, with no administrator rights. See [WINDOWS-NATIVE.md](https://github.com/parallelworks/activate-studio/blob/main/docs/WINDOWS-NATIVE.md), or [WINDOWS.md](https://github.com/parallelworks/activate-studio/blob/main/docs/WINDOWS.md) for the Linux app in WSL2.
- **Linux:** `install.sh` installs it for you alone, and a `.deb` or `.rpm` package for everyone. See [LINUX-APP.md](https://github.com/parallelworks/activate-studio/blob/main/docs/LINUX-APP.md).

On macOS and Windows the Studio's server keeps running after you close the window, so it opens at once next time. **Stop Background Server**, in the app's menu, stops it until you open the app again. On Linux, `activate-studio --stop` stops it.

## Getting started

The checklist at the foot of the page lists four first steps. Each has a button that opens the place to do it. A step ticks itself once the Studio sees it done; nothing is ticked by hand.

1. **Sign in with ACTIVATE.** **Sign in** opens **Settings**, **Accounts**, where you sign in. The Studio then reaches your clusters, buckets and piko as you. On your own computer this step is optional.
2. **Move your data.** **Upload files** opens **+ Add** in My library, or in the shared library where you have no My library. **Transfers** brings files from a cluster or a bucket instead. The step is done once you have added a file.
3. **Add a library.** Its button opens **Add a library…**, for a folder on a cluster or host, or one of your ACTIVATE buckets. The step is done once you have one.
4. **Use piko.** **New piko chat** opens a chat that piko answers, in My library where you have one. The step is done once a chat of yours has a piko session. Where piko is not ready yet, the button is the next step instead, such as **Install piko** or **Add an endpoint**; see **piko on your computer**.

### Steps that do not apply

A step that cannot apply here says why and does not hold up the rest. **Use piko** on a Studio that is not connected to ACTIVATE is one. The count beside the title, such as **1 of 3 done**, leaves such steps out, and an optional step not yet done.

### Fold, close and bring it back

- Click **Getting started** to fold the checklist to one line. On a phone it starts folded.
- The **×** closes it. **Help**, beside it, opens this page.
- **Show the checklist**, below, brings it back.
- It goes away by itself once every step is done.

# Files and libraries

## Library

The **Library** page shows your libraries as a folder tree beside the open file.

### Choose a library

- The picker above the tree lists each library with what you may do in it, such as **Read/write** or **Read only**, and the system it is on. **All libraries** shows them all in one tree.
- On a Studio you sign in to, the library everyone searches is marked **(shared)**. **My library** and the libraries you add (see **Add libraries**) are yours.

### Find a file

- In the tree, the arrow keys move between rows and Enter opens a file.
- To find a file by its name or by the words inside it, use **Search** in the sidebar, or press Ctrl+K (⌘K on a Mac).
- The eye button above the tree, **Show hidden files and folders**, shows names that start with a dot.

### Open a file

Click a file to open it beside the tree. Text, tables, images, PDFs, office documents, email and 3D models open in place; **Open and read files** has what each kind shows.

- The bar above the file has **Find**, which searches it, **Edit** on a text file you may change, and **Copy link**, **Labels**, **Download** and **Delete**.
- Tabs show what the file holds, such as **Rendered** and **Source** for Markdown, or **Pages** and **Indexed text** for a PDF. **Indexed text** is the text search reads in the file.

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

Leaving with changes that are not saved asks **Save your changes?** first. A CSV or TSV file opens in a grid to edit; see **Tables and task lists**.

### Rename, move, copy and delete

Right-click a file or folder for these:

- **Rename…** changes its name.
- **Cut** or **Copy**, then right-click a folder and choose **Paste 1 item** (or the number you chose), moves or copies it there. You can also drag it onto a folder to move it.
- **Copy to another library…** copies it into another library and leaves the original.
- **New folder** and **New file…**, on a folder, make one inside it.
- **Delete…** asks first. A deleted file cannot be restored.

### Download

- **Download**, above an open file or on its right-click menu, downloads the file.
- **Download as zip**, on a folder's right-click menu, downloads the folder.
- For several items, click **Select multiple items to download, label, move or delete** above the tree, tick them, and click **Download** in the bar that opens.

### What others see

- In the shared library, everyone who signs in sees your changes, and a delete removes the file for everyone.
- An open file follows changes made elsewhere. **Reload** reads it again.
- Search finds a change made in the Studio at once in the main library, and about 20 seconds after the last change in a library on a cluster.
- A file put in the folder from outside (a terminal, a job, another program) is found at the next background sync (every 5 minutes by default), or at once with **Sync now** at the foot of the sidebar.
- In a library on a cluster, such a file is found at the next **Rebuild**, on the library's card in **Settings**, **Indexing**, **Libraries**.

### When you cannot change a file

What you may not do shows greyed out, with the reason when you point at it. The shared library's administrators choose who may change its files, and the picker says what that means for you. Keep files of your own in My library.

### Messages

- **This file changed after you opened it.** Someone saved it while you edited. Nothing of yours is saved yet. **Keep theirs** drops your changes. **Overwrite** replaces their version with yours. **Save mine as a copy** saves yours beside it. **Keep editing** goes back.
- **This file was moved or deleted after you opened it.** **Make it again** saves your text where the file was. **Save mine as a copy** saves it beside. **Discard mine** drops it.
- **… is larger than 1 MB, the most a file edited here may hold.** Download the file and change it on your computer, then add it again.
- **Could not download …: this folder is over 50,000 files or 8 GB, too large to download as a zip; download the folders inside it one at a time.**
- **not enough free space: it needs … and … is free.** Free space there, or add the files to another library.

## Transfers

**Transfers** copies, moves and syncs files between libraries, folders on this computer, your clusters and saved locations.

A transfer runs on its own while the Studio runs, and the page lists each one with its progress. **Transfers** in the sidebar shows how many are under way, and a red dot for a failure in the last day that you have not seen.

### Start a transfer

1. Click **New transfer**. Two locations show side by side.
2. Choose **Copy**, **Move** or **Sync** at the top.
3. Tick files or folders on one side, open the folder they go to on the other, and press **Start** on the arrow pointing that way.
4. Read the plan and press its button, such as **Copy 1 file**. **Cancel** changes nothing.

- **Copy** puts what you ticked in the open folder on the other side.
- **Move** copies, checks the copy, and only then removes the originals.
- **Sync** makes the other side match one folder by sending new and changed files. It deletes nothing unless you tick **Delete files at the destination that are not in the source**.

**Transfer options** holds **Replace files that already exist at the destination**, **Compare by checksum**, **Keep modification times** and the **Mover**, which **Automatic** chooses for you. **Back to activity** returns to the list.

You can also tick results in **Search** or **Query** and press **Transfer…**. A selection in several libraries makes one transfer for each, confirmed one at a time.

### From the Library

**Copy to another library…** on a right-click, dragging an item to another library, and **Paste** into another library all copy through Transfers: choose the folder, check the plan, then start. A download that is too large offers **Copy with Transfers**.

### The plan

Every transfer is confirmed. The plan says what goes where, how many files and how large, what is replaced or deleted, the free space there, and how the files move. A name already at the destination stops the plan unless **Replace files that already exist at the destination** is ticked.

### Locations

- A library you may write to can be a destination. A read-only location is a source only. On your own computer, a read-only side offers **Save a location for its files…**.
- **Add a location**, here or in **Settings**, **Transfers**, takes a name, a host and a folder, and tests the connection before saving it.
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
- Ctrl+Z undoes and Ctrl+Shift+Z redoes (⌘ on a Mac). Alt+Enter puts a line break in a value.
- On a phone or tablet, tap a cell twice to change it.
- **Edit as text** opens the file in the text editor. A file of more than 10,000 rows, 256 columns or 300,000 values is edited as text, and its table says so.

Rows you did not change are saved exactly as they were. A save never writes over a change someone made since you opened the file.

### Make a table

In **+ Add** or a folder's right-click menu, choose **New file…**, then **Table (CSV)**. Type the column names separated by commas, such as `Date, Issue, Status`. The file opens in the table editor.

### Task lists

On a Markdown file's **Rendered** tab, click a box (`- [ ]` or `- [x]`) to tick or untick it. The click saves that one line. If the file changed after it was shown, nothing is saved and it shows as it is now.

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
- **Share…** is not offered for a folder on a host reached over ssh.
- **Access** on the library's card in **Settings**, **Indexing**, **Libraries** lists every folder you shared.

### What the other person sees

They get a notice, **… shared … with you**, with **Add to my libraries**. They also find the folder under **Shared with me** in **Add a library…** once they choose the same cluster. It is indexed and read as them. A folder shared with every account sends no notice. The notice goes if you stop sharing.

### Send a link

Right-click a file, folder or library and choose **Copy link**, or click **Copy link** above an open file. The link opens the file in the viewer, or the folder in the tree.

- **A link gives no access.** Whoever opens it signs in and needs their own access to the item. Share the folder first.
- The link holds no file name or path, so it can go in an email or a ticket.
- It follows the item when it is renamed or moved in the Studio. If the item was deleted or replaced, the link says so.
- Someone you shared a folder with opens links into it once they have added the folder.
- If signing in lands on the Studio's first page, open the link again.
- In the app on your own computer the item reads **Copy link (this computer only)**, since nobody else reaches that Studio.

## Add libraries

A library is a folder that the Studio indexes and searches with the rest. Add a folder on a cluster or host, or on your own computer, as a library of its own. A bucket has its own page: **Add an ACTIVATE bucket**.

### Add a folder

1. In **Library**, click the arrow beside **+ Add** and choose **Add a library…**. **Add a library** in **Settings**, **Indexing**, **Libraries** opens the same form.
2. **Choose a place.** On a Studio you sign in to, it lists your clusters, with the one marked **Where this Studio runs**, and **Another cluster…**. On your own computer it lists **This computer**, the hosts in your `~/.ssh/config`, **Another host…** and **A bucket (rclone remote)**.
3. **Choose a folder.** The list shows that place's folders as your account there sees them. Type a path or open a folder, and press Enter to use it.
4. Read the card the Studio shows under the folder, then press **Index**, or **Make the folder and index** for a folder that is not there yet.

The library joins the Library's picker, Search and the chat's scope when its build finishes. **Settings**, **Indexing**, **Libraries** shows it at once, with how far the build has got.

### The card under the folder

The folder is checked as soon as you choose it, as you.

- A red line stops and says what to do. **Check again** repeats the check.
- An amber line, such as a folder another account could change, does not stop you.
- A folder that is not there yet reads **New, made when you confirm**. Where you have sudo there without a password, it is made with sudo, owned by you and closed to other accounts.
- **Did you mean** offers a folder one or two letters off what you typed.
- On a cloud cluster, a folder on the cluster's own disks can be lost when its nodes are replaced or it is destroyed. The card says so and offers a folder on storage attached to it, where there is some.

### Before you index

- **Name** is the library's name, the folder's to begin with.
- **Index depth** says how much of each file is indexed; see **Indexing**.
- **Who sees it** is **Only me** or **Shared**, for a folder you own.
- **More options** holds **Index folder**, where the index is written, **Use as My library**, and folders and file types to leave out.

### An index that is already built

**Connect an existing index**, under the place and folder, connects an index built elsewhere, read only. It is searched by words and meaning where the index holds them.

### Folders shared with you

After you choose a cluster, folders others shared with you there are listed under **Shared with me**, each with **Add**. Such a folder is indexed and read as you.

### What others see

A folder on a cluster is indexed, read and written as your account there, never as the Studio's. On a Studio you sign in to, a library you add is yours alone unless you share it.

## Add an ACTIVATE bucket

An ACTIVATE bucket can be a library. The Studio lists its objects, so search, Stats and the tree work on their names, sizes and times. Nothing is copied and no key is entered.

### Add one

1. Click the arrow beside **+ Add** and choose **Add a library…**.
2. Under **Choose a place**, choose the bucket from **ACTIVATE buckets**.
3. Choose a folder of it, or the whole bucket. Tick others under **Add as well** to add several.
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
- A save checks that the file is as you opened it, and keeps the other version if someone changed it since.
- Labels stay with the Studio and are never written to the bucket.

### Limits

- Where the bucket refuses a change, the action says so in one line, and the library is read only here until **List again**.
- In Azure, every change goes through the pw CLI, which makes no empty folder. Add a file to a new folder instead.
- A bucket in Oracle Cloud cannot be read.
- Removing the library deletes its index, never the objects.

## Your libraries in Settings

**Settings**, **Indexing**, **Libraries** shows each library as a card: what you may do in it, its state and counts, its folder and index, and the button that keeps its index current, such as **Update index**, **Rebuild** or **List again**.

Wherever a library's name shows, the shared library is marked **(shared)** and a bucket **(bucket)**. Each browser tab remembers the library it shows.

### Rename a library

Point at its name on the card and click the pencil, or right-click the library in the tree and choose **Rename library…**. The name is a label only: files, links, saved queries and chats that name it keep working. Clear the name to go back to the old one.

On a Studio you sign in to, the dialog says who sees the new name. A name you give your own library is yours. An administrator's name for the shared library is everyone's.

### Remove a library

Open **More** (**⋯**) on the card and choose **Remove**. It asks first.

- **Remove** never deletes the folder that was indexed.
- For a library built on a cluster, **Remove** keeps the index there. **Remove and delete index** deletes it too, after naming its folder.
- A library built on this computer and a bucket delete their index, which the Studio keeps in a folder of its own.
- On a Studio you sign in to, you remove your own libraries only.

### A library on a cloud cluster's home

A cloud cluster's home is on its own disks, and can be lost when its nodes are replaced or it is destroyed. A card whose folder or index is there says so.

- Where the cluster has a `/shared`, **Move to /shared** copies the index, and the folder when it is under home, to your folder there. Search goes on meanwhile. The old folder stays until you delete it.
- A library whose folder or index is gone says so on its card, with **Rebuild** and **Remove**.

### Export and import

- **Export…** saves the libraries you tick as a file to share: where each one is and how it is built, with no keys or settings. **Leave out the user name**, on by default, lets each person connect with their own login.
- **Import…** reads such a file, or one dropped on the page, and adds the libraries you tick. **Connect as** takes the login where the file names none.

On your own computer, the page also suggests folders to add, such as Documents, Desktop and Downloads.

# Basics

## Assistant

Ask in plain language. The assistant searches your libraries, reads the files that matter, and links each source; a link opens the file in the Library, in the library it came from. A file a reply only names, such as `reports/plan.docx` or its full path, opens the same way when it is in one of your libraries. Conversations are kept in the Studio. A chat goes into a library only when you save it, and is then searchable like any other file.

Equations in an answer are typeset, whether the model writes them as `\( \)` and `\[ \]`, `$$ $$`, or single dollars such as `$x^2$`. Prices such as $5 and $10, shell variables such as `$HOME`, and code are left as written. A formula that cannot be read shows its source, dimmed; hold the pointer over it for the reason. A saved chat, and any Markdown file in the Library, shows its equations too.

An image in an answer, a task's text or a Markdown file whose address is the Studio's own, written out or relative (`/api/…`, `pic.png`), reads **[Image blocked: …]** and is not asked for, whether the Studio or piko answers. A picture or page of a library file the assistant shows, and a live viewer such as a 3D model, still show.

A picture, page or 3D model of a file in any of your libraries shows from the library the file is in, and its link, which names a library other than the main one, opens it there, whether the Studio or piko answers. Where two libraries the chat searches have a file at the same path, the assistant asks which one. In a chat from before, a picture whose address names no library shows the main library's copy where the main library has the file, and otherwise the copy in the one library the chat searches that has that path, or a line where more than one has it. Where a picture cannot show, a line in its place says why: the file is no longer in the library, more than one library has a file at that path (its link opens the one meant), its library cannot be reached right now, it was not found and one of the chat's libraries cannot be reached, or it is in a library you cannot open here. A library whose host is slow does not hold up a file another library has: it gets a moment more to answer, then the file is shown.

### Start a chat

**New chat** opens an empty one; the starters under the box are examples to click.

- **+**, then **Add files**, attaches files or images. They are kept under `uploads/chat` and indexed: on a Studio you sign in to, in your My library, written as you and read by you alone; elsewhere in the main library. Without a My library there, add one first (the arrow beside **+ Add**, then **Add a library…**); an administrator with none attaches in the main library, where everyone who signs in reads it. **Attachments**, in the chat list, lists what was attached.
- **@** points at a library file. The list starts at the top folder of the chat's library and narrows as you type; choosing a file writes `@[path]`, and the assistant gets its text with your question.
- **+**, then **Tools**, switches kinds of tools on or off: the knowledge base, platform workflows, platform changes, agents, editing the library, transfers, extensions, and each attached MCP server. A dot on **+** means something is off. The choice is kept in this browser. Without ACTIVATE the platform switches are not shown.
- **Scope**, at the top right, chooses which libraries the chat searches, and limits answers to the labels you choose. It starts at **All libraries**; at least one stays ticked. The libraries you tick are a limit for every tool in the chat, also in a piko chat: the assistant searches, reads and lists only those, and a step that asks for another library says it was not searched. Each search step says how many libraries it searched.
- **Persona**, at the top right, gives the conversation a standing way of working; see **Agents**.
- **Allocation**, beside a model your organization shares, is what it bills, with what that has spent; you can choose another.
- **Effort**, beside the model, sets how long the model reasons before it answers. **Default** leaves it to the model; **Low**, **Medium**, **High**, **Extra high** and **Max** ask for less or more. Each conversation keeps its own, and a new chat starts with the last one you chose. A model without the setting answers as always. In a piko chat it is piko's own, from **Low** to **Max**, starting at piko's default: **High** unless that machine sets another.

What answers a chat, piko or the Studio, and how to switch between them is under **Choose what answers: piko or the Studio**, after this page.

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
- The chats are kept in one file beside the index, `conversations.json`. Where the Studio finds it but cannot read it (its permissions, another owner, a disk error, or a file that is not JSON), it never writes over it: before the next chat is saved the file is moved into the folder `conversations.json.unread` beside it, readable by the Studio's account alone, and the log names it and says why. **Notices** says it too: to administrators with the file, why, where it is kept and what to do, and to everyone else in one sentence, that the chats from before could not be read and come back once an administrator puts it right. New chats are saved as usual, and the earlier ones come back by themselves once that file can be read (its permissions put right, say), after a restart too; a chat that went on meanwhile gets its earlier messages back, and a chat someone else began meanwhile stays theirs. Where it cannot be moved, nothing is saved over it, and the chats begun meanwhile are kept only until the Studio stops.
- On a Studio people sign in to, a message sent to a chat that is no longer there (deleted in another tab, say) is not lost: a new chat of yours opens with it, not sent, with **Retry**, and a notice says **This chat is no longer on the Studio. Your message is kept in a new chat, without the earlier messages.** The new chat holds only that message, with any you queued while a reply was written, and the files with them that you may still open; the message says which files are not there. The new chat is titled from its first message, as a new chat is, and is answered by what answered the chat you sent to (piko or the Studio), so **Retry** there sends it without choosing anything first; where that one is not for you, it is answered as a new chat of yours would be, and a piko chat starts a new session on the model a new piko chat of yours starts with. Another message, or **Retry**, from the page you were on goes to the same new chat, each message once, also one sent while piko works, and none of them reaches piko; each shows there, not sent, as it is kept. While the Studio cannot save its chats (see above), the notice says the new chat is kept only until the Studio stops. A chat that is not there, opened at its address, renamed or downloaded from a list shown before it went, says **This chat is no longer on the Studio.**, the same for a chat of someone else's.
- Where signing in is optional, you sign in before your first chat: a notice at the top of the chat says **Sign in to chat**, with **Sign in**, and what you wrote is still in the box after.
- **Search conversations** (⌘/Ctrl+Shift+F) finds chats. **Select chats**, above New chat, deletes several.
- A chat's menu has **Rename**, **Download** (a Markdown file; a notice says where it went) and **Delete**.
- **Save**, at the top right of an open chat, writes a copy to `chat-sessions/` in a library you choose: My library, where only you read it (the default), the shared main library, which everyone who uses the Studio can read, or another library you may write in. Each choice says who can read the copy there. Saving again replaces the copy, except in the main library when you are not one of its administrators, where the first copy stays; deleting the chat leaves it. You can also ask the assistant to save or remember a chat, and name the library; it saves to My library unless you ask for another, and to the shared library only when you ask for it there. A download or a saved copy holds what was said: a message sent again at the end of the chat is in it once, where it was sent, a message put away with **Dismiss** is left out, and one that was never sent is headed **User (not sent)**.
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

- A message sent while it runs steers it: the reply takes it in whole at its next step and shows "You added", several in the order sent. One the reply does not take in (sent as its final answer is written, with attachments, or to piko or an outside harness) goes after it, with those sent after it, in their order and with their attachments; piko and an outside harness get them as one message. So does one too long for the model to take in along with the reply so far, and a line says so; if the window is closed or reloaded before the reply ends, the chat keeps it as not sent after the reply, with its **Retry**. If that fails, they go with your next. Where the reply itself fails, nothing goes after it: each message waiting behind it is kept in the chat as not sent, after the failed message, in its order and with its attachments, with its own **Retry**. Neither your next message nor the failed message's **Retry** takes it along. This happens as the reply fails while the chat is open, or when you come back to the chat, and the messages kept stay there when you close the window. The same holds for messages sent while a new chat is made. Escape stops the reply while the chat is shown. A Stop that does not stop the reply (the Studio, piko or an outside harness did not take it) says so, with what refused it: the reply may still be running, and **Stop** stays there to press again. A piko chat on your own endpoint stops the same way. With piko gone from this computer, Stop says so, and that nothing is running. Where the page cannot tell which machine a session is on, Stop is not sent, and the chat says so: open the chat again and press it once more. A Stop that comes just as the reply ends says nothing. **Retry** right after **Stop** waits until the stopped reply has ended, up to the 10 seconds Stop itself waits, and is then answered.
- Thinking and tool calls stay folded to one line each; click one to open it. Finished calls fold into a row such as "Ran 3 searches, read 2 files". A call still running reads in the present, such as "Searching for pumps" or "Opening plan.pdf"; a file looked for and not shown reads "Looked for plan.pdf". A search says how many libraries it searched: "7 hits, 2 libraries searched" where each of them had hits, or "10 hits in 3 of 10 libraries searched" where only some did. In a piko chat, its calls of the Studio's library tools are named as the Studio names them, such as "Searched for pumps", and a page or picture of a library file is drawn in the same frame as in the Studio's replies. A folder listing's row lists its folders and files, up to 200 and then "and N more", and a search's row lists the files it found, each opening in the viewer (with the searched words in the find bar when found by them). A search's row also has **GUFI command**, the commands it ran, as Search does. Only you see the commands, the listing and the files found.
- A reply with no answer says why and offers **Retry with** links to the other models. Nothing goes to another model until you click one. A provider that rate limits is retried twice. A message whose reply was cut off offers **Retry**. A reply whose connection to the page drops before it ends is never shown as finished: where the Studio is still writing it, the message says so, and opening the chat again follows it to its end; where it was saved meanwhile, it shows, also where none of it had shown yet (a laptop closed during a long tool run, say); where the Studio cannot be reached, the message says **The connection to the Studio was lost. Open this chat again to see the reply.**; otherwise **Retry** sends the message again. A message the model failed on stays where you typed it, and the messages after it are not sent with it. **Retry** sends it once. Where nothing came after it, it is sent in its place. Where you sent others since, it is sent at the end of the chat, and the chat then shows it there alone, not also where you typed it, as do a download or saved copy of the chat; so does a message whose reply was cut off. One whose failed reply ran a tool stays where you typed it, with what the tool did, and its copy goes at the end. A piko chat moved to the Studio's assistant shows a message piko never got the same way, with **Retry**. A message refused before anything answers it (piko cannot start, an outside harness will not take it, or you need to sign in first) is kept the same way, with any messages it brought: it stays in the chat with **Retry** when you open another chat or close the window, and **Retry** sends it once, to whatever answers the chat then. When you come back to the chat, the message still says why it was refused, in the words it had when you sent it. Where that was piko gone from this computer, **Install piko** is at the top of the chat; **Retry** then sends the message.
- Ctrl+F (⌘F on a Mac) finds text in the open conversation; Enter and Shift+Enter step through matches, Escape closes the bar.
- Where the chat is narrow, the buttons at the top right show only icons; hover one for its name.

## Choose what answers: piko or the Studio

The button at the top right of a chat, **piko** or **Studio**, names what answers it. Press it to change that.

- **Studio** answers from the libraries with the Studio's own tools and the model under the message box. It needs no ACTIVATE account, only a model (see **Accounts**).
- **piko** is the ACTIVATE agent harness. It answers in a piko session of yours that searches and reads the libraries with the Studio's tools, works in files, and runs the commands you approve. It is the default where the Studio runs under ACTIVATE and piko can be reached. On a Studio several people share, it runs as you once you sign in with ACTIVATE, and works in your own space.
- **URSA** is an open source agent harness for scientific work, in preview. It is listed once someone switches it on in **Settings**, **Feature previews** (see **Use URSA** under **Assistant**). On a Studio with sign-in, only the person the Studio runs as can choose it.

piko was called pw code before. Its commands in a terminal still start with `pw code`, which every version of pw takes; from pw 8.3.0, `pw piko` does the same.

### About switching

A conversation keeps what answered it last, in any browser, until you switch it. A new chat starts with your last choice in this browser, marked **default** in the menu. With **Engine** set to **The Studio** (**Settings**, **External access**, **What answers in Assistant**), new chats start with the Studio unless you choose piko in the chat's menu where it is listed, and a chat that already has a piko session goes on with piko, through ACTIVATE or your endpoint.

Switching keeps the conversation: piko is given the turns it did not see, and the Studio reads them all. In a chat both have answered, each reply names which one gave it. You cannot switch while a reply is being written.

### Without an ACTIVATE sign-in

- With no other harness switched on, and piko not offered here (see **piko on your computer**), the Studio answers and there is no button.
- A chat that piko answered keeps the button where piko cannot answer any more, so **Studio** can take it on.
- Once piko has an endpoint of yours, the menu lists piko too, and it answers only a chat you give it (see **Your own endpoint**).

### With an ACTIVATE sign-in

- The menu always lists piko, greyed out with the reason where it cannot answer.
- If you are no longer signed in, the Studio answers, with one line under the reply saying why and linking **Settings**, **Accounts**. The chat stays with the Studio until you sign in and switch back.

### Your own endpoint

- **Install and use my endpoint** gives piko your endpoint. Without an ACTIVATE sign-in, once it is done, piko has the open chat, on the model the Studio uses where your endpoint has it, and a chat with messages says so in a line that names the model. **Studio** in the menu takes it back.
- A chat on the endpoint the Studio gave piko (**Install and use my endpoint**, or **Settings**, **piko**) goes to your endpoint and nowhere else, with or without a sign-in. It has no voice button and no link to piko on the web.
- A chat on an endpoint you added to piko yourself is answered by your own piko where you are signed in, as before, with **Open in Code** and its web link. Without a sign-in, the Studio's piko for endpoints answers it. That piko is not given your environment, so an endpoint you added with its key in a variable says so and sends nothing: give the key in **Settings**, **piko**, or keep it in a file.
- A chat stays with the piko it began with, whether you sign in or out later.
- A model your endpoint no longer lists is marked **not offered now** in the message box, where piko reads the endpoint's list. A reply that fails because the endpoint does not serve its model (as vLLM, Ollama, OpenAI, llama.cpp's server and LiteLLM say it) says so, with what the endpoint answered under **Details**, **Pick another model** above the message box and **Retry** once you pick one; where the model list is fixed, the line says where to change it.

**The key.** Your endpoint's key goes in **Settings**, **Accounts**.

- If your endpoint refuses the key you gave the Studio, the dialog stops there and says so, with **Open Settings, Accounts**. Put the right key there: piko is given it as you save it, with nothing more to press in the dialog, and the chat's model list has it without a restart.
- In a chat, a key the endpoint refused is said in a line under the reply and in a notice above the message box, which moves the messages up. The notice opens **Settings**, **Accounts**, and stays until the key works.
- A key piko has lost on the entry the Studio gave it is said in the Studio's words. **Give it the key again**, in the notice, gives it again and checks that your endpoint takes it. Where piko still has an older key than the one saved in Settings (a change that did not reach it), the line says that instead, and the notice gives the saved key the same way.
- **Retry** in the notice sends the refused message again, once.
- When the key works, the notice and the model's warnings under **Status** and in the corner go. Once a later reply is answered, the failed reply's line turns quiet.
- The notice shows for a reply that fails while the chat is open, not again when you come back to the chat.
- Saving does not wait for piko, even while piko is still taking an earlier change: the newest key you saved is the one piko ends up with, after a restart too. A key or an address saved while the Studio was stopping, before piko had it, is given when the Studio next starts; a start with nothing waiting changes nothing in piko.

### When piko cannot start or is not installed

- Without a sign-in and with pw not on this computer, a message for piko says that piko is not installed, with **Install piko** in a notice at the top of the chat.
- Without a sign-in, a pw that cannot run here, or one older than the Studio needs, is named with its path and what is wrong. Where the Studio installed it, **Settings**, **piko** mends it (**Update**, or **Remove piko** and install it again); a pw you installed yourself is left as it is.
- Without a sign-in, where piko cannot use your endpoint on this Studio (an administrator turned it off, the Studio runs as root, as a system account or in a container, or on Windows), a message for piko says why, not that piko needs ACTIVATE.
- If piko is installed but cannot start on this computer, the **Install and use my endpoint** dialog says why, and **Settings**, **piko** says it too. Where trying again would meet the same, the dialog offers only **Close**. The menu keeps piko, greyed out with why.

### When piko does not answer

- If piko cannot reach the Studio's tools, the Studio answers that message and is the default for the next ten minutes.
- If piko is down or failing, the chat says so and does not answer another way.
- If piko on this computer stops answering for a while, as when the computer is loaded or has just woken up, a chat you started with piko, or one that has a piko session, stays with piko. Each message says that piko is not answering, with **Retry**, and goes once when you press it. What a new chat starts with does not change.
- While piko does not answer, the menu keeps piko, greyed out with why, and the chat asks again every few seconds while it is on screen, so piko is back in the menu within a few seconds of answering. **Retry**, a message, opening the piko menu and **Check again** ask again at once.
- Where piko did not start, or another machine could not be reached, the Studio asks again by itself after 15 seconds, or after 5 minutes for another machine, where each ask logs in.
- If the machine drops the connection, the Studio tries again for about ten seconds, then says that your message was not sent, with what `ssh` said under **Details of the message that was not sent**. A message that may have arrived is never sent again by itself, except as below.
- On a Studio no one signs in to, a message to piko on this computer while piko is not running starts piko, and waits for it up to 45 seconds under **piko is starting**, then goes once; a picture attached meanwhile waits the same way. **Do not send** in that notice, or **Stop**, ends the wait: the message is not sent and comes back to the message box with its pictures. Where piko does not start, the message is not sent, and the chat says so with what to check.
- A message to piko that has not gone when the page is reloaded or closed comes back to the message box as the chat opens again, with a line that says it was not sent, unless piko took it or the chat shows it as not sent with **Retry**. Until piko answers, a line with its words says what is known: not sent, shown with **Retry** once piko runs; or not known yet whether piko got it, back in the box if piko does not have it. Pictures sent with it are not kept.
- Where the connection drops before piko answers a message or a steer, the chat sends it again by itself for up to a minute, where piko on that machine takes a send's name (as pw 8.6 does). The repeat gets the answer the first got, also where piko restarted in between, so piko takes the message once and it shows in the chat once.
- A turn that fails says so once.
- Once your message shows as sent, the message box is empty, even if its turn fails, and ↑ brings it back. The text stays there only if the message is not shown.

**When piko tries a model again.** One line says so and is replaced at each try, not stacked. On your endpoint it reads **The endpoint cannot be reached. piko tries again by itself. Stop ends the turn.**, with what piko said under it. The words of the reply that came before stay on screen, also on that reply where you stop the turn, and the line goes when the reply comes or the turn ends. How often piko tries again is piko's own.

Where piko itself stopped during its tries (it was stopped, or the computer restarted), nobody tries again. The reply then says **The endpoint could not be reached.**, or on another model that the reply ended while piko was trying the model again, unless the line over the message box already says why the reply did not finish.

### When piko is on another ACTIVATE platform

The Studio sends nothing to piko that runs on a different ACTIVATE platform from its own, or that does not say which; the menu and the chat name both platforms. piko that names no platform is taken to be on the Studio's where pw on that machine is signed in to the Studio's platform only.

On your own computer the Studio then runs a piko of its own beside yours, with nothing to press, and yours stays as it is; a chat whose session was in yours goes on in a new one. A chat that goes on in a new session keeps its title, and one without a title is named after your message, not the earlier messages the new session is given. Where the Studio cannot run its own, and on a cluster, press **Restart piko on** and the Studio's platform, in the chat, to switch it. If sessions are running, it says how many would end and asks first.

### More about piko

When piko on a machine is not signed in to ACTIVATE, see **Sign piko in on a machine**. How a piko chat works, from where it runs to its approvals, is under **A piko chat**.

## A piko chat

- **Where it runs** shows over the message box: the machine and the folder. They start at the machine you chose last in this browser while it takes new sessions, else at the Studio's own, named with **(this Studio)** and listed first, where piko runs as you; and your library's folder, or `~/studio-chat`. Choose others before the first message; after it they stay.
- **After the first message** the message box keeps the cursor as the session starts, with what you typed meanwhile. A message you sent as the session started goes once and does not come back into the box. Messages you send while the first reply is written reach piko once each, in the order you sent them: those sent before the session's view opened go to the running reply as it opens, ahead of what you send from its box, and one with files goes after the reply, with those sent after it; a message with a picture stays in the box, with a line that says why, until that one has gone. One that piko refuses after you opened another chat is back in that chat's box when you open it again, with a line that says it did not reach piko. Where you clicked elsewhere first, the cursor stays there, and what you typed still goes in the box. Opening another chat from the list takes nothing with it. The words of a new chat's first message that was not sent stay with that chat, with its **Retry** or its **Not sent** card, and **New chat** opens empty; only words that never reached the Studio come back in the New chat box.
- **From the Library:** right-click a folder or file and choose **New piko chat here** (see **Library**). The machine and folder are set already.
- **Another folder:** the list shows the folders your own account can read. The session has the Studio's tools as always, and the Studio writes nothing of its own into a folder you chose.
- **Your libraries:** at the top of the folder list, under **Your libraries**, are the folders of your libraries on the machine you chose: the main library where it is on that machine, My library, the libraries you added on that cluster or host, and folders shared with you there, each by the name you see it by and its path. Pick one to start there. Bucket libraries are not listed, since a bucket has no folder on a machine. The folders are listed while the Studio looks, and the heading is not shown when none of your libraries is on that machine. Enter still uses the folder shown above the list; the up arrow reaches the libraries.
- **Another machine:** one of yours that is connected to ACTIVATE and takes new sessions from it. The Studio's own machine can be chosen at once; your other machines are listed as ACTIVATE returns them, and until then the list says **Loading clusters…**. If ACTIVATE does not list them, the list says why and has **Retry**; **No clusters** means it listed none that take new sessions. A mark beside it says whether piko there has the Studio's tools, and **Add the Studio's tools to cluster-a** (the machine's name), ticked on your first message, adds them where it can. Its models and its widest permission mode are that machine's own. A persona does not go to another machine. A cluster whose login host already runs a piko of yours that connected to ACTIVATE by itself is listed once, by the cluster's name, and a session there starts in that piko. A chat that started on the cluster before then and finds its session open in that piko moves to it.
- **Open in another piko:** piko lets one process run a session at a time. Where another piko has the chat's session open on a host the Studio cannot move the chat to, a note above the message box says so, with the commands to run in a terminal on that host: `pw code daemon status` names it and its pid, and `pw code daemon stop` closes it when no turn of yours is running there. The session stays saved, and the chat goes on from your next message. The Studio does not stop anything there for you.
- **Model:** pick one under the message box. A new chat offers piko's models, starting with the one you chose last, else the one set under **Settings**, **External access**, **piko model**. If there is only one, the chat uses it. If it says "Choose a model to start", choose one with **Select a model** in the message box; its **Choose a model** button opens that list. Models under **Claude Code on** a machine run on its own Claude Code sign-in. If the model piko is set to use is not enabled for you, the chat moves to one that is and says so. A chat the Studio's assistant answered, opened again, goes on with the model of its last reply; where that model is not offered now (your endpoint's address changed, or the model was taken down), one quiet line says so and names the model in the box it goes on with, until you pick a model or the next reply comes. Where the list of models cannot be read for now (your endpoint or the gateway does not answer, or an inference session is not answering), the chat keeps its model: the picker shows it as **not answering now**, a message to it is still sent, and if no answer comes the error names the model, with **Retry**. A model the Studio has not listed since it started cannot be kept that way: the line then says it is not answering now and names the model the chat goes on with. Where a provider refuses the Studio's test request, its models show **[unavailable]** or **[locked]** in the picker until it answers again; a chat on one keeps it.
- **Permission mode:** beside the effort, before the first message, choose what the agent may do: **Read only**, **Plan**, **Accept edits**, **Auto** or **Bypass permissions**. A new chat starts at **Auto**, or at the widest mode below it the machine takes, such as **Accept edits** where its ceiling is accept-edits. Where an administrator chose a mode under **Settings**, **External access**, **piko permissions**, a new chat starts there instead, still within the machine's ceiling. It never starts at **Bypass permissions**; pick it yourself where the machine allows it. The list offers only the modes the chosen machine's piko takes, up to its remote permission ceiling, which `pw code daemon status` names; **Plan** shows unavailable, with why, where the machine rules it out. Once the chat has a session, the picker in its message box changes the mode of the running session, as piko allows.
- **Images:** paste one, drop it on the chat or add it with **+**, and piko's model sees it; a large picture is scaled down to fit. A message with a picture shows in the chat as you send it, and the line over the message box says **Uploading the image** until the picture is there and the message has gone to piko. Where the picture does not upload, the message is not sent: its words and picture are back in the box, with a line that says why. Files attached to the first message go too: a picture as a picture, any other file by its place in the library. Click a picture in the chat to see it larger.
- **Tokens:** the status panel's **Tokens** card shows what the session has used, as piko in a terminal counts it: the context in use against the model's window, and the input and output tokens of the session, its main conversation and each subagent. It updates as each reply is written. A session that ran before the Studio opened shows its totals at once, and its context at once where piko on its machine reports it, else after its next reply. piko does not report cache reads and writes, so the card has none. On a phone, the chip after the folder over the message box opens the same counts. A session on the Code page shows them too.
- **Approvals:** when piko asks to run a command, a bar over the message box shows it with **Allow** and **Deny**. A plan shows with **Approve** and **Reject**; what you type under it goes back with **Reject**. Hidden characters in it show as marks, and the bar counts them. You can also answer in piko on the web, and the bar leaves when either answers. Escape interrupts the turn. A turn runs on when the page reloads.
- **While it works:** a message you send steers the turn. It waits over the message box with **reaches the agent after its current step**, and **Send now** there has piko read it at once, as Ctrl+Enter does in piko in a terminal: a reply being written is cut short and asked again with your message, a running shell command or subagent moves to the background, and any other step finishes first. **Edit** takes it back until piko reads it. Where piko on the machine is too old for Send now, pressing it says so, and it is not offered there again until the page reloads; the message is read after the current step all the same. One sent while a new chat's session is being made waits until the session is there. Each message a turn read is kept in the chat after the turn's first one and before its reply, so a chat saved to a library, exported, searched or continued with the Studio's assistant has it; a chat from v1.236 or before gets them when it is opened. **/accounts** opens the AI accounts piko can use on that machine, with their usage, where you can switch.
- **Stopped before piko's first word:** the message stays in the chat once, with **Stopped.** under it, in every window that has the chat open and when you open the chat again. It does not come back into the message box; send it again to have piko answer it. A message with a picture or a long paste, or one in a session not opened from a chat, comes back into the box as before; one the chat did not keep that way comes back once the chat has been checked, within a few seconds.
- **Not sent:** a message that did not reach piko, and that you sent others after, shows over the message box in the open chat, without opening it again, with its words, the names of its files, and **Not sent. Retry sends it at the end of this session.** **Retry** sends it to the session after a turn that is running, and it goes from the list: words alone go as the message box sends them, and a message with files goes the way the chat sends one, with its files. **Dismiss** puts it away without sending it. The chat keeps that, so it stays away in every browser, and the message stays in the chat's history.
- **piko ended mid-reply:** where piko stopped during a reply (it was stopped or upgraded, or the computer restarted), the chat no longer shows the reply as still being written: it shows what piko kept of the turn. Where piko kept nothing of your message, it shows on the **Not sent** card, with why the reply did not finish. Where piko kept the message, a line over the message box says why the reply did not finish, with **Retry**, which sends the message again once; the line goes once another message follows. A message you sent during that reply that piko never kept (one it took to steer the reply, or one waiting for the reply to finish) shows on its own **Not sent** card after that turn, also where you had left the chat or closed the page meanwhile; it shows once you open the chat again if piko could not be asked as the reply ended. **Retry** sends its words at the end of the session; where the message had a picture, the card says the Studio did not keep it and that **Retry** sends the words without it. A message that waited behind a first message that failed shows on a **Not sent** card too, and that message's **Retry** does not take it along.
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

## piko on your computer

On a Studio of your own, run as your own account, the Studio can install piko for you. It is not offered on a Studio people sign in to, nor where an administrator turned it off.

- **Install.** Choose **piko** at the top right of a chat, or **Use piko** in **Getting started**, and press **Install**. The Studio downloads pw, which carries piko, from your ACTIVATE platform, and checks it against the platform's signed list before it runs anything. It goes in `~/.local/bin`, with piko beside it. **Also use piko in a terminal** adds one line to your shell's start file; without the tick, nothing of your shell is changed. Nothing is installed until you press. If the platform cannot be reached, the dialog says so with the name it tried, such as "activate.parallel.works could not be reached. Check the connection.", with what the network said under **Details**, and **Try again** looks again.
- **Use with your endpoint.** Without an ACTIVATE sign-in, **Install and use my endpoint** gives piko the model endpoint the Studio already uses. piko then sends those chats to that endpoint and nowhere else. With an ACTIVATE sign-in, piko answers with ACTIVATE's models; a chat on the endpoint the Studio gave piko still goes only to that endpoint.
- **Update.** **Settings**, **piko** names a newer pw when there is one. **Update** never cuts a reply short: while one runs, it offers to wait for it.
- **Remove.** **Remove piko**, in the same place, takes away the pw the Studio installed, the piko beside it and the line it added to your shell's start file, if it added one. Your sessions stay saved, and the page says what it took until piko is installed again. Before you remove it, the dialog says that reaching clusters and signing in to ACTIVATE stop working here only where this Studio is signed in to ACTIVATE or has a cluster through that pw. Once piko is not installed, **Settings**, **piko** says what it answers with once it is: with an ACTIVATE sign-in, ACTIVATE's models or an endpoint you give it; without one, an endpoint you give it, or ACTIVATE's models after you sign in under **Settings**, **Accounts**.
- **After piko is gone.** A piko chat on this computer whose piko no longer answers, after **Remove piko** or after pw was deleted outside the Studio, says in one line that piko is not on this computer any more, with **Install piko** where the Studio can install it. A piko that still answers, such as one started from a terminal with a pw the Studio does not find, goes on as before. A chat open as piko goes shows that line as soon as the Studio learns it, without your leaving the window, a chat on your ACTIVATE account as well as one on your own endpoint: the first message you send after pw went is refused with that line and **Install piko**, and with no note on the Studio's tools. A message piko never got stays in the box as you sent it. Pictures that went with it, or were waiting in the box, are shown under the line, kept to go with the message, and are back in the box once piko is installed: send it again then, and piko gets it once, with its pictures. A picture taken out with its **×** under the line is not kept. The chat does not try to reconnect, and what you type stays in the box; sending checks once more whether piko answers. Once piko is installed again, the same chat goes on, with no restart of the Studio; when the install dialog closes, the chat's box has the focus again, so Enter sends what is in it. To go on without piko, choose **Studio** in the chat's menu at the top right: the Studio answers that chat from your next message. On Windows, where pw is in its folder but this Studio does not run it yet, the line offers **Choose it in Settings** in place of **Install piko**. Where pw is found but will not start, the line stays, alone, until pw changes, you send, or you open the chat again. Where an administrator turned the offer off, the line has no **Install piko**, and the menu still offers **Studio**.
- **In a terminal.** piko in a terminal can also read web pages without asking. In the Studio, a chat on your endpoint cannot; commands it runs still ask first, except in the Auto and Bypass modes.

On Windows, where pw is not on this computer, the step is **Install pw yourself**: it gives one Windows PowerShell command to paste. Where your ACTIVATE platform has pw v8.6.0 or newer, the command runs the platform's own installer for Windows (`irm https://<platform>/cli/install.ps1 | iex`). On an older platform it downloads pw from the platform, keeps it only where it matches the platform's signed list, and adds its folder to your own Path. piko on Windows needs bash, which comes with Git for Windows. Then sign in with ACTIVATE.

## Search

One box searches four ways, and each result says how it was found: **name** (any part of a file's name), **folder** (its folder has the search in its name), **words** (whole words inside files: PDFs, office documents, notes, code, and text in images), and **meaning** (passages that say the same thing in other words). Hover the label to see every way a result was found. **How search works**, under the results, explains each kind.

- **Searching**, above the box, picks the libraries: tick any of them, or **All libraries**. Each result says which library it is in when more than one is ticked.
- **Refine** splits the box in two. **Name or path** takes words and patterns, such as `*.docx`, with OR and -word. **Text or meaning** takes words inside files in full-text syntax (`AND`, `OR`, `NOT`, `"phrase"`, `prefix*`). **Search text and meaning only in files whose name or path matches** lists only files that match both.
- Use "quotes" for a phrase, OR between alternatives, -word to leave a word out, and word* for words that start the same way. A search with quotes, a short word, or a code such as ABC-12 matches words only.
- Results found more than one way come first, then the best of each kind. Label chips under the box narrow them.
- Tick results to label them together, or press **Transfer…** to copy or move them.
- **Export CSV** saves the results listed (with **Load more** for up to 1,000), and **Copy** puts them on the clipboard for a spreadsheet. The address carries the search, so it can be bookmarked.
- **GUFI commands**, under the results, shows the commands that found them, ready to copy and run, with their time, exit status and **Error output**. Error output leaves out the expected "no such table" lines for the text or vector tables, from folders without text or vectors.

When a search leaves a library out, or searches it only in part, a line above the results names it and says why, such as that its text is not read yet, it did not answer within the time limit, or it could not be reached over ssh. Its name opens the library's card in Settings. Each library's search has a time limit, 20 seconds by default; **Settings**, **Indexing**, **Sync and search** sets 10 seconds to an hour, or **No limit**. **Stop**, beside **Search**, ends one that is running. While a search runs after one that found nothing, the results say **Searching…** until it answers.

### How deep a library is searched

A library's **index depth** is how far its index goes, each stop adding to the one before and taking longer: **Names**; **Text** (the words inside files); **Text + OCR** (text in images and scanned pages); **Meaning on documents** (search by meaning over the first few passages of documents and images); **Meaning on all files**, about three times the indexing time; and **Meaning on whole files**, every passage of every file rather than the first twelve. Indexing whole files can take much longer. If you have many long files, use **Meaning on all files** unless you need to search beyond the first twelve passages. Libraries Studio builds start at Meaning on documents. Change it in **Settings**, **Indexing**, **Libraries**, in each card.

Search by name works first, then text, then meaning in the background; the line above the results says when meaning is still being computed. Should a folder's meaning fail to save (a full disk, say), the folder is left out of search by meaning, with the error in that sync's log, until a file in it changes or the library is rebuilt. A library built on this computer takes a new depth at once. One on a remote computer offers **Rebuild now** or **Later**, and keeps answering from its current index until then. Where a rebuild says **Ready; some files were not read**, its card names the reason and **Rebuild** reads only those.

# Organize and analyze

## Labels

Labels organize files without moving them. Label a folder and everything in it carries the label, including files added later. Apply labels from the tree, the viewer, search results<!-- ai -->, or by asking the assistant<!-- /ai -->; filter by them in Search, Query<!-- ai --> and the chat's Scope<!-- /ai -->.

- With several items selected, the Labels panel lists a label only some of them carry under **On some of these items**: click it to add it to the rest, or its X to remove it. The tag button at the top of the tree shows or hides each item's own labels.
- In the main library on this computer, labels are saved on the files; elsewhere, including read-only folders, Studio keeps them itself and never changes the files. They are removed with the library. The Labels panel says which.
- <!-- ai -->**Suggest labels…**, on a folder's right-click menu, asks the model to propose labels for the files under it that have none. Nothing is saved until you accept.<!-- /ai -->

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
- **Desktops** are drawn by the Studio. Click in one to type. The bar above it has **Fit**, **Scale** or **Actual size**, the picture quality, **Clipboard**, **Ctrl+Alt+Del** and **Logs**; **Pan** moves around a desktop larger than its view. Under **Clipboard**, **Send what this computer copied** needs the browser's leave to read it, which it gives only at an https address or on your own computer; elsewhere paste the text into the box there and press **Send**. A dropped connection is tried again by itself.
- Without ACTIVATE, run workflow YAML files of your own with [Meridian](https://github.com/parallelworks/meridian), the open-source workflow engine.

## Agents

Ask the assistant to delegate a piece of work, such as "delegate the Q3 pump test summary to the reviewer". It starts a piko session in a new folder under `agents/<instructions>/`, or the folder you name, with the instructions you chose in that folder's `AGENTS.md` and a goal it works toward until it is met. The session is on the **Code** page, marked delegated, with a **Delegated** filter. When it finishes, the Studio indexes what it wrote, and the assistant gives you a link and can say how it is going. It reads the library and writes in its folder without asking; a shell command beyond listing its folder waits for you. Delegation is turned on under **Settings**, **External access**.

You can also ask the assistant to run a piko agent on one of your clusters ("start an agent on my cluster in ~/project to fix the failing tests, and keep going until they pass"). It starts there with your key and its goal; ask how it is doing, give it direction, or pause, resume or clear its goal. `pw code attach <cluster>/<session>` opens it in a terminal. When it runs where your library is, what it writes is indexed and linked when it finishes. To pick up a session you have, name it or say what it was about.

The **Agents** page has three tabs:

- **Earlier tasks**: tasks of the earlier engine, kept to read, with their results under `tasks/`. Work you delegate now is on the Code page.
- **Fleet**: standing agents that wake on a schedule or when something changes, each a piko session working in `agents/fleet/<name>`. What an agent asks is named above the list, with **Approve** and **Deny**; its detail has its conversation, **Wake now**, **Pause**, **Retire**, and its session on the Code page. They run as the account this computer's piko is signed in to, so they need a Studio of one with ACTIVATE; on a Studio where people sign in, none run. Without ACTIVATE, **Fleet** shows only where there are agents already, to read or retire.
- **Instructions and skills**: write how agents should work once, and **Apply to a folder** puts it in that folder's `AGENTS.md` (or `.agents/skills` for a skill). Pick a library you may write, then a folder. The list below shows where each is applied, with **take off**. piko uses a folder's skills once you have opened that folder in piko and approved it. Where the Studio cannot read its record of the folders it wrote in people's own libraries (`agents-md/space-folders.json`), applying or taking off in My library is refused before anything is written there, and **Notices** tells administrators.

## Code

Code shows your piko sessions as piko on the web does. It is in the menu once you sign in with ACTIVATE under **Settings**, **Accounts**, and can be shown or hidden in Setup's **Sidebar**. It lists your sessions on the platform's machines, with your own sign-in or key and never the Studio's account. Its entry in the menu counts the sessions waiting on you, which **Notices** lists too. On a Studio of one with the pw CLI signed in, it lists this computer's own sessions.

### The list

Sessions are grouped: what needs you, pinned, your own groups, then active and inactive, and archived last. Each row has its state, its machine, its pull requests, and **in a chat** (a link that opens that chat) or **delegated** where the Studio uses it. **Delegated** shows only delegated work. A row's **⋯** menu has **Open**, **Continue in Assistant**, **Open in ACTIVATE**, **Rename**, **Pin**, **Fork**, **Stop**, **Archive** or **Restore**, **Move to group**, **Leave worktree** and **Delete**. Archiving or deleting a session in a worktree asks what to do with the worktree. **New session**, **Open in ACTIVATE** and **How sessions appear** are at the right of the header. To list a session you run in a terminal, run `/rc` in it, or start it with `pw code --remote`.

### Start a session

Choose the machine (the Studio's own, marked **(this Studio)**, is first and is the default until you pick another), the folder (type a path, Tab opens a folder, Enter uses it), the permission mode, the model and the effort, then describe the task. The first message may have images and may start with `/goal` or `/plan`. While it starts you can open other sessions; if it does not start, your message is back in its box with the reason. On the Studio's own machine a session always has the Studio's tools; on another machine, where piko there has them, which a mark beside the machine shows. Below, what waits on you is answered in place.

### Continue in Assistant

**Continue in Assistant** carries a session on in a chat, which shows its whole transcript and each turn live as it runs, whoever started it. A session on another machine stays there; your messages, answers and **Stop** go to it through ACTIVATE as you, and it takes at most what its machine allows from ACTIVATE. On a Studio where people sign in only you see such a chat, even where chats are shared with everyone, since it holds your session's turns. The chat asks first and says where it runs. The chat and the session have one name, and the last rename wins.

- **/** lists the session's commands, with what each takes after its name (`/clear` starts a new session in the same folder). **!** runs a shell command on its machine. **+** or a paste adds an image. **Ctrl+B** moves a shell command it waits on to the background. Tasks, goal, subagents and pull requests sit over the message box. The session's terminal button gives the command that picks it up in a terminal.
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
- **Where the Studio keeps your choices:** which machines have the tools and where you said not to add them are kept in `studio-tools-machines.json` in the Studio's data folder. Where the Studio cannot read it (its permissions, another owner, a disk error, or a file that is not JSON), the tools are added on no machine, a session started there says why, and **Add**, **Remove** and a choice are refused, so nothing is written over it; **Notices** tells administrators which file and why. It is read again at the next try.
- **An account several people share:** where several people log in to a machine as the same Linux account, they share that account's piko, its entry and the Studio's connection to it, so a session of anyone's there can use the tools of whoever set them up last. Set them up only on an account that is yours.

## Terminal

The terminal is a panel pulled up from the bottom of whatever page you are on, not a page of its own. Open it with the terminal icon at the top of the navigation, beside the Studio's mark, or press Ctrl and the backquote key from anywhere, and it stays open as you move between pages. Drag its top edge to make it taller or shorter.

The toolbar works as ACTIVATE's does: **+** opens a shell, the chevron beside it picks where one runs, **split** puts a second shell beside the first, **…** holds the terminal actions (split, unsplit, clear, close), **maximize** fills the window with the terminal, and **close** ends its shells after asking if one is still running. A double-click on the toolbar also maximizes it. Each tab holds its shells and a tab's **×** ends them.

Pick a target: **This computer** (PowerShell on Windows), **Your workspace** (your ACTIVATE workspace, reached with your ACTIVATE sign-in), a library, a host the Studio already reaches over ssh, or a cluster over `pw ssh`. A workspace that is off is started first, and the shell says so while it waits. A library opens a shell in its folder, on the machine that holds it; a library on this computer is offered only where **This computer** is. Only clusters that are up are offered; one that is stopped or still being made waits until it answers. A cluster login uses your own ACTIVATE credential, never the Studio's, so on a Studio several people use you act as yourself there. Plain ssh logs in with the Studio user's own keys and cannot separate people, so it is offered only with sign-in off. Only sites the Studio already has are offered; if a connection still fails, the shell shows ssh's own message.

With sign-in on, **+** opens a shell on your own ACTIVATE workspace, with your own credential; it needs your ACTIVATE sign-in under **Settings**, **Accounts**. The Studio asks for your workspace to start as its page loads, as ACTIVATE does when you sign in, so it is usually up by the time you open a shell. **This computer**, ssh hosts and libraries on either are not offered then: those shells would run as the Studio's own account, which no person may borrow. Clusters and libraries on them are. The shell on this computer does not inherit the Studio's secret-named environment variables, such as its `PW_API_KEY`.

# More

## Getting around

The address bar follows what you are looking at, so back and forward work.

- **Notices**, the bell in the navigation, lists what needs you across the Studio: chats and sessions waiting on you or with a reply you have not seen, delegated work that ended (for people with ACTIVATE), transfers that failed in the last day, libraries whose index could not be built, folders shared with you, and files the Studio keeps that it could not read. A shared folder's notice says who shared it, on which machine and whether you may write in it. Each opens where it is dealt with, and **Dismiss** takes one off until something else happens there. Assistant, Code and Agents in the menu count from the same list, amber where something waits on you and blue where there is only something to read. Where people sign in, each person sees only their own. A file the Studio could not read is shown to administrators with the file's full path, why, and what to do, and goes by itself once the file reads again (looked at again every few seconds while the page is open); dismissed, it is told again if the file goes bad again after it was put right. A library built here that waits for one of its files is listed by the library's name, and a file all indexes read is listed once. What you dismissed and saw is kept in a file of your own; where the Studio cannot read it, the list still shows, **Dismiss** says so, and nothing is saved over it. For the chats file and the settings file the others see one sentence without the file's name; the lists of what people add and choose are shown to administrators only, and so are the files that say what is indexed, the choice of which of this computer's ACTIVATE sign-ins the Studio uses, the secret saved keys are sealed with, and the files that keep people signed in, each with what holds until it reads again: nothing indexed, no ACTIVATE sign-in of this computer used, no saved key opened or saved, or sign-ins kept only until the Studio stops. The files of what is indexed, and each library's own, are looked at as the Studio starts, so their notice does not wait for the first sync. A library's own file is listed by the name the library is shown by now, a person's file of notices as one person's record of notices, and the file of delegations as the record of delegations. The secret saved keys are sealed with is kept as it is when it is empty or damaged; removing it makes a new one, and the keys saved before then have to be entered again. The notice of the sign-in files goes only once the Studio restarts with them readable. A copy the Studio kept of a file in the `unread` folder of its data folder is listed for administrators too, read from that folder, so it is there after a restart: the full paths of the file and of the copy, what is out of use since, and how to bring it back (repair the copy, stop the Studio, put it back and start the Studio; this drops what was saved to the file since). It goes once the copy is removed, or with **Dismiss**; a later copy is a new notice. Where a person's own list of libraries cannot be read, or was kept as a copy, that person is told in one sentence that some of their libraries may be missing and that an administrator can bring them back.
- **Search**, in the navigation, or Ctrl+K (⌘K on a Mac), opens Search from anywhere.
- In the desktop app, Ctrl+= and Ctrl+- (⌘= and ⌘- on a Mac) make everything larger or smaller, and Ctrl+0 returns to actual size. In a browser, its own zoom does this.
- The pages are under **Knowledge** and **Run**; click a group's name to fold it away. On a window 760 pixels wide or narrower, as on a phone, the navigation is a bar along the bottom, and in the Library the tree fills the page until you open a file.
- **Install app**, in the navigation, installs Studio as a desktop app in its own window, with Studio's icon or the one this Studio was given. An app installed before the icon changed keeps the old one: in Chrome, open it, click **App update available** in its title bar, then **Review app update** and **Update**. In another browser, or if it was added from Safari, remove the app and install it again. An installed app has no address bar, so its sidebar has **Reload**, under **Dark mode**, and on a phone it is in **More**. Reload keeps you on the page you were on and picks up a newer version of the Studio if one was deployed. The Studio, and an installed app, opens in your theme from its first frame: the one you chose with **Dark mode**, else your device's when it is set to dark, else the Studio's default.
- The bottom of the navigation shows who you are signed in as, whether the models are reachable, the index's file count for the library selected, and when the background sync last ran, with **Sync now** for those who may change the main library. Before the main library's first build it says **Not indexed yet**, with no **Sync now**, since a sync has nothing to bring up to date; its tooltip says where the index is built. Click any of them for details.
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

Where the Studio cannot read its settings file (its permissions, another owner, a disk error, or a file that is not JSON), it never saves over it: a change says so and names the file, and Settings and **Notices** tell its administrators which file and why. On a Studio with sign-in where the file has not been read since the Studio started, **Notices** tells the others in one sentence that some features may be off until an administrator puts it right; where it went bad after a read, the settings read before stay in use and only administrators are told. On a Studio with sign-in, until the file can be read, what an administrator may have closed is closed: AI features and the tools, the terminal, full query exports, the grounded model's endpoint, the voice and URSA previews, delegation, MCP access, coding-agent accounts and shared chat history are off, only administrators add and change files in the shared library, and updates are neither looked for nor installed by themselves. Once the file reads again, Save settings on a form loaded before then saves nothing and loads the form again from the file, so make the change again. A file that goes bad while the Studio runs leaves the settings read before in use. On a Studio of one, an empty settings file counts as none.

The same holds for the other files the Studio keeps of what people add and choose: the libraries added in Settings, each person's libraries and bucket libraries, the names given to libraries, labels, saved queries, saved model keys, the record of delegations and the folders shared from a library. Where the Studio cannot read one, a change to it says so and names the file for an administrator (renaming or sharing a library of your own too), **Notices** tells administrators which file and why, and nothing is saved over it until it can be read. A file that is not JSON is left as it is while it is only read, and counts there as empty, or as it last read; when something is saved to it, it is first kept in the `unread` folder of the Studio's data folder, open to the Studio's account alone, and a new one is written; **Notices** then tells administrators where the copy is, what is out of use since and how to bring it back. A file that reads again by then is not written over: the change is refused, so it can be made again with what the file holds. The record of shares is kept where it is instead, and while it cannot be read nothing is shared, taken back, moved or removed that it would have to record. A saved model key removed while the file of saved keys cannot be read is no longer used, and the Studio says that it is still in that file and must be removed again once the file can be read. The Studio's smaller records work the same way: the steers you gave piko that it has not shown landing, the model each person chose last for piko, the library each chat writes to, the documents made from others, and the calls waiting for your approval. Where one cannot be read, what changes meanwhile is kept until the Studio stops, nothing is written over the file, and it joins the file once that reads; a call held in the file cannot be approved until then, so none runs twice. **Notices** tells administrators which file and why. Saving a setting in the launcher's `studio.env` keeps its comments and other lines as they are.

## Signing in

A Studio may ask you to sign in with your organization's account, and then takes you to the page you were on. Your name at the bottom of the navigation shows what the sign-in says, with **Sign out**, which ends your session here and not your organization's. Inside ACTIVATE's session view, **Sign in** opens a new tab; keep using Studio there.

Signing in tells Studio who you are. It does not let Studio act for you on the platform: that takes your own **Sign in with ACTIVATE** under **Settings**, **Accounts**.

When a change goes through ACTIVATE's session view and the Studio takes too long to answer, the page says the Studio did not answer in time and the change may have been made, and reads the folder again. A delete that went anyway is done: **Delete** again closes the dialog.

## Accounts

**Settings**, **Accounts** holds the accounts Studio uses for you. A Studio of one works without any: libraries on this computer, remote computers over ssh, and chat with a model of your own. On a Studio people sign in to, browsing and searching the main library need none. Where its administrator requires everyone to use an account of their own, sign in with ACTIVATE first; its row starts open. Click a row to open or close it.

- **OpenAI-compatible endpoint**: models from any service that speaks the OpenAI API, such as a site's portal or Ollama on this computer. The base URL usually ends in `/v1`. **Advanced** is for portals that differ, such as the header the key goes in. **Test** checks the endpoint and whether the model calls tools, which search needs. An address on this computer is saved with no key where none is typed, and its key box then says no key is stored; where that server asks for one, Model access and the chat say so ("asks for a key, and none was sent"), and its key goes in the box before you save again. An address elsewhere needs its key before **Save and use**. It covers models only, never the platform. **Anthropic Messages API** is for Anthropic's API (the Anthropic preset, `https://api.anthropic.com/v1`, where it turns on by itself) or a proxy that speaks it: the Studio then talks to it in Anthropic's own format, so prompts are cached between turns and the model's thinking is kept through its tool calls. Off, the endpoint is sent OpenAI chat completions. The setup wizard has the same switch. A Studio started with `OPENAI_BASE_URL` and `OPENAI_API_KEY` for a service that is not an ACTIVATE platform shows that endpoint here as **In the Studio's environment**: its key is a model key, so ACTIVATE stays **Not signed in**.
- **ACTIVATE**: turns on piko and the Code page, libraries on ACTIVATE systems, workflows, desktops, the assistant's platform tools and models. **What it turns on in this Studio** lists each with its state; a part that has no sign-in says **Sign in to use** there, and **Sign in with ACTIVATE to use this** on its own page. The Code page and the choice of piko show once you sign in.
- **Claude Code accounts**: the accounts piko signs in with where it runs for you here, with how much of each one's limits is used. They are on for a Studio of your own; where people sign in, or ACTIVATE deployed the Studio, they are off unless you already had some, here or on another of your machines, and the administrator chooses under **Settings**, **External access**, **Claude Code accounts**.

For ACTIVATE, choose how you sign in:

- **Sign in with ACTIVATE** (a Studio several people use): a code to approve on the platform. Studio keeps it for you alone and renews it until **Sign out**. If the platform stops accepting it, or it cannot be renewed, **ACTIVATE** says **Sign in again**, and so does each page that needs it; click **Sign in again** and approve a new code.
- **pw CLI on this computer** (a Studio of one): the platforms the pw CLI is signed in to; **Use** picks one, and **Follow the pw CLI's current context** follows it. **Stop using the pw CLI** makes Studio read none of this computer's ACTIVATE sign-ins and never signs the CLI out; **Use it again** turns it back on. Where the Studio cannot read that choice, it uses none of them until it can, and **Notices** tells administrators which file and why.
- **ACTIVATE API key**: a token or key from your account, for models and the platform. The host is the platform's own, such as `platform.example.com`; an address with a path is an endpoint, and **Use as an endpoint** moves it there.

On a Studio several people use, every ACTIVATE part runs as you, so workflows never run under someone else's account. Without a sign-in no part runs; only models set by the administrator for everyone are shared, shown as **From the administrator's endpoint**. **Subscriptions through ACTIVATE** connects a ChatGPT plan or GitHub Copilot.

Where the Studio was started with a credential that acts for you, ACTIVATE refuses that credential two things: connecting a ChatGPT plan, and, where a cluster's agent holds it for you, a desktop on your ACTIVATE workspace. The Studio then uses your own sign-in where it has one: on a Studio of one, it asks once more with the pw CLI's sign-in to the same platform, and only where that is you, in the same organization; on a Studio several people use, your **Sign in with ACTIVATE** comes before the credential it was started with. Where a sign-in under **Settings**, **Accounts** would then be used, the page says **Sign in yourself for this, under Settings, Accounts**, with **Open Accounts**; where it would not, it says to do it in ACTIVATE in your browser, with no button.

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

**Settings**, **General**, **Updates** also has **Roll back**, **Check for updates automatically**, and **Install updates automatically when idle**. **Roll back** downloads the earlier version again, so it needs the network: where it cannot download it, it says so beside the button, nothing is changed, and you can press it again later. Before every change of version Studio saves your settings, conversations and credentials, and puts them back if an older version cannot read them. A version before v1.236.1 does not know piko's endpoint. Rolled back to one, piko chats on your own endpoint lose their piko session there, and their pictures and messages not sent may not show. From the next update on, chats you did not write in there are as they were, and one the Studio answered there goes back to piko when you choose piko in its menu. **Channel** is **Stable** or **Preview**, which gets new versions first. If a new version fails to start three times, the app puts the earlier one back.

A window left open while the Studio is updated, or while it cannot be reached, keeps working. A part of the page that loads the first time it is used, such as a viewer, a form or the folder picker, waits while the Studio cannot be reached and loads once it answers. Where it cannot come, because the Studio was updated since the window was opened or because the browser keeps a download that failed until the page reloads, that part says so with **Reload**, a line above the page says it too, and the rest of the page stays, with the message box and what you typed in it. A reply whose formatting cannot load shows as written. Should the page itself stop working, it says so with **Reload** rather than going blank; words typed in a chat's message box are kept over the reload, other changes not yet saved are not.

To remove the macOS app, choose **Uninstall ACTIVATE Studio…** in its app menu; on Windows, uninstall it from **Settings**, **Apps**, **Installed apps**. Neither removes your documents.

## The index

Studio is built on GUFI, the Grand Unified File Index from Los Alamos National Laboratory: a tree of small databases, one per folder, holding each file's details, its text, and search vectors. Access follows the file system's permissions, and a change re-indexes only the folder it touched.

A build runs in four phases, each with its count: **names**, **documents** (PDFs and Office files converted to text), **text** (images, other formats and full-text tables) and **meaning**. The index line at the bottom of the navigation, Settings and Stats show its progress; click the line for **Stop** and **View log**. Text and vectors are kept between builds, so an update redoes only what changed. A cut-off build is taken up at the next start.

Studio uses GUFI 0.8.1. An index built by an earlier version keeps working. One from GUFI 0.7.0 or earlier with rolled-up folders lists some files more than once, so its library says to rebuild it.

On macOS, a folder in Desktop, Documents or Downloads, in iCloud Drive, or on a removable or network volume can be read only once macOS allows it, in **System Settings**, **Privacy & Security**, **Files and Folders** (or Full Disk Access). Until then Studio indexes the rest and names what it could not read.

**Settings**, **Indexing**, **Building** has the threads, how documents are read, and **What this computer can read**, with the command that installs each reader this computer lacks. Its **Memory limit** is the most memory the Studio and everything it starts may hold, as a share (`50%`) or an amount (`6G`), or `off`. It applies at once, and an empty field goes back to the deployment's. Under it the field shows what the Studio holds now and what was last stopped to stay within it; on Linux, indexing slows or pauses first, then other work stops. Only an administrator can change it, and a deployment can lock it. **Storage and logs** says where the index is and has **Log GUFI commands**. Where the Studio's own data is under home on a cloud cluster, which can lose it, it gives the steps to move it to shared storage. A format Studio does not read can be given a reader of your own, listed in `extractors.json`; CUSTOMIZATION.md has the details.

With **Who can open it** set to **Only people the folder permissions allow** (on the shared library's card, above), the index is built so that each of its folders opens to the same accounts and groups as the library's own, and each sync keeps it so: people who read the index with GUFI from their own accounts see what they may open. It needs Linux.

**Settings**, **Indexing**, **Building**, **What is left out** has two lists for every index Studio builds on this computer. A folder with a listed name is not indexed at all. By default that is `.git`, `node_modules`, `.venv`, `venv`, `__pycache__`, `dist`, `build`, `.cache`, `.pytest_cache`, `screenshots`, `.ipynb_checkpoints`, `.claude` and `.github`, and the folders file servers keep snapshots in: `.snapshot`, `~snapshot`, `.zfs`, `.snapshots` and `#snapshot`, each a copy of the files around it. A file of a listed type, such as `.iso` or `.vmdk`, keeps its name in the index, but its text and meaning are not read, so it costs no reading time. A library's card shows what it leaves out under **Left out**: **Change…** gives it lists of its own, and **Use the lists for all libraries** goes back. The Add a library forms that build here take more to leave out. A change applies at the next sync: folders newly left out are taken out of the index, and text is read or dropped for a file type. A folder no longer left out comes back at the next sync, dot folders too. The lists do not apply to an index connected as it is, or one built on another system. Each is a plain text file, one name a line: `skip-dirs.txt` and `skip-types.txt` beside Studio's settings, and a library's own in its folder; CUSTOMIZATION.md has the details. If one of them, or another of Studio's files that say what is indexed (its indexing settings, the depth an index was built at, which folder it is of, or the embedding endpoint), is there but Studio's account cannot read it, nothing is indexed until it can: **Building**, and **Notices** for administrators, say which file and why, the footer says **Sync failed**, and **Change…** is not offered, so the file is not written over with the defaults.

A library built on this computer has **View log** on its card: its own lines of the index log, from its recent builds and syncs. **Copy the log** copies them. **Copy for support…** shows one block to read before you copy it into an email: Studio's version and this computer's system, what the library is and how it is built, what it leaves out, how its last build went, and its log lines. It has no keys, tokens or passwords.

**Settings**, **Feature previews**, **GUFI common external database schema** writes each library's text in the schema GUFI's own tools read, so `gufi_query` and `gufi_vt` can search it. It is a preview and off by default: a library is converted after its next index update, or with **Write now**, and stays converted if you turn it off again. Once converted, a library keeps its text and vectors only in the new format: the Studio's own copies in its index are removed after the new files are read back, and each later update writes only the folders it changed. A library's first conversion removes them a few folders at a time, each index file written again beside itself and put in its place, so it takes a fraction of the time it took; an index file that is a link, or whose permissions or owner cannot be given to a new file, is changed in place, as before. Two writes of one library never run at once: a second one, from another Studio or `studio-remote` on the same index, stops and says which process holds it, and a write that cannot take the index's lock stops and says why (on a file system that takes no locks at all it goes on, and says so; EXTDB-PREVIEW.md has what NFS and Lustre mount options mean for it); an index file another program is writing meanwhile is left as it is and is written by the library's next write. Search by words and by meaning, passage previews, the meaning map and the Query page read the new format. If this computer's GUFI cannot read it back, the library keeps both copies and Feature previews says why. Each library's vectors for search by meaning are written with its text, so **Write now** on a large bucket library takes a while: its text is embedded then. A write stopped partway, by a restart or a crash, is finished by the next one, even when no file changed, which keeps the new-format files the stopped one finished where it proves each whole and as it would write it now; the library's row then says **Writing stopped partway. Press Write now to finish it.** Where the write may still be running in another process or on another computer, the row says by which and since when, and offers **Write anyway** in place of **Write now**: two writes of one library at once can damage its index. the first write of each converted library after updating to this version puts all of its text into the new format's files again once, so it takes longer than the ones after it, and needs room on the disk for a second copy of the library's spread tree meanwhile (where there is not that room, it takes longer still). Search answers throughout. While it is on, the section shows where each library's files are, with copy buttons. Your libraries built on a cluster or another computer are listed too, with the system's name: **Write now** converts one there, as you, from what its index holds, and a build there with the preview on writes the new format. On this computer a write leaves the index files of every folder no index update touched as they are, so one changed by hand stays so until its folder is indexed again or the library is rebuilt. Such a library also keeps its text and vectors only in the new format; if that system's GUFI cannot read it, the library stays as it was and its Details card says why. A library converted by an earlier Studio, which kept both copies, is written in the new format alone when the Studio next starts, with the preview on or off. Files with very large inode numbers, as on a Samba share mounted on macOS, are written in the new format with the rest; a library whose earlier conversion kept their text in its index is written again once at start. Folders whose names hold %, ? or # are converted like any other. Going back to v1.235 or earlier (**Roll back**, or a move from Preview to Stable) is safe for a converted library: that version keeps it up to date in a file of its own, and this one takes what it read when it next starts. After going back, press **Rebuild** on a converted library before you change its embedding model; otherwise the files in folders not indexed since going back lose search by meaning. A site that writes its own databases with `index-extract` uses one version of it for every step: the `spread` of v1.235 and earlier skips the records a later `files` wrote, and says nothing. Where people sign in, only administrators see it. EXTDB-PREVIEW.md has what it writes, the commands for GUFI's tools, and the risks.

**Settings**, **Feature previews**, **Voice conversations** adds a **Voice** button to the chat's composer, beside send, so you can talk in a chat in place of typing. Press it in an open chat or a new one; your browser asks once for the microphone. What you say becomes your message in the chat, and the chat's assistant answers it as it answers a typed message, with the same model, tools, libraries and history. The answer shows in the chat, and the voice tells you the gist in a sentence or three: tables, code and links stay on screen, and a long answer ends with a note that the rest is in the chat. The voice acknowledges a request at once and keeps talking with you while the chat works on it, which can take minutes when the assistant runs tools. A bar above the composer shows whether the voice is listening, thinking or speaking, a level meter, what it heard and said, and the request it is working on in the chat. Talk over the voice and it stops to listen; **Stop talking** stops it too, and **Mute** holds your microphone. **End**, the **Voice** button again, or opening another chat ends voice and leaves an ordinary chat; a reply still being written finishes there, and the chat's stop button stops it. It needs a Speakrail voice service, set up as below. The service holds one conversation at a time. The Linux app's window cannot use a microphone yet, so on Linux open the Studio in a browser to talk with it; on a computer with no microphone the bar says none was found. Where people sign in, everyone who signs in gets the Voice button, since your words go into your own chat and are answered with your own access; what you say and the open chat's recent turns go to the voice service the administrator set up.

To set the voice service up on your own computer, in the Mac or Linux app or a Studio you run yourself, open **Settings**, **Feature previews** and press **Set up voice**. The Studio picks the voice models that fit, downloads them (about 15 GB, and on Linux up to 12 GB of container images), turns voice on, and starts the service; you can leave the page meanwhile, and **Cancel** keeps what came down so far. After that the service starts when you press **Voice**, which on Linux can take three or four minutes while the models load (the first time, about seven), and gives its memory back when nobody has talked for a while. **Stop** ends it now, **Update** brings the version a newer Studio expects, and **Remove** deletes it and turns voice off. It needs:

- Mac: Apple silicon, 16 GB of memory, and Apple's command line tools (`xcode-select --install`).
- Linux: an NVIDIA GPU with 12 GB of memory or more, 16 GB of computer memory, and Docker with the NVIDIA Container Toolkit.

Where your computer cannot run it, Feature previews says why. You can then use a Speakrail service elsewhere. On a Studio started from ACTIVATE, an administrator presses the same **Set up voice**: the Studio starts ACTIVATE's speakrail workflow on its own host, and Feature previews shows when the service runs, with **Stop**, **Start** and **Remove**. The first time, ACTIVATE may ask you to approve the workflow's access to your account variables. Where the deployment names who started the Studio, only they can do this. The service holds the host's GPU memory until it is stopped. If a service already runs on the host, switching the preview on is the only step. Where the Studio cannot read its record of the run, `voice-run.json` in its data folder, it cannot tell whether a run goes on: Feature previews says so, nothing is started, stopped or removed, and **Notices** tells administrators which file and why. An administrator makes it readable or repairs it; or, once sure on ACTIVATE that no run of the voice service goes on (an empty file holds nothing to repair), removes the file.

To use a voice service on another computer, set **Voice service address** to the service's ACTIVATE address (the https address its endpoint opens at): the Studio opens it with your ACTIVATE sign-in or API key, and there is no token to copy. With neither, the check and the voice bar offer **Connect ACTIVATE**, which shows a code to approve on ACTIVATE; then the check runs again, or press **Start again**. Such a service answers only the person who started it. For an https service that is not on ACTIVATE and asks for a token, store it under **Access token**; it is kept for that address and not shown again. **Check** says what the service took, or what is missing.

## Old text still to place

A name too long for the tree shows whole when the pointer rests on it or the arrow keys reach it. Drag the edge between the tree and the file to widen the tree, or double-click it to fit the widest name. Tab reaches the tree: the arrow keys move between rows and open and close folders, and Enter opens.

- **Edit**, in the viewer's header, changes a text file up to 1 MB in an editor with line numbers and colors for the file's kind (Markdown, JSON, YAML, Python, shell, Go, JavaScript, TypeScript, HTML, CSS, SQL, TOML, INI). On a Mac, Cmd for Ctrl: **Ctrl+S** saves and keeps editing, **Ctrl+F** or **Find** opens find and replace (Enter goes to the next match), **Ctrl+Z** undoes and **Ctrl+Shift+Z** redoes. **Wrap** turns line wrapping on or off; it starts on for Markdown and plain text. Leaving with unsaved changes asks first. A save never writes over a change made since you opened the file: the Studio offers **Keep theirs**, **Save mine as a copy**, **Overwrite** or **Keep editing**.

<!-- ai -->- **New piko chat here**, on a right-click of a folder, file or library, opens a new piko chat whose session works in that folder, as you, on the machine that holds it. On a file it uses the file's folder and puts a link to the file in the message. Nothing starts until you send, and the choice is for that chat alone. It shows to people with ACTIVATE. Where a chat cannot start there, it is greyed out and says why, such as a bucket, a folder you cannot write in, or a machine with no piko connected; it is never started elsewhere instead. Where piko stops answering, the menu says so within seconds of being opened again, and offers it again once it answers. **Add to chat** puts the file in the chat you have open as a link, or a folder's path, with the library's name.<!-- /ai -->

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

On a Studio people sign in to, each library's card under **Settings**, **Indexing**, **Libraries** has **Access**, which says who can open the library and who changes its files. The Library's picker says the same under each library's name. For the shared library its administrators choose **Who may change files** there: **Everyone who signs in** (the default: add, edit, rename, move, label and delete), **Everyone adds; administrators change** (others only add new files and folders), or **Administrators only** (read only for others). Files a person adds or changes are written by the Studio's account and everyone who signs in can read them. Each change is recorded in the app log with the account that made it. For My library, and other folders of your own on a cluster, **Access** lists the folders you shared and with whom, each with **Stop sharing**, and **Share…** shares the whole library.

- **Gone with a cluster.** piko keeps its sessions under home, so a cloud cluster whose home was lost has none of them, nor the folders they worked in. The Studio remembers the sessions and folders it opened, and names what is gone in one line rather than an empty list. A chat whose session is gone says so when you open it, and your next message starts a new session with its earlier messages, in the same folder, or in your own when that is gone too. Where piko has the session again by then (its home put back), the chat goes on in it. A folder you chose that is gone is named, and nothing is made in its place. The Code page names sessions the Studio opened that the cluster no longer has, and the folder picker says when a folder is gone. A library whose folder or index is gone says so on its card, with Rebuild or Remove.

#### Who can open it (Preview)

**Who can open it**, on the shared library's card, is off until an administrator turns it on. **Only people the folder permissions allow** has each person open only the folders their own account on the cluster may open, in the Studio and in search. My library, buckets and shared folders are as before.

To turn it on:

1. Make a folder for the index, such as `/shared/studio-index`, on a disk that outlives the machine, owned by the Studio's account and outside the library and the Studio's data.
2. On the shared library's card, under **Access**, set **Who can open it** to **Only people the folder permissions allow**.
3. Read **What happens**, type the folder, and press **Check**: it says which folders close to whom, and anything that stops it.
4. Press **Turn it on**. The card says **Being turned on** while the index is built; then the Studio restarts by itself, or the card says how to restart it. Until then everything is as before.
5. Each person needs login access to the cluster and their own ACTIVATE sign-in: **Sign in with ACTIVATE** under **Settings**, **Accounts**, or their ACTIVATE API key there.

##### What closes while it is on

For everyone, administrators included, each saying why: the shared library to the assistant and its tools, attachments, personas, and to the Studio's MCP and harness tools; label suggestions, in every library for now; piko on the library; the meaning map; the move menu and the labels to add; Query's runs, saved queries and `/v1`; transfers, AGENTS.md, agents and past tasks, the assistant's agent and task tools among them. Only administrators change files. Search, the Library, My library and other libraries stay open. To use what is closed, turn the setting off. Query, **Stats** and the chat's **Attachments** say so as they open, with the reason a try would get; **Stats** names Query and the meaning map.

The assistant and piko go on with the shared library left out: with **All libraries** they read your other libraries; with no other library they answer without one, **Scope** says **No library**, and piko works in your own folder. A piko session is told so as it starts, as left out for now, and your messages go to it as you wrote them. Each tool call on the shared library is refused by itself. A message about the shared library alone is refused.

A chat with the assistant begun before the setting came into use does not go on: start a new chat for it. A piko chat from before still answers from what it holds, and the Studio's tools refuse it; a piko session from before cannot be continued in a chat. That counts from the restart that put the setting in use, not from the press, so a chat begun during the build is one of them; building it again (for the library moved too) and **Check again** change nothing, and after a start with another main folder, which opens the library to everyone, it counts from the restart that puts the setting back in use. Where the Studio cannot tell when that was, it counts from its own last start. A refused message stays in its chat as not sent, with the reason and **Retry**.

In the chat, before anything is typed, a line says which it is: where the chat would read only the shared library, a piko chat started in it included, that the assistant does not read it, with no starters (with other libraries, leave it out under **Scope**); that the shared library is left out; or, with no other library, that the assistant answers without one, and that a library of your own, added under **Settings**, **Indexing**, **Libraries**, has it read your files.

##### What each person sees

Only the folders their account may open, in the tree, in search and in label counts. A file closed to someone who may open its folder still shows them its name and size, as `ls` does, while its contents do not open and its words are not found, so a name that must be hidden belongs in a closed folder. A file closed to some of the people who may open its folder shows its label to nobody. New folders and files get the access of the folder they are put in.

##### Turning it off

Choose **Everyone who signs in**: the index is built again as it was, and everything is as before from the next start. A version of the Studio from before this setting needs it turned off first; Updates does not install one while it is on.

##### When the card says something else

Where the setting or its index cannot be read at a start, only administrators open the shared library, and **Turn it off…** is always offered. The card says which case it is:

- **The setting is gone with the Studio's data folder:** **Turn it on again…**.
- **The library looks moved:** **This is the same library, moved…** shows who could open which folder now, then builds it again.
- **The index's folder is not there**, as when its disk is mounted late: restart the Studio once it is. **Check again** says what a start would find.
- **The index's record is not its own**, as after an older version ran: nothing to do; it is built again and on from the start after.
- **Launched asking for this setting:** closed to all but administrators until one of them turns it on or off.
- **Its record outside the Studio's data cannot be read or written:** the setting holds. Put the Studio account's config folder right.
- **A record from a Studio with another index folder, or another computer:** it decides nothing here.
- **A record that differs only by the index folder's disk:** everyone can open the library now; the card says how to close it. **Keep it off** ends the warning on a Studio that never had it on.
- **Looking in every database of the index:** wait; it opens by itself.
- **Made for another main folder:** off for this one; **Remove it…** removes the old folder's index.
- **Read as an administrator once it was in use, and what failed**, as when the cluster did not answer in two minutes: nothing is closed for it. **Check again** reads it as you now.

##### Groups

A change of someone's groups on the cluster reaches what they open in the Studio within about seven minutes, or longer where the cluster itself keeps their groups for a while. On an existing cluster connected by the ACTIVATE agent, it reaches it once their agent there has been started again; an administrator who takes someone out of a group ends that person's processes on the cluster, the agent among them. A folder closed to their account by name or mode closes at the next sync.

Groups are ACTIVATE groups, and they hold people, not other groups. Where one group should read a folder and only part of it should go to fewer people, use a folder below with another group on it: for example, **lab** reads `Projects`, and `Projects/Budget` is closed to all but **finance**.

<!-- ai -->### Ask the assistant for one

Ask for a transfer, such as "copy the reports/2026 folder from the library to my cluster". The chat shows the plan and waits for **Yes, allow this call**; **No** cancels it. The transfer is then listed here, and a note in the chat says how it ended. The assistant can report on transfers and cancel one, which asks first. With sign-in off it can propose a saved location, tested before it is saved. Switch these tools off in the chat's Tools menu.<!-- /ai -->

Drag files or folders onto the tree in the **Library**, or use **+ Add**, which also takes a web address to save a page or PDF. On a Studio you sign in to, you can add, edit, rename, move, label and delete files in the main library, unless its administrators limit you to adding or to reading. What you write there is written by the Studio's own account, and everyone who uses the Studio can read and change it, so keep private files in My library. Where you may only add, a name already taken is refused, never replaced. New material in the main library is searchable in about a second. Files copied in outside Studio are picked up within minutes by the background sync, or at once with **Sync now**, at the bottom of the navigation, for those who may change the main library.

- **A folder on a network share** (SMB, NFS, AFP or WebDAV, or an sshfs or rclone mount) is indexed like any other folder: names first, then text and meaning. Each document is copied to this computer in one read from start to end, then read and the copy removed, since a reader that jumps around in a file waits on the network at every jump. A large share takes a while; the card shows how far it has got.

- **A cloud storage folder** (OneDrive, Google Drive, Dropbox or Box on a Mac, in `~/Library/CloudStorage`) is offered among the suggested folders. Every file is indexed by name; text is read from the files already on the computer, and the card counts those kept online only. Its card always has **Download and read them**, which downloads and reads them at every pass, and **Stop downloading**. A file you open later is read at the next **Rebuild**.

- **Documents that could not be read** are counted on the card. Click the line to see each one and why, such as password protected, no permission to open it, or could not be downloaded from the provider. The index log names them all; on a Studio with sign-in, its administrators read it. Documents read whose text did not reach the index get one line on the card; the index log says why, and **Rebuild** reads them again.

<!-- ai -->- The assistant's file tools work there too, as you, within the chat's scope: writing, editing, moving, copying and deleting files, and saving a chat to it.<!-- /ai -->

<!-- kbLabel -->
