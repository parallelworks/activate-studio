# Workflows tab

The Workflows tab offers a set of ACTIVATE workflows chosen for this Studio. Each appears as a tile; opening one shows the workflow's own input form, and Validate or Run submits it to the platform. The assistant sees the same set: `list_workflows` lists those workflows first, marked `offeredHere`, marketplace and GitHub entries included, and `get_workflow`, `workflow_configs`, and `run_workflow` accept every kind of entry.

The tab appears only when the Studio can reach a platform with the viewer's own ACTIVATE credential (on a Studio of one, the pw CLI's sign-in or `PW_API_KEY` counts as theirs). Without one it says **Sign in with ACTIVATE to use this**. A Studio running anywhere else does not show it.

## Choosing the set

An entry is one of three kinds:

| Entry | Runs |
|---|---|
| `name` | a workflow saved on the account; a viewer without it can add a copy from its tile |
| `marketplace/<slug>` | the marketplace workflow, by slug, with no copy in anyone's account |
| `github.com/<owner>/<repo>[/path][@ref]` | a workflow file in that repository, with no copy in anyone's account |

An administrator picks workflows in Settings, Workflows, from the workflows on the platform account the Studio is deployed under (a site deployment offers from that site's workflows), from the marketplace, or from a GitHub repository. Order in the list is the order of the tiles. A name that is no longer on the account is flagged there and shown as an unavailable tile.

At deploy time, the Offered Workflows input (environment variable `STUDIO_WORKFLOWS`, comma-separated names) sets the initial list. A list saved in Settings takes its place; clearing it in Settings returns to the deploy-time list.

## GitHub workflows

A GitHub entry reaches workflows that are never published to the marketplace, such as the component workflows in a repository of building blocks (a design of experiments, a design explorer) that other workflows call. A directory provides its workflow file in one of two layouts:

| Layout | Entries |
|---|---|
| `<dir>/workflow.yaml` (or `.yml`) | one, the directory or the file |
| `<dir>/yamls/<variant>.yaml` | one per variant file; a directory with a single variant can be named by directory |

`pw workflows run` takes a directory only when it holds a workflow.yaml, so the Studio resolves an entry to its file and runs that, ref included: `github.com/parallelworks/workflows/workflows/doe@canary` runs `github.com/parallelworks/workflows/workflows/doe/yamls/general.yaml@canary`. A directory with several variants is refused until one is named.

In Settings, Workflows, From GitHub takes a repository, a directory, or a file, as an entry or a GitHub link (`https://github.com/<owner>/<repo>/tree/<ref>/<path>` is rewritten to `github.com/<owner>/<repo>/<path>@<ref>`), and lists every workflow file found under it with the title and first paragraph of its directory's README. Ticking one adds it to the set. Tiles take the same title and summary, and the first PNG, JPEG, or WebP in the directory's `thumbnails/` as their icon (SVG is skipped).

The Studio reads repositories through GitHub's public API, which allows 60 requests an hour from one address without a token, and caches each repository's file list for 10 minutes. Set `GITHUB_TOKEN` on a Studio that browses often. Forms show for public repositories only; a private repository still runs, through the platform's connected account.

*Access to account variables:* a workflow can declare `permissions` in its YAML (`'*'` is every account variable). The platform runs it only with `--trust`, after which the grant stays with the repository until `pw workflows permissions revoke` removes it. The tab shows the requested access above Run and Validate, which stay disabled until the viewer ticks the approval; a validation needs it too. The assistant's `run_workflow` returns the requested access without running, and runs with `trust: true` only after the user approves in the conversation.

*Configuration or system:* for a workflow with saved configurations, `run_workflow` submits nothing until the launch names a configuration (`config`) or a system (`resource`), or the inputs fill the workflow's compute-clusters input. Otherwise it returns the configurations to choose from. A launch left to the workflow's default system can fail minutes later in a step that reads the system's details.

## Who a run belongs to

Workflow records on the platform are per user, and a run uses the caller's credential. A viewer with their own platform key runs their own copy of each workflow, under their own allocation and permissions. When a viewer lacks a curated workflow, the tile's form offers to add it: the Studio copies the deployment account's definition into the viewer's account with `pw workflows create`. On a Studio several people use, a viewer without a key of their own runs nothing: the deployment's credential is never lent to a person, so no run goes under someone else's account and allocation. The curated list itself is read from the deployment's account, which the Studio uses only to read those definitions.

Only workflows in the set can be run from the tab; any other name is refused with 403.

## The form

The form is the platform's own renderer from `@parallelworks/ui`, fed by the platform's schema conversion, so conditional fields, groups, and defaults behave as they do on the platform. The workflow's definition is read from the platform API (`GET /api/workflows/<name>`), which keeps the inputs in the order the workflow declares them; `pw workflows get -o json` returns them sorted by name, so it is used only when the API cannot answer. A workflow's saved configurations appear as presets, and a line under the title gives the workflow's source: local (stored in the account), remote (the record's `remote` block: repository, branch, and workflow file; a GitHub entry's repository, ref, and path), or a marketplace item. A few input types read live platform data, and the Studio supplies those:

| Input type | In the Studio |
|---|---|
| `compute-clusters` | a list of the viewer's clusters; submitted as the cluster's `pw://` reference |
| `dynamicPartitionDropdown` | the partitions of the chosen cluster, with free nodes |
| `bucket` | a list of the viewer's buckets |
| `dynamicAccountDropdown`, `dynamicQOSDropdown` | text inputs, since the platform API does not list Slurm accounts or QoS; a preset fills them |
| `editor` | a text area |
| Kubernetes and instance types | text inputs |

A form that defines a layout in `$meta.layout` (sections, stacks, and responsive grids, at the top of the inputs or inside a group) is drawn with it, here and in the side view's Form tab. Grid columns follow the width of the form, not the window, so the narrow side view gets each grid's `base` columns. The layout's scoped `css` is applied; the renderer accepts only layout and appearance properties and drops a block that has any other. The workflow composer leaves the source workflows' layouts out, since each names its own workflow's fields.

Recent runs from the tab are listed below the tiles with their state.

## README

A workflow kept in a repository shows its README beside the form, or below it on a narrow window. Each kind of entry names where its README lives:

- an account workflow from a repository, including a copy of a marketplace workflow, names its repository, branch, and README path in its record's `remote` block;
- a marketplace entry names them for each version, and the Studio uses the version tagged `latest`;
- a GitHub entry reads the `README.md` in its workflow's directory.

The README is read through the platform's repository route (`/api/repositories/readme`) with the viewer's key, which reaches private GitHub repositories and projects on registered GitLab servers. A GitHub README falls back to the raw file host. Relative images are served through `GET /api/workflows/item/asset`, which reads image files from the same repository with the same key. Other relative links go to the file's page on the repository's site. A workflow defined only on the platform has no README, and the page shows its description.

## Sessions

Workflows often open a session: a design explorer, a notebook, a remote desktop. The tab lists the viewer's running sessions above the recent runs, with the run that opened each, and the runs table names each run's session; clicking a session opens it. The list comes from the platform API (`GET /api/sessions`) with the viewer's key, because the CLI's session output leaves out the field that ties a session to its run in older releases. A session that a job registers for itself, such as a study viewer or a model server, can come back with no run recorded; it is then matched to a run by name, since those workflows name it `<prefix>-<run id>`.

From the Sessions list, a session the Studio can relay (see the side view below) opens in a side view on the page, with the same tabs, **Pop out**, and **Hide** as the chat's; **Window** opens it in a window of its own (the same window again if it is already open) and **New tab** in a new tab. A session served only under the platform's address opens in a window. A run's id in the runs table opens the run's Form, Graph, and Session tabs in the same side view, and a run started from a tile's form opens there when it is submitted. When the Studio itself is open inside the platform's page, **Open** opens the session's page on the platform (`/sessions/<user>/<name>`) in a new tab instead: the platform shows the session embedded there, and a window opened from inside the platform's frame would inherit that frame's restrictions. The browser signs in to each session's host through the platform's login page, which refuses to load in a frame, and on a customer platform a session that had been signed in still refused its frame. A window of its own loads every session the way the platform's own pages do. The platform can embed a session because its page is the outer page: it reads its own login and gets a one-time sign-in pass for the session through `/me/embed`. The Studio is on another site, so the browser does not send the platform login to that route from the Studio, and the route accepts no API key or CLI token. Embedding sessions in the Studio needs a way for the Studio to get that pass, such as delegated sign-in through the platform's OIDC applications.

In chat, `list_sessions` and `watch_run` give the assistant each session with the markdown that shows it, `![name](/?embed=session&user=<owner>&name=<session>)`: a card with the session's state and buttons that open it. When a run launched from chat opens a session, the run watcher adds it to that conversation once it is running.

## The side view

When a reply launches a workflow, a side view opens beside the chat and follows the run. **Form** shows the workflow's form filled with the inputs the run was given, as the platform drew it. **Graph** is the platform's graph of the run, its jobs colored by state and refreshed every few seconds until the run ends (`GET /api/runs/item?slug=`, which reads `/api/workflow-runs/<slug>` with the viewer's key). **Session** shows the web session the run opened, such as a study viewer, inside the pane. The pane moves from the form to the graph to the session as each becomes worth watching, unless the viewer picks a tab. A conversation opened later starts with the side view hidden and a button to bring it back; it follows the newest run that `run_workflow`, `watch_run`, or `workflow_run_detail` named.