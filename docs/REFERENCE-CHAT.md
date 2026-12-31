# Reference: the assistant and piko

## Assistant

### What a reply shows

- Replies can show things inline: images, document pages, a workflow's steps as an interactive diagram, and an interactive 3D model.
- The thinking line above a reply expands to show the reasoning and each tool call as it happens, and stays with the message afterward. While the reply streams, the thinking stays one line until clicked, and each tool call is one row, its result summary beside its name, so nothing opens or closes on its own as the answer arrives.
- Finished tool calls fold into a row such as "Ran 3 searches, read 2 files". A call still running reads in the present, such as "Searching for pumps" or "Opening plan.pdf"; a file looked for and not shown reads "Looked for plan.pdf". A search says how many libraries it searched: "7 hits, 2 libraries searched" where each of them had hits, or "10 hits in 3 of 10 libraries searched" where only some did.
- In a piko chat, its calls of the Studio's library tools are named as the Studio names them, such as "Searched for pumps", and a page or picture of a library file is drawn in the same frame as in the Studio's replies.
- A folder listing's row lists its folders and files, up to 200 and then "and N more", and a search's row lists the files it found, each opening in the viewer (with the searched words in the find bar when found by them). A search's row also has **GUFI command**, the commands it ran, as Search does. Only the person who asked sees the commands, the listing and the files found.
- A file path in a table cell, as a link or inline code, wraps only after `/`, `_`, `.` or `-` (`<wbr>` there, `components/breakable.tsx`), never mid word, and headers wrap between words, so a table fits the reading column where it can and scrolls sideways where it cannot.
- Equations are typeset, whether the model writes them as `\( \)` and `\[ \]`, `$$ $$`, or single dollars such as `$x^2$`. Prices such as $5 and $10, shell variables such as `$HOME`, and code are left as written. A formula that cannot be read shows its source, dimmed, with the reason when the pointer rests on it. A saved chat, and any Markdown file in the Library, shows its equations too.
- A long reply folds behind **Show more**, except the latest one, so opening a conversation ends on the last line of its answer.
- In a conversation of six or more messages, a column of ticks along the thread's left edge marks each message. Pointing at a tick previews the message; clicking it scrolls there.

### Pictures in a reply

- An image in an answer, a task's text or a Markdown file whose address is the Studio's own, written out or relative (`/api/…`, `pic.png`), reads **[Image blocked: …]** and is not asked for, whether the Studio or piko answers. A picture or page of a library file the assistant shows, and a live viewer such as a 3D model, still show.
- A picture, page or 3D model of a file in any of the person's libraries shows from the library the file is in, and its link, which names a library other than the main one, opens it there, whether the Studio or piko answers. Where two libraries the chat searches have a file at the same path, the assistant asks which one. A library whose host is slow does not hold up a file another library has: it gets a moment more to answer, then the file is shown.
- In a chat from before, a picture whose address names no library shows the main library's copy where the main library has the file, and otherwise the copy in the one library the chat searches that has that path, or a line where more than one has it.
- Where a picture cannot show, a line in its place says why: the file is no longer in the library, more than one library has a file at that path (its link opens the one meant), its library cannot be reached right now, it was not found and one of the chat's libraries cannot be reached, or it is in a library the person cannot open here.

### Citation links

- Citation links are repaired as the reply streams (`server-go/internal/chat/citations.go`), since small models copy the prompt's example or leave the link out. A path with `relative/path/` in front (the placeholder an earlier prompt carried), a link whose target is a bare path a tool returned, a bare `[path]` naming a file a tool returned in the conversation (each tool call keeps the files it returned), and percent-encoding in the link text all become `[path](#open=file:path)`, with `%20` in the target only.
- A file of a library other than the main one gets `&lib=<id>`, from the tool that returned it or else the conversation's library, so the link opens it there. A bracket is held back only until it closes on its line, and other brackets are left as written.
- A file a reply only names, such as `reports/plan.docx` or its full path, opens the same way when it is in one of the person's libraries.

### Scope

- **Scope** is the libraries the conversation searches (any of them, or all) and the labels its retrieval is limited to; both are enforced on the server. It starts at all libraries, and at least one stays ticked. In a chat the Studio answers, the line under the message box names it (**Searches all libraries**) and opens its menu. In a piko chat, whose line has the folder and the mode, the menu is **Scope** under **…**, and a chip in the header names a choice of less than everything (`components/ChatScope.tsx`).
- The libraries ticked are a limit for every tool in the chat, also in a piko chat: the assistant searches, reads and lists only those, and a step that asks for another library says it was not searched. Each search step says how many libraries it searched.

### Attachments

- An attachment is filed into the library under `uploads/chat` and indexed, and its content, including text read from images, is part of the conversation. Clicking its tile later opens the file in the Library.
- On a Studio with sign-in it goes to the person's My library, whose id the attachment's id names, written as them and read by them alone; elsewhere, to the main library. A person without a My library there adds one first. An administrator with none attaches in the main library, where everyone who signs in reads it. **Attachments**, in the chat list, lists what was attached.

### Mentions with @

- **@** in the composer lists the chat library's folders and files (`components/MentionPalette.tsx`): the top folder at first, a folder's entries after a `/`, and otherwise files whose name or path matches what was typed (`GET /api/search?name=`, in the libraries the chat's scope ticks), falling back to the folder's own listing where the library has no index.
- A chosen file is written as `@[path]`, or `@[library:path]` for a library other than the main one, with the library's name (`@[My library:notes/a.md]`) where that name is its own, else its id; the server and the page read either back. In sent messages the tokens are drawn as links with the CSS Custom Highlight API, without changing the message's DOM, and a click opens the file.
- Before the first model call the server reads each file named that way in the latest user message (`server-go/internal/chat/mentions.go`; a pasted `#open=file:` link counts the same): up to 8 files and 16,000 characters of index text between them (at least 1,500 each), read as `read_kb_file` reads, with the viewer's own access, into the system prompt for that turn. A file that cannot be read says why in its place.

### Effort

- **Effort** beside the model sends `effort` on `POST /api/chat/stream`: `low`, `medium`, `high`, `xhigh` (**Extra high**) or `max` (the server also takes `minimal`; anything else, **Default** included, is the model's default and sends nothing). It goes to the model as `reasoning_effort`, which the ACTIVATE gateway checks. A model without the setting answers as always.
- A model whose `chatTemplateKwargs` entry sets `reasoning_effort` (gpt-oss) takes it there instead, capped at `high`, and one whose entry sets `enable_thinking` (Qwen) thinks for `medium` and above. A provider that refuses it (an error naming the reasoning effort) gets the turn again without it, and that model goes without until the Studio restarts.
- The choice is kept in the browser, per conversation (`ade-chat-effort-by-chat`), and a new chat starts from the last one chosen (`ade-chat-effort`).
- In a piko chat the effort is the session's own, and the levels are the model's (piko's slider, **Low** to **Max**). A new piko chat's first message sends `pwcodeEffort` (`low`, `medium`, `high`, `xhigh` or `max`), the effort its session is made with, kept in the browser with the Code page's start (`studio.code.agents:startEffort`). Nothing is sent until one is chosen, and piko's own level on the machine holds: **High** unless that machine sets another.

### Commands with /

- The **/** list filters as you type; the arrow keys move, Enter or Tab inserts, and Escape closes. With the Studio answering, `/skill_name` applies a skill, `/tool_name` runs a tool, `/agent_name` adopts an agent file for one message, and `/help` lists them all.
- In a piko chat with no session yet the list is `GET /api/chat/pwcode/start/machines/{machine}/palette?workspace=&model=&persona=` (`server-go/internal/chat/pwcodepalette.go`), for the machine and folder chosen over the box: the daemon's `/v1/palette` there (the platform's `/api/code/machines/{machine}/palette` on another machine), as the viewer. That has the skills, custom commands and MCP prompts a session in that folder could start with, and piko's own commands, which a daemon gives only for a live session.
- piko's own commands are kept by piko release in `pwcode-commands.json` in the index folder, without anything of a person's own: read from each session as the chat makes it or its view reads its palette, and, for a release not known, from a live session on that machine. Until a release is known the newest known stands in, and until any is, the few the session view runs by itself. `?own=1` answers these alone, asking no machine; a machine that does not answer gets them too.
- `agents`, `approve`, `auth`, `rewind` and `settings`, which answer only in a terminal, and the commands the Studio does not send (below) are left out; a session's own palette names them in `notListed`, and its menu leaves them out.

### Commands in a piko chat

What **/** lists and what is sent, in one place; the routes are above and under Code.

| Command | In a piko chat |
|---|---|
| piko's own, such as `/compact`, `/goal`, `/model`, `/plan`, `/clear` | listed and sent. `/clear` starts a new session in the same folder, which the chat goes on with |
| the session folder's skills, custom commands and MCP prompts | listed and sent |
| `/agents`, `/approve`, `/auth`, `/rewind`, `/settings` | answer only in a terminal, so they are not listed |
| `/rename`, `/fork`, `/archive`, `/resume`, `/remote-control` (`/rc`), by any of their names | manage the session or its machine, so they are not listed, and refused (403) however they are written: use the session's menu on the Code page, or the machine itself |
| `/permissions` with a mode | held to the same limit as the mode picker, and logged. Anything else after it is refused |
| a command the session does not list | refused. In the message box the line comes back with the reason |

### Which tools a reply is sent

- A reply sends the model only the tools it needs. The knowledge base tools, skills, and custom and remote tools always go; the workflow and HPC tools, the agent tools, and the file-writing and labeling tools go when the question names their subject or the conversation used them (asking for a table file, such as a CSV, a TSV, an xlsx or a spreadsheet, names the file-writing tools' subject), and the model can add a group itself with `more_tools`. The system prompt's workflow catalog and HPC guidance go with the workflow and agent tools.
- The reader's **+**, **Tools** switches (`GET /api/chat/tool-options`: knowledge base, platform workflows, platform changes, agents, editing the library, transfers, extensions, and each attached MCP server) arrive with each request as `tools`. The choice is kept in the browser, and a dot on **+** means something is off.
- A group switched off is not sent, not offered by `more_tools`, and not added by the question's wording; a call to a tool switched off does not run, and the model is told why. A request without `tools` gets every tool.
- A reply may spend up to 50 model rounds calling tools (Settings, Assistant tools, "Most tool rounds per reply", 5 to 200; `STUDIO_MAX_TOOL_ROUNDS` sets the deployment default). At the limit the assistant answers from what it gathered and says it stopped, and asking it to continue picks up from there.
- Each reply logs its timing (rounds, tool calls, model time, tool time, time to the first model answer, and per round the time and the characters sent and written) as `reply timing` in the server log.

### When the Studio reaches no platform

- A Studio reaches a platform when it has a platform credential (the person's own platform key, or on a Studio of one `PW_API_KEY` or the pw CLI's sign-in, unless Stop using the pw CLI is chosen) and its gateway is a platform's: the one the pw CLI's context or the default names, or one that `PW_GATEWAY_URL` or `OPENAI_BASE_URL` names with the path `/api/openai/v1`. With `OPENAI_BASE_URL` naming a model server on this computer and no pw CLI sign-in it reaches none.
- Then the workflow, platform-change, and agent tools are not sent, `more_tools` and the **Tools** menu do not offer those groups, the system prompt leaves out the platform section and its mentions of workflow diagrams, sessions, and delegation, the workflow catalog is not asked of the pw CLI, and the Workflows page is hidden.
- A call to a tool that was not offered (one that needs a platform, one turned off, or a name the model made up) does not run, and the model is told in one line that it is not available in this Studio.

### Tools that read the library and the docs

- `studio_docs` reads this Studio's own documents (the guide, this reference and the others) for how-to questions. A document longer than one answer (24,000 characters) comes back as its opening and the names of its sections; `find` gives the passages that have the question's words, under their headings, and `section` one section whole, in parts when it is long (`part`). `access-control` is one of them (`server-go/internal/helpdoc/read.go`).
- `read_kb_file` reads up to 25 files in one call (`paths`), each under its own heading, so a question over many documents takes fewer model rounds.
- `read_kb_file` returns the text the library's index holds for a file, read with `gufi_query` on that host for a library on another system: the file's row in the `words` table of its folder, which is the extracted text of an office document or PDF, the OCR or description of an image, or the contents of a plain text file (at most the first 500,000 characters of it).
- Where the folder has no such row and holds an external database in GUFI's common schema, the file's `ext_bm25` chunks are joined in order of asset and sequence, to the same length. That walk goes to level 1 with every statement kept to level 0, since GUFI 0.8.1 attaches a folder's external databases only in folders above `--max-level`.
- The index text works when the original file cannot be reached, and it can lag behind a file changed since the library was last indexed. Each result opens with a line naming its source, such as `[source: index; it can lag behind the file]`. Where the index has no text for a document or an image, a library on this computer gives the text in its own extraction cache. For a plain text file the index has no text for, the original is read instead, and the source line says so. Without any of these, the model is told in one line that no text was read, and why.
- `read_original` opens the original file: a plain text file as it is, and a document or an image as the extracted text kept for it on this computer. It tries the library's own location first (the folder on this computer, or the library's host over ssh or pw ssh) and then the host the library names for reading originals (Settings, Indexing, Libraries, **Originals via**; see [LIBRARIES.md, Reading originals through another host](LIBRARIES.md#reading-originals-through-another-host)), over ssh as the user.
- `read_original`'s result names where the file was read, and when no host has it, which hosts were tried and what each said. It takes `path` or `paths` (up to 25), `offset` and `library` as `read_kb_file` does, and is offered to MCP clients as well. `show_in_viewer` is for showing a file to the user, not for reading it.
- A library on another computer that refused the sign-in over ssh, or did not answer, is said by `list_kb_dir`, `read_kb_file`, `read_original` and `show_in_viewer` in the words `search_kb` and the library's card use (`libraries.FailureReason`): the library, the computer, and **Check** on its card, not ssh's own line (`server-go/internal/chat/reachwords.go`).
- `show_in_viewer` takes `path`, or `paths` naming one file, where `target` is missing, and says which argument it needs when none is given.

### Workflows and HPC runs

- The assistant recommends workflows from the account's catalog, checks a run with a dry run first, and launches it only when asked. It lists and inspects runs, including their errors and the end of their logs.
- When it launches work on an HPC system it reads the site's partitions, walltime limits, and saved configurations from the platform, and follows the run to the end. If the platform's per-user workspace has shut down while idle, a launch starts it and tries again.
- `run_workflow` takes the workflow, the system name (`resource`), and inputs by plain name; it places each input where the workflow declares it, and fills an empty scheduler account, QoS, or partition from the user's most recent completed run on that system (the same workflow's runs first), saying which run the values came from. A dry run says that nothing ran and how to launch.
- A side view shows the run's form, the live graph of its jobs, each step's log, and the web session it opens. **Beside chat** adds a session as a tab there, **Full screen** shows it over the Studio, and **Pop out** opens it in a window.
- Asked for the person's sessions or desktop, the assistant answers with a card for each that opens it and keeps its state current. The assistant does not see what is on a desktop's screen.

### Platform tools

- `list_storage`, `start_cluster`, `resume_cluster`, `stop_cluster`, `destroy_cluster`, and `cancel_workflow_run` call the platform API with the viewer's key, under the names and descriptions the platform's own web chat uses. A result is capped at 16 KB, and a refused call returns the platform's own message.
- `list_storage` returns each item's name, display name, category, type, owner, cloud, region, size, status and its description, whether it is attached, URI, and group, and nothing else.
- The cluster tools take `clusterName` and an optional `user`, which is the viewer's own username when left out; the organization in the path comes from the viewer's platform account, never from the model.
- `hpc_status` reads the Status Monitor at the address in Settings (`HPC_STATUS_URL`), else one found among the viewer's own running sessions, as the platform lists them with their key: a session someone else shared is not asked. What was found is kept five minutes for that viewer alone. Each request carries the viewer's ACTIVATE key only where `internal/outbound` gives it (https, not this computer, and an address the platform lists among the sessions they may open), and follows no redirect; a monitor that asks for a sign-in the viewer does not have says so.
- When a platform tool's command is refused for its credential, the assistant is told whose credential failed (the user's key, or the deployment's when the user has none) and that the fix is a current key under Settings, "Accounts", not a change to the command.

### Changes that ask first

`start_cluster`, `resume_cluster`, `stop_cluster`, `destroy_cluster`, and `cancel_workflow_run` change something on the platform, and each call waits for the user's approval. Their descriptions tell the model so. Launching a Status Monitor (`launch_status_monitor`) and starting piko on a site (`start_agent_daemon`) wait the same way (`server-go/internal/chat/heldtools.go`), and so do a library delete and the transfer tools (below).

- When the model calls one, the server does not run it. It records the call (the conversation, the tool call id, the tool, its arguments in a canonical form with the owner filled in, a hash of the tool's definition, and the viewer) in `held-tool-calls.json` beside the index, stores the reply with the call marked waiting and an approval request, and ends the reply there.
- The chat draws the request with the chat package's approval block: the call as it will run, **Yes, allow this call**, **No, deny this call**, and a denial with a note. For `stop_cluster` and `destroy_cluster` a button under it runs the other with the same arguments.
- The answer goes back on `POST /api/chat/stream` as `resume` (the message, the tool call id, allowed or not, and an alternative's name). The server runs only what it recorded for that call: the request never says what to run.
- It refuses, and runs nothing, when the answer comes from anyone but the viewer the call was held for, names other arguments, names a tool the hold does not allow in its place, arrives after the hold expired (30 minutes; `STUDIO_APPROVAL_TTL_MS`), or the tool's definition changed since. A hold is taken out before its call runs, so an answer runs one call once. A denial tells the model the user declined, with the user's note if they wrote one.
- The result goes into the stored message that asked, with the decision and who made it, and the reply continues from where it paused as a new message under that one.
- One call is held per round of tool calls; another change asked for in the same round is refused with a note to call it again after the answer.
- The platform's tools are offered only to a person present who can approve them: a verified user with their own platform key (on a standalone deployment, the deployment's credential), in their own conversation, with a platform configured. Someone else opening the conversation sees whose answer a request waits for and no buttons. They are never offered to the OpenAI-compatible endpoint or to MCP clients, where nobody can approve a call, and a call that reaches them from anywhere but an approved hold does not run.
- They are their own switch in **+**, **Tools**, "Platform changes", marked as asking first, and in Settings, Assistant tools, each is marked "Asks first" and can be turned off.

### Files the assistant writes

- A file is written, indexed and linked, and a file that exists is replaced only when the person says so. A large file is written in parts.
- A report can have a cover page, landscape pages, a font, text size, margins, line spacing, page breaks, or a line at the top or bottom of every page. Images from the library are placed where the report names them. Pages are numbered, footnotes are listed under Notes, and tables are fitted to the page. Slides are not made; ask for a PDF or Word document with a heading per slide.
- Asked for Markdown, PDF and Word together, the assistant writes the Markdown once and makes the others from it. A change edits the Markdown and remakes them in seconds. A PDF or Word document the person replaced with their own is left alone. A text file in the library is edited in place too.
- Moves, renames and copies run at once, inside one library, and never replace a file. A delete shows the files and waits for **Yes, allow this call**, and cannot be undone; only files are deleted, never folders. Copying or moving to another library or system is a transfer.
- On a Studio with My library the assistant writes to the library the person names ("save it to my library", or a path that starts with its name, such as `My library/notes/plan.md`). When they name none, it uses the library the chat has been working in, or asks **Where should this be saved?** with a button for each place. A file the assistant may not change is refused with the reason.
- The library tools work in libraries only, by one rule for every tool and the shared library's gate (`server-go/internal/chat/computerpath.go`). A path inside a library's own folder on the Studio's computer is that library's path, given before the gate looks at the call. A path naming a place on a computer outside every library is refused before anything is read or written, naming the place and saying what can be done: save the file in a library and give its link. Such a path is `~`, `$HOME`, a drive letter or a share; a path from the root that starts with a computer's folder (`/home`, `/Users`, `/var`, `/tmp` and the like), even where the library has a folder of that name at its top or a library has that name, in any case (one made of a home folder), and the answer then says to name that library or folder without the slash in front (`home/person/out`), each with what reaches it: the path without the slash reaches a library of that name, so a folder of that name at a library's top then needs its library named in the call as well; or one that starts with another folder at the Studio's computer's root (`/data`) where the library's top has none of that name, or where more of the path is there on the computer than in the library. In a library on another computer, whose top cannot be seen, a path of the last kind is read there and does not write, move, rename, copy, label or delete anything. A path from the root that is the library's and the computer's alike, to its end, is the library's, and a read of it says the computer has one there too, in a note of the Studio's in brackets after a blank line, so the file's text and a listing's lines end as they are. A write, or the destination of a copy or a move, makes no new folder at a library's top from a path with a slash in front: where its first folder (a destination's only folder too) is at the top of no library the call works in, or that library's top cannot be seen, nothing is done, and the answer says to name the path without the slash to make it in the library. `/w.csv` is a file at the library's top, and a read is the library's. The Studio gives the model a library's paths without a slash in front. piko is offered as well only where the place's first folder is on the Studio's computer and the Studio offers that computer as a piko site; a call on the MCP route is told to use its own file tools. `/notes/a.md` is the library's top, as before, where the library has a folder `notes`, and a library with any other name at the front (`/My library/a.md`) is that library's, and so is `~archive/a.md` where the library has a folder `~archive` at its top; `~draft.md` is a file's name. A delete held for approval lists, and runs on, the paths as rewritten. A write on a Studio one person uses names the library in its answer ("Wrote Desktop/top5.csv in My library").
- In a bucket library the file tools work too, as the person, with their own ACTIVATE sign-in, within the chat's scope: writing, editing, moving, copying and deleting files, and saving a chat to it.
- When a reply ends, chips above the box suggest what to do next, and one for each file the reply wrote opens it in the Library.

### Transfers from a chat

A transfer asked for in a chat ("copy the reports/2026 folder from the library to my cluster") shows the plan and waits for **Yes, allow this call**; **No** cancels it. The transfer is then listed on the Transfers page, and a note in the chat says how it ended. The assistant can report on transfers and cancel one, which asks first. With sign-in off it can propose a saved location, tested before it is saved. These tools have their own switch under **+**, **Tools**.

### Suggested next messages

- As a reply ends, `GET /api/chat/suggestions` answers up to three next messages, read from the reply's steps. They show above the message box while it is empty; the first is also the box's placeholder, which Tab writes. They go as the next message is sent, and each reply brings its own.
- In a piko chat they follow the chat's first turn alone: later turns go straight to the session, so sending one takes them away.

### Messages sent while a reply runs

- A message sent while a reply is running goes to that reply (`POST /api/chat/steer`), which takes it in whole as a user message before its next model call and shows "You added", several in the order sent. Once taken it leaves the chat's queue.
- One the reply does not take in (sent as its final answer is written, with attachments, or to piko or an outside harness) goes out from the queue after it, with those sent after it, in their order and with their attachments; piko and an outside harness get them as one message. So does one too long for the model to take in along with the reply so far, and a line says so.
- If the window is closed or reloaded before the reply ends, the chat keeps a queued message as not sent after the reply, with its **Retry**. If that fails, they go with the person's next message. The same holds for messages sent while a new chat is made.
- Where the reply itself fails, nothing goes after it: each message waiting behind it is kept in the chat as not sent, after the failed message, in its order and with its attachments, with its own **Retry**. Neither the next message nor the failed message's **Retry** takes it along. This happens as the reply fails while the chat is open, or when the person comes back to the chat, and the messages kept stay there when the window closes.

### Stopping a reply

- Escape stops the reply while the chat is shown. A Stop that does not stop the reply (the Studio, piko or an outside harness did not take it) says so, with what refused it: the reply may still be running, and **Stop** stays there to press again. A piko chat on the person's own endpoint stops the same way.
- With piko gone from this computer, Stop says so, and that nothing is running. Where the page cannot tell which machine a session is on, Stop is not sent, and the chat says so: open the chat again and press it once more. A Stop that comes just as the reply ends says nothing.
- **Retry** right after **Stop** waits until the stopped reply has ended, up to the 10 seconds Stop itself waits, and is then answered.

### When a reply fails or is cut off

- A reply with no answer says why and offers **Retry with** links to the other models. Nothing goes to another model until one is clicked. A provider that rate limits is retried twice. A message whose reply was cut off offers **Retry**.
- A user message with no reply under it, in a conversation that nothing is answering, shows that no reply was saved, with **Retry**: the Studio restarted mid-turn, or the turn failed or was stopped before any text. A turn that is stopped or fails keeps the text and the tool calls it had, so their errors stay readable.
- A reply whose connection to the page drops before it ends is never shown as finished. Where the Studio is still writing it, the message says so, and opening the chat again follows it to its end. Where it was saved meanwhile, it shows, also where none of it had shown yet (a laptop closed during a long tool run, say). Where the Studio cannot be reached, the message says **The connection to the Studio was lost. Open this chat again to see the reply.** Otherwise **Retry** sends the message again.
- A message the model failed on stays where it was typed, and the messages after it are not sent with it. **Retry** sends it once. Where nothing came after it, it is sent in its place. Where others were sent since, it is sent at the end of the chat, and the chat then shows it there alone, not also where it was typed, as do a download or saved copy of the chat; so does a message whose reply was cut off. One whose failed reply ran a tool stays where it was typed, with what the tool did, and its copy goes at the end.
- A piko chat moved to the Studio's assistant shows a message piko never got the same way, with **Retry**.
- A message refused before anything answers it (piko cannot start, an outside harness will not take it, or the person needs to sign in first) is kept the same way, with any messages it brought: it stays in the chat with **Retry** when another chat is opened or the window closed, and **Retry** sends it once, to whatever answers the chat then. Coming back to the chat, the message still says why it was refused, in the words it had when it was sent. Where that was piko gone from this computer, **Install piko** is at the top of the chat; **Retry** then sends the message.

### Models and keys

- A model whose provider has locked or rejected its key shows **[locked]** or **[unavailable]** in the model list, with a notice above the conversation. Settings, "Model access" has the unlock link and **Re-check**. A key the person's own endpoint refuses, with no unlock link, is put right under Settings, "Accounts", which the notice says and opens.
- Under Settings, "Accounts", a key added is checked and the page shows which models it reaches. A deployment can require a personal key; until one is added, chat and models wait while browsing, search, and adding material stay open.
- **Allocation**, beside a model the organization shares, is what it bills, with what that has spent; another can be chosen.

### In the browser

- Ctrl+F (⌘F on a Mac) finds text in the open conversation; Enter and Shift+Enter step through matches, Escape closes the bar.
- The chat's header (`components/ChatHeader.tsx`) is a row of its own over the thread: the title, which renames the chat; what answers it; a persona that is not the default; the status panel's button; and **…** with what is wanted now and then. A long title is cut, with the whole of it in the tooltip.
- What answers is chosen in the header rather than under the message box, since it decides what the line there says.
- The line under the box, and what goes over it in a new piko chat, are placed beside the box in the package's dock (`useByComposer` with `chat/composerBox.ts`). The package gives the box's class to the **Jump to latest** pill, the pinned prompt and the box that edits a sent message as well, so the box is looked for in the dock only. The thread under the header and the notices may shrink to the room they leave (`.chat-own > *` in `styles.css`); the package draws it at the full height of the column, and the bottom of the box and the line under it were cut.
- A reply's time and length are in its details, after its actions, and on a touch screen, which has no pointer to show them with, beside **Copy** (`pwcode/turnEnd.ts`).
- Copy buttons fall back to copying from a hidden text box (`document.execCommand('copy')`, `web/src/clipboard.ts`) when the browser refuses the clipboard API, as it does in a frame not granted clipboard access, such as the Studio opened inside the ACTIVATE page, and on plain http.
- On a touch screen of any width the page itself never scrolls (`@media (hover: none) and (pointer: coarse)` in `styles.css`), and when the on-screen keyboard closes the page returns to the top, so the composer stays on the bottom edge on an iPad as on a phone.

## The chat list

- The list is by each chat's last turn, the latest first: `lastTurnAt` in `GET /api/chat/conversations`, when a message of the person's was sent or a reply kept, or by a turn of a piko chat's session that the chat does not keep, such as one typed into piko in a terminal (`chat/pwcodeturnat.go`). piko keeps no time on a message of the person's; a turn's end says when it ended (`turnEnd.endedAt`, on its `turn_end` history item and on the feed frame that ends it). On the feed the chat's page follows, a message (`user_message` with a `seq`) moves the last turn to when it passed, and the frame that ends a turn to when it ended; a turn that ended more than two seconds before its message passed is the daemon replaying what a page coming back from an older cursor missed, and the time its message gave is taken back for when it ended. As the chat is opened, the end of the session's last turn is read from the transcript's tail on its way to the page, and from the session's detail where the Studio reads it. Only ever later than the stored time, never past now, and never the time the chat was opened. piko's list of sessions says no such time: its `updatedAt` is when the session was last saved, which need not be a turn (on pw v8.6.0 a change of effort or permission mode does not save it, but a later one may), so it only says which sessions to look at (`chat/pwcodelook.go`). Where the Studio reads that list anyway (`ownListing`: the chat page's names, which it follows every 30 seconds, and the Code page's sessions), a chat on this computer's daemon or an endpoint whose session runs no turn and was saved more than two seconds after the chat's last turn, and later than when it was last looked at, has its transcript's tail read (`?tail=50&older=omit`), once, in the background, at most four at a time and eight for one read of the list, each for ten seconds at most, and once more where the machine did not answer or failed (not where it refused); the end of its last turn becomes the chat's last turn. A session whose settings alone changed has no later end and moves nothing; a daemon without the transcript route is not read whole for it; a relayed chat's session is not looked at, and moves when it is opened. Neither the list nor a page waits for a look. (A rename or a note of the Studio's moves only the chat's `updatedAt`.) The listing's `lastTurnAt` is the later of the stored one and the chat's last message's time that is not a note (a chat used on an older version after a roll back has newer messages than its stored field, and one kept before the field has messages only), else `updatedAt`, else `createdAt`, worked out as it is read and never written. The row's time and its day group are that same time. The page reads the list again, on no timer of its own, as a chat starts or stops working, as a turn of the Studio's is kept, as a read of a session (as the chat is opened, or a look) moved a chat's last turn (the names answer's `turned`, a count by person that such a move reads again at once on the person's live sockets: `web/src/pwcode/chatNames.ts`; a page's first answer above 0 counts as a move, as a chat may have moved between the page reading its chats and its first names), and, for the piko chat it shows, as that session's transcript gains a message of the person's while no turn of it was seen running (a short turn typed into piko in a terminal, begun and ended between two of the page's draws: `useNoticeState` in `web/src/pwcode/session/noticeState.ts`).
- A piko chat names the machine its session is on, with the machine's icon. Chats that are working or waiting are first, under **Active**, and the list is read again as a turn starts or ends, and when the Studio has kept the person's message (`chatTurn.ts`: a piko send answered, or the first word of a Studio reply's stream). While the pointer is over the rows, a row has focus that matches `:focus-visible` (the keyboard's, not a click's) or a row's menu is open, the order is held (times and marks still change, a deleted chat goes at once) and applied when they leave.
- **Select chats** selects conversations by click, or a range with Shift-click, and deletes the selection after a confirmation. A copy of a chat saved to a library stays there.
- A chat's **Download** writes a Markdown file, and a notice says where it went.
- Where signing in is optional, a person signs in before their first chat: a notice at the top of the chat says **Sign in to chat**, with **Sign in**, and what they wrote is still in the box after.
- The button at the foot of the list folds it to a rail of marks. The arrow keys, Home and End move between them. On a phone, and on a touch screen such as an iPad where the chat would be too narrow beside it, the list opens over the page from the button at the top left of the chat, as the Code page's **Sessions** list does.
- **Model access**, at the foot of the list, opens the settings that say where models come from.
- A reload, an update and a restart of the app come back to the chat that was open, and to **New chat** where that was open (`web/src/chat/keptChat.ts`). A tab keeps it in session storage (`studio.chat.open`), as it keeps its address (`lastLocation.ts`), so a tab or window opened by hand starts with **New chat** and leaves the first tab its chat. The app's own window and a Home Screen app on an iPhone or iPad (`navigator.standalone`), which start afresh, keep it in local storage too, for the next start. Each is kept with its person and put back only for the person the browser was last signed in as, and kept only once `/api/config` names that person. A chat put back is read once before it shows, with nothing drawn meanwhile, and where it is gone or not the person's, **New chat** shows with nothing said. Going to another page and back keeps the chat in the address (`#chat=<id>`). What was typed in its message box and not sent stays with it, as before.

### Who reads a chat

On a Studio people sign in to, chats are their owner's alone unless an administrator turns sharing on. Where it is on, **All chats** lists everyone's, and others open a chat read only: its menu has only **Download**. Only its owner sends to it, renames or deletes it. Others read it with what its answers quote from the owner's own libraries, except a chat that continues a piko session on another of the owner's machines.

### Where chats are kept

- The chats are kept in one file beside the index, `conversations.json`. Where the Studio finds it but cannot read it (its permissions, another owner, a disk error, or a file that is not JSON), it never writes over it: before the next chat is saved the file is moved into the folder `conversations.json.unread` beside it, readable by the Studio's account alone, and the log names it and says why.
- **Notices** says it too: to administrators with the file, why, where it is kept and what to do, and to everyone else in one sentence, that the chats from before could not be read and come back once an administrator puts it right.
- New chats are saved as usual, and the earlier ones come back by themselves once that file can be read (its permissions put right, say), after a restart too; a chat that went on meanwhile gets its earlier messages back, and a chat someone else began meanwhile stays theirs. Where it cannot be moved, nothing is saved over it, and the chats begun meanwhile are kept only until the Studio stops.

### A message to a chat that is gone

- On a Studio people sign in to, a message sent to a chat that is no longer there (deleted in another tab, say) is not lost: a new chat of the sender's opens with it, not sent, with **Retry**, and a notice says **This chat is no longer on the Studio. Your message is kept in a new chat, without the earlier messages.**
- The new chat holds only that message, with any queued while a reply was written, and the files with them that the person may still open; the message says which files are not there. It is titled from its first message, as a new chat is, and is answered by what answered the chat it was sent to (piko or the Studio), so **Retry** there sends it without choosing anything first. Where that one is not for the person, it is answered as a new chat of theirs would be, and a piko chat starts a new session on the model a new piko chat of theirs starts with.
- Another message, or **Retry**, from the page they were on goes to the same new chat, each message once, also one sent while piko works, and none of them reaches piko; each shows there, not sent, as it is kept. While the Studio cannot save its chats (see above), the notice says the new chat is kept only until the Studio stops.
- A chat that is not there, opened at its address, renamed or downloaded from a list shown before it went, says **This chat is no longer on the Studio.**, the same for a chat of someone else's.

### Saving a chat to a library

- Chats are not written into a library on their own. **Save chat**, in the header's **…** menu (`components/SaveChat.tsx`), asks `GET /api/chat/conversations/<id>/save` where the copy would go (`{library, label, path, space, shared, readers, replaces, choices}`; `choices` is every library the person may save to, their own space first where they have one, then the main library, then the rest). Each choice says who can read the copy there.
- `POST` to the same path saves it, to the library named by `?library=` or `{"library": "..."}` (an id or a name) or the default: the Markdown transcript, named for the day the chat started and the start of its id, in `chat-sessions/` of that library, written as the person outside the main library, and in the main library labeled `chat-session` and with the owner's `user-<name>` label.
- `shared` is true for the main library of a Studio with sign-in on; `readers` says who can read the copy there. Saving again replaces the copy, and deleting the chat leaves it. `replaces` is false where the person may only add to the main library (`mainLibraryEditors`), and a save over a copy already there is a 409.
- A `POST` that names no library when the default is the shared main library (a person with no library of their own) is a 409, so nothing lands where everyone reads it unless it was chosen. A library the person may not write in is a 403 or a 404.
- The `save_chat_to_library` tool, in the editing group, does the same when the person asks the assistant to save or remember the chat, with an optional `library`. It refuses the shared main library unless the person's last message asked for it (`askedFor` in `chat/savechat.go`), including when they have no library of their own, and then lists the choices for the assistant to ask; its copy holds the conversation up to the person's last message.
- A download or a saved copy holds what was said: a message sent again at the end of the chat is in it once, where it was sent, a message put away with **Dismiss** is left out, and one that was never sent is headed **User (not sent)**.
- Earlier versions exported every chat into the main library's `chat-sessions/` on their own; those files stay until someone removes them.

## piko chats

The button at the top of a chat, beside its title, **piko** or **Studio**, names what answers it.

- **Studio** answers from the libraries with the Studio's own tools and the model under the message box. It needs no ACTIVATE account, only a model.
- **piko** answers in a piko session of the person's. It is the default where the Studio runs under ACTIVATE and piko can be reached. On a Studio several people share, it runs as the person once they sign in with ACTIVATE, and works in their own space.
- **URSA**, an open source agent harness for scientific work, in preview, is listed once someone switches it on in **Settings**, **Feature previews** (see [REFERENCE-APP.md, Feature previews](REFERENCE-APP.md#feature-previews)). On a Studio with sign-in, only the person the Studio runs as can choose it.

piko was called pw code before. Its commands in a terminal still start with `pw code`, which every version of pw takes; from pw 8.3.0, `pw piko` does the same.

### Switching between piko and the Studio

- A conversation keeps what answered it last, in any browser, until it is switched. With **Engine** set to **The Studio** (**Settings**, **External access**, **What answers in Assistant**), new chats start with the Studio unless piko is chosen in the chat's menu where it is listed, and a chat that already has a piko session goes on with piko, through ACTIVATE or the person's endpoint.
- Switching keeps the conversation: piko is given the turns it did not see, and the Studio reads them all.

### When the menu lists piko

- Without an ACTIVATE sign-in, with no other harness switched on, and piko not offered here (see [piko on your computer](#piko-on-your-computer)), the Studio answers and there is no button.
- A chat that piko answered keeps the button where piko cannot answer any more, so **Studio** can take it on.
- Without a sign-in, once piko has an endpoint of the person's, the menu lists piko too, and it answers only a chat it is given (see [piko on your own endpoint](#piko-on-your-own-endpoint)).
- With an ACTIVATE sign-in the menu always lists piko, greyed out with the reason where it cannot answer. If the person is no longer signed in, the Studio answers, with one line under the reply saying why and linking **Settings**, **Accounts**. The chat stays with the Studio until they sign in and switch back.

### piko on your own endpoint

- **Install and use my endpoint** gives piko the person's endpoint. Without an ACTIVATE sign-in, once it is done, piko has the open chat, on the model the Studio uses where the endpoint has it, and a chat with messages says so in a line that names the model. **Studio** in the menu takes it back.
- A chat on the endpoint the Studio gave piko (**Install and use my endpoint**, or **Settings**, **piko**) goes to that endpoint and nowhere else, with or without a sign-in. It has no voice button and no link to piko on the web.
- A chat on an endpoint the person added to piko themselves is answered by their own piko where they are signed in, with **Open on the Code page** and its web link. Without a sign-in, the Studio's piko for endpoints answers it. That piko is not given the person's environment, so an endpoint added with its key in a variable says so and sends nothing: give the key in **Settings**, **piko**, or keep it in a file.
- A chat stays with the piko it began with, whether the person signs in or out later.
- A model the endpoint no longer lists is marked **not offered now** in the message box, where piko reads the endpoint's list. A reply that fails because the endpoint does not serve its model (as vLLM, Ollama, OpenAI, llama.cpp's server and LiteLLM say it) says so, with what the endpoint answered under **Details**, **Pick another model** above the message box and **Retry** once one is picked; where the model list is fixed, the line says where to change it.
- With an ACTIVATE sign-in, piko answers with ACTIVATE's models, except in a chat on the endpoint the Studio gave it.

### Your endpoint's key

The endpoint's key goes in **Settings**, **Accounts**.

- If the endpoint refuses the key given to the Studio, the **Install and use my endpoint** dialog stops there and says so, with **Open Settings, Accounts**. piko is given the right key as it is saved there, with nothing more to press in the dialog, and the chat's model list has it without a restart.
- In a chat, a key the endpoint refused is said in a line under the reply and in a notice above the message box, which moves the messages up. The notice opens **Settings**, **Accounts**, and stays until the key works. It shows for a reply that fails while the chat is open, not again on coming back to the chat. **Retry** in the notice sends the refused message again, once.
- A key piko has lost on the entry the Studio gave it is said in the Studio's words. **Give it the key again**, in the notice, gives it again and checks that the endpoint takes it. Where piko still has an older key than the one saved in Settings (a change that did not reach it), the line says that instead, and the notice gives the saved key the same way.
- When the key works, the notice and the model's warnings under **Status** and in the corner go. Once a later reply is answered, the failed reply's line turns quiet.
- Saving does not wait for piko, even while piko is still taking an earlier change: the newest key saved is the one piko ends up with, after a restart too. A key or an address saved while the Studio was stopping, before piko had it, is given when the Studio next starts; a start with nothing waiting changes nothing in piko.

### When piko cannot start or is not installed

- Without a sign-in and with pw not on this computer, a message for piko says that piko is not installed, with **Install piko** in a notice at the top of the chat.
- Without a sign-in, a pw that cannot run here, or one older than the Studio needs, is named with its path and what is wrong. Where the Studio installed it, **Settings**, **piko** mends it (**Update**, or **Remove piko** and install it again); a pw installed by the person is left as it is.
- **Update** reads the platform's piko version without a sign-in.
- Without a sign-in, where piko cannot use the person's endpoint on this Studio (an administrator turned it off, the Studio runs as root, as a system account or in a container, or on Windows), a message for piko says why, not that piko needs ACTIVATE.
- If piko is installed but cannot start on this computer, the **Install and use my endpoint** dialog says why, and **Settings**, **piko** says it too. Where trying again would meet the same, the dialog offers only **Close**. The menu keeps piko, greyed out with why.

### When piko does not answer

- If piko cannot reach the Studio's tools, the Studio answers that message and is the default for the next ten minutes.
- If piko is down or failing, the chat says so and does not answer another way.
- If piko on this computer stops answering for a while, as when the computer is loaded or has just woken up, a chat started with piko, or one that has a piko session, stays with piko. Each message says that piko is not answering, with **Retry**, and goes once when it is pressed. What a new chat starts with does not change.
- While piko does not answer, the menu keeps piko, greyed out with why, and the chat asks again every few seconds while it is on screen, so piko is back in the menu within a few seconds of answering. **Retry**, a message, opening the piko menu and **Check again** ask again at once.
- Where piko did not start, or another machine could not be reached, the Studio asks again by itself after 15 seconds, or after 5 minutes for another machine, where each ask logs in.
- If the machine drops the connection, the Studio tries again for about ten seconds, then says that the message was not sent, with what `ssh` said under **Details of the message that was not sent**. A message that may have arrived is never sent again by itself, except as below.
- On a Studio no one signs in to, a message to piko on this computer while piko is not running starts piko, and waits for it up to 45 seconds under **piko is starting**, then goes once; a picture attached meanwhile waits the same way. **Do not send** in that notice, or **Stop**, ends the wait: the message is not sent and comes back to the message box with its pictures. Where piko does not start, the message is not sent, and the chat says so with what to check.
- A message to piko that has not gone when the page is reloaded or closed comes back to the message box as the chat opens again, with a line that says it was not sent, unless piko took it or the chat shows it as not sent with **Retry**. Until piko answers, a line with its words says what is known: not sent, shown with **Retry** once piko runs; or not known yet whether piko got it, back in the box if piko does not have it. Pictures sent with it are not kept.
- Where the connection drops before piko answers a message or a steer, the chat sends it again by itself for up to a minute, where piko on that machine takes a send's name (as pw 8.6 does). The repeat gets the answer the first got, also where piko restarted in between, so piko takes the message once and it shows in the chat once.
- A turn that fails says so once. Once a message shows as sent, the message box is empty, even if its turn fails, and ↑ brings it back. The text stays there only if the message is not shown.

### When piko tries a model again

One line says so and is replaced at each try, not stacked. On the person's endpoint it reads **The endpoint cannot be reached. piko tries again by itself. Stop ends the turn.**, with what piko said under it. The words of the reply that came before stay on screen, also on that reply where the turn is stopped, and the line goes when the reply comes or the turn ends. How often piko tries again is piko's own.

Where piko itself stopped during its tries (it was stopped, or the computer restarted), nobody tries again. The reply then says **The endpoint could not be reached.**, or on another model that the reply ended while piko was trying the model again, unless the line over the message box already says why the reply did not finish.

### When piko is on another ACTIVATE platform

The Studio sends nothing to piko that runs on a different ACTIVATE platform from its own, or that does not say which; the menu and the chat name both platforms. piko that names no platform is taken to be on the Studio's where pw on that machine is signed in to the Studio's platform only.

On the person's own computer the Studio then runs a piko of its own beside theirs, with nothing to press, and theirs stays as it is; a chat whose session was in theirs goes on in a new one. A chat that goes on in a new session keeps its title, and one without a title is named after the new message, not the earlier messages the new session is given. Where the Studio cannot run its own, and on a cluster, **Restart piko on** and the Studio's platform, in the chat, switches it. If sessions are running, it says how many would end and asks first.

### piko with the ACTIVATE key saved under Accounts

On a Studio without sign-in, where neither the Studio's environment nor pw's sign-in gives a credential for the Studio's platform, an ACTIVATE API key saved under **Settings**, **Accounts** turns piko on, as that page says. The Studio runs a piko of its own on this computer and gives it the key as `PW_API_KEY` in that piko's environment, with the Studio's host named on a TLS platform. The key is not written to pw's sign-ins or its config, and not put on a command line. Commands piko runs can use this key, as they can a `PW_API_KEY` in the Studio's environment.

- A key for another ACTIVATE platform turns nothing on, and the menu names the key's platform and the Studio's.
- New chats go to that piko while the key is what turns piko on. A chat stays on the piko its session is in, also once pw is signed in to the platform and new chats go to the person's own again.
- Once the key is saved, changed or removed, that piko starts again with the key as it is then, at the next request once it has nothing a stop would cut off, as piko itself tells it: no reply running, no approval or question waiting, and no command or monitor left in the background. A message sent meanwhile waits for the start and is sent once. While it waits, a new chat says that piko is finishing what it was doing and starts again with the key once that is done.
- Where the Studio does not use that piko as it runs (it names no platform, as one started with a pw context that has since gone, or names another), its sessions are not read, and its status alone decides: idle where it says it is not busy, busy where it says busy or says nothing of it. A failure kept from before the key changed is not given again, and a chat right after the start is answered.
- That piko started by pw in a terminal, with the command the chat shows while it was not running, has no key and names no platform, so the Studio does not use it while it runs and says why. Once it is idle it is started again with the key, once for that key, while the key is what turns piko on; pw in that terminal starts it again whenever it has stopped. One that names the Studio's platform, started some other way, is started again with the key the same way.
- The piko for the person's endpoint is never given the key, and its chats stay on their endpoint.

### Where a piko chat runs

- Where the session runs shows under the message box: the machine and the folder. They start at the machine chosen last in this browser while it takes new sessions, else at the Studio's own, named with **(this Studio)** and listed first, where piko runs as the person; and their library's folder, or `~/studio-chat`. Others can be chosen before the first message; after it they stay.
- The folder list shows the folders the person's own account can read. The session has the Studio's tools as always, and the Studio writes nothing of its own into a folder chosen there.
- **Your libraries**, at the top of the folder list, are the folders of the person's libraries on the chosen machine: the main library where it is on that machine, My library, the libraries added on that cluster or host, and folders shared with them there, each by the name they see it by and its path. Bucket libraries are not listed, since a bucket has no folder on a machine. The folders are listed while the Studio looks, and the heading is not shown when none of their libraries is on that machine. Enter still uses the folder shown above the list; the up arrow reaches the libraries.
- Another machine is one of the person's that is connected to ACTIVATE and takes new sessions from it. The Studio's own machine can be chosen at once; other machines are listed as ACTIVATE returns them, and until then the list says **Loading clusters…**. If ACTIVATE does not list them, the list says why and has **Retry**; **No clusters** means it listed none that take new sessions.
- A mark beside a machine says whether piko there has the Studio's tools, and **Add the Studio's tools to cluster-a** (the machine's name), ticked on the first message, adds them where it can. Its models and its widest permission mode are that machine's own. A persona does not go to another machine.
- A cluster whose login host already runs a piko of the person's that connected to ACTIVATE by itself is listed once, by the cluster's name, and a session there starts in that piko. A chat that started on the cluster before then and finds its session open in that piko moves to it.
- piko lets one process run a session at a time. Where another piko has the chat's session open on a host the Studio cannot move the chat to, a note above the message box says so, with the commands to run in a terminal on that host: `pw code daemon status` names it and its pid, and `pw code daemon stop` closes it when no turn of the person's is running there. The session stays saved, and the chat goes on from the next message. The Studio does not stop anything there.

### New piko chat here

**New piko chat here**, on a right-click of a folder, file or library, opens a new piko chat whose session works in that folder, as the person, on the machine that holds it. On a file it uses the file's folder and puts a link to the file in the message. Nothing starts until the message is sent, and the choice is for that chat alone. It shows to people with ACTIVATE. Where a chat cannot start there, it is greyed out and says why, such as a bucket, a folder the person cannot write in, or a machine with no piko connected; it is never started elsewhere instead.

Where piko stops answering, the menu says so within seconds of being opened again, and offers it again once it answers. **Add to chat** puts the file in the open chat as a link, or a folder's path, with the library's name. The route it asks is in [REFERENCE-LIBRARY.md, Library](REFERENCE-LIBRARY.md#library).

### When a cluster has lost its sessions

piko keeps its sessions under home, so a cloud cluster whose home was lost has none of them, nor the folders they worked in. The Studio remembers the sessions and folders it opened, and names what is gone in one line rather than an empty list. A chat whose session is gone says so when it is opened, and the next message starts a new session with its earlier messages, in the same folder, or in the person's own when that is gone too. Where piko has the session again by then (its home put back), the chat goes on in it.

A folder chosen that is gone is named, and nothing is made in its place. The Code page names sessions the Studio opened that the cluster no longer has, and the folder picker says when a folder is gone. A library whose folder or index is gone says so on its card, with Rebuild or Remove.

### The first message of a piko chat

- After the first message the message box keeps the cursor as the session starts, with what was typed meanwhile. A message sent as the session started goes once and does not come back into the box. Where the person clicked elsewhere first, the cursor stays there, and what they typed still goes in the box.
- Messages sent while the first reply is written reach piko once each, in the order sent: those sent before the session's view opened go to the running reply as it opens, ahead of what is sent from its box, and one with files goes after the reply, with those sent after it; a message with a picture stays in the box, with a line that says why, until that one has gone.
- One that piko refuses after another chat was opened is back in that chat's box when it is opened again, with a line that says it did not reach piko. Opening another chat from the list takes nothing with it. The words of a new chat's first message that was not sent stay with that chat, with its **Retry** or its **Not sent** card, and **New chat** opens empty; only words that never reached the Studio come back in the New chat box.
- Files attached to the first message go too: a picture as a picture, any other file by its place in the library.

### A piko chat's model

- A new chat offers piko's models, starting with the one chosen last, else the one set under **Settings**, **External access**, **piko model**. If there is only one, the chat uses it. If it says "Choose a model to start", the **Choose a model** button opens the **Select a model** list in the message box. Models under **Claude Code on** a machine run on that machine's own sign-in for them. If the model piko is set to use is not enabled for the person, the chat moves to one that is and says so.
- A chat the Studio's assistant answered, opened again, goes on with the model of its last reply; where that model is not offered now (the endpoint's address changed, or the model was taken down), one quiet line says so and names the model in the box it goes on with, until a model is picked or the next reply comes.
- Where the list of models cannot be read for now (the endpoint or the gateway does not answer, or an inference session is not answering), the chat keeps its model: the picker shows it as **not answering now**, a message to it is still sent, and if no answer comes the error names the model, with **Retry**. A model the Studio has not listed since it started cannot be kept that way: the line then says it is not answering now and names the model the chat goes on with.
- Where a provider refuses the Studio's test request, its models show **[unavailable]** or **[locked]** in the picker until it answers again; a chat on one keeps it.

### A piko chat's permission mode

The mode is chosen in the line under the message box, before the first message or after it. The line says what each does (`web/src/pwcode/permissionWords.ts`), and its hint begins with piko's own name, which Settings, piko's limit and piko in a terminal use:

| In the chat | piko's name |
| --- | --- |
| Reads only | Read only |
| Plans only | Plan |
| Edits files without asking | Accept edits |
| Rarely asks | Auto |
| Works without asking | Bypass permissions |

 A new chat starts at **Auto**, or at the widest mode below it the machine takes, such as **Accept edits** where its ceiling is accept-edits. Where an administrator chose a mode under **Settings**, **External access**, **piko permissions**, a new chat starts there instead, still within the machine's ceiling. It never starts at **Bypass permissions**, which the person picks where the machine allows it.

The list offers only the modes the chosen machine's piko takes, up to its remote permission ceiling, which `pw code daemon status` names; **Plan** shows unavailable, with why, where the machine rules it out. Once the chat has a session, the picker in its message box changes the mode of the running session, as piko allows.

A step piko refused because of the mode says so under the step: "Not run: this chat was set to **Reads only**, so nothing was changed" (or **Plans only**), with **Change what piko may do**, which opens the picker in the message box. The person picks; the button changes and sends nothing. No chip offers a retry of that step. piko gives the refusal no code, so it is read from the step's result in piko's words, the same from piko 0.9.0 to 0.18.1: "is not available in read-only mode" (or plan mode), "plan mode only allows edits to plan files" and "mode allows only non-mutating shell commands" (`web/src/pwcode/modeRefused.ts`, `server-go/internal/chat/moderefused.go`). A shell command is folded into the run's line, which says how many failed; the note shows once the run is opened.

A step piko ran and that failed is drawn failed (a red dot, piko's words under it), on the Code page and in a chat, while the turn runs and opened again. piko sends no flag for a call of its own tools that failed (isError stays unset on the watcher feed, and the session's history has none), so a step's result is read in piko's words, as pw v8.6.0 and piko's source give them: "Error executing <tool>: ..." where the tool ended with an error (wrong arguments, a missing folder, permission denied, a full or read-only file system), "Error: ..." where piko did not run it (an edit whose old text is not in the file, an unknown tool), a last line "Exit code: N" for a shell command that ended with an error, "Error fetching URL" or an HTTP status of 400 or more for a fetch, and "ripgrep error" for a search. piko cuts a result over 50 KB in its middle and adds a notice after the end it keeps ("... output truncated to 50KB ...", where it saved the whole output); the exit code is the last line before that notice, on the feed and in the history alike. The server keeps 4,000 characters of a step's result and sets its status from the whole result. Of a shell command it keeps the start and the end (`keptResult`), so the exit code and what the command wrote to STDERR stay; a command saved before kept only its start and may no longer show its exit code, and the page never turns such a step from failed to done. Under a failed command the page says why (`web/src/pwcode/commandFailure.ts`, `session/FailedCommand.tsx`): its exit code, then the last lines of STDERR, or of the output where there are none; a stream piko kept only the start of ("[output truncated]") gives no lines, and a saved result without its exit code says only that the command ended with an error. The package's own line under a failed step is the first line of its result, so the page hides it there and draws its own under the row, and above the output of the step opened (`FailedCommand.css`). A command's own output comes as it printed it, so its lines end with a line break; piko's own words for a shell call it did not run are one line without one, and that tells them apart: a command that printed a line beginning with Error, and went through, is done. ReadFile numbers its lines and WebFetch puts the HTTP status first, so a file or page that begins with Error is never a failure. A write or edit that failed shows piko's words in place of the change it asked for. The server reads a step so while the reply streams and from piko's history (`server-go/internal/chat/stepfailed.go`); the page reads it the same way for the Code page and for a chat saved before (`web/src/pwcode/stepFailed.ts`, `stepFailed.css`), since the package's own reading knows only "Error:" and the exit code.

A Studio tool that failed and sums itself up only as "error" (or "failed") is stored and streamed with the tool's own words in place of that word: the first line of its result, without "Tool error: " (`shownSummary`, server-go chat loop.go). A chat saved before keeps "error".

### Pictures and tokens in a piko chat

- A picture pasted, dropped on the chat or added with **+** goes to piko's model; a large picture is scaled down to fit. A message with a picture shows in the chat as it is sent, and the line over the message box says **Uploading the image** until the picture is there and the message has gone to piko. Where the picture does not upload, the message is not sent: its words and picture are back in the box, with a line that says why. A picture in the chat opens larger on a click.
- The status panel's **Tokens** card shows what the session has used, as piko in a terminal counts it: the context in use against the model's window, and the input and output tokens of the session, its main conversation and each subagent. It updates as each reply is written. A session that ran before the Studio opened shows its totals at once, and its context at once where piko on its machine reports it, else after its next reply.
- piko does not report cache reads and writes, so the card has none. On a phone, **Tokens** in the **…** menu opens the same counts. A session on the Code page shows them too.
- The line under the message box says how full the conversation is only once it matters: from piko's own warning level where piko reports one, else from 70 percent of the model's window. It opens the counts.

### Approvals and steering in a piko chat

- When piko asks to run a command, the chat's view shows piko's own approval bar over the message box, with **Yes, allow this command** and **No, deny this command** (the words are piko's, from `@parallelworks/piko`). A plan shows with **Approve plan** and **Keep planning**; what is typed under it goes back with **Keep planning** (`web/src/pwcode/session/PlanAnswer.tsx`). Where that view is not shown, the chat page's banner asks the same with **Allow** and **Deny**, or **Approve** and **Reject** for a plan (`web/src/components/PWCodeEngine.tsx`). Hidden characters in it show as marks, and the bar counts them. An answer in piko on the web works too, and the bar leaves when either answers. Escape interrupts the turn. A turn runs on when the page reloads.
- A message sent while piko works steers the turn. It waits over the message box with **reaches the agent after its current step**, and **Send now** there has piko read it at once, as Ctrl+Enter does in piko in a terminal: a reply being written is cut short and asked again with the message, a running shell command or subagent moves to the background, and any other step finishes first. **Edit** takes it back until piko reads it.
- Where piko on the machine is too old for Send now, pressing it says so, and it is not offered there again until the page reloads; the message is read after the current step all the same. One sent while a new chat's session is being made waits until the session is there.
- Each message a turn read is kept in the chat after the turn's first one and before its reply, so a chat saved to a library, exported, searched or continued with the Studio's assistant has it; a chat from v1.236 or before gets them when it is opened.
- **/accounts** opens the AI accounts piko can use on that machine, with their usage, where they can be switched.

### Messages that did not reach piko

- Stopped before piko's first word, the message stays in the chat once, with **Stopped.** under it, in every window that has the chat open and when the chat is opened again. It does not come back into the message box. A message with a picture or a long paste, or one in a session not opened from a chat, comes back into the box; one the chat did not keep that way comes back once the chat has been checked, within a few seconds.
- A message that did not reach piko, and that others were sent after, shows over the message box in the open chat, without opening it again, with its words, the names of its files, and **Not sent. Retry sends it at the end of this session.** **Retry** sends it to the session after a turn that is running, and it goes from the list: words alone go as the message box sends them, and a message with files goes the way the chat sends one, with its files. **Dismiss** puts it away without sending it. The chat keeps that, so it stays away in every browser, and the message stays in the chat's history.
- Where piko stopped during a reply (it was stopped or upgraded, or the computer restarted), the chat no longer shows the reply as still being written: it shows what piko kept of the turn, with each tool call's arguments and result as in a reply the chat followed. A call piko kept no result of shows as failed. Where piko kept nothing of the message, it shows on the **Not sent** card, with why the reply did not finish. Where piko kept the message, a line over the message box says why the reply did not finish, with **Retry**, which sends the message again once; the line goes once another message follows.
- A message sent during that reply that piko never kept (one it took to steer the reply, or one waiting for the reply to finish) shows on its own **Not sent** card after that turn, also where the person had left the chat or closed the page meanwhile; it shows once the chat is opened again if piko could not be asked as the reply ended. **Retry** sends its words at the end of the session; where the message had a picture, the card says the Studio did not keep it and that **Retry** sends the words without it.
- A message that waited behind a first message that failed shows on a **Not sent** card too, and that message's **Retry** does not take it along.

### Opening the session elsewhere, tools and instructions

- **Open in piko on the web**, in the **…** menu at the top right, opens the session in ACTIVATE to follow or continue it there. **Open on the Code page**, in that menu, opens it on the Code page, where the Studio knows the session's machine.
- piko searches with the index, reads files, writes reports and other files into the library, applies labels, runs workflows, and starts delegated work with the Studio's tools. Tools that only read, and delegating, run without asking; those that write ask first, and kinds switched off under **+**, **Tools** stay off. The menu says whether the session has them. Deletes, cluster changes and transfers stay with the Studio.
- In a folder of the Studio's, such as My library, the Studio keeps a section in that folder's `AGENTS.md` that tells piko to search with the index first. The person's own text in the file stays.

### piko's sign-in on a machine

piko on a cluster reaches its models through ACTIVATE with the pw CLI's sign-in on that machine. A machine whose piko is not signed in, or whose sign-in expired or was revoked, is marked **!** in the machine list, with **piko not signed in to ACTIVATE**, and listed under **piko sign-in to ACTIVATE** in the status panel's **Connections**. A message is held until piko is signed in, with its words kept in the box; sending again checks once more. Where piko there turns out not to be offered within a few seconds of the hold, as when the Studio then finds its daemon signed out, the message held goes on, so the chat says why. Where the Studio cannot reach the machine, it says that instead.

When a person signs in to ACTIVATE in the Studio with a code, and piko on the Studio's own machine is not signed in, that follows in the same place as **Step 2 of 2**. **Not now** leaves it for later.

After **Sign piko in on** and the code is approved, the Studio checks that the sign-in is the person's, has the sessions they already have open there use it, and marks the machine signed in. Until the code is approved, nothing is saved. A code nobody approves expires after about fifteen minutes. One sign-in runs at a time for a person and a machine; another tab of the Studio, or the page after a reload, shows the same one with its code.

The sign-in is the pw CLI's own, saved on that machine in the person's home folder, in `~/.config/pw/credentials`, readable only by their account there (mode 600), and also by root and anyone with sudo on that machine. It renews itself while it is used, and lapses after 30 days unused, or 90 days at most. Nothing of the Studio's own sign-in goes to the machine. ACTIVATE is to sign piko in on cloud clusters itself, as it does for workspaces; once it does, this step will not be needed.

After a sign-in by hand (under **Or sign it in by hand**, `pw auth` with the Studio's ACTIVATE host, or `pw auth --with-api-key`), piko there uses that sign-in from then on: a session it starts afterwards has it with nothing restarted, and **Check again** has the chat's session on the Studio's own machine read it too. If a session already open there still cannot reach a model, running `pw code daemon stop` there while no reply is running, then sending again, starts piko again with the sign-in.

A reply that fails for want of a sign-in shows the same steps in its place, with what piko said under the reply's details. A reply stopped in the session's own view, in piko on the web, says **Stopped.**

### piko on your computer

On a Studio of one person's own, run as their own account, the Studio can install piko. It is not offered on a Studio people sign in to, nor where an administrator turned it off.

- **Install** is offered from **piko** at the top of a chat, or **Use piko** in **Getting started**. The Studio downloads pw, which carries piko, from the ACTIVATE platform, and checks it against the platform's signed list before it runs anything. It goes in `~/.local/bin`, with piko beside it. **Also use piko in a terminal** adds one line to the shell's start file; without the tick, nothing of the shell is changed. Nothing is installed until **Install** is pressed.
- If the platform cannot be reached, the dialog says so with the name it tried, such as "activate.parallel.works could not be reached. Check the connection.", with what the network said under **Details**, and **Try again** looks again.
- **Update**, in **Settings**, **piko**, never cuts a reply short: while one runs, it offers to wait for it.
- **Remove piko**, in the same place, takes away the pw the Studio installed, the piko beside it and the line it added to the shell's start file, if it added one. On Linux that line stays where the Studio's own command in `~/.local/bin` also needs it. Sessions stay saved, and the page says what it took until piko is installed again. Before removing, the dialog says that reaching clusters and signing in to ACTIVATE stop working here only where this Studio is signed in to ACTIVATE or has a cluster through that pw.
- Once piko is not installed, **Settings**, **piko** says what it answers with once it is: with an ACTIVATE sign-in, ACTIVATE's models or an endpoint given to it; without one, an endpoint given to it, or ACTIVATE's models after a sign-in under **Settings**, **Accounts**.
- piko in a terminal can also read web pages without asking. In the Studio, a chat on the person's endpoint cannot; commands it runs still ask first, except in the Auto and Bypass modes.

### After piko is gone from this computer

- A piko chat on this computer whose piko no longer answers, after **Remove piko** or after pw was deleted outside the Studio, says in one line that piko is not on this computer any more, with **Install piko** where the Studio can install it. A piko that still answers, such as one started from a terminal with a pw the Studio does not find, goes on as before.
- A chat open as piko goes shows that line as soon as the Studio learns it, without leaving the window, a chat on the ACTIVATE account as well as one on the person's own endpoint: the first message sent after pw went is refused with that line and **Install piko**, and with no note on the Studio's tools. A message piko never got stays in the box as it was sent.
- Pictures that went with it, or were waiting in the box, are shown under the line, kept to go with the message, and are back in the box once piko is installed: send it again then, and piko gets it once, with its pictures. A picture taken out with its **×** under the line is not kept.
- The chat does not try to reconnect, and what is typed stays in the box; sending checks once more whether piko answers. Once piko is installed again, the same chat goes on, with no restart of the Studio; when the install dialog closes, the chat's box has the focus again, so Enter sends what is in it. Choosing **Studio** in the chat's menu has the Studio answer that chat from the next message.
- On Windows, where pw is in its folder but this Studio does not run it yet, the line offers **Choose it in Settings** in place of **Install piko**. Where pw is found but will not start, the line stays, alone, until pw changes, a message is sent, or the chat is opened again. Where an administrator turned the offer off, the line has no **Install piko**, and the menu still offers **Studio**.

### piko on Windows

Where pw is not on this computer, the step is **Install pw yourself**: it gives one Windows PowerShell command to paste. Where the ACTIVATE platform has pw v8.6.0 or newer, the command runs the platform's own installer for Windows (`irm https://<platform>/cli/install.ps1 | iex`). On an older platform it downloads pw from the platform, keeps it only where it matches the platform's signed list, and adds its folder to the person's own Path. piko on Windows needs bash, which comes with Git for Windows.

## AI features

The `aiEnabled` setting (`PUT /api/settings {aiEnabled}`; the client config carries it) is on unless a deployment sets `AI_ENABLED=0` or saves it off. Settings, General has the switch on its AI features tab, which saves as it is switched, beside the mission, the suggested questions and the captioning model.

### What turns off with AI features

- Assistant and Agents leave the sidebar, and a link to either opens the first page shown. The wizard and Settings also take them out of the `sections` setting, and put them back when AI features are turned on; their switches under Sidebar are not shown meanwhile. Their views are not mounted, so nothing of theirs polls the server, and the guide leaves out its Assistant and Agents pages.
- The footer drops its model line, and the status panel its Model card, agent activity and attached MCP servers (it stops asking `/api/delegated`, `/api/fleet` and `/api/settings/mcp-servers`). The Library drops Suggest labels and Add to chat, and Stats its Studio activity card (chat conversations, transcripts and attachments).
- Settings hides the sections whose every setting is the assistant's: Assistant tools and Extensions; their addresses (`#view=settings:tools`, `ext`) open General, AI features, with the address rewritten to `#view=settings:ai`. Feature previews stays, in the Studio group. The AI features tab keeps the switch and one line on what it adds; the personal-key options, the mission, the suggested questions and the captioning model return with it. Indexing, Building drops image descriptions.
- External access keeps MCP (the caller brings its own model, and `/api/mcp` does not depend on `aiEnabled`) and drops delegation, attached MCP servers and the grounded model, which `/v1` refuses while off. Model access is left out (`#view=settings:access` opens Accounts), and Accounts keeps the ACTIVATE card (pw CLI, sign-in, API key, the deployment's credential) without the Models row, the OpenAI-compatible endpoint card and subscriptions.
- Settings reads `/api/chat/models`, `/api/chat/tools`, `/api/extensions`, `/api/tasks/runtime`, `/api/rag/endpoint`, `/api/rag/calls` and `/api/settings/mcp-servers` only while AI features are on. Switching them on brings all of it back without a reload.
- `POST /api/chat/stream` answers "AI features are off in this Studio." as the reply's text and ends, without calling a model or recording the turn. `GET /api/chat/models` lists no models, with that message as `error`; `GET /api/ai/health` answers `status: "off"`; `/v1` refuses with 403; `POST /api/kb/label-suggestions` refuses with 409; indexing captions no images.
- Search, the library, query, statistics, history and the MCP endpoint are unchanged.

### The shared library while its folders' permissions close it

- While a message about the shared library would be refused for its folders' permissions, the shared library in `GET /api/config`'s `libraries` carries `assistantWhy` (`foldergate.AssistantWhy`): the refusal's subject for that viewer, which the empty chat shows in place of its subtitle where its scope, or a new piko chat's library, takes the shared library in, with no starters.
- Where the shared library is the viewer's only library, the line says the assistant answers without a library and that a library of their own has it read their files; the chat shows no starters and the line under its message box says **Searches no library**. It follows the gate: none with the setting off, and none once the assistant reads the library as the person. A refused `POST /api/chat/stream` shows its reason alone. piko's notice that it could not reach the Studio's tools names the Studio's own sentence where the Studio refused it, once where every address it tried gave the same.
- While the gate is on, the shared library in `GET /api/config`'s `libraries` also carries `closedWhy` (`foldergate.PagesWhy`), keyed by part: `query` and `map`, the sentences `POST /api/query` and `GET /api/kb/semantic-map` would be refused with for that viewer; `stats`, one sentence for both, which the Stats banner shows; and `attachments`, only where the viewer's attachments would go into the shared library (an administrator with no My library of their own), what `POST /api/chat/attachments` would answer.
- Query shows its sentence below the editor, where a run's error shows, where its scope takes the shared library in, and the chat's Attachments panel its own. Where the setting is not known, each part carries the not-known sentence for someone who is not an administrator. None with the setting off.

### The assistant's routes while the setting is on

- While the setting is on, the assistant's routes (`POST /api/chat/stream`, `POST /api/chat/steer`, piko's `continue` and `restart`, `/api/mcp` and a harness's `POST /api/harness/<id>/v1/chat/completions`) go on closed to the shared library in place of being refused (`foldergate` `Others` and `Every`), for administrators too; one that names the shared library alone, as `library` or `pwcodeLibrary`, is refused.
- The chat's scope is then the viewer's other libraries (`chat/leftout.go`): `all` is each of them, and none left is no library at all, never the main one: the prompt says so, no tool that reads a library is offered, and the Studio searches nothing first. `library: null`, which the page sends for someone with one library, names none, as without the key.
- A piko session made in such a chat lists no library tool over `/api/mcp`, as its token says (`chatToken.NoLibrary`), and `/api/mcp` resolves the viewer again once the token names the person (`platform.ForgetViewer`).
- A piko session made for such a chat is told in its own instructions that the shared library is left out for now (`sessionClosedNote`; a relayed session's instructions and a harness's first message too), worded to stay true should the setting go off while the session lasts: a Studio tool that answers from the library then means it may be used; what goes with the person's message says only a scope they set, without the shared library.
- A message to the assistant in a chat that began before the setting came into use is refused with a sentence, and continuing a piko session from before in a chat answers 409. A piko chat's session from before still answers from what it holds, through the Code page's own message route, which stays as it is, and each Studio tool call it makes over `/api/mcp` is refused with the same sentence.
- The line is the choice's `inUse` (`config.IndexAccess.InUse`, `app.FolderInUse`): the start of the process (`app.StartedAt`) with the index lock at the first start to put it in use, kept by later starts, by the rebuild for a library moved and by **Check again**, and cleared when it goes off or a start with another main folder finds it off; not `at`, which moves with each change. Known, it is the line by itself, so a start with its clock set back does not move it.
- `inUse` is taken only where the choice is on and for this folder; where it is not known (the record unreadable, the choice lost, another folder's choice, or required with nobody having chosen), the line is this process's start, since a request is closed only where the setting is on or not known, as it has been since then. A chat begun after the choice was saved but before that start read the library as before, and counts as before.
- `task_status`, `agent_sessions`, `agent_steer`, `agent_goal` and `agent_approve` are refused on a closed call, as `agent_status` is: sessions and tasks delegated before may work in the library's folders as the Studio's account.

### The personal model key with sign-in off

- With sign-in off the personal model key routes act for the one user, and their answers carry `single: true`: `GET /api/me/model-key` reports the key (`mode`, `last4`, `baseUrl`), `POST /api/me/model-key {key, baseUrl, endpoint}` saves it, `POST /api/me/model-key/clear` removes it, and `POST /api/me/model-key/test {key, baseUrl, endpoint, model, tools}` asks the endpoint's `/models` (see Endpoint options under Settings, Accounts for `endpoint`, `model` and `tools`).
- The test answers `status` `ok` with `models` and the model `ids` (at most 500), `ok` with `models: 0` for an endpoint that offers none, `auth` for a refused key, or `unreachable` with a `message`, and a base URL that is not http(s) is a 400.
- A 404 sets `notFound` to the URL tried, and the message names it and says what to do: on the ACTIVATE gateway path (`…/api/openai/v1`), that the host is not an ACTIVATE platform and an OpenAI-compatible service goes under OpenAI-compatible endpoint; on a base URL that ends in `/chat/completions` or `/models`, the base URL without it; on one that already ends in a version such as `/v1`, that the endpoint may not list its models and model names can be typed under Advanced; on anything else, the same address with `/v1`.
- The key is kept in the vault beside the index (`user-credentials.json`), encrypted with the `.credentials-secret` beside it, since there is no sign-in to tie a browser cookie to; the startup scrub of personal entries keeps it while sign-in is off. A request without a user then uses it wherever a user's key is used: chat, the model listing, the footer's health check, and label suggestions. With sign-in on, or with `DISABLE_PERSONAL_KEYS=1`, nothing changes.
- The wizard saves the default model it offers as `ragDefaultModel`, the default for label suggestions and the grounded model, and as the chat's remembered model in the browser (`aiChat.model`). Settings, Accounts appears on a single-user install for the endpoint.

## Using it from other tools

The deployment serves an OpenAI-compatible endpoint with two models:

| Model | Does | Suits |
|---|---|---|
| `studio-agent` | runs the full assistant and returns a finished answer with citations | tool-calling clients such as piko |
| `studio-rag` | adds retrieved, cited context to one fast model call | plain chat clients and scripted questions |

Settings, "External access" chooses which of the two appear in model lists (`studio-agent` by default); both can be called by name either way. `studio-agent/<model id>` pins the underlying model for a request. The same section can publish the endpoint into the platform's chat and provider catalog, shows the registration state and the exact model ids, and logs recent calls with the model used, the credential, the retrieval terms, and the timing. The MCP endpoint and the command to add it to piko are there too. Inside the Studio's own chat the published models are hidden, since the chat already has the same grounding.

`studio-agent` never runs a custom tool, with sign-in or without, since any key the model gateway takes reaches `/v1`; on a Studio of one it keeps its other tools, and custom tools run in the Studio's own chats. Where people sign in, `studio-agent` is refused, and `studio-rag` answers only people of this Studio, each calling with their own ACTIVATE key: someone who has signed in here or an administrator, as the platform says of the key. Anyone else, and a call with no key or the Studio's own, gets 403.

Where people sign in, answers draw on the main library and on no one's own library. The endpoint is not published to the platform's catalog there, since the platform calls it without the caller's key; Settings says so in place of the Register button.
