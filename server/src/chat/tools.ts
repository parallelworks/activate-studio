import { execFile } from 'node:child_process'
import { recordRun } from '../runs.js'
import { withWorkspace } from '../workspace.js'
import { AsyncLocalStorage } from 'node:async_hooks'
import fs from 'node:fs/promises'
import path from 'node:path'
import { EXTRACT_CACHE, gufiInstalled, isMissingCli, KB_ROOT, MAX_PREVIEW_BYTES, NO_CLI_MESSAGE, PROJECT_ROOT, PW_CLI } from '../config.js'
import { REMOTE_PREFIX } from '../userLibraries.js'
import { cachedText, classify, listDir, readFileContent, KbError } from '../kb.js'
import { getLibrary, lacks, type Library } from '../libraries.js'
import { INDEX_TEXT_CAP, indexedTextState } from '../gufi.js'
import { openOriginal, OriginalUnreachable } from '../originals.js'
import { annotateHits } from '../tags.js'
import { effectiveSettings } from '../settings.js'
import { composeWorkflows } from '../workflowCompose.js'
import { agentBody, extAgents, extSkills, extTools, skillBody } from '../extensions.js'
import { callRemoteTool, isRemoteTool, remoteToolSpecs } from '../mcpClient.js'
import { parseWorkflowEntry, entryTitle } from '../workflowEntries.js'
import { workflowDefinition } from '../workflowsTab.js'
import { browseGithub, githubSummary } from '../githubWorkflows.js'
import { gatewayKey } from './gateway.js'
import { type GufiCommand, traced } from '../gufiTrace.js'
import { ASKS_FIRST_TOOLS, asksFirst, platformToolSpecs, prepareArgs, runPlatformTool } from './platformTools.js'
import type { CitedFile } from './citations.js'
import { HIT_SNIPPET_MAX, LISTED_MAX, type FolderListing, type SearchHits } from '../conversations.js'

export interface ToolSpec {
  type: 'function'
  function: {
    name: string
    description: string
    parameters: Record<string, unknown>
  }
}

/** What each built-in actually executes, shown in the Settings tool
 *  catalog so "built-in" is not a black box. */
export const TOOL_CALLS: Record<string, string> = {
  search_kb: 'gufi_query full-text (fts5 words), filename, and vector (sqlite-lembed gvec) searches over the index, blended and label-annotated; grep -ri over the knowledge base when no index exists',
  read_kb_file: 'reads the text the index holds for the file (gufi_query on its words table: extracted text, OCR, or a plain text file\'s contents, on another system too), else the library\'s extraction cache; a plain text file the index has no text for is read from the original',
  read_original: 'opens the original file at its library\'s own location (this computer, or over ssh on the library\'s host), then on the host the library names for reading originals, over ssh as the user; plain text as it is, and the extraction cache\'s text for documents and images here',
  list_kb_dir: 'directory listing under the knowledge base root',
  query_corpus: 'canned gufi_query aggregations over the per-directory index databases',
  get_labels: 'reads the user.studio.tags xattr maps cached from the filesystem',
  write_kb_file: 'fs write into the knowledge base (path-checked, excluded dirs refused) followed by an incremental reindex of the touched subtree',
  suggest_labels: 'reads the first ~1200 characters of each unlabelled file and asks the deployment model to propose labels from the existing vocabulary (proposals only, nothing applied)',
  apply_labels: 'setfattr user.studio.tags on the main library\'s paths plus an in-place upsert into the index databases; another library\'s labels are kept by the Studio',
  list_workflows: 'pw workflows ls, plus the marketplace and GitHub entries in this Studio\'s collection',
  list_github_workflows: 'GitHub tree and README reads for a repository (no platform call)',
  get_workflow: 'pw workflows get <name> -o json',
  serve_model: 'pw workflows get/run on the deployment-configured serving workflow for the engine (settings key serveWorkflows)',
  run_workflow: 'pw workflows run <name> (dry-run validation unless a real run was requested)',
  workflow_configs: 'pw workflows get <name> -o json, reading its saved input configurations',
  hpc_environments: 'pw environments ls (scheduler partitions, limits and required fields per system)',
  watch_run: 'pw workflows runs view <id>, polled until the run changes or exposes a session',
  workflow_runs: 'pw workflows runs ls',
  list_sessions: 'GET /api/sessions on the platform with the user\'s key',
  agent_sites: 'pw clusters ls',
  agent_sessions: 'GET /v1/sessions on the site\'s pw code daemon',
  start_agent: 'pw ssh to the site, then POST /v1/sessions, a message, and /goal on its pw code daemon',
  agent_status: 'GET /v1/sessions/<id> and its state on the site\'s pw code daemon',
  agent_steer: 'POST /v1/sessions/<id>/direction or /messages on the site\'s pw code daemon',
  agent_goal: 'POST /v1/sessions/<id>/goal on the site\'s pw code daemon',
  agent_approve: 'POST /v1/sessions/<id>/approvals/<approval> on the site\'s pw code daemon',
  agent_stop: 'POST /v1/sessions/<id>/interrupt on the site\'s pw code daemon',
  workflow_run_detail: 'pw workflows runs get <id>',
  compose_workflow: 'reads each source workflow with pw workflows get, then emits a workflow that runs them as `uses:` subworkflow steps',
  validate_workflow: 'parses the YAML (inline or a knowledge base file) and validates it against the platform\'s /workflow.schema.json',
  pw_help: 'pw help <command>, which runs no command',
  list_clusters: 'pw cluster ls -o json',
  hpc_status: 'GET against the configured Status Monitor REST API (fleet, cluster-usage, placement, insights, storage, events)',
  cluster_command: 'pw ssh <resource> <command> (read-only scheduler guidance; state changes only on explicit request)',
  show_in_viewer: 'no external call; returns viewer deep-link or inline-embed markdown',
  studio_docs: 'reads one of the documents under docs/ in the app installation',
  use_skill: 'loads extensions/skills/<name>.md into the conversation',
  delegate: 'spawns concurrent pw code one-shot agents with a server-enforced ceiling and depth limit; results are written under tasks/ in the corpus',
  task_status: 'reads the in-memory task board and its subtask tree',
  list_storage: 'GET /api/storage on the platform with the user\'s key; each item reduced to its name, display name, category, type, owner, cloud, region, size, status, attachment, URI, and group',
  start_cluster: 'POST /api/organizations/<organization>/users/<user>/clusters/<name>/provision on the platform with the user\'s key, after the user approves the call in the chat',
  resume_cluster: 'POST /api/organizations/<organization>/users/<user>/clusters/<name>/resume on the platform with the user\'s key, after the user approves the call in the chat',
  stop_cluster: 'POST /api/organizations/<organization>/users/<user>/clusters/<name>/stop on the platform with the user\'s key, after the user approves the call (or chooses destroy_cluster instead) in the chat',
  destroy_cluster: 'POST /api/organizations/<organization>/users/<user>/clusters/<name>/destroy on the platform with the user\'s key, after the user approves the call (or chooses stop_cluster instead) in the chat',
  cancel_workflow_run: 'POST /api/workflow-runs/<slug>/cancel on the platform with the user\'s key, after the user approves the call in the chat',
}

/** The documents studio_docs can read, by the name the model passes. */
const STUDIO_DOCS: Record<string, string> = {
  help: 'HELP.md', reference: 'REFERENCE.md', deploy: 'DEPLOY.md', architecture: 'ARCHITECTURE.md', customization: 'DEPLOY.md', libraries: 'LIBRARIES.md',
  workflows: 'WORKFLOWS.md', agents: 'DELEGATION.md', 'multi-user': 'MULTI-USER.md', macos: 'MACOS.md', updates: 'UPDATES.md', extraction: 'EXTRACTION.md',
  'extdb-preview': 'EXTDB-PREVIEW.md',
}

export const TOOL_SPECS: ToolSpec[] = [
  {
    type: 'function',
    function: {
      name: 'search_kb',
      description:
        'Full-text and semantic search over the connected knowledge base. Returns matching file paths with snippets. Use this before answering questions about the knowledge base content. Use query for a plain search, or name and text for a refined one: name for file and folder names (words, or patterns such as *.docx), text for the words in files and their meaning, with match "all" to look for the text only in files whose name or path matches.',
      parameters: {
        type: 'object',
        properties: {
          query: { type: 'string', description: 'Search terms: plain words, and -word to leave out the files holding it (write "-40" in quotes to search for the number); leave empty when name or text is given' },
          name: { type: 'string', description: 'Refined search: words or patterns for file and folder names, such as "budget *.xlsx"' },
          text: { type: 'string', description: 'Refined search: the words in files, in fts5 syntax (AND, OR, NOT, "phrase", prefix*); also searched by meaning without its operators' },
          match: { type: 'string', enum: ['any', 'all'], description: 'Refined search: "any" lists matches of either kind (default); "all" looks for text only in files whose name or path matches' },
          limit: { type: 'number', description: 'Max results, default 10' },
          tags: { type: 'string', description: 'Comma-separated label filter: only return material carrying at least one of these labels (e.g. "validated" or "research,theoretical")' },
          library: { type: 'string', description: 'Which library to search: an id from list_libraries, several ids separated by commas, or "all" for every library; default the one selected in this conversation' },
        },
        required: [],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'read_kb_file',
      description:
        'Read the text the knowledge base holds for files, by relative path (as returned by search_kb or list_kb_dir): the text in the index, which is what search matched. That is the extracted text of an office document or PDF, the OCR or description of an image, and a plain text file\'s contents. It works when the original file cannot be reached. Each result says its source. It says plainly when the index holds no text for a file; for a plain text file the index has none for, the original is read. The index can lag behind a file changed since the library was last indexed, and holds at most the first 500,000 characters of a file: read_original opens the file itself. To read several files, pass them together in paths in one call: each comes back under its own heading, the first part of each when there are many. To show a file to the user, use show_in_viewer.',
      parameters: {
        type: 'object',
        properties: {
          path: { type: 'string', description: 'Path relative to the knowledge base root' },
          paths: { type: 'array', items: { type: 'string' }, description: 'Several paths to read in one call, up to 25' },
          offset: { type: 'number', description: 'Character offset to start from, default 0' },
          library: { type: 'string', description: 'Which library: an id from list_libraries; default the one selected in this conversation' },
        },
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'read_original',
      description:
        'Open the original file itself, by relative path (as returned by search_kb or list_kb_dir), not the index\'s copy of its text. Use it when read_kb_file says the index holds no text, when the file may have changed since it was indexed, when a file is longer than the index keeps, or when the exact bytes matter. It looks for the file at its library\'s own location first (this computer, or the library\'s host over ssh) and then on the other host the library names for reading originals, over ssh as the user; the result says where it read the file. Plain text files come back as text. A document or an image comes back as its extracted text where this Studio has it (use read_kb_file for the index\'s text of a document on another system). When no host has the file, it says which hosts were tried and why each failed. To read several files, pass them together in paths in one call; offset, and library are as in read_kb_file.',
      parameters: {
        type: 'object',
        properties: {
          path: { type: 'string', description: 'Path relative to the library\'s root' },
          paths: { type: 'array', items: { type: 'string' }, description: 'Several paths to read in one call, up to 25' },
          offset: { type: 'number', description: 'Character offset to start from, default 0' },
          library: { type: 'string', description: 'Which library: an id from list_libraries; default the one selected in this conversation' },
        },
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'list_kb_dir',
      description: 'List a knowledge base directory. Empty path lists the root.',
      parameters: {
        type: 'object',
        properties: {
          path: { type: 'string', description: 'Directory path relative to the knowledge base root, empty for root' },
          library: { type: 'string', description: 'Which library: an id from list_libraries; default the one selected in this conversation' },
        },
        required: [],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'list_libraries',
      description: 'List the libraries this user can search and read: the knowledge base, read-only indexes on this host, and the user\'s own libraries on their clusters, with what each supports. Search, read, list, and query tools take a library id; search and query also take "all".',
      parameters: { type: 'object', properties: {}, required: [] },
    },
  },
  {
    type: 'function',
    function: {
      name: 'list_workflows',
      description:
        'List the platform workflows registered in this account with names, descriptions, and tags, plus the marketplace and GitHub workflows this Studio offers. Workflows offered on the Workflows tab are marked offeredHere and listed first; prefer them when one fits, and point the user to that tab to run it from its form. These are composable building blocks: use this catalog to recommend which workflows fit a task or could be assembled together. For workflows kept in a GitHub repository and not registered anywhere, use list_github_workflows.',
      parameters: { type: 'object', properties: {}, required: [] },
    },
  },
  {
    type: 'function',
    function: {
      name: 'list_github_workflows',
      description:
        'List the workflows in a GitHub repository, or under one directory of it, such as github.com/parallelworks/workflows/workflows@canary: one entry per workflow file (a directory\'s workflow.yaml or each yamls/<variant>.yaml), with the title and summary from its README. Component workflows (a design of experiments, a design explorer, solvers) live there without being published to the marketplace. Pass an entry as the name to get_workflow, workflow_configs, and run_workflow.',
      parameters: {
        type: 'object',
        properties: {
          repo: { type: 'string', description: 'github.com/<owner>/<repo>[/path][@ref], for example github.com/parallelworks/workflows/workflows@canary' },
        },
        required: ['repo'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'get_workflow',
      description:
        'Fetch a workflow definition by name. Returns its YAML jobs, inputs, and a DAG summary (jobs and needs-edges) suitable for describing or previewing the workflow before running it.',
      parameters: {
        type: 'object',
        properties: {
          name: { type: 'string', description: 'Workflow from list_workflows or list_github_workflows: an account workflow name, marketplace/<slug>, or github.com/<owner>/<repo>/<path>[@ref]' },
        },
        required: ['name'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'pw_help',
      description:
        'Show the help text for a pw CLI command to discover the platform command surface (clusters, sessions, storage, workflows, AI). Example commands: "workflows run", "clusters", "sessions".',
      parameters: {
        type: 'object',
        properties: {
          command: { type: 'string', description: 'Subcommand path, space separated; empty for the top-level command list' },
        },
        required: [],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'compose_workflow',
      description:
        'Combine existing workflows into a new one that runs each as a subworkflow step, merging their inputs. Use it to assemble a chain toward a goal: list_workflows to see what exists, then compose the ones that fit. Returns the composed workflow.yaml for review; nothing is saved to the platform. To show it, write the YAML into the knowledge base and embed /?embed=dag&path=<that file>.',
      parameters: {
        type: 'object',
        properties: {
          workflows: {
            type: 'array',
            description: 'Workflows to run, in order. Each is a name (cloudinit) or a marketplace reference with an optional version (marketplace/cloudinit/v1.0.1).',
            items: {
              type: 'object',
              properties: {
                uses: { type: 'string', description: 'Workflow reference' },
                name: { type: 'string', description: 'Label for the step' },
                id: { type: 'string', description: 'Job id; derived from the reference when omitted' },
                needs: { type: 'array', items: { type: 'string' }, description: 'Job ids to wait for; omit for a straight chain' },
              },
              required: ['uses'],
            },
          },
          parallel: { type: 'boolean', description: 'Run the steps independently instead of chaining each after the previous one' },
        },
        required: ['workflows'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'serve_model',
      description:
        'Launch a model-serving workflow (vLLM or Ollama) so a new model becomes available on the platform. Without launch=true it describes the chosen engine: which workflow it runs, the inputs that workflow takes, and this deployment\'s preset values. With launch=true it submits the run; do that only when the user asked to launch a model in this conversation. A vLLM launch downloads the model, serves it on the chosen resource, and registers it in the platform model catalog (session:<owner>:<name>/<model>); an Ollama launch serves an Ollama plus Open WebUI session on a Kubernetes cluster, and models are pulled inside it afterwards. Watch progress with workflow_runs and workflow_run_detail.',
      parameters: {
        type: 'object',
        properties: {
          engine: { type: 'string', description: "Which serving engine: 'vllm' or 'ollama' (the configured engines; call with no engine to list them)" },
          model: { type: 'string', description: 'For vllm: the HuggingFace model id to serve (fills model.hf_model_id). For ollama, models are pulled after launch instead.' },
          inputs: { type: 'string', description: 'JSON object of workflow inputs, merged over the deployment preset (e.g. {"resource": "my-cluster", "endpoint": {"name": "qwen38-27b"}})' },
          launch: { type: 'boolean', description: 'false (default) describes; true submits the run' },
        },
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'validate_workflow',
      description:
        'Validate workflow YAML against the platform\'s workflow schema. Pass yaml text, or path for a file in the knowledge base. Run this after composing or editing a workflow and fix every error it reports before writing the file, embedding its DAG, or offering to run it; a workflow that fails this check will fail on the platform too.',
      parameters: {
        type: 'object',
        properties: {
          yaml: { type: 'string', description: 'Workflow YAML text to validate' },
          path: { type: 'string', description: 'Knowledge base path of a workflow YAML file to validate instead of inline text' },
        },
        required: [],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'workflow_configs',
      description:
        'List a workflow\'s saved input configurations: the named, ready-made settings for running it on a particular HPC system. Most site-specific detail a user should not have to know (queue or partition, QoS, walltime, GPU directives, account) is already correct in these. Call this before run_workflow whenever a request names a system ("on vega", "on juno"), and prefer the configuration whose name matches that system over composing scheduler settings yourself. Configurations marked builtin ship with the workflow; the others were saved by this account and usually carry a resource and a chosen model as well.',
      parameters: {
        type: 'object',
        properties: {
          name: { type: 'string', description: 'Workflow from list_workflows or list_github_workflows: an account workflow name, marketplace/<slug>, or github.com/<owner>/<repo>/<path>[@ref]' },
          config: { type: 'string', description: 'Optional: one configuration name, to see its full resolved inputs instead of the summary list' },
        },
        required: ['name'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'hpc_environments',
      description:
        'List the schedulable partitions (queues) on a connected HPC system, with their state, free node count, walltime ceiling, the defaults the site applies, and which submission fields the site requires. Use this to choose a partition and a legal walltime, to check a system has capacity before submitting, and when a request names a system that workflow_configs has no configuration for, so scheduler settings have to be built from the site\'s own values rather than guessed.',
      parameters: {
        type: 'object',
        properties: {
          cluster: { type: 'string', description: 'Cluster name from list_clusters; omit to list every system that has partitions' },
        },
        required: [],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'run_workflow',
      description:
        'Run a platform workflow, or validate it with dry_run. The simplest launch names the workflow, the system in resource (for example vega), and inputs by their plain names ({"batch_size": 4}); the Studio places each input where the workflow declares it and fills the cluster reference, partition, scheduler account, and QoS from the user\'s last completed run on that system, saying what it filled. Pass config to start from a saved configuration from workflow_configs; inputs are merged on top of it and win. When composing or exploring on your own initiative, validate with dry_run:true. When the user has asked in this conversation to run a workflow, their request is the authorization: launch the real run without asking again for confirmation. After a real run, report the run id and call watch_run.',
      parameters: {
        type: 'object',
        properties: {
          name: { type: 'string', description: 'Workflow from list_workflows or list_github_workflows: an account workflow name, marketplace/<slug>, or github.com/<owner>/<repo>/<path>[@ref]' },
          config: { type: 'string', description: 'Saved configuration name from workflow_configs to load settings from' },
          resource: { type: 'string', description: 'Target system name, e.g. vega. Sets the workflow\'s compute-clusters input; only needed when the configuration does not already carry one, or to retarget it' },
          inputs: { type: 'string', description: 'JSON object of input values, merged over the configuration' },
          dry_run: { type: 'boolean', description: 'true validates without executing (default true)' },
          trust: { type: 'boolean', description: 'Grant a GitHub workflow the account variables it declares (shown by get_workflow as permissions). Set true only after the user has approved that access in this conversation; never on your own initiative.' },
        },
        required: ['name'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'watch_run',
      description:
        'Check a workflow run and wait briefly for it to make progress. Returns the run state, the state of each job, and the session URL once the run exposes one. Use it after launching anything the user is waiting on, such as a served model or an interactive session, and call it again to keep following a run that is still working. It returns as soon as something changes, so repeated calls are how progress gets reported.',
      parameters: {
        type: 'object',
        properties: {
          run: { type: 'string', description: 'Run identifier from run_workflow or workflow_runs; omit to follow the most recent run' },
          wait: { type: 'number', description: 'Seconds to wait for a change before returning, 0-120, default 45' },
        },
        required: [],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'agent_sites',
      description: 'List where pw code agents can run: the user\'s active clusters, plus this Studio\'s host when it is offered. Lists only.',
      parameters: { type: 'object', properties: {}, required: [] },
    },
  },
  {
    type: 'function',
    function: {
      name: 'agent_sessions',
      description: 'List the pw code sessions on a site: id, name, state, workspace, and model. These include sessions the user started in pw code itself.',
      parameters: { type: 'object', properties: { site: { type: 'string', description: 'Where the agent runs: one of the user\'s clusters by name (from agent_sites), or local for this Studio\'s host when offered' } }, required: ['site'] },
    },
  },
  {
    type: 'function',
    function: {
      name: 'start_agent',
      description: 'Start a pw code agent on a site: a session in a workspace there, given the objective. With a goal it keeps working turn after turn until an evaluator finds the goal met or max_turns is reached, without returning to you in between; use a goal for iterative work (fix until the tests pass, run until the residual converges, refine until a check succeeds) and write it as a condition that can be checked from the transcript. The agent runs as the user on that machine with their files and tools. Only start one when the user asks for an agent or remote work in this conversation. Returns the session id; follow it with agent_status.',
      parameters: {
        type: 'object',
        properties: {
          site: { type: 'string', description: 'Where the agent runs: one of the user\'s clusters by name (from agent_sites), or local for this Studio\'s host when offered' },
          objective: { type: 'string', description: 'What the agent should do, as you would brief a colleague: context, inputs, where outputs go' },
          goal: { type: 'string', description: 'Optional completion condition the agent works toward, checked after every turn' },
          max_turns: { type: 'number', description: 'Bound on the goal loop, default 20' },
          workspace: { type: 'string', description: 'Working directory on the site: absolute, or under ~, $HOME, or $WORKDIR. Default: a new directory under ~/studio-agents' },
          model: { type: 'string', description: 'Model id for the session; default: the chat\'s current model when it is a platform model, else the site\'s pw code default' },
          permission_mode: { type: 'string', enum: ['accept-edits', 'read-only', 'plan'], description: 'accept-edits (default) edits files in the workspace and asks before commands; read-only only reads; plan only plans' },
        },
        required: ['site', 'objective'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'agent_status',
      description: 'Where a pw code agent stands: running or idle, its goal (active, paused) and the last goal check (turn count, met or not and why), what it waits for approval on, and the end of its transcript.',
      parameters: { type: 'object', properties: { site: { type: 'string', description: 'Where the agent runs: one of the user\'s clusters by name (from agent_sites), or local for this Studio\'s host when offered' }, session: { type: 'string', description: 'The pw code session id, from start_agent or agent_sessions' }, lines: { type: 'number', description: 'Transcript lines to include, default 12' } }, required: ['site', 'session'] },
    },
  },
  {
    type: 'function',
    function: {
      name: 'agent_steer',
      description: 'Give a pw code agent direction. By default the text reaches the turn it is working on without ending it; with mode message it queues as the next turn. Use it to correct course, add a constraint, or answer a question the agent asked.',
      parameters: { type: 'object', properties: { site: { type: 'string', description: 'Where the agent runs: one of the user\'s clusters by name (from agent_sites), or local for this Studio\'s host when offered' }, session: { type: 'string', description: 'The pw code session id, from start_agent or agent_sessions' }, text: { type: 'string' }, mode: { type: 'string', enum: ['direction', 'message'] } }, required: ['site', 'session', 'text'] },
    },
  },
  {
    type: 'function',
    function: {
      name: 'agent_goal',
      description: 'Manage a pw code agent\'s goal: set a new condition (it starts working toward it), show the current one, pause the loop, resume it, or clear it.',
      parameters: { type: 'object', properties: { site: { type: 'string', description: 'Where the agent runs: one of the user\'s clusters by name (from agent_sites), or local for this Studio\'s host when offered' }, session: { type: 'string', description: 'The pw code session id, from start_agent or agent_sessions' }, action: { type: 'string', enum: ['set', 'show', 'pause', 'resume', 'clear'] }, condition: { type: 'string', description: 'For set: the completion condition' }, max_turns: { type: 'number', description: 'For set: bound on the loop, default 20' } }, required: ['site', 'session', 'action'] },
    },
  },
  {
    type: 'function',
    function: {
      name: 'agent_approve',
      description: 'Answer a pw code agent\'s approval request (listed by agent_status). Only when the user has decided it in this conversation: show them the request and ask, then pass their answer.',
      parameters: { type: 'object', properties: { site: { type: 'string', description: 'Where the agent runs: one of the user\'s clusters by name (from agent_sites), or local for this Studio\'s host when offered' }, session: { type: 'string', description: 'The pw code session id, from start_agent or agent_sessions' }, approval: { type: 'string', description: 'The approval id from agent_status' }, allow: { type: 'boolean' }, message: { type: 'string', description: 'For a denial: what to tell the agent' } }, required: ['site', 'session', 'approval', 'allow'] },
    },
  },
  {
    type: 'function',
    function: {
      name: 'agent_stop',
      description: 'Interrupt a pw code agent\'s current turn. A goal stays set; pause or clear it with agent_goal to keep it from starting again.',
      parameters: { type: 'object', properties: { site: { type: 'string', description: 'Where the agent runs: one of the user\'s clusters by name (from agent_sites), or local for this Studio\'s host when offered' }, session: { type: 'string', description: 'The pw code session id, from start_agent or agent_sessions' } }, required: ['site', 'session'] },
    },
  },
  {
    type: 'function',
    function: {
      name: 'list_sessions',
      description:
        'List the platform sessions the user can open: the interactive apps workflows start (a design explorer, a notebook, a remote desktop) and running endpoints, with the run that opened each. Use it whenever the user asks to see, show, or open sessions or a design explorer, including by a word ("show me the modo sessions": match "modo"). Pass run to keep the sessions one workflow run opened, or match to keep those whose name, run, or workflow contains a word. Each running session comes with markdown that shows it in the reply as a card with buttons that open it; put that markdown in the reply.',
      parameters: {
        type: 'object',
        properties: {
          run: { type: 'string', description: 'Keep only the sessions this run opened (a run slug from run_workflow or workflow_runs)' },
          match: { type: 'string', description: 'Keep only sessions whose name, run, or workflow contains any of these words, case-insensitive (for example "modo", or "modo 00006")' },
          all: { type: 'boolean', description: 'Include sessions that are not running; default false' },
        },
        required: [],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'workflow_runs',
      description: 'List recent workflow runs with their status (running, completed, error).',
      parameters: {
        type: 'object',
        properties: {
          limit: { type: 'number', description: 'Max runs to return, default 15' },
        },
        required: [],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'query_corpus',
      description:
        'Structured statistics about the corpus from the file index: largest, newest, oldest, recent (last N days), by_extension totals, big_directories. Use for questions about corpus composition, sizes, and recent activity.',
      parameters: {
        type: 'object',
        properties: {
          canned: { type: 'string', enum: ['largest', 'newest', 'oldest', 'recent', 'by_extension', 'big_directories'] },
          n: { type: 'number', description: 'Row limit, default 25' },
          days: { type: 'number', description: 'For recent: window in days, default 7' },
          subtree: { type: 'string', description: 'Restrict to a subtree, empty for whole corpus' },
          library: { type: 'string', description: 'Which library: an id from list_libraries, or "all" for every library (ranked answers re-ranked across them); default the one selected in this conversation' },
        },
        required: ['canned'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'suggest_labels',
      description:
        'Read files that carry no labels and propose labels for them, reusing the corpus vocabulary where it fits and proposing new labels where it does not. Returns proposals only; nothing is applied. Use when the user asks how the library should be labelled, or asks for help classifying material, then show the proposals and apply them with apply_labels once the user agrees.',
      parameters: {
        type: 'object',
        properties: {
          dir: { type: 'string', description: 'KB-relative directory to look at; empty for the whole corpus' },
          limit: { type: 'number', description: 'How many files to consider (default 40, max 200)' },
          include_labelled: { type: 'boolean', description: 'Also consider files that already have labels (default false)' },
        },
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'write_kb_file',
      description:
        'Write a text file into the knowledge base and index it, for material generated in the conversation: a case file, a script, a geometry (ASCII STL), a note. Use ONLY when the user asked for something to be created or saved. Excluded and dot-directories are refused, and an existing file is only replaced with overwrite=true. After writing a viewable file (STL, markdown, case files), show_in_viewer displays it.',
      parameters: {
        type: 'object',
        properties: {
          path: { type: 'string', description: 'KB-relative path to write, e.g. models/generated/dam.stl' },
          content: { type: 'string', description: 'The full file content (text; up to 2 MB)' },
          overwrite: { type: 'boolean', description: 'Replace an existing file (default false)' },
        },
        required: ['path', 'content'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'apply_labels',
      description:
        'Add or remove provenance labels on knowledge base files or directories. A directory label applies to its whole subtree. Use ONLY when the user explicitly asks to label, tag, or reclassify something.',
      parameters: {
        type: 'object',
        properties: {
          paths: { type: 'string', description: 'Comma-separated paths relative to the library\'s root' },
          add: { type: 'string', description: 'Comma-separated labels to add' },
          remove: { type: 'string', description: 'Comma-separated labels to remove' },
          library: { type: 'string', description: 'Which library the paths are in: an id from list_libraries; default the one selected in this conversation, or the knowledge base when all are selected' },
        },
        required: ['paths'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'get_labels',
      description: 'List the label vocabulary in use across the knowledge base with usage counts (labels convey provenance such as research versus validated).',
      parameters: { type: 'object', properties: {}, required: [] },
    },
  },
  {
    type: 'function',
    function: {
      name: 'studio_docs',
      description:
        'Read this Studio\'s own documentation to answer questions about using the application itself: "help" is the in-app user guide (chat, library, search, agents, workflows, query, labels, adding material, installing as an app, navigation), "reference" the details behind each part of the guide (search syntax, keyboard use, model markers, query types, the external endpoints), "deploy" running it on ACTIVATE, in a container, or as a server and connecting models, "architecture" explains the index and retrieval design, "customization" covers deployment configuration, "libraries" several indexes at once, "workflows" the Workflows tab, "agents" delegated agents and pw code sessions, "multi-user" several people on one deployment, "macos" running on macOS, "extraction" the index-extract program that reads a list of files and writes their text for an index (on this computer, next to the storage, or as a scheduler job array), "extdb-preview" the GUFI common external database schema feature preview (what it writes, pointing GUFI\'s tools at it, its risks). Use for any question about how the Studio works or how to do something in it; do not search the knowledge base for these.',
      parameters: {
        type: 'object',
        properties: {
          doc: { type: 'string', enum: Object.keys(STUDIO_DOCS), description: 'Which document to read' },
        },
        required: ['doc'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'show_in_viewer',
      description:
        'Get a link that opens something in the library viewer: a knowledge base file (images render as images, PDFs as PDFs, STL and STEP models in a 3D viewer) or a workflow DAG diagram. Returns a markdown link; include it verbatim in your reply so the user can click through. Use whenever the user asks to see, show, open, or display a file, image, document, or workflow graph.',
      parameters: {
        type: 'object',
        properties: {
          kind: { type: 'string', enum: ['file', 'workflow_dag'], description: 'What to display' },
          target: { type: 'string', description: 'KB-relative file path, or workflow name for workflow_dag' },
        },
        required: ['kind', 'target'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'workflow_run_detail',
      description: 'Inspect one workflow run: status detail, and its errors and recent logs when it failed or is running.',
      parameters: {
        type: 'object',
        properties: {
          run: { type: 'string', description: 'Run identifier from workflow_runs' },
        },
        required: ['run'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'list_clusters',
      description: 'List the compute clusters connected to this account: name, status, active nodes, type. Use this before any cluster_command call to find the right cluster name and confirm it is running.',
      parameters: { type: 'object', properties: {} },
    },
  },
  {
    type: 'function',
    function: {
      name: 'hpc_status',
      description:
        'Live status of the HPC fleet from the deployment\'s Status Monitor: which systems are up and how busy, queue depth and node availability per system, allocation burn, storage quotas and purge exposure, open insights, and placement recommendations for where a job would start fastest. Use before recommending where to submit or launch anything (including serve_model targets), and to answer "is X up", "which queue", "how much allocation is left". Read-only.',
      parameters: {
        type: 'object',
        properties: {
          view: { type: 'string', description: "One of: summary (fleet at a glance), fleet (every system), queues (queue health; add cluster for one system), placement (where to submit), insights (open findings), storage (quotas and purge), events (recent changes)" },
          cluster: { type: 'string', description: 'System name, for queues' },
        },
        required: ['view'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'delegate',
      description:
        'Break the current request into subtasks and have agents work them concurrently. Each agent gets its own context and writes a result file into the corpus; you get back a task id, not their output. Delegate when the work genuinely splits into independent strands that are each substantial, for example one per document, per system, or per question. Do not delegate work that is small enough to do directly, that is tightly interdependent, or where one strand needs another\'s answer first. Fewer, larger subtasks beat many small ones.',
      parameters: {
        type: 'object',
        properties: {
          execution: { type: 'string', enum: ['local', 'campaign'], description: 'local runs agents beside the server, bounded at 15 minutes each: right for quick parallel lookups. campaign submits each agent as a platform workflow run on a named system, hours-long and surviving restarts: right for long or many-agent work. Default local.' },
          resource: { type: 'string', description: 'Campaign only: the connected system to run agents on, from list_clusters. When the user does not name one, consult hpc_status placement before choosing.' },
          runtime: { type: 'string', enum: ['session', 'runner'], description: 'Local only, and only when the deployment allows both: session runs each agent as a pw code session the user can watch, steer, and approve requests for on the Agents tab; runner runs a one-shot agent with no live view. Default session.' },
          objective: { type: 'string', description: 'What the whole task is trying to achieve' },
          subtasks: {
            type: 'array',
            description: 'The independent strands. Give each a clear objective, a boundary, and what it should produce.',
            items: {
              type: 'object',
              properties: {
                persona: { type: 'string', description: 'Optional persona name from the library' },
                objective: { type: 'string', description: 'This subtask, stated so an agent with no other context can do it' },
              },
              required: ['objective'],
            },
          },
        },
        required: ['objective', 'subtasks'],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'task_status',
      description: 'The state of a delegated task: each subtask, its state and lineage, and recent board messages. With no id, lists tasks.',
      parameters: {
        type: 'object',
        properties: { id: { type: 'string', description: 'Task id from delegate; omit to list all' } },
        required: [],
      },
    },
  },
  {
    type: 'function',
    function: {
      name: 'cluster_command',
      description: 'Run a command on a running cluster over SSH (pw ssh <cluster> <command>). Intended for read-only scheduler and system queries: squeue, sinfo, sacct, scontrol show, qstat, pbsnodes, df, nvidia-smi, hostname. State-changing commands (sbatch, scancel, qsub, qdel, rm, kill) are appropriate when the user asked for that action in this conversation; the request itself is the authorization, so do not ask again for confirmation. Do not initiate state changes the user did not request. The command line is read by the person\'s login shell on the cluster, which may be csh or tcsh: for sh syntax ($(...), for loops, 2>&1, VAR=value before a command), send sh -c \'<script>\' with no newline or ! inside the quotes.',
      parameters: {
        type: 'object',
        properties: {
          cluster: { type: 'string', description: 'Cluster or resource name from list_clusters' },
          command: { type: 'string', description: 'The command line to run on the cluster' },
        },
        required: ['cluster', 'command'],
      },
    },
  },
  // The platform operations the platform's own web chat offers, by the same
  // names and descriptions (platformTools.ts); the ones that change
  // something run only after the user approves each call.
  ...platformToolSpecs(),
]

const TOOL_OUTPUT_CAP = 24_000

/** Split a model-supplied argument string into argv words.
 *
 *  Quote-aware so `--flag "two words"` still arrives as two arguments, and
 *  deliberately nothing more: no metacharacter, expansion, or substitution
 *  handling. The words produced here are passed to the command as positional
 *  parameters, so anything the model writes is data rather than shell syntax. */
export function splitToolArgs(input: string): string[] {
  const out: string[] = []
  let cur = ''
  let started = false
  let quote: '"' | "'" | null = null
  for (const ch of input) {
    if (quote) {
      if (ch === quote) quote = null
      else cur += ch
      continue
    }
    if (ch === '"' || ch === "'") {
      quote = ch
      started = true
      continue
    }
    if (/\s/.test(ch)) {
      if (started || cur) out.push(cur)
      cur = ''
      started = false
      continue
    }
    cur += ch
    started = true
  }
  if (started || cur) out.push(cur)
  return out
}

/** Specs for user-defined command tools from Settings. Names that collide
 *  with a built-in are dropped. */
/** Settings-stored custom tools plus file-based tools from
 *  extensions/tools/*.json; settings win on a name collision. */
function allCustomTools(): { name: string; description: string; command: string }[] {
  const merged = new Map<string, { name: string; description: string; command: string }>()
  for (const t of extTools()) merged.set(t.name, t)
  for (const t of effectiveSettings().customTools ?? []) if (t.name && t.command) merged.set(t.name, t)
  return [...merged.values()]
}

/** The command line behind a custom or file-based tool, for display. */
export function commandFor(name: string): string | undefined {
  return allCustomTools().find(t => t.name === name)?.command
}

export function customToolSpecs(): ToolSpec[] {
  const builtin = new Set(TOOL_SPECS.map(t => t.function.name))
  return allCustomTools()
    .filter(t => t.name && t.command && !builtin.has(t.name))
    .map(t => ({
      type: 'function' as const,
      function: {
        name: t.name,
        description: `${t.description || 'Custom deployment tool.'} (Runs a configured command on the Studio server; output is returned here.)`,
        parameters: {
          type: 'object',
          properties: {
            args: { type: 'string', description: 'Extra command-line arguments for the configured command; omit for none. Passed as positional parameters, so shell syntax has no effect and quotes group words.' },
          },
        },
      },
    }))
}

/** The tool list a chat request actually gets: built-ins plus custom tools,
 *  minus anything disabled in Settings. */
/** use_skill only exists when skill files are present; its description
 *  carries the current catalog so the model knows what is loadable. */
export function skillToolSpec(): ToolSpec | null {
  const skills = extSkills()
  if (!skills.length) return null
  // Every skill's name and description ship in this tool's description on
  // every request, so a large library is a standing token cost: ~146
  // characters each, which is roughly 2,200 tokens at sixty skills. Past a
  // threshold the descriptions are clipped to the part that identifies the
  // skill, which keeps selection possible while bounding the cost; the
  // full text is always in the file the skill loads.
  const FULL_DESC_LIMIT = 25
  const clip = skills.length > FULL_DESC_LIMIT
  const listed = skills
    .map(s => {
      const d = clip ? s.description.slice(0, 60).trim() : s.description
      return `${s.name}${d ? ` (${d}${clip && s.description.length > 60 ? '…' : ''})` : ''}`
    })
    .join('; ')
  return {
    type: 'function',
    function: {
      name: 'use_skill',
      description: `Load a skill: task-specific instructions to follow for the current request. Available skills: ${listed}. Load one whenever the user names it or the task clearly matches its description, then follow the returned instructions.${clip ? ' Descriptions here are shortened; loading a skill returns its full instructions.' : ''}`,
      parameters: {
        type: 'object',
        properties: {
          name: { type: 'string', enum: skills.map(s => s.name), description: 'Skill to load' },
        },
        required: ['name'],
      },
    },
  }
}

/** Deterministic /help listing of everything slash-invocable. */
export function slashListing(): string {
  const lines: string[] = ['Slash commands resolve before the model sees the message.', '']
  const skills = extSkills()
  if (skills.length) {
    lines.push('Skills (instructions applied to your request):')
    for (const sk of skills) lines.push(`- /${sk.name}${sk.description ? ` : ${sk.description}` : ''}`)
    lines.push('')
  }
  const agents = extAgents()
  if (agents.length) {
    lines.push('Agents (standing instructions adopted for one message):')
    for (const a of agents) lines.push(`- /${a.name}${a.description ? ` : ${a.description}` : ''}`)
    lines.push('')
  }
  const customs = allCustomTools()
  if (customs.length) {
    lines.push('Command tools (run directly; add arguments after the name):')
    for (const t of customs) lines.push(`- /${t.name}${t.description ? ` : ${t.description}` : ''}`)
    lines.push('')
  }
  lines.push('Built-in tools can also be invoked by name, e.g. /search_kb my topic.')
  lines.push('Everything here also works in plain language; slash form just makes it explicit.')
  return lines.join('\n')
}

/** Resolve a leading /command on a user message. Returns the replacement
 *  message content, or { listing } for meta commands answered without a
 *  model call, or null when the message is not a recognized command. */
export function expandSlashCommand(content: string): string | { listing: string } | null {
  const m = /^\/([A-Za-z0-9_-]+)([\s\S]*)$/.exec(content.trim())
  if (!m) return null
  const name = m[1].toLowerCase().replace(/-/g, '_')
  const rest = m[2].trim()
  // The names people actually try. "tools" was the one that reached the
  // model as literal text and got a confused answer back.
  if (['help', 'commands', 'skills', 'tools', 'agents', 'personas', 'list'].includes(name)) {
    return { listing: slashListing() }
  }
  const skill = skillBody(name)
  if (skill != null) {
    return `Follow these instructions for this request.\n\n${skill}\n\nRequest: ${rest || 'Apply the instructions to the current conversation context.'}`
  }
  const agent = agentBody(name)
  if (agent != null) {
    return `Adopt these standing instructions for this request.\n\n${agent}\n\nRequest: ${rest || 'Proceed.'}`
  }
  const toolNames = new Set([...TOOL_SPECS, ...customToolSpecs()].map(t => t.function.name))
  if (toolNames.has(name)) {
    return `Call the ${name} tool now${rest ? ` with arguments derived from: ${rest}` : ''}, then answer from its output.`
  }
  // A bare unknown /word is someone guessing at the command set, and
  // passing it through means the model answers a question about a string.
  // Anything with content after it is left alone, so a pasted path such as
  // /shared/corpus/file.md still reaches the model as what it is.
  if (!rest) return { listing: `There is no /${m[1]} command.\n\n${slashListing()}` }
  return null
}

export function activeToolSpecs(): ToolSpec[] {
  const eff = effectiveSettings()
  const disabled = new Set(eff.disabledTools ?? [])
  // Delegation is opt-in, and an unavailable capability should not be
  // described to the model at all: a tool it can see is a tool it will
  // try, and the refusal costs a turn.
  if (!eff.delegationEnabled) { disabled.add('delegate'); disabled.add('task_status') }
  const skill = skillToolSpec()
  return [...TOOL_SPECS, ...customToolSpecs(), ...(skill ? [skill] : [])].filter(t => !disabled.has(t.function.name))
}

/**
 * The tool list for a turn no person is present for, such as the
 * OpenAI-compatible endpoint other tools call: everything but the tools
 * that change something, since nobody could approve their calls.
 */
export function unattendedToolSpecs(): ToolSpec[] {
  return activeToolSpecs().filter(t => !asksFirst(t.function.name))
}

/**
 * Tools that go to the model only when a conversation needs them. All 50
 * tool definitions went out on every round, about 45,000 characters, and
 * a round's time grows with what it sends: a question about documents ran
 * 40 seconds where pw code took 24 with the same model. The knowledge base
 * tools, skills, and custom and remote tools always go; a group joins when
 * the question names its subject, when the conversation used it before, or
 * when the model asks for it with more_tools.
 */
export const TOOL_GROUPS: Record<string, { summary: string; names: string[]; cue: RegExp }> = {
  workflows: {
    summary: 'platform workflows: find, compose, validate, and run them; follow runs; list sessions, clusters, and storage; serve models',
    names: ['list_workflows', 'list_github_workflows', 'get_workflow', 'pw_help', 'compose_workflow', 'serve_model', 'validate_workflow',
      'workflow_configs', 'hpc_environments', 'run_workflow', 'watch_run', 'workflow_runs', 'workflow_run_detail', 'list_sessions',
      'list_clusters', 'list_storage', 'hpc_status', 'cluster_command'],
    cue: /\b(workflows?|runs?|running|launch|submit|jobs?|clusters?|hpc|slurm|pbs|partition|qos|queue|sessions?|explorer|endpoints?|serve|deploy|dry.?run|allocation|compute|nodes?|study|studies|sweep|doe|optimi[sz]|activate|account|apps?|applications?|catalog|marketplace|platform|gpus?|models? (server|endpoint)|storage|buckets?|disks?|file ?systems?|lustre|nfs)/i,
  },
  // Each call to these waits for the user's approval in the chat, so they
  // are their own group and their own switch in the reader's Tools menu.
  changes: {
    summary: 'starting, resuming, stopping, and destroying cloud clusters and cancelling workflow runs; the user approves each call',
    names: [...ASKS_FIRST_TOOLS],
    cue: /\b(start|resume|restart|stop|shut ?down|destroy|tear ?down|cancel|abort|turn (on|off)|spin (up|down)|power (on|off|up|down))\b[^.?!\n]{0,60}\b(clusters?|controllers?|runs?|jobs?)\b|\b(clusters?|runs?)\b[^.?!\n]{0,40}\b(start|resume|stop|destroy|cancel)/i,
  },
  agents: {
    summary: 'pw code agents on connected systems and delegated subtasks',
    names: ['agent_sites', 'agent_sessions', 'start_agent', 'agent_status', 'agent_steer', 'agent_goal', 'agent_approve', 'agent_stop', 'delegate', 'task_status'],
    cue: /\b(agents?|delegat|pw code|subtasks?|steer|in parallel)/i,
  },
  editing: {
    summary: 'writing files into the knowledge base and suggesting or applying labels',
    names: ['write_kb_file', 'suggest_labels', 'apply_labels'],
    cue: /\b(labels?|tags?|tagging|write|save|create|draft|edit|update|append|notes?|file it|add (a|an|the) )/i,
  },
}
export const MORE_TOOLS = 'more_tools'

/** The groups that work only with a platform: its workflows, sessions,
 *  clusters and storage through the pw CLI and the platform API, changes to
 *  them, and pw code agents, which run over it. A Studio that reaches no
 *  platform offers none of them, so a small model is not handed tools that
 *  can only fail. */
export const PLATFORM_GROUPS = ['workflows', 'changes', 'agents']

export function toolGroupOf(name: string): string | null {
  for (const [g, def] of Object.entries(TOOL_GROUPS)) if (def.names.includes(name)) return g
  return null
}

/** Whether a tool belongs to a group that needs a platform. */
export function needsPlatform(name: string): boolean {
  const g = toolGroupOf(name)
  return !!g && PLATFORM_GROUPS.includes(g)
}

/** The groups a reply starts with: those its recent user text calls for, and those the conversation already used. */
export function initialToolGroups(userText: string, usedTools: string[] = []): Set<string> {
  const groups = new Set<string>()
  for (const [g, def] of Object.entries(TOOL_GROUPS)) if (def.cue.test(userText)) groups.add(g)
  for (const name of usedTools) { const g = toolGroupOf(name); if (g) groups.add(g) }
  return groups
}

/** The tools to send this round: everything outside a group, the active groups, and more_tools for the rest. */
export function selectToolSpecs(all: ToolSpec[], active: Set<string>): ToolSpec[] {
  const out = all.filter(t => { const g = toolGroupOf(t.function.name); return !g || active.has(g) })
  const offered = Object.entries(TOOL_GROUPS).filter(([g, def]) => !active.has(g) && all.some(t => def.names.includes(t.function.name)))
  if (!offered.length) return out
  return [...out, {
    type: 'function',
    function: {
      name: MORE_TOOLS,
      description: `More tools exist than are listed. Call this to add a group when the request needs it: ${offered.map(([g, def]) => `${g} (${def.summary})`).join('; ')}.`,
      parameters: { type: 'object', properties: { group: { type: 'string', enum: offered.map(([g]) => g) } }, required: ['group'] },
    },
  } as ToolSpec]
}

/**
 * The switches a reader sees under the composer's Tools menu: one per kind
 * of tool, not per tool, since forty-odd names such as workflow_run_detail
 * mean little to a reader. The chat package remembers the choice in the
 * browser and sends the ids left on with each request.
 */
const TOOL_OPTION_TEXT: Record<string, { label: string; description: string }> = {
  kb: { label: 'Knowledge base', description: 'Search, read and query the library' },
  workflows: { label: 'Platform workflows', description: 'Run and follow workflows and sessions' },
  changes: { label: 'Platform changes', description: 'Start, stop, and destroy clusters and cancel runs' },
  agents: { label: 'Agents', description: 'Start pw code agents and subtasks' },
  editing: { label: 'Editing the library', description: 'Write files and apply labels' },
  extensions: { label: 'Extensions', description: "This deployment's own tools and skills" },
}

/** Which of the reader's switches a tool belongs to. */
export function toolOptionOf(name: string): string {
  const group = toolGroupOf(name)
  if (group) return group
  if (name === 'use_skill' || customToolSpecs().some(t => t.function.name === name)) return 'extensions'
  if (isRemoteTool(name)) return `mcp:${name.slice(0, name.indexOf('__'))}`
  return 'kb'
}

/** The reader's switches for what this deployment offers now, in a fixed order. */
export async function readerToolOptions(): Promise<{ id: string; label: string; description: string; asksFirst?: boolean }[]> {
  const ids = new Set((await activeToolSpecsWithRemote()).map(t => toolOptionOf(t.function.name)))
  // The chat package marks a switch whose calls wait for the reader's approval.
  const fixed = Object.keys(TOOL_OPTION_TEXT).filter(id => ids.has(id)).map(id => ({ id, ...TOOL_OPTION_TEXT[id], ...(id === 'changes' ? { asksFirst: true } : {}) }))
  const servers = [...ids].filter(id => id.startsWith('mcp:')).sort().map(id => ({
    id, label: id.slice(4), description: 'Tools from an attached MCP server',
  }))
  return [...fixed, ...servers]
}

/** Whether the reader left a tool's switch on; null means no choice was sent. */
export function readerAllows(name: string, allowed: Set<string> | null): boolean {
  return !allowed || name === MORE_TOOLS || allowed.has(toolOptionOf(name))
}

/** The switch's label, for telling the model which one is off. */
export function toolOptionLabel(name: string): string {
  const id = toolOptionOf(name)
  return TOOL_OPTION_TEXT[id]?.label ?? id.replace(/^mcp:/, 'MCP server ')
}

/** The tool list including any attached MCP servers. Async because a
 *  remote listing is a network call; cached for a minute in the client. */
export async function activeToolSpecsWithRemote(): Promise<ToolSpec[]> {
  const disabled = new Set(effectiveSettings().disabledTools ?? [])
  const remote = await remoteToolSpecs().catch(() => [])
  return [...activeToolSpecs(), ...remote.filter(t => !disabled.has(t.function.name))]
}

/**
 * Find a running Status Monitor without being told where it is.
 *
 * The monitor is usually a session in the same account, so its URL is
 * discoverable rather than configuration: list sessions, keep the running
 * ones whose name or workflow looks like a monitor, and probe each for
 * the fleet endpoint. The first that answers is it. Configuration still
 * wins when set, since a deployment may point at a shared monitor that is
 * not a session of this user's at all.
 *
 * Probing is what makes this safe to guess with: a session that merely
 * sounds like a monitor but does not serve /api/fleet/summary is skipped
 * rather than reported as one.
 */
let monitorCache: { at: number; url: string | null } = { at: 0, url: null }
const MONITOR_TTL_MS = 300_000

/** The sessions a run opened, for watch_run: running ones with the markdown that shows them. */
async function runSessionsNote(slug: string): Promise<string> {
  const key = toolContext.getStore()?.userKey || gatewayKey()
  if (!key) return ''
  try {
    const { listSessions, sessionEmbed, sessionOfRun } = await import('../sessions.js')
    return (await listSessions(key)).filter(x => sessionOfRun(x, slug))
      .map(x => x.status === 'running'
        ? `Session ${x.name} is running. Show it in the reply with this markdown:\n${sessionEmbed(x)}`
        : `Session ${x.name}: ${x.status}.`)
      .join('\n')
  } catch { return '' }
}

function platformAuth(): Record<string, string> {
  const key = gatewayKey()
  return key ? { Authorization: `Bearer ${key}` } : {}
}

async function probeMonitor(base: string): Promise<boolean> {
  try {
    const res = await fetch(`${base}/api/fleet/summary`, {
      headers: platformAuth(), signal: AbortSignal.timeout(6000), redirect: 'manual',
    })
    if (!res.ok) return false
    // A platform login redirect answers 200 with HTML; the monitor answers JSON.
    return (res.headers.get('content-type') ?? '').includes('json')
  } catch {
    return false
  }
}

export async function discoverStatusMonitor(): Promise<string | null> {
  if (Date.now() - monitorCache.at < MONITOR_TTL_MS) return monitorCache.url
  let found: string | null = null
  try {
    const rows = JSON.parse(await pwCli(['sessions', 'ls', '-o', 'json'], 20_000)) as any[]
    const sessions = Array.isArray(rows) ? rows : []
    const looksLikeMonitor = (x: any) => /status|hpc.?mon/i.test(`${x?.name ?? ''} ${x?.targetName ?? ''}`)
    const candidates = sessions
      .filter(x => String(x?.status) === 'running' && typeof x?.externalHref === 'string' && /^https?:/i.test(x.externalHref))
      .sort((a, b) => Number(looksLikeMonitor(b)) - Number(looksLikeMonitor(a)))
      .slice(0, 8)
    for (const c of candidates) {
      const base = String(c.externalHref).replace(/\/+$/, '')
      if (await probeMonitor(base)) { found = base; break }
    }
  } catch { /* no CLI or no sessions: nothing to discover */ }
  monitorCache = { at: Date.now(), url: found }
  return found
}

/**
 * What a reader needs from a run: its state, each job's state, and the
 * output of the steps, most recent and any failed ones first. The raw run
 * record is the wrong thing to hand over: it embeds the workflow's own
 * script text and ran to the output cap before a single line of job
 * output, so the assistant could not see the result of the job it had
 * just launched and went looking for it with shell commands instead.
 */
export function summarizeRunDetail(viewText: string, errorsText: string, logsText: string, cap = 12_000): { text: string; status: string } {
  const lines: string[] = []
  let status = 'unknown'
  try {
    const v = jsonFromCli<any>(viewText)
    status = String(v.status ?? 'unknown')
    lines.push(`Run ${v.slug ?? v.id ?? ''} of ${v.workflowName ?? v.workflow ?? ''}: ${status}` +
      `${v.createdAt ? `, started ${v.createdAt}` : ''}${v.completedAt ? `, ended ${v.completedAt}` : ''}`)
    const jobs = v.executedJobs ?? {}
    for (const [name, j] of Object.entries<any>(jobs)) {
      const host = j?.ssh?.remoteHost ? ` on ${j.ssh.remoteHost}` : ''
      const steps = (j?.steps ?? []).map((st: any) => `${st.name}: ${st.status}`).join('; ')
      lines.push(`  ${name}: ${j?.status ?? '?'}${host}${steps ? ` [${steps}]` : ''}`)
    }
  } catch {
    lines.push(`Run detail:\n${viewText.trim().slice(0, 1500)}`)
  }
  if (errorsText.trim()) lines.push('', 'Errors:', errorsText.trim().slice(0, 3000))

  // Step output, by section header, dropping the platform's "error fetching
  // logs" placeholders. Failed steps first and longest, then the rest in
  // run order, each trimmed to its tail.
  const sections: { head: string; failed: boolean; body: string }[] = []
  const re = /^=== job: (.+?) > step: (.+?) \((\w*),[^)]*\) ===\s*$/gm
  const heads = [...logsText.matchAll(re)]
  for (let i = 0; i < heads.length; i++) {
    const h = heads[i]
    const start = h.index! + h[0].length
    const end = i + 1 < heads.length ? heads[i + 1].index! : logsText.length
    const body = logsText.slice(start, end).split('\n').filter(l => !/^\(error fetching logs/.test(l)).join('\n').trim()
    if (!body || h[3] === 'skipped') continue
    sections.push({ head: `${h[1]} > ${h[2]} (${h[3] || 'ran'})`, failed: /^(error|failed)$/i.test(h[3]), body })
  }
  const tail = (t: string, n: number) => t.split('\n').slice(-n).join('\n')
  const ordered = [...sections.filter(s => s.failed), ...sections.filter(s => !s.failed)]
  if (ordered.length) {
    lines.push('', 'Step output (tails; failed steps first):')
    for (const s of ordered) lines.push(`--- ${s.head} ---`, tail(s.body, s.failed ? 60 : 30))
  } else if (logsText.trim()) {
    lines.push('', 'Logs (tail):', tail(logsText.trim(), 60))
  }
  let text = lines.join('\n')
  if (text.length > cap) text = text.slice(0, cap) + '\n… (truncated)'
  return { text, status }
}

/** What pw's help command is asked about: the command's words up to the
 *  first that is not a command name, and no further than ssh, whose words
 *  after it are a machine and a command for it. */
function helpTopic(command: string): string[] {
  const parts: string[] = []
  for (const p of command.split(/\s+/).filter(Boolean)) {
    if (parts.length === 4 || !/^[a-z][a-z0-9-]*$/i.test(p)) break
    parts.push(p.toLowerCase())
    if (parts.at(-1) === 'ssh') break
  }
  return parts
}

function pwCli(args: string[], timeoutMs = 30_000): Promise<string> {
  // The caller's own key (when they added one) scopes platform actions to
  // their account; otherwise the deployment credential applies.
  const userKey = toolContext.getStore()?.userKey
  const env = userKey ? { ...process.env, PW_API_KEY: userKey } : process.env
  return new Promise((resolve, reject) => {
    execFile(PW_CLI, args, { timeout: timeoutMs, maxBuffer: 8 * 1024 * 1024, env }, (err, stdout, stderr) => {
      // "spawn pw ENOENT" tells the model nothing it can act on and reads
      // as though the command failed, so name the actual condition.
      if (err && isMissingCli(err)) return reject(new Error(NO_CLI_MESSAGE))
      const denied = cliAuthFailure(String(stdout ?? ''), String(stderr ?? ''), !!userKey)
      if (denied) return reject(new Error(denied))
      // A refused request comes back as the platform's problem document on
      // stdout with nothing on stderr; passing stderr or "Command failed"
      // left the model guessing at syntax and credentials.
      if (err) return reject(new Error(problemMessage(String(stdout ?? '')) ?? (cliNoise(String(stderr ?? '')) || err.message)))
      resolve(stdout)
    })
  })
}

/** The platform's problem document, when the CLI printed one for a refused request. */
export function problemMessage(stdout: string): string | null {
  if (!stdout.includes('{')) return null
  let doc: any
  try { doc = jsonFromCli<any>(stdout) } catch { return null }
  if (!doc || typeof doc !== 'object' || typeof doc.status !== 'number' || doc.status < 400) return null
  const parts: string[] = [String(doc.detail || doc.title || `status ${doc.status}`)]
  for (const e of Array.isArray(doc.errors) ? doc.errors.slice(0, 8) : []) {
    const at = String(e?.pointer ?? '').replace(/^#\/?/, '').replace(/\//g, '.')
    parts.push(`${at || 'input'}: ${e?.detail ?? e?.code ?? 'invalid'}`)
  }
  return `The platform refused the request (${doc.status}): ${parts.join('; ')}`
}

/** stderr without the CLI's upgrade notice. */
const cliNoise = (stderr: string) => stderr.split('\n').filter(l => !/new version of the PW CLI|pw upgrade/i.test(l)).join('\n').trim()

/**
 * The CLI's answer when the credential it ran with was refused or missing.
 * A model handed the raw 401 body or "no context configured" guesses at
 * input shapes and syntax, so say whose credential failed and what fixes it.
 */
export function cliAuthFailure(stdout: string, stderr: string, personal: boolean): string | null {
  // The refusal arrives as a problem document in place of the output; only
  // that shape counts, so a listing that mentions the word does not.
  const head = stdout.trim().slice(0, 300)
  const refused = (head.startsWith('{') && /"status":\s*40[13]\b/.test(head) && /"title":\s*"(Unauthorized|Forbidden)"/.test(head))
    || /\b(401|Unauthorized)\b/.test(stderr)
  const missing = /no context configured|could not extract platform host|invalid credential format/i.test(`${stderr}\n${head}`)
  if (!refused && !missing) return null
  return personal
    ? 'The platform refused the user\'s own key for this command (unauthorized). It may have expired or been revoked; ask the user to add a current ACTIVATE API key under Settings, Model access. This is a credential problem, not a problem with the command or its inputs.'
    : 'No usable platform credential for this command: the user has no personal ACTIVATE key in this Studio, and the deployment\'s own credential was ' + (refused ? 'refused by the platform' : 'missing') + '. Ask the user to add their ACTIVATE API key under Settings, Model access. This is a credential problem, not a problem with the command or its inputs.'
}

/**
 * The pw CLI appends notices to stdout ("A new version of the PW CLI is
 * available"), so `-o json` output is JSON followed by prose often enough
 * that a bare JSON.parse is a latent failure in every tool that calls one.
 * Take the first balanced JSON value and ignore whatever trails it.
 */
function jsonFromCli<T = unknown>(text: string): T {
  const start = text.search(/[[{]/)
  if (start < 0) throw new Error(`no JSON in CLI output: ${text.slice(0, 160)}`)
  const open = text[start]
  const close = open === '[' ? ']' : '}'
  let depth = 0
  let inStr = false
  let esc = false
  for (let i = start; i < text.length; i++) {
    const c = text[i]
    if (inStr) {
      if (esc) esc = false
      else if (c === '\\') esc = true
      else if (c === '"') inStr = false
      continue
    }
    if (c === '"') inStr = true
    else if (c === open) depth++
    else if (c === close && --depth === 0) return JSON.parse(text.slice(start, i + 1)) as T
  }
  return JSON.parse(text.slice(start)) as T
}

/** A workflow record, including its saved input configurations. */
async function wfDoc(name: string): Promise<any> {
  // Marketplace and GitHub workflows have no account record; their YAML is
  // read where they live, with the caller's key, as the Workflows tab does.
  const e = parseWorkflowEntry(name)
  if (e && e.kind !== 'account') {
    const d = await workflowDefinition(e.entry, toolContext.getStore()?.userKey ?? null)
    return { name: e.entry, runAs: d.runAs, displayName: d.displayName, description: d.description, yaml: d.yaml, configurations: [], permissions: d.permissions }
  }
  const clean = name.replace(/[^A-Za-z0-9_.-]/g, '')
  // The API keeps the declared input order; the CLI's JSON sorts it.
  const { workflowRecord } = await import('../platformRecords.js')
  return await workflowRecord(clean, toolContext.getStore()?.userKey || gatewayKey())
    ?? jsonFromCli<any>(await pwCli(['workflows', 'get', clean, '-o', 'json'], 60_000))
}

/** Declared inputs of a workflow, flattened to dotted paths with types. */
function declaredInputs(wf: any): { path: string; type: string; def: unknown }[] {
  const on = wf?.yaml?.on ?? wf?.yaml?.[true as unknown as string] ?? {}
  const rows: { path: string; type: string; def: unknown }[] = []
  const walk = (prefix: string, obj: Record<string, any>): void => {
    for (const [k, v] of Object.entries(obj ?? {})) {
      // `$meta` holds the form's layout and label settings, not an input.
      if (!v || typeof v !== 'object' || k.startsWith('$')) continue
      if (v.type === 'group') walk(`${prefix}${k}.`, v.items ?? {})
      else rows.push({ path: `${prefix}${k}`, type: String(v.type ?? ''), def: v.default })
    }
  }
  walk('', on?.execute?.inputs ?? {})
  return rows
}

function setPath(obj: Record<string, any>, dotted: string, value: unknown): void {
  const parts = dotted.split('.')
  let cur = obj
  for (const p of parts.slice(0, -1)) {
    if (!cur[p] || typeof cur[p] !== 'object') cur[p] = {}
    cur = cur[p]
  }
  cur[parts[parts.length - 1]] = value
}

/** Preset under caller inputs: later values win, groups merge by key. */
function mergeInputs(base: any, over: any): any {
  if (!over || typeof over !== 'object' || Array.isArray(over)) return over ?? base
  const out = { ...(base && typeof base === 'object' && !Array.isArray(base) ? base : {}) }
  for (const [k, v] of Object.entries(over)) out[k] = mergeInputs(out[k], v)
  return out
}

/**
 * A workflow's compute-clusters input wants `pw://<owner>/<name>`, and a
 * user says "vega". The owner is whatever account the cluster is attached
 * under, which the environments listing reports, so resolve it there and
 * fall back to the bare name rather than guessing an owner.
 */
/**
 * The partition to submit to when the request named none: the system's
 * "up" partition with the most free nodes. Site accounts and QoS are
 * per-user and stay the caller's to supply; a partition is a fact about
 * the system, and a scheduler with no default one rejects the job with
 * "No partition specified", which a user asking in plain language
 * should never have to see.
 */
async function defaultPartition(resource: string): Promise<{ name: string; why: string } | null> {
  const bare = resource.replace(/^pw:\/\/[^/]+\//, '').replace(/[^\w.-]/g, '').toLowerCase()
  try {
    const envs = jsonFromCli<any[]>(await pwCli(['environments', 'ls', '-o', 'json'], 60_000))
    const up = envs
      .filter(e => String(e?.clusterName ?? '').toLowerCase() === bare && e.partitionState === 'up' && e.partitionName)
      .sort((a, b) => (Number(b.availNodes) || 0) - (Number(a.availNodes) || 0))
    if (!up.length) return null
    return { name: String(up[0].partitionName), why: `${up[0].availNodes}/${up[0].totalNodes} nodes free, max walltime ${up[0].maxTime}` }
  } catch {
    return null
  }
}

function pathGet(obj: Record<string, unknown>, dotted: string): unknown {
  return dotted.split('.').reduce<unknown>((o, k) => (o && typeof o === 'object' ? (o as Record<string, unknown>)[k] : undefined), obj)
}

/**
 * Inputs a model wrote by plain name ({"batch_size": 4}) placed at the path
 * the workflow declares for them (optimizer.batch_size), when exactly one
 * declared input has that name. Small models rarely get the nesting right,
 * and a misplaced value is silently ignored by the workflow.
 */
export function placeFlatInputs(inputs: Record<string, any>, declared: { path: string }[]): string[] {
  const top = new Set(declared.map(d => d.path.split('.')[0]))
  const moved: string[] = []
  for (const k of Object.keys(inputs)) {
    if (top.has(k)) continue
    const hits = declared.filter(d => d.path.split('.').pop() === k)
    if (hits.length !== 1) continue
    setPath(inputs, hits[0].path, inputs[k])
    delete inputs[k]
    moved.push(`${k} → ${hits[0].path}`)
  }
  return moved
}

/** The first value under a key named key anywhere in a run's inputs. */
function findKey(obj: unknown, key: string): unknown {
  if (!obj || typeof obj !== 'object') return undefined
  for (const [k, v] of Object.entries(obj as Record<string, unknown>)) {
    if (k === key && v != null && v !== '' && typeof v !== 'object') return v
    const deeper = findKey(v, key)
    if (deeper !== undefined) return deeper
  }
  return undefined
}

const siteCache = new Map<string, { at: number; v: { account?: string; qos?: string; partition?: string; from?: string } }>()

/**
 * The scheduler account, QoS, and partition of the user's most recent
 * completed run on a system. Those are per user and per site, so no
 * workflow default carries them, and a small model told they "cannot be
 * guessed" gave up; the user's own last good run is the right answer.
 */
async function siteDefaults(cluster: string, workflow = ''): Promise<{ account?: string; qos?: string; partition?: string; from?: string }> {
  const name = cluster.replace(/^pw:\/\/[^/]+\//, '').toLowerCase()
  const hit = siteCache.get(name)
  if (hit && Date.now() - hit.at < 10 * 60_000) return hit.v
  const out: { account?: string; qos?: string; partition?: string; from?: string } = {}
  try {
    const listed = jsonFromCli<any>(await pwCli(['workflows', 'runs', 'list', '-o', 'json'], 60_000))
    const runs: any[] = Array.isArray(listed) ? listed : Array.isArray(listed?.runs) ? listed.runs : []
    // Completed runs, the same workflow's first, newest first within each.
    const wf = workflow.replace(/^.*\//, '').toLowerCase()
    const done = runs.filter(r => /complete/i.test(String(r?.status ?? '')))
      .sort((a, b) => Number(String(b?.workflowName ?? '').toLowerCase() === wf) - Number(String(a?.workflowName ?? '').toLowerCase() === wf)
        || String(b?.createdAt ?? '').localeCompare(String(a?.createdAt ?? '')))
      .slice(0, 40)
    const { platformJson } = await import('../platformRecords.js')
    const key = toolContext.getStore()?.userKey || gatewayKey()
    // Six at a time, in order, stopping at the first run on this system that carries an account or QoS.
    for (let i = 0; i < done.length && !out.from; i += 6) {
      const batch = await Promise.all(done.slice(i, i + 6).map(r =>
        platformJson<any>(`/api/workflow-runs/${encodeURIComponent(String(r.slug))}`, key).then(run => ({ r, inputs: run?.inputs })).catch(() => ({ r, inputs: null }))))
      for (const { r, inputs } of batch) {
        if (!inputs || !JSON.stringify(inputs).toLowerCase().includes(name)) continue
        const account = findKey(inputs, 'account'), qos = findKey(inputs, 'qos'), partition = findKey(inputs, 'partition')
        if (account === undefined && qos === undefined) continue
        if (account !== undefined) out.account = String(account)
        if (qos !== undefined) out.qos = String(qos)
        if (partition !== undefined) out.partition = String(partition)
        out.from = String(r.slug)
        break
      }
    }
  } catch { /* nothing to offer */ }
  siteCache.set(name, { at: Date.now(), v: out })
  return out
}

async function resolveResource(name: string): Promise<string> {
  const raw = name.trim()
  if (raw.startsWith('pw://')) return raw
  const bare = raw.replace(/[^\w.-]/g, '')
  try {
    const envs = jsonFromCli<any[]>(await pwCli(['environments', 'ls', '-o', 'json'], 60_000))
    const hit = envs.find(e => String(e?.clusterName ?? '').toLowerCase() === bare.toLowerCase())
    if (hit?.clusterUser) return `pw://${hit.clusterUser}/${hit.clusterName}`
    if (hit?.clusterName) return String(hit.clusterName)
  } catch { /* the bare name is still worth trying */ }
  return bare
}

function grepFallback(query: string, limit: number): Promise<string[]> {
  const args = [
    '-ril', '--include=*.md', '--include=*.txt', '--include=*.py', '--include=*.yaml',
    '--exclude-dir=.git', '--exclude-dir=node_modules', '--exclude-dir=.venv', '--exclude-dir=__pycache__',
    query, KB_ROOT,
  ]
  return new Promise(resolve => {
    execFile('grep', args, { timeout: 20_000, maxBuffer: 8 * 1024 * 1024 }, (_err, stdout) => {
      const rels = stdout.split('\n').filter(Boolean).slice(0, limit)
        .map(p => p.startsWith(KB_ROOT + '/') ? p.slice(KB_ROOT.length + 1) : p)
      resolve(rels)
    })
  })
}

export interface ToolOutcome {
  result: string
  summary: string
  /** The GUFI commands the tool ran, for the chat's tool block to show
   *  and a person to copy; never sent to the model. */
  gufi?: GufiCommand[]
  /** The files the result names, each with its library (null for the main
   *  folder): what a citation in the reply may link to (citations.ts). */
  files?: CitedFile[]
  listing?: FolderListing
  hits?: SearchHits
}

/** A hit as the call's row shows it: its snippet on one line, cut to
 *  HIT_SNIPPET_MAX characters. */
function rowHit(h: { path: string; snippet?: string; mode?: string; kinds?: string[] }, library: string): SearchHits['entries'][number] {
  const one = (h.snippet ?? '').split(/\s+/).filter(Boolean).join(' ')
  const chars = [...one]
  const snippet = chars.length > HIT_SNIPPET_MAX ? chars.slice(0, HIT_SNIPPET_MAX).join('') + '…' : one
  const kinds = h.kinds?.length ? h.kinds : h.mode ? [h.mode] : []
  return { path: h.path, ...(library !== 'kb' ? { library } : {}), ...(kinds.length ? { kinds } : {}), ...(snippet ? { snippet } : {}) }
}

const rowHits = (entries: SearchHits['entries']): { hits?: SearchHits } => (entries.length ? { hits: { entries } } : {})

/** A tool's files for citations: library ids as links take them, the main
 *  folder as null, and a bounded number. */
function citedFiles(rows: { path: string; library?: string | null }[]): CitedFile[] {
  return rows.slice(0, 60).map(r => ({ path: r.path, library: r.library && r.library !== 'kb' ? r.library : null }))
}

// Per-invocation context (caller's own platform key for pw CLI executions)
// travels via AsyncLocalStorage so nested helpers stay signature-stable and
// concurrent tool calls from different users cannot cross-contaminate.
const toolContext = new AsyncLocalStorage<{ userKey: string | null; conversationId?: string | null; userId?: string | null; library?: string | null }>()

export async function executeTool(name: string, argsJson: string, ctx?: { labelScope?: string[]; userKey?: string | null; model?: string | null; library?: string | null; conversationId?: string | null; userId?: string | null }): Promise<ToolOutcome> {
  return toolContext.run({ userKey: ctx?.userKey ?? null, conversationId: ctx?.conversationId ?? null, userId: ctx?.userId ?? null, library: ctx?.library ?? null }, async () => {
    const { result, commands } = await traced('tool', () => executeToolImpl(name, argsJson, ctx))
    return commands.length ? { ...result, gufi: commands } : result
  })
}

// The library a tool call reads from: the primary unless the conversation
// named one. A library without files on this host can be searched but its
// files cannot be opened, and the tool says so instead of failing oddly.
function toolLibrary() {
  return getLibrary(toolContext.getStore()?.library ?? null, undefined, toolContext.getStore()?.userId ?? null)
}
function toolSourceRoot(): string {
  const lib = toolLibrary()
  if (!lib.sourceRoot) throw new Error(`${lib.label} has no files on this host; it can be searched but not read`)
  return lib.sourceRoot
}
/** The library a tool call names, else the conversation's; "all" is only
 *  for search and query, so reading and listing need one named. */
function namedLibrary(name: unknown) {
  const want = String(name ?? '').trim() || toolContext.getStore()?.library || null
  if (String(want).toLowerCase() === 'all') throw new Error('name one library (an id from list_libraries) to read or list; "all" is for search and query')
  return getLibrary(want, undefined, toolContext.getStore()?.userId ?? null)
}
function scopeParam(name: unknown): string | null {
  return String(name ?? '').trim() || toolContext.getStore()?.library || null
}

/** What a read tool returns for one file: its text, with a line saying where
 *  the text came from, or why there is none. */
type ToolText = { text: string; source: string; label: string } | { text: null; why: string }

/** The line that opens a file's text, so the model knows what it holds. */
const labelOf = (what: string, note = '') => `[source: ${what}${note ? `; ${note}` : ''}]`

const pathParts = (rel: string) => path.posix.normalize(rel).split('/').filter(p => p && p !== '.')

/** What a file's kind is called in a sentence. */
const kindName = (kind: string) => (kind === 'image' ? 'an image' : kind === 'extracted' ? 'a document' : kind === 'model' ? 'a 3D model' : 'a file')

/**
 * A file's text for read_kb_file: the text the library's index holds for it
 * (the Studio's words table: what a build read out of a document or an
 * image, or the contents of a plain text file, up to INDEX_TEXT_CAP
 * characters), which works when the original cannot be reached, whether the
 * library is on this computer or on another system. Where the index has none, a
 * document or an image in a library here gives the text in the library's
 * extraction cache (its entry only; the file need not be there), and any
 * other file is read from the original, where the Studio can: a plain text
 * file the index was built without, or a log with no known suffix. The
 * source is named in each result. Without text, the reason, in a line the
 * model can pass on.
 */
async function indexTextForTool(lib: Library, rel: string): Promise<ToolText> {
  const parts = pathParts(rel)
  if (!parts.length || parts.includes('..')) throw new KbError(400, 'invalid path')
  const kind = classify(parts.at(-1)!, false)
  // 1. The index. A library known to hold no words, or with no index, is not asked.
  let unreadable = ''
  const canAsk = lib.caps.index && (lib.indexRoot.startsWith(REMOTE_PREFIX) || gufiInstalled())
  // A library here known to hold no words is not asked; one on another
  // system is, since what it held when it was connected can have changed.
  const knownNone = !lib.indexRoot.startsWith(REMOTE_PREFIX) && lacks(lib, 'fullText')
  if (canAsk && !knownNone) {
    const r = await indexedTextState(lib.indexRoot, parts.slice(0, -1).join('/'), parts.at(-1)!)
    if (r.state === 'text') {
      const cut = r.text.length >= INDEX_TEXT_CAP
      return { text: r.text, source: 'index', label: labelOf('index', cut ? `the index keeps at most the first ${INDEX_TEXT_CAP.toLocaleString('en-US')} characters of a file` : 'it can lag behind the file') }
    }
    if (r.state === 'unreadable') unreadable = r.error
  }
  // 2. The extraction cache, for a document or an image in a library here.
  if ((kind === 'extracted' || kind === 'image') && !lib.site) {
    const c = await cachedText(rel, lib.cacheRoot ?? EXTRACT_CACHE)
    if (c) return { text: c.content, source: 'extracted', label: labelOf('extracted text kept by the library') }
  }
  const noIndex = unreadable ? 'the index could not be read' : !canAsk ? 'there is no index to read' : knownNone ? 'the library was indexed without text' : 'the index holds no text for it'
  if (kind === 'model') return { text: null, why: `${rel} is a 3D model: ${noIndex}, and it has no text. show_in_viewer opens it.` }
  // 3. The original, for what the index holds no text of and the Studio can read as it is.
  let o
  try {
    o = await openOriginal(lib, rel, { viewerId: toolContext.getStore()?.userId ?? null })
  } catch (e) {
    if (e instanceof OriginalUnreachable) throw new KbError(e.status, `${noIndex.charAt(0).toUpperCase()}${noIndex.slice(1)}${unreadable ? ` (${unreadable})` : ''}, and the original could not be reached. ${e.message} Answer from the search snippets, and say that the file itself was not read.`)
    throw e
  }
  const fc = o.file
  if (fc.content != null) {
    return { text: fc.content, source: fc.source === 'extracted' ? 'extracted' : 'original', label: labelOf(fc.source === 'extracted' ? `extracted text of the original on ${o.where}` : `the original file on ${o.where}`, [canAsk ? noIndex : '', fc.truncated ? 'the first 512 KB of the file' : ''].filter(Boolean).join('; ')) }
  }
  if (kind === 'extracted' || kind === 'image') {
    const what = kindName(kind)
    return {
      text: null,
      why: lib.site || o.via === 'read-through'
        ? `The text of ${rel} is not available: it is ${what} in ${lib.label} on ${o.where}, where the Studio opens only plain text files, and the index holds no text for it. Answer from the search snippets, and say that the file itself was not read.`
        : `No text has been read out of ${rel} (${what}, ${fc.size} bytes): ${lib.label} has not extracted it${kind === 'image' ? ' (no OCR text or description)' : ''}, or could not. Answer from the search snippets, and say that the file itself was not read.`,
    }
  }
  return { text: null, why: `Binary file (${fc.kind}, ${fc.size} bytes); no text available.` }
}

/**
 * A file's text for read_original: the original, opened at the library's
 * own location and then on the host named for reading originals
 * (openOriginal). A text file as it is, and a document or an image as the
 * text in the extraction cache of a library here, which is the only
 * extraction a read does. Where no host has the file, the error names the
 * hosts tried and what each said.
 */
async function originalTextForTool(lib: Library, rel: string): Promise<ToolText> {
  const parts = pathParts(rel)
  if (!parts.length || parts.includes('..')) throw new KbError(400, 'invalid path')
  const kind = classify(parts.at(-1)!, false)
  let o
  try {
    o = await openOriginal(lib, rel, { viewerId: toolContext.getStore()?.userId ?? null })
  } catch (e) {
    if (e instanceof OriginalUnreachable) throw new KbError(e.status, `${e.message} Answer from the search snippets or read_kb_file, and say that the file itself was not read.`)
    throw e
  }
  const fc = o.file
  const where = o.via === 'read-through' ? `${o.where}, after ${lib.site ?? 'this computer'} could not give it` : o.where
  if (fc.content != null) {
    return { text: fc.content, source: fc.source === 'extracted' ? 'extracted' : 'original', label: labelOf(fc.source === 'extracted' ? `extracted text of the original, found on ${where}` : `the original file on ${where}`, fc.truncated ? 'the first 512 KB of the file' : '') }
  }
  if (kind === 'extracted' || kind === 'image') {
    const what = kindName(kind)
    return {
      text: null,
      why: o.where === 'this computer'
        ? `${rel} is there (${what}, ${fc.size} bytes on ${where}) but ${lib.label} has no extracted text for it, and reading a file does not extract it. read_kb_file returns the index's text for it, when it has any.`
        : `${rel} is there (${what}, ${fc.size} bytes on ${where}), but the Studio opens only plain text files over ssh and does not extract documents or images from another host. read_kb_file returns the index's text for it, when it has any.`,
    }
  }
  return { text: null, why: `${rel} is there on ${where} but is not text (${fc.kind}, ${fc.size} bytes); no text available.` }
}

/** A library with no files on this host can be searched, and read from its
 *  index, but its originals can be opened only through the host named for them. */
function noFilesHere(lib: Library, needsFiles: boolean): void {
  if (needsFiles && !lib.site && !lib.sourceRoot && !lib.readThrough) {
    throw new Error(`${lib.label} has no files on this host; it can be searched and read from its index (read_kb_file), but its originals cannot be opened. Settings, Indexing, Libraries can name another host that has them.`)
  }
  if (!needsFiles && !lib.site && !lib.sourceRoot && !lib.caps.index) throw new Error(`${lib.label} has no files on this host and no index to read; it can be searched but not read`)
}

/** read_kb_file and read_original: one file with an offset, or up to 25 in
 *  one call, each under its own heading with its share of the budget. */
async function readTool(args: any, read: (lib: Library, rel: string) => Promise<ToolText>, needsFiles: boolean): Promise<ToolOutcome> {
  // Several files in one call: a question about every proposal read
  // them one call each, and each round trip to the model is seconds.
  if (Array.isArray(args.paths) && args.paths.length) {
    const paths = (args.paths as unknown[]).map(String).filter(Boolean).slice(0, 25)
    const lib = namedLibrary(args.library)
    noFilesHere(lib, needsFiles)
    // Split a 30,000-character budget between the files, at least 1,200
    // each: every result rides along in each later round of the reply.
    const each = Math.max(1_200, Math.floor(30_000 / paths.length))
    const read1 = new Set<string>()
    const parts = await Promise.all(paths.map(async rel => {
      try {
        const t = await read(lib, rel)
        read1.add(rel)
        if (t.text == null) return `### ${rel}\n${t.why}`
        const more = t.text.length > each ? `\n[first ${each} of ${t.text.length} characters; read it alone with path and offset for the rest]` : ''
        return `### ${rel}\n${t.label}\n${t.text.slice(0, each)}${more}`
      } catch (e) {
        return `### ${rel}\nnot read: ${String((e as Error).message ?? e).slice(0, 600)}`
      }
    }))
    return { result: parts.join('\n\n'), summary: `${paths.length} files`, files: citedFiles(paths.filter(p => read1.has(p)).map(path => ({ path, library: lib.id }))) }
  }
  const rel = String(args.path ?? '')
  if (!rel) throw new Error('path or paths is required')
  const offset = Math.max(0, Number(args.offset) || 0)
  const lib = namedLibrary(args.library)
  noFilesHere(lib, needsFiles)
  const t = await read(lib, rel)
  const files = citedFiles([{ path: rel, library: lib.id }])
  if (t.text == null) return { result: t.why, summary: 'no text', files }
  const slice = t.text.slice(offset, offset + TOOL_OUTPUT_CAP)
  const more = t.text.length > offset + TOOL_OUTPUT_CAP
    ? `\n[truncated; continue with offset=${offset + TOOL_OUTPUT_CAP}]` : ''
  return { result: `${t.label}\n${slice}${more}`, summary: `${slice.length} chars (${t.source})`, files }
}

async function executeToolImpl(name: string, argsJson: string, ctx?: { labelScope?: string[]; userKey?: string | null; model?: string | null }): Promise<ToolOutcome> {
  let args: any = {}
  try { args = argsJson ? JSON.parse(argsJson) : {} } catch { /* tolerate bad JSON */ }
  try {
    switch (name) {
      case 'search_kb': {
        const query = String(args.query ?? '').slice(0, 200)
        const limit = Math.min(Number(args.limit) || 10, 25)
        const { scopeWithOmitted, searchScope } = await import('../libraryScope.js')
        const { omissionsText } = await import('../omissions.js')
        const { refineOf, validateText } = await import('../refine.js')
        const refine = refineOf({ name: args.name, text: args.text, match: args.match })
        if (!query.trim() && !refine) return { result: 'Give query, or name or text.', summary: 'nothing to search for' }
        if (refine) {
          try { await validateText(refine.text) } catch (e) { return { result: String((e as Error).message ?? e), summary: 'text not readable' } }
        }
        const inScope = scopeWithOmitted(scopeParam(args.library), toolContext.getStore()?.userId ?? null)
        const libs = inScope.libs
        if (gufiInstalled() || libs.some(l => l.site)) {
          const slow: string[] = []
          const omitted = inScope.omitted
          const scoped = await searchScope(libs, refine ? '' : query, limit + 5, { semantic: refine ? !!refine.text : true, nameLimit: 5, slow, omitted, refine })
          // Every library left out, or searched in part, is named, so an
          // answer never takes a missing library's silence for "no matches".
          const lateNote = omitted.length ? `\n${omissionsText(omitted)}${slow.length ? ` Search ${slow.length === 1 ? 'one that did not answer in time' : 'one of those that did not answer in time'} on its own to wait for it.` : ''}` : ''
          if (libs.length > 1 || libs[0].id !== 'kb') {
            const other = scoped.filter(h => h.library.id !== 'kb' || libs.length === 1)
            const own = libs.length > 1 ? await annotateHits(scoped.filter(h => h.library.id === 'kb'), args.tags ? String(args.tags).split(',').filter(Boolean) : undefined) : []
            const hits = [...own.map(h => ({ ...h, library: { id: 'kb', label: '' } })), ...other].slice(0, limit)
            const result = (hits.length
              ? hits.map(h => `[library ${h.library.id}] ${h.path}\n  ${h.snippet || '(filename match)'}`).join('\n') + '\nRead a hit with read_kb_file and its library id.'
              : 'No matches.') + lateNote
            return { result, summary: `${hits.length} hits in ${libs.length} librar${libs.length === 1 ? 'y' : 'ies'}`, files: citedFiles(hits.map(h => ({ path: h.path, library: h.library.id }))), ...rowHits(hits.map(h => rowHit(h, h.library.id))) }
          }
          // A conversation-level label scope is enforced here regardless of
          // what the model asked for; model-requested tags narrow further
          // only when they fall inside the scope.
          const scope = ctx?.labelScope?.filter(Boolean) ?? []
          const requested = args.tags ? String(args.tags).split(',').filter(Boolean) : undefined
          let filter = requested
          if (scope.length) {
            const within = requested?.filter(t => scope.includes(t))
            filter = within?.length ? within : scope
          }
          // searchScope's order already fuses every kind of match.
          const hits = await annotateHits(scoped.slice(0, limit + 5), filter)
          const result = (hits.length
            ? hits.map(h => `${h.path}${h.tags?.length ? ` [labels: ${h.tags.join(', ')}]` : ''}\n  ${h.snippet || '(filename match)'}`).join('\n')
            : 'No matches.') + lateNote
          return { result, summary: `${hits.length} hits`, files: citedFiles(hits.map(h => ({ path: h.path, library: libs[0].id }))), ...rowHits(hits.map(h => rowHit(h, libs[0].id))) }
        }
        const rels = await grepFallback(refine ? (refine.text || refine.name) : query, limit)
        return { result: rels.length ? rels.join('\n') : 'No matches.', summary: `${rels.length} hits (grep fallback)`, files: citedFiles(rels.map(r => ({ path: r }))), ...rowHits(rels.map(r => ({ path: r }))) }
      }
      case 'read_kb_file': return await readTool(args, indexTextForTool, false)
      case 'read_original': return await readTool(args, originalTextForTool, true)
      case 'list_kb_dir': {
        const lib = namedLibrary(args.library)
        if (!lib.site && !lib.sourceRoot) throw new Error(`${lib.label} has no files on this host; it can be searched but not listed`)
        const entries = lib.site ? await (await import('../userLibraries.js')).remoteTree(lib.indexRoot, String(args.path ?? '')) : await listDir(String(args.path ?? ''), lib.sourceRoot!)
        const result = entries.map(e => `${e.type === 'dir' ? 'd' : '-'} ${e.path}${e.type === 'dir' ? '/' : ` (${e.size}b)`}`).join('\n')
        const listing: FolderListing = {
          ...(lib.id !== 'kb' ? { library: lib.id } : {}),
          total: entries.length,
          entries: entries.slice(0, LISTED_MAX).map(e => (e.type === 'dir' ? { path: e.path, dir: true as const } : { path: e.path, size: e.size })),
        }
        return {
          result: result || '(empty)', summary: `${entries.length} entries`, files: citedFiles(entries.filter(e => e.type === 'file').map(e => ({ path: e.path, library: lib.id }))),
          ...(entries.length ? { listing } : {}),
        }
      }
      case 'compose_workflow': {
        const list = (args.workflows ?? []) as { uses: string; name?: string; id?: string; needs?: string[] }[]
        const composed = await composeWorkflows(list, { chain: !args.parallel })
        // Validated against the platform's own schema before it is handed
        // back: a composition that merely looks plausible renders a broken
        // DAG and fails at submission, and this is the moment to say so.
        const { validateWorkflowDoc } = await import('../workflowSchema.js')
        const verdict = await validateWorkflowDoc(composed.yaml)
        const notes = [
          composed.missing.length ? `could not read: ${composed.missing.join(', ')} (inputs for those steps were not merged)` : '',
          composed.conflicts.length ? `input conflicts: ${composed.conflicts.join('; ')}` : '',
          verdict.ok === true ? `schema check: valid against ${verdict.source}` : '',
        ].filter(Boolean)
        const failure = verdict.ok === false
          ? `\n\nSCHEMA CHECK FAILED against ${verdict.source}; fix these before writing or running this workflow:\n${verdict.errors.map(e => `- ${e}`).join('\n')}`
          : verdict.ok === null ? `\n\n(${verdict.errors[0]})` : ''
        return {
          result: [
            composed.yamlText,
            notes.length ? `\n# ${notes.join('\n# ')}` : '',
            failure,
          ].join(''),
          summary: `composed ${list.length} workflows, ${composed.inputs.length} inputs${verdict.ok === false ? ', schema errors' : ''}`,
        }
      }
      case 'list_workflows': {
        const out = await pwCli(['workflows', 'ls', '-o', 'json'])
        const wfs = JSON.parse(out) as any[]
        const offered = effectiveSettings().workflowCollection ?? []
        const catalog = wfs.map(w => ({
          name: w.name,
          displayName: w.displayName,
          description: w.description || '',
          tags: (w.tags ?? []).filter(Boolean),
          type: w.type,
          ...(offered.includes(w.name) ? { offeredHere: true } : {}),
        }))
        for (const name of offered) {
          const e = parseWorkflowEntry(name)
          if (!e || e.kind === 'account') continue
          const g = e.kind === 'github' ? await githubSummary(e).catch(() => null) : null
          catalog.push({
            name: e.entry, displayName: g?.title || entryTitle(e),
            description: g?.description || (e.kind === 'github' ? 'Workflow in a GitHub repository' : 'Marketplace workflow'),
            tags: [], type: e.kind, offeredHere: true,
          })
        }
        catalog.sort((x, y) => Number(!!y.offeredHere) - Number(!!x.offeredHere))
        return { result: JSON.stringify(catalog, null, 1), summary: `${catalog.length} workflows${offered.length ? `, ${offered.length} offered here` : ''}` }
      }
      case 'pw_help': {
        const cli = ['help', ...helpTopic(String(args.command ?? ''))]
        const out = await pwCli(cli)
        return { result: out.trim().slice(0, TOOL_OUTPUT_CAP), summary: `pw ${cli.join(' ')}` }
      }
      case 'serve_model': {
        const { effectiveSettings } = await import('../settings.js')
        let engines: Record<string, { workflow: string; inputs?: Record<string, unknown> }> = {}
        try { engines = JSON.parse(effectiveSettings().serveWorkflows) } catch { /* fall through to empty */ }
        const engine = String(args.engine ?? '').toLowerCase()
        if (!engine || !engines[engine]) {
          const listing = Object.entries(engines).map(([k, v]) => `${k}: workflow ${v.workflow}`).join('\n')
          return {
            result: `Configured serving engines:\n${listing || '(none configured on this deployment)'}\nCall again with engine and launch=false to see that workflow's inputs.`,
            summary: 'engines listed',
          }
        }
        const cfg = engines[engine]
        // Deep-merge: preset under caller inputs, group by group.
        const merge = (base: any, over: any): any => {
          if (!over || typeof over !== 'object' || Array.isArray(over)) return over ?? base
          const out = { ...(base && typeof base === 'object' ? base : {}) }
          for (const [k, v] of Object.entries(over)) out[k] = merge(out[k], v)
          return out
        }
        let merged: Record<string, unknown> = { ...(cfg.inputs ?? {}) }
        if (args.inputs) merged = merge(merged, JSON.parse(String(args.inputs)))
        if (engine === 'vllm' && args.model) {
          merged = merge(merged, { model: { hf_model_id: String(args.model) } })
        }
        if (args.launch !== true) {
          // Describe: the workflow's declared inputs plus the preset.
          let declared = ''
          try {
            const { workflowRecord } = await import('../platformRecords.js')
            const doc = await workflowRecord(cfg.workflow, toolContext.getStore()?.userKey || gatewayKey())
              ?? JSON.parse((await pwCli(['workflows', 'get', cfg.workflow, '-o', 'json'], 60_000)).split('\n\n')[0])
            const ins = doc?.yaml?.on?.execute?.inputs ?? doc?.yaml?.[true as any]?.execute?.inputs ?? {}
            const rows: string[] = []
            const walk = (prefix: string, obj: Record<string, any>) => {
              for (const [k, v] of Object.entries(obj ?? {})) {
                if (k.startsWith('$')) continue
                if (v && typeof v === 'object' && v.type === 'group') walk(`${prefix}${k}.`, v.items ?? {})
                else if (v && typeof v === 'object') rows.push(`${prefix}${k} (default: ${JSON.stringify(v.default ?? null)})`)
              }
            }
            walk('', ins)
            declared = rows.join('\n')
          } catch (e) {
            declared = `(could not read the workflow: ${String((e as Error).message ?? e).slice(0, 120)})`
          }
          return {
            result: `Engine ${engine} runs workflow ${cfg.workflow}.\nDeclared inputs:\n${declared}\n\nInputs that would be submitted now:\n${JSON.stringify(merged, null, 1)}\n\nCall again with launch=true to submit. Only do so if the user asked to launch a model.`,
            summary: `${engine} serve described`,
          }
        }
        const out = await pwCli(['workflows', 'run', '-i', JSON.stringify(merged), cfg.workflow, '-o', 'json'], 180_000)
        return {
          result: `Run submitted for ${cfg.workflow}.\n${out.trim().slice(0, 2000)}\nWatch it with workflow_runs / workflow_run_detail. A vLLM endpoint appears in the model catalog once the model finishes loading.`,
          summary: `${engine} serve launched`,
        }
      }
      case 'validate_workflow': {
        const { validateWorkflowDoc } = await import('../workflowSchema.js')
        const { parse: parseYamlText } = await import('yaml')
        let text = String(args.yaml ?? '')
        if (!text && args.path) {
          const file = await readFileContent(String(args.path))
          text = file.content ?? ''
        }
        if (!text.trim()) return { result: 'Nothing to validate: pass yaml text or a knowledge base path.', summary: 'error' }
        let doc: unknown
        try { doc = parseYamlText(text) } catch (e) {
          return { result: `Not parseable as YAML: ${String((e as Error).message ?? e).slice(0, 300)}`, summary: 'parse error' }
        }
        const verdict = await validateWorkflowDoc(doc)
        if (verdict.ok === true) return { result: `Valid against ${verdict.source}.`, summary: 'valid' }
        if (verdict.ok === null) return { result: verdict.errors[0], summary: 'schema unavailable' }
        return {
          result: `Invalid against ${verdict.source}:\n${verdict.errors.map(e => `- ${e}`).join('\n')}`,
          summary: `${verdict.errors.length} schema errors`,
        }
      }
      case 'workflow_configs': {
        const wf = await wfDoc(String(args.name ?? ''))
        const configs = (wf?.configurations ?? []) as any[]
        if (!configs.length) {
          const sites = declaredInputs(wf).filter(r => r.type === 'compute-clusters').map(r => r.path)
          return {
            result: `Workflow ${wf?.name ?? args.name} has no saved configurations. Build inputs from its declared schema (get_workflow) and the site's own values (hpc_environments).`
              + (sites.length ? `\nIts target-system input is: ${sites.join(', ')}.` : ''),
            summary: 'no configurations',
          }
        }
        const wanted = args.config ? String(args.config).toLowerCase() : ''
        if (wanted) {
          const one = configs.find(c => String(c.name ?? c.id ?? '').toLowerCase() === wanted)
          if (!one) return { result: `No configuration named ${args.config}. Available: ${configs.map(c => c.name ?? c.id).join(', ')}`, summary: 'no such config' }
          return {
            result: `Configuration "${one.name ?? one.id}"${one.builtin ? ' (builtin)' : ''} of ${wf.name} sets:\n${JSON.stringify(one.inputs ?? {}, null, 1)}`,
            summary: `config ${one.name ?? one.id}`,
          }
        }
        // A summary line per configuration: enough for the model to pick
        // one by system name without pulling every nested input.
        const rows = configs.map(c => {
          const ins = (c.inputs ?? {}) as any
          const sl = ins.cluster?.slurm ?? {}
          const pb = ins.cluster?.pbs ?? {}
          const bits: string[] = []
          if (ins.resource) bits.push(`resource=${ins.resource}`)
          if (sl.partition) bits.push(`partition=${sl.partition}`)
          if (sl.qos) bits.push(`qos=${sl.qos}`)
          // The site account is the one required value the builtin
          // configurations omit, so name it wherever it does appear.
          if (sl.account) bits.push(`account=${sl.account}`)
          if (sl.time) bits.push(`walltime=${sl.time}`)
          if (sl.scheduler_directives) bits.push(`sbatch="${String(sl.scheduler_directives).trim().replace(/\n+/g, '; ')}"`)
          if (pb.scheduler_directives) bits.push(`pbs="${String(pb.scheduler_directives).trim().split('\n').filter(l => l && !l.startsWith('##')).join('; ')}"`)
          if (ins.service?.models) bits.push(`models=${ins.service.models}`)
          return `${c.name ?? c.id}${c.builtin ? ' (builtin)' : ' (saved by this account)'}: ${bits.join(', ') || '(no scheduler settings)'}`
        })
        return {
          result: `Saved configurations for ${wf.name}:\n${rows.join('\n')}\n\n`
            + 'Pass one as run_workflow config to launch with these settings; add resource only if the configuration has none.',
          summary: `${configs.length} configurations`,
        }
      }
      case 'hpc_environments': {
        const want = String(args.cluster ?? '').replace(/[^\w.-]/g, '').toLowerCase()
        const envs = jsonFromCli<any[]>(await pwCli(['environments', 'ls', '-o', 'json'], 90_000))
        const rows = want ? envs.filter(e => String(e.clusterName ?? '').toLowerCase() === want) : envs
        if (!rows.length) {
          const names = [...new Set(envs.map(e => e.clusterName))].sort()
          return { result: `No partitions found for "${args.cluster}". Systems with partitions: ${names.join(', ')}`, summary: 'no match' }
        }
        if (!want) {
          // Fleet view: one line per system, so the model can pick a target
          // before asking for that system's partitions in detail.
          const by = new Map<string, any[]>()
          for (const e of rows) {
            const k = String(e.clusterName)
            if (!by.has(k)) by.set(k, [])
            by.get(k)!.push(e)
          }
          const lines = [...by.entries()].sort().map(([name, list]) => {
            const up = list.filter(e => e.partitionState === 'up')
            const free = up.reduce((n, e) => n + (Number(e.availNodes) || 0), 0)
            return `${name} (${list[0].clusterDisplayName || name}), ${list[0].schedulerType}: ${list.length} partitions, ${up.length} up, ${free} nodes free`
          })
          return { result: `Systems with schedulable partitions:\n${lines.join('\n')}\n\nCall again with a cluster name for its partitions and submission fields.`, summary: `${by.size} systems` }
        }
        const head = `${rows[0].clusterDisplayName || want} (${want}), scheduler ${rows[0].schedulerType}, attached as user ${rows[0].clusterUser}`
        const detail = rows.map(e => {
          const req = (e.fields ?? []).filter((f: any) => f.required).map((f: any) => f.key)
          return `  ${e.partitionName}: ${e.partitionState}, ${e.availNodes}/${e.totalNodes} nodes free, max walltime ${e.maxTime}`
            + `\n    defaults ${JSON.stringify(e.defaults ?? {})}`
            + `\n    required ${req.join(', ') || '(none)'}`
        })
        return {
          result: `${head}\n${detail.join('\n')}\n\n`
            + 'account and qos are per-user site values; take them from a saved configuration (workflow_configs) when one exists for this system rather than inventing them.',
          summary: `${rows.length} partitions on ${want}`,
        }
      }
      case 'run_workflow': {
        // Collection entries keep their form (a GitHub ref needs its @);
        // anything else is sanitized as before.
        const parsed = parseWorkflowEntry(String(args.name ?? ''))
        let wfName = parsed?.entry ?? String(args.name ?? '').replace(/[^A-Za-z0-9_./-]/g, '')
        const dryRun = args.dry_run !== false
        const cliArgs = ['workflows', 'run']
        if (dryRun) cliArgs.push('--dry-run')
        // A GitHub workflow runs from its resolved file, and one that
        // declares account variables runs only with the user's approval.
        if (parsed?.kind === 'github') {
          const gdoc = await wfDoc(wfName)
          wfName = gdoc.runAs ?? wfName
          if (gdoc.permissions?.length) {
            if (args.trust !== true) {
              return {
                result: `Not run. ${parsed.entry} asks for access to these account variables: ${gdoc.permissions.join(', ')} ('*' means all of them). Running it grants that access to the repository, revocable with pw workflows permissions revoke. Ask the user to approve; if they do, call run_workflow again with trust: true.`,
                summary: 'needs the user\'s approval',
              }
            }
            cliArgs.push('--trust')
          }
        }
        // Resource targeting needs the workflow's schema: the input that
        // carries the target system is declared as compute-clusters, and
        // its key differs between workflows.
        let inputs: Record<string, unknown> = args.inputs ? JSON.parse(String(args.inputs)) : {}
        if (args.resource) {
          const target = await resolveResource(String(args.resource))
          let doc: any = null
          try { doc = await wfDoc(wfName) } catch { /* fall back to the conventional key */ }
          const slots = doc ? declaredInputs(doc).filter(r => r.type === 'compute-clusters').map(r => r.path) : []
          for (const p of slots.length ? slots : ['resource']) setPath(inputs, p, target)
        }
        if (args.config) cliArgs.push('--saved-inputs', String(args.config))
        // --inputs overrides --saved-inputs wholesale in the CLI, so merge
        // the configuration in here rather than letting it be dropped.
        if (Object.keys(inputs).length) {
          if (args.config) {
            try {
              const doc = await wfDoc(wfName)
              const cfg = (doc?.configurations ?? []).find((c: any) =>
                String(c.name ?? c.id ?? '').toLowerCase() === String(args.config).toLowerCase())
              if (cfg?.inputs) inputs = mergeInputs(cfg.inputs, inputs)
            } catch { /* send what we have */ }
          }
          cliArgs.push('-i', JSON.stringify(inputs))
        }
        // Inputs written by plain name go where the workflow declares them,
        // and an empty scheduler account, QoS, or partition is taken from
        // the user's last completed run on the target system.
        let fillNote = ''
        try {
          const doc = await wfDoc(wfName)
          const declared = declaredInputs(doc)
          let merged = inputs
          if (args.config && !Object.keys(inputs).length) {
            const cfg = (doc?.configurations ?? []).find((c: any) => String(c.name ?? c.id ?? '').toLowerCase() === String(args.config).toLowerCase())
            if (cfg?.inputs) merged = mergeInputs(cfg.inputs, {})
          }
          const moved = placeFlatInputs(merged, declared)
          const clusterSlot = declared.find(r => r.type === 'compute-clusters')?.path
          const cluster = String(args.resource ?? (clusterSlot ? pathGet(merged, clusterSlot) : undefined) ?? '')
          const filled: string[] = []
          const schedulerOn = findKey(merged, 'scheduler') !== false && findKey(merged, 'scheduler') !== 'false'
          if (cluster && schedulerOn) {
            const want = (t: string, leaf: string) => declared.filter(r => (r.type === t || r.path.endsWith(`slurm.${leaf}`)) && !pathGet(merged, r.path))
            const empty = { account: want('slurm-accounts', 'account'), qos: want('slurm-qos', 'qos'), partition: want('slurm-partitions', 'partition') }
            if (empty.account.length || empty.qos.length || empty.partition.length) {
              const site = await siteDefaults(cluster, wfName)
              for (const k of ['account', 'qos', 'partition'] as const) {
                if (!site[k]) continue
                for (const r of empty[k]) { setPath(merged, r.path, site[k]); filled.push(`${k} ${site[k]}`) }
              }
              if (filled.length) fillNote = `\nFilled from your run ${site.from} on ${cluster.replace(/^pw:\/\/[^/]+\//, '')}: ${[...new Set(filled)].join(', ')}.`
            }
          }
          if (moved.length) fillNote += `\nPlaced inputs: ${moved.join('; ')}.`
          if (moved.length || filled.length) {
            inputs = merged
            const i = cliArgs.indexOf('-i')
            if (i >= 0) cliArgs[i + 1] = JSON.stringify(inputs); else cliArgs.push('-i', JSON.stringify(inputs))
          }
        } catch { /* the submission will say what is missing */ }
        // A workflow with saved configurations is launched from one of them
        // or for a named system. A launch that names neither, and gives the
        // workflow's compute-clusters input no value, runs against whatever
        // the workflow defaults to and can fail minutes later in a step that
        // reads the system's details (seen: a script built from an empty
        // resource field). Ask for the choice before anything is submitted.
        if (!args.resource && !args.config) {
          try {
            const doc = await wfDoc(wfName)
            const configs = (doc?.configurations ?? []).map((c: any) => String(c.name ?? c.id ?? '')).filter(Boolean)
            const slots = declaredInputs(doc).filter(r => r.type === 'compute-clusters').map(r => r.path)
            const empty = slots.filter(p => { const v = pathGet(inputs, p); return v == null || v === '' || (typeof v === 'object' && !Object.keys(v as object).length) })
            if (configs.length && empty.length) {
              return {
                result: `This launch names no saved configuration and no system, so ${empty.join(', ')} would be left to the workflow's default. Launch again with config set to one of: ${configs.slice(0, 12).join(', ')}; or with resource set to a system name. Nothing was submitted.`,
                summary: 'needs a configuration or a system',
              }
            }
          } catch { /* the submission will say what is missing */ }
        }
        // A scheduler submission with no partition fails at sbatch on any
        // system without a default one. Fill it from the platform's view
        // of the system, after the configuration merge so a configured
        // partition always wins, and say which one was chosen.
        let partitionNote = ''
        if (args.resource && inputs.scheduler !== false) {
          try {
            const doc = await wfDoc(wfName)
            const slots = declaredInputs(doc).filter(r => r.type === 'slurm-partitions').map(r => r.path)
            const empty = slots.filter(p => !pathGet(inputs, p))
            if (empty.length) {
              const chosen = await defaultPartition(String(args.resource))
              if (chosen) {
                for (const p of empty) setPath(inputs, p, chosen.name)
                const i = cliArgs.indexOf('-i')
                if (i >= 0) cliArgs[i + 1] = JSON.stringify(inputs); else cliArgs.push('-i', JSON.stringify(inputs))
                partitionNote = `\nPartition ${chosen.name} was chosen for ${args.resource} (${chosen.why}); name one in inputs to override.`
              }
            }
          } catch { /* the submission will say what is missing */ }
        }
        cliArgs.push(wfName, '-o', 'json')
        let out: string
        let wsStarted = false
        try {
          const launched = await withWorkspace({ cli: pwCli, retryEveryMs: Number(process.env.STUDIO_WORKSPACE_RETRY_MS) || undefined }, () => pwCli(cliArgs, 180_000))
          out = launched.value
          wsStarted = launched.started
        } catch (e) {
          // The builtin site configurations carry a partition, QoS and
          // walltime but no account, because an account is per user. That
          // failure is the common one here and it has a specific remedy,
          // so name it instead of returning the raw validation line.
          const msg = String((e as Error).message ?? e)
          if (/missing required field/i.test(msg)) {
            const missing = /missing required fields?:\s*([^;]+)/i.exec(msg)?.[1]?.trim() ?? msg.split(':').pop()?.trim() ?? 'a required field'
            let known = ''
            try {
              const doc = await wfDoc(wfName)
              const accts = [...new Set((doc?.configurations ?? [])
                .map((c: any) => c?.inputs?.cluster?.slurm?.account)
                .filter(Boolean))]
              if (accts.length) known = ` Configurations on this workflow use account ${accts.join(' or ')}; reuse one if it applies to this system.`
            } catch { /* the plain message still helps */ }
            return {
              result: `The submission was rejected for a missing value: ${missing}.${known}`
                + ' No earlier completed run of yours on this system carried it either, so ask the user for that value (for example the project account to charge) and launch again with it in inputs.',
              summary: 'missing required input',
            }
          }
          throw e
        }
        const trimmed = out.trim()
        let where = ''
        let launched = ''
        try {
          const r = jsonFromCli<any>(trimmed)
          const run = r?.run ?? r
          if (run?.slug || run?.id) where = dryRun
            ? '\nThe inputs are valid; nothing ran. To launch it, call run_workflow again with the same arguments and dry_run false.'
            : `\nRun ${run.slug ?? run.id}. Follow it with watch_run.`
          if (!dryRun && (run?.slug || run?.id)) launched = String(run.slug ?? run.id)
          // A real launch is registered so it is followed across a Studio
          // restart and its end is reported into this conversation.
          if (!dryRun && (run?.slug || run?.id)) {
            const store = toolContext.getStore()
            recordRun({ slug: String(run.slug ?? run.id), workflow: wfName, resource: args.resource ? String(args.resource) : null, conversationId: store?.conversationId ?? null, owner: store?.userId ?? null })
          }
        } catch { /* text output is fine */ }
        const wsNote = wsStarted ? '\n(The platform user workspace was not running; it was started and the launch retried.)' : ''
        return {
          result: (trimmed.slice(0, TOOL_OUTPUT_CAP) || (dryRun ? 'Validation passed.' : 'Run submitted.')) + where + partitionNote + fillNote + wsNote,
          // The run's id in the summary is what the chat's run pane follows.
          summary: dryRun ? 'dry run ok' : launched ? `run submitted: ${launched}` : 'run submitted',
        }
      }
      case 'watch_run': {
        const wait = Math.max(0, Math.min(Number(args.wait ?? 45) || 45, 120))
        let id = String(args.run ?? '').replace(/[^A-Za-z0-9_.:/-]/g, '')
        if (!id) {
          const listed = jsonFromCli<any>(await pwCli(['workflows', 'runs', 'list', '-o', 'json']))
          const runs = (Array.isArray(listed) ? listed : listed?.runs ?? []) as any[]
          if (!runs.length) return { result: 'No workflow runs on this account yet.', summary: 'none' }
          id = String(runs[0].slug ?? runs[0].id)
        }
        // The view is addressed by slug; an id is what a submission hands
        // back, so accept either and translate when the first lookup fails.
        const view = async (key: string): Promise<any> =>
          jsonFromCli<any>(await pwCli(['workflows', 'runs', 'view', key, '-o', 'json'], 60_000))
        let doc: any
        try {
          doc = await view(id)
        } catch {
          const listed = jsonFromCli<any>(await pwCli(['workflows', 'runs', 'list', '-o', 'json']))
          const runs = (Array.isArray(listed) ? listed : listed?.runs ?? []) as any[]
          const hit = runs.find(r => r.id === id || r.slug === id)
          if (!hit) return { result: `No run named ${id}. List them with workflow_runs.`, summary: 'not found' }
          id = String(hit.slug ?? hit.id)
          doc = await view(id)
        }
        const stamp = (d: any): string => `${d?.status}|${Object.entries(d?.executedJobs ?? {})
          .map(([k, v]: [string, any]) => `${k}:${v?.status}`).join(',')}`
        const TERMINAL = new Set(['completed', 'error', 'failed', 'canceled', 'cancelled'])
        const started = Date.now()
        let before = stamp(doc)
        // Poll rather than sleep the full wait: the point is to return the
        // moment something changes, so a caller reporting progress in chat
        // is not a fixed interval behind the run.
        while (wait > 0 && !TERMINAL.has(String(doc?.status)) && Date.now() - started < wait * 1000) {
          await new Promise(r => setTimeout(r, 5000))
          try {
            const next = await view(id)
            doc = next
            if (stamp(next) !== before) { before = stamp(next); break }
          } catch { break }
        }
        const jobs = Object.entries(doc?.executedJobs ?? {}).map(([k, v]: [string, any]) => {
          // Which step is executing only means something while the job is
          // live; on a skipped or finished job it names a step that never ran.
          const live = /^(running|in_progress|active|started)$/i.test(String(v?.status))
          const step = live ? (v?.steps ?? []).find((s: any) => s?.status && s.status !== 'completed') : null
          // A job the run has not reached yet carries no status at all, and
          // "undefined" reads as a fault rather than as its turn not coming.
          const state = v?.status ? String(v.status) : 'not started'
          return `  ${k}: ${state}${v?.ssh?.remoteHost ? ` on ${v.ssh.remoteHost}` : ''}${step?.name ? ` (at "${step.name}")` : ''}`
        })
        const svc = (doc?.inputs as any)?.service ?? {}
        const parts = [`Run ${doc?.slug ?? id} of ${doc?.workflowName}: ${doc?.status}`, jobs.join('\n')]
        if (svc.endpoint_name) {
          const live = !TERMINAL.has(String(doc?.status))
          parts.push(`Endpoint "${svc.endpoint_name}"${svc.models ? ` serving ${svc.models}` : ''}: `
            + (live
              ? 'appears in the platform model catalog and session list once wait_for_endpoint completes.'
              : `not serving, the run is ${doc?.status}.`))
        }
        if (TERMINAL.has(String(doc?.status)) && String(doc?.status) !== 'completed') {
          parts.push('Use workflow_run_detail for the errors and log tail.')
        } else {
          parts.push(await runSessionsNote(String(doc?.slug ?? id)))
        }
        return { result: parts.filter(Boolean).join('\n').slice(0, TOOL_OUTPUT_CAP), summary: `${doc?.slug ?? id}: ${doc?.status}` }
      }
      case 'agent_sites': {
        const A = await import('../agentSites.js')
        const key = A.agentKey(toolContext.getStore()?.userKey)
        const sites = await A.listSites(key)
        const list = sites.map(x => `${x.name}${x.kind === 'local' ? ' (this Studio\'s host)' : x.type ? ` (${x.type})` : ''}`).join('\n') || 'No sites: the user has no active clusters.'
        return { result: list.slice(0, TOOL_OUTPUT_CAP), summary: `${sites.length} site${sites.length === 1 ? '' : 's'}` }
      }
      case 'agent_sessions': {
        const A = await import('../agentSites.js')
        const rows = await A.agentSessions(String(args.site ?? ''), A.agentKey(toolContext.getStore()?.userKey))
        const lines = rows.map(r => `${r.id}  ${r.status ?? ''}  ${r.name ?? ''}  ${r.workspace ?? ''}  ${r.model ?? ''}`.trim())
        return { result: (lines.join('\n') || 'No sessions on that site.').slice(0, TOOL_OUTPUT_CAP), summary: `${rows.length} session${rows.length === 1 ? '' : 's'}` }
      }
      case 'start_agent': {
        const A = await import('../agentSites.js')
        const model = args.model ? String(args.model) : (ctx?.model && /^[^\s:]+:[^\s]+\/[^\s]+$/.test(ctx.model) ? ctx.model : null)
        const r = await A.startAgent({
          site: String(args.site ?? ''), key: A.agentKey(toolContext.getStore()?.userKey),
          objective: String(args.objective ?? ''), goal: args.goal ? String(args.goal) : null,
          maxTurns: Number(args.max_turns) || undefined, workspace: args.workspace ? String(args.workspace) : null,
          model, permissionMode: args.permission_mode ? String(args.permission_mode) : null,
        })
        return {
          result: `Started pw code session ${r.session} on ${r.site} (${r.host}), workspace ${r.workspace}, mode ${r.mode}${r.goal ? ', with a goal it works toward until met or bounded' : ''}. Follow it with agent_status; it can also be opened in a terminal there with pw code attach ${r.site}/${r.session}.`,
          summary: `agent started on ${r.site}`,
        }
      }
      case 'agent_status': {
        const A = await import('../agentSites.js')
        const st = await A.agentStatus(String(args.site ?? ''), A.agentKey(toolContext.getStore()?.userKey), String(args.session ?? ''), Number(args.lines) || 12)
        const goal = st.goal ? `goal: ${st.goal.active ? (st.goal.paused ? 'paused' : st.goal.checking ? 'checking' : 'active') : 'not active'}` : 'goal: none'
        const check = st.lastCheck ? `last check: turn ${st.lastCheck.turns ?? '?'}, ${st.lastCheck.outcome || 'not met yet'}${st.lastCheck.reason ? `: ${st.lastCheck.reason}` : ''}` : ''
        const asks = st.approvals.length ? `waiting for approval:\n${st.approvals.map(a => `  ${a.id}: ${a.text}`).join('\n')}` : ''
        return {
          result: [`${st.session} on ${st.site}: ${st.status}, workspace ${st.workspace}, model ${st.model}`, goal, check, asks, 'recent:', ...st.recent].filter(Boolean).join('\n').slice(0, TOOL_OUTPUT_CAP),
          summary: `${st.status}${st.approvals.length ? ', needs approval' : ''}`,
        }
      }
      case 'agent_steer': {
        const A = await import('../agentSites.js')
        const r = await A.agentSteer(String(args.site ?? ''), A.agentKey(toolContext.getStore()?.userKey), String(args.session ?? ''), String(args.text ?? ''), args.mode === 'message' ? 'message' : 'direction')
        return { result: 'delivered' in r ? 'Delivered to the working turn.' : r.asMessage ? 'No turn was working; sent as the next message.' : 'Queued as the next turn.', summary: 'steered' }
      }
      case 'agent_goal': {
        const A = await import('../agentSites.js')
        const r = await A.agentGoal(String(args.site ?? ''), A.agentKey(toolContext.getStore()?.userKey), String(args.session ?? ''), String(args.action ?? ''), args.condition ? String(args.condition) : null, Number(args.max_turns) || undefined)
        const st = r?.status
        return { result: `${(r?.output ?? '').trim() || 'Done.'}${st ? `\n(goal ${st.active ? (st.paused ? 'paused' : 'active') : 'not active'})` : ''}`.slice(0, TOOL_OUTPUT_CAP), summary: `goal ${String(args.action ?? '')}` }
      }
      case 'agent_approve': {
        const A = await import('../agentSites.js')
        await A.agentApprove(String(args.site ?? ''), A.agentKey(toolContext.getStore()?.userKey), String(args.session ?? ''), String(args.approval ?? ''), args.allow === true, args.message ? String(args.message) : undefined)
        return { result: args.allow === true ? 'Approved.' : 'Denied.', summary: args.allow === true ? 'approved' : 'denied' }
      }
      case 'agent_stop': {
        const A = await import('../agentSites.js')
        await A.agentStop(String(args.site ?? ''), A.agentKey(toolContext.getStore()?.userKey), String(args.session ?? ''))
        return { result: 'Interrupted. A goal stays set until paused or cleared with agent_goal.', summary: 'interrupted' }
      }
      case 'list_sessions': {
        const key = toolContext.getStore()?.userKey || gatewayKey()
        if (!key) return { result: 'No platform credential: the user can add their ACTIVATE API key under Settings, Model access.', summary: 'no credential' }
        const { listSessions, sessionEmbed, sessionOfRun } = await import('../sessions.js')
        const run = args.run ? String(args.run) : ''
        const match = args.match ? String(args.match).trim().toLowerCase() : ''
        // Models write "modo|dettrain|00006" or "modo dettrain": any word matches.
        const words = match.split(/[|,\s]+/).filter(Boolean)
        // A session a job registers for itself (a study viewer) has no run
        // recorded; it is the run's by name, as the session cards match it.
        const rows = (await listSessions(key))
          .filter(x => (!run || sessionOfRun(x, run)) && (args.all === true || x.status === 'running'))
          .filter(x => !words.length || words.some(w => [x.name, x.run?.slug, x.run?.workflow].some(v => String(v ?? '').toLowerCase().includes(w))))
        if (!rows.length) return { result: run ? `Run ${run} has no ${args.all === true ? '' : 'running '}session.` : match ? `No ${args.all === true ? '' : 'running '}session matches "${match}".` : 'No running sessions.', summary: 'none' }
        const lines = rows.map(x => [
          `${x.name} (${x.type || 'session'}, ${x.status}${x.user ? `, owner ${x.user}` : ''}${x.resource ? `, on ${x.resource}` : ''}${x.run ? `, opened by run ${x.run.slug} of ${x.run.workflow}` : run ? `, the session of run ${run}` : ''})`,
          x.status === 'running' ? sessionEmbed(x) : '',
        ].filter(Boolean).join('\n'))
        return { result: lines.join('\n\n').slice(0, TOOL_OUTPUT_CAP), summary: `${rows.length} session${rows.length === 1 ? '' : 's'}` }
      }
      case 'workflow_runs': {
        const limit = Math.min(Number(args.limit) || 15, 50)
        const out = await pwCli(['workflows', 'runs', 'list', '-o', 'json']).catch(() => pwCli(['workflows', 'runs', 'list']))
        let result = out.trim()
        try {
          const runs = (JSON.parse(out) as any[]).slice(0, limit)
          result = JSON.stringify(runs, null, 1)
        } catch { /* plain text fallback */ }
        return { result: result.slice(0, TOOL_OUTPUT_CAP), summary: 'runs listed' }
      }
      case 'list_libraries': {
        const { listLibraries } = await import('../libraries.js')
        const { meaningSearched, wordsSearched } = await import('../libraryScope.js')
        const libs = listLibraries(undefined, toolContext.getStore()?.userId ?? null)
        // What a search there reads, as searchScope decides it.
        const result = libs.map(l => `${l.id}: ${l.label}${l.primary ? ' (the knowledge base, read and write)' : l.site ? ` (your library on ${l.site}, read only)` : ' (read only)'}; search: names${wordsSearched(l) ? ', full text' : ''}${meaningSearched(l) ? ', semantic' : ''}`).join('\n')
        return { result: result || 'No libraries.', summary: `${libs.length} librar${libs.length === 1 ? 'y' : 'ies'}` }
      }
      case 'query_corpus': {
        const { queryScope } = await import('../query.js')
        const r = await queryScope({
          canned: String(args.canned ?? ''),
          n: Math.min(Number(args.n) || 25, 100),
          days: Math.min(Number(args.days) || 7, 3650),
          subtree: args.subtree ? String(args.subtree) : undefined,
          library: scopeParam(args.library) ?? undefined,
        }, toolContext.getStore()?.userId ?? null)
        const lines = [r.columns.join(' | '), ...r.rows.map(row => row.join(' | '))]
        return { result: lines.join('\n').slice(0, TOOL_OUTPUT_CAP), summary: `${r.rows.length} rows in ${r.elapsedMs} ms` }
      }
      case 'suggest_labels': {
        const { suggestLabels } = await import('../labeling.js')
        const { effectiveSettings } = await import('../settings.js')
        // The model already answering this conversation reads the files
        // too; the configured default is only a fallback for callers that
        // have no conversation, such as the Library button.
        const model = ctx?.model || effectiveSettings().ragDefaultModel
        if (!model) {
          return {
            result: 'No model is available for labelling on this deployment.',
            summary: 'no labelling model',
          }
        }
        const out = await suggestLabels({
          dir: String(args.dir ?? ''),
          limit: Number(args.limit) || 40,
          includeLabelled: !!args.include_labelled,
          model,
          key: ctx?.userKey ?? null,
        })
        if (!out.proposals.length) {
          return { result: `Looked at ${out.considered} files and had nothing to propose.`, summary: 'no proposals' }
        }
        const lines = out.proposals.map(p2 => `${p2.path}: [${p2.labels.join(', ')}]${p2.why ? ` (${p2.why})` : ''}`)
        const fresh = out.newLabels.length ? `\nNew labels proposed: ${out.newLabels.join(', ')}` : ''
        return {
          result: `Proposals for ${out.proposals.length} of ${out.considered} unlabelled files. Nothing has been applied; use apply_labels once the user agrees.${fresh}\n${lines.join('\n')}`,
          summary: `${out.proposals.length} label proposals`,
        }
      }
      case 'write_kb_file': {
        const { resolveKb, KbError } = await import('../kb.js')
        const { EXCLUDE_DIRS } = await import('../config.js')
        const fsp = await import('node:fs/promises')
        const pathMod = await import('node:path')
        const rel = String(args.path ?? '').replace(/^\/+|\/+$/g, '')
        const content = String(args.content ?? '')
        if (!rel || !content) return { result: 'path and content are required', summary: 'error' }
        if (content.length > 2 * 1024 * 1024) return { result: 'Content over 2 MB; write it in parts or as multiple files.', summary: 'too large' }
        for (const part of rel.split('/')) {
          if (EXCLUDE_DIRS.has(part) || part.startsWith('.')) return { result: `Not writable: ${part} is excluded.`, summary: 'refused' }
        }
        let abs: string
        try { abs = resolveKb(rel) } catch (e) { return { result: String((e as Error).message ?? e), summary: 'refused' } }
        const exists = await fsp.stat(abs).then(() => true, () => false)
        if (exists && args.overwrite !== true) {
          return { result: `${rel} already exists. Pass overwrite=true to replace it, or choose another name.`, summary: 'exists' }
        }
        await fsp.mkdir(pathMod.dirname(abs), { recursive: true })
        await fsp.writeFile(abs, content)
        const { reindexForFile } = await import('../indexing.js')
        const { ms } = await reindexForFile(rel).catch(() => ({ ms: 0 }))
        // The affordance arrives exactly when it is needed: a written model
        // or page comes back with the ready-made embed markdown, so the
        // assistant shows the built-in viewer instead of building its own.
        const ext = pathMod.extname(rel).toLowerCase()
        let show = 'show_in_viewer can display it.'
        if (['.stl', '.step', '.stp', '.obj', '.glb', '.gltf'].includes(ext)) {
          show = `Show the interactive 3D model inline in your reply with this markdown, then its link:\n![${rel.split('/').pop()}](/?embed=model&path=${encodeURIComponent(rel)})\n[${rel}](#open=file:${rel.replace(/ /g, '%20')})\nIterate by rewriting the file with overwrite=true; the embed always renders the current version.`
        } else if (['.html', '.htm'].includes(ext)) {
          show = `Show the page inline, sandboxed, with this markdown, then its link:\n![${rel.split('/').pop()}](/?embed=html&path=${encodeURIComponent(rel)})\n[${rel}](#open=file:${rel.replace(/ /g, '%20')})\nThe sandbox allows inline scripts and styles only, no network requests, so keep the page self-contained.`
        }
        return {
          result: `Wrote ${rel} (${content.length} bytes)${exists ? ', replacing the previous version' : ''} and re-indexed in ${ms} ms. ${show}`,
          summary: `wrote ${rel}`,
        }
      }
      case 'apply_labels': {
        const { applyLabelsIn } = await import('../tags.js')
        const paths = String(args.paths ?? '').split(',').map((x: string) => x.trim()).filter(Boolean)
        const add = String(args.add ?? '').split(',').map((x: string) => x.trim()).filter(Boolean)
        const remove = String(args.remove ?? '').split(',').map((x: string) => x.trim()).filter(Boolean)
        // The paths' own library: a label on a path of another library
        // applied to the main one would land on a different file, or none.
        // With All libraries selected and none named, the main library, as before.
        const named = String(args.library ?? '').trim()
        const scoped = toolContext.getStore()?.library ?? null
        const lib = namedLibrary(named || (String(scoped ?? '').toLowerCase() === 'all' ? 'kb' : scoped))
        const { updated, stored } = await applyLabelsIn(lib, paths.map(p2 => p2.replace(/^\/+|\/+$/g, '')), add, remove)
        const result = Object.entries(updated).map(([p2, t]) => `${p2}: [${t.join(', ')}]`).join('\n')
        const where = stored === 'files' ? 'on the files, and re-indexed' : `kept by the Studio for ${lib.label}`
        return { result: `Labels updated (${where}):\n${result}`, summary: `${paths.length} paths labeled` }
      }
      case 'get_labels': {
        const { tagMaps } = await import('../tags.js')
        const maps = await tagMaps()
        const counts = new Map<string, number>()
        for (const tags of [...maps.dirTags.values(), ...maps.fileTags.values()]) {
          for (const t of tags) counts.set(t, (counts.get(t) ?? 0) + 1)
        }
        const result = [...counts.entries()].map(([t, c]) => `${t}: ${c}`).join('\n') || 'No labels in use yet.'
        return { result, summary: `${counts.size} labels` }
      }
      case 'studio_docs': {
        const which = String(args.doc ?? 'help').toLowerCase()
        const file = STUDIO_DOCS[which] ?? 'HELP.md'
        let md = await fs.readFile(path.join(PROJECT_ROOT, 'docs', file), 'utf8')
        const eff = effectiveSettings()
        md = md.replaceAll('{appName}', eff.appName).replaceAll('{kbLabel}', eff.kbLabel)
        return { result: md.slice(0, TOOL_OUTPUT_CAP), summary: `${file} (${md.length} chars)` }
      }
      case 'show_in_viewer': {
        const kind = args.kind === 'workflow_dag' ? 'workflow_dag' : 'file'
        let target = String(args.target ?? '')
        if (kind === 'file') {
          const fc = await readFileContent(target).catch(() => null)
          if (!fc) {
            const entries = await listDir(target).catch(() => null)
            if (!entries) return { result: `Not found in the knowledge base: ${target}`, summary: 'not found' }
          }
        } else {
          target = target.replace(/[^A-Za-z0-9_./-]/g, '')
          await pwCli(['workflows', 'get', target])
        }
        const href = `#open=${kind}:${encodeURIComponent(target)}`
        const label = kind === 'file'
          ? `Open ${target.split('/').pop()} in the Library`
          : `Open the ${target} DAG in the Library`
        // Images and page-rendered documents can be SHOWN inline in the chat,
        // not just linked; interactive DAG and 3D viewers embed as windows
        // (the chat renders /?embed= image sources as same-origin iframes).
        const suffix = (target.match(/\.[a-z0-9]+$/i)?.[0] ?? '').toLowerCase()
        const rawUrl = `/api/kb/raw?path=${encodeURIComponent(target)}`
        if (kind === 'workflow_dag') {
          return {
            result: `Show the interactive DAG inline in your reply with this markdown, then the link:\n![${target} DAG](/?embed=dag&workflow=${encodeURIComponent(target)})\n[${label}](${href})`,
            summary: `inline DAG + link for ${target}`,
          }
        }
        if (kind === 'file' && ['.stl', '.step', '.stp'].includes(suffix)) {
          return {
            result: `Show the interactive 3D model inline in your reply with this markdown, then the link:\n![${target.split('/').pop()}](/?embed=model&path=${encodeURIComponent(target)})\n[${label}](${href})`,
            summary: `inline 3D viewer + link for ${target}`,
          }
        }
        if (kind === 'file' && ['.png', '.jpg', '.jpeg', '.gif', '.webp', '.svg'].includes(suffix)) {
          return {
            result: `This is an image; show it inline in your reply with this markdown, then the link:\n![${target.split('/').pop()}](${rawUrl})\n[${label}](${href})`,
            summary: `inline image + link for ${target}`,
          }
        }
        if (kind === 'file' && ['.pdf', '.docx', '.pptx', '.xlsx', '.doc', '.ppt', '.xls', '.odt', '.odp', '.ods'].includes(suffix)) {
          return {
            result: `This document renders as page images; you can show its first page inline with this markdown, then the link:\n![${target.split('/').pop()} page 1](/api/kb/pdf-page?path=${encodeURIComponent(target)}&page=1)\n[${label}](${href})`,
            summary: `inline page + link for ${target}`,
          }
        }
        return {
          result: `Link ready. Include this markdown link verbatim in your reply so the user can open it (${kind === 'file' ? 'the Library viewer opens the file and reveals it in its directory' : 'the Library viewer renders the workflow DAG'}): [${label}](${href})`,
          summary: `link for ${target}`,
        }
      }
      case 'workflow_run_detail': {
        const id = String(args.run ?? '').replace(/[^A-Za-z0-9_.:/-]/g, '')
        const view = await pwCli(['workflows', 'runs', 'view', id, '-o', 'json']).catch(() =>
          pwCli(['workflows', 'runs', 'view', id]))
        const errors = await pwCli(['workflows', 'runs', 'errors', id]).catch(() => '')
        const logs = await pwCli(['workflows', 'runs', 'logs', id]).catch(() => '')
        const { text, status } = summarizeRunDetail(view, errors, logs)
        return { result: text, summary: `${id}: ${status}` }
      }
      case 'list_github_workflows': {
        const e = parseWorkflowEntry(String(args.repo ?? '').trim())
        if (e?.kind !== 'github') return { result: 'repo must be github.com/<owner>/<repo>[/path][@ref].', summary: 'error' }
        const list = await browseGithub(e)
        const text = JSON.stringify(list.map(w => ({ name: w.entry, title: w.title, summary: w.description })), null, 1)
        return { result: text.length > TOOL_OUTPUT_CAP ? text.slice(0, TOOL_OUTPUT_CAP) : text, summary: `${list.length} workflows in ${e.owner}/${e.repo}` }
      }
      case 'get_workflow': {
        const wf = await wfDoc(String(args.name ?? ''))
        const jobs = wf.yaml?.jobs ?? {}
        const edges: string[] = []
        for (const [job, def] of Object.entries<any>(jobs)) {
          for (const dep of def?.needs ?? []) edges.push(`${dep} -> ${job}`)
        }
        const dag = { name: wf.name, displayName: wf.displayName, jobs: Object.keys(jobs), edges }
        const permissions = wf.permissions?.length ? { permissions: wf.permissions, note: 'Running this workflow grants its repository these account variables; ask the user before passing trust to run_workflow.' } : {}
        const result = JSON.stringify({ dag, ...permissions, yaml: wf.yaml }, null, 1)
        return {
          result: result.length > TOOL_OUTPUT_CAP ? JSON.stringify({ dag }, null, 1) : result,
          summary: `${dag.jobs.length} jobs, ${edges.length} edges`,
        }
      }
      case 'list_clusters': {
        const out = await pwCli(['cluster', 'ls', '-o', 'json'])
        let rows: any[] = []
        try { rows = jsonFromCli<any[]>(out) } catch { return { result: out.slice(0, TOOL_OUTPUT_CAP), summary: 'clusters' } }
        // schedulerType decides whether a job is described with #SBATCH or
        // #PBS, so a listing without it cannot be acted on.
        const slim = rows.map(c => ({
          name: c.name,
          displayName: c.displayName || undefined,
          status: c.status,
          scheduler: c.schedulerType || undefined,
          activeNodes: c.activeNodes,
          type: c.type,
          connection: c.connectionString || undefined,
        }))
        return { result: JSON.stringify(slim, null, 1), summary: `${slim.length} clusters` }
      }
      case 'hpc_status': {
        const { effectiveSettings } = await import('../settings.js')
        const eff2 = effectiveSettings()
        if (args.launch) return { result: 'hpc_status only reads, so nothing was launched.', summary: 'not launched' }
        const base = eff2.hpcStatusUrl || await discoverStatusMonitor()
        if (!base) {
          return { result: `No Status Monitor is configured on this deployment, and no running session on this account answers as one. Set the Status Monitor URL in Settings (or HPC_STATUS_URL).`, summary: 'not configured' }
        }
        const view = String(args.view ?? 'summary')
        const cluster = String(args.cluster ?? '').replace(/[^\w.-]/g, '')
        const paths: Record<string, string> = {
          summary: '/api/fleet/summary',
          fleet: '/api/fleet',
          queues: cluster ? `/api/cluster-usage/${cluster}` : '/api/cluster-usage',
          placement: '/api/placement',
          insights: '/api/insights',
          storage: '/api/storage',
          events: '/api/events',
        }
        const path2 = paths[view]
        if (!path2) return { result: `Unknown view: ${view}. Views: ${Object.keys(paths).join(', ')}`, summary: 'bad view' }
        try {
          const res = await fetch(`${base}${path2}`, { headers: platformAuth(), signal: AbortSignal.timeout(30_000) })
          if (!res.ok) return { result: `Status Monitor returned ${res.status} for ${path2}.`, summary: `http ${res.status}` }
          const text = await res.text()
          return { result: text.slice(0, TOOL_OUTPUT_CAP), summary: `${view}${cluster ? `:${cluster}` : ''}` }
        } catch (e) {
          return { result: `Status Monitor unreachable at ${base}: ${String((e as Error).message ?? e).slice(0, 120)}`, summary: 'unreachable' }
        }
      }
      case 'cluster_command': {
        const cluster = String(args.cluster ?? '').replace(/[^\w.\/:@-]/g, '')
        const command = String(args.command ?? '')
        if (!cluster || !command) return { result: 'cluster and command are required', summary: 'error' }
        // Refuse rather than truncate: a command cut mid-token is a
        // different command, and the failure it produces points nowhere.
        if (command.length > 8000) {
          return { result: 'Command too long (over 8000 characters). For writing files into the knowledge base, use write_kb_file instead of shell redirection.', summary: 'command too long' }
        }
        const out = await pwCli(['ssh', cluster, command], 90_000)
        return {
          result: (out.trim() || '(no output)').slice(0, TOOL_OUTPUT_CAP),
          summary: `${cluster}: ${command.slice(0, 40)}`,
        }
      }
      case 'use_skill': {
        const skillName = String(args.name ?? '')
        const body = skillBody(skillName)
        if (body == null) return { result: `No such skill: ${skillName}`, summary: 'error' }
        return {
          result: `Skill ${skillName} loaded. Follow these instructions for the current request:\n\n${body.slice(0, TOOL_OUTPUT_CAP)}`,
          summary: `skill ${skillName}`,
        }
      }
      case 'delegate': {
        const { createTask, taskSummary } = await import('../tasks.js')
        const agents = Array.isArray(args.subtasks) ? args.subtasks : []
        if (!args.objective || !agents.length) return { result: 'objective and subtasks are required', summary: 'error' }
        const model = String(ctx?.model ?? '')
        if (!model) return { result: 'No model in context to run agents with.', summary: 'error' }
        const eff = effectiveSettings()
        if (!eff.delegationEnabled) {
          return { result: 'Delegation is disabled for this deployment; do the work yourself in this conversation.', summary: 'disabled' }
        }
        if (agents.length > eff.delegationMaxAgents) {
          return { result: `Too many subtasks: this deployment allows ${eff.delegationMaxAgents}. Combine them into fewer, larger strands.`, summary: 'over ceiling' }
        }
        try {
          const execution = args.execution === 'campaign' ? 'campaign' as const : 'local' as const
          const resource = execution === 'campaign' && args.resource
            ? await resolveResource(String(args.resource)) : null
          const m = createTask({
            objective: String(args.objective), model,
            agents: agents.map((a: { persona?: string; objective: string }) => ({ persona: a.persona, objective: a.objective })),
            maxAgents: eff.delegationMaxAgents,
            maxDepth: eff.delegationMaxDepth,
            execution, resource,
            runtime: args.runtime === 'runner' ? 'runner' : args.runtime === 'session' ? 'session' : undefined,
          })
          const sum = taskSummary(m)
          return {
            result: `Task ${sum.id} started with ${sum.agents.length} subtasks (ceiling ${sum.maxAgents}, depth ${sum.maxDepth}${sum.execution === 'campaign' ? `; campaign on ${sum.resource}, agents run as platform workflow runs and survive restarts` : ''}). Results land under tasks/${sum.id}/ in the knowledge base. In your reply, give the user this link to watch the agents live: [View agents working](#view=agents:${sum.id}). Poll with task_status; do not wait idly, tell the user it is running.`,
            summary: `task ${sum.id}`,
          }
        } catch (e) {
          return { result: `Could not delegate: ${String((e as Error).message)}`, summary: 'error' }
        }
      }
      case 'task_status': {
        const { getTask, listTasks, taskSummary } = await import('../tasks.js')
        const mid = String(args.id ?? '')
        if (!mid) {
          const all = listTasks()
          return { result: all.length ? JSON.stringify(all, null, 1) : 'No delegated tasks.', summary: `${all.length} tasks` }
        }
        const m = getTask(mid)
        if (!m) return { result: `No such task: ${mid}`, summary: 'error' }
        const sum = taskSummary(m)
        const tail = m.board.slice(-15).map(b => `[${b.topic}] ${b.from}: ${b.body.slice(0, 200)}`).join('\n')
        return {
          result: `${JSON.stringify({ ...sum, agents: sum.agents.map(a => ({ name: a.name, status: a.state, depth: a.depth, parent: a.parent, note: a.note, result: a.resultPath })) }, null, 1)}\n\nRecent board:\n${tail}`,
          summary: `task ${mid}: ${sum.state}`,
        }
      }
      case 'list_storage': {
        const key = toolContext.getStore()?.userKey || gatewayKey()
        if (!key) return { result: 'No platform credential: the user can add their ACTIVATE API key under Settings, Model access.', summary: 'no credential' }
        const prepared = prepareArgs(name, args, null)
        if ('problem' in prepared) return { result: prepared.problem, summary: 'invalid arguments' }
        const out = await runPlatformTool(name, prepared.args, key)
        let count: number | null = null
        try { const v = JSON.parse(out.result); if (Array.isArray(v)) count = v.length } catch { /* truncated or an error */ }
        return { result: out.result, summary: out.failed ? 'failed' : count === null ? 'storage listed' : `${count} storage item${count === 1 ? '' : 's'}` }
      }
      // These change something on the platform. The chat route holds each
      // call until the person who asked approves it and runs it from the
      // hold (approvals.ts); a call that reaches this point came from
      // somewhere no one can approve it, so it does not run.
      case 'start_cluster':
      case 'resume_cluster':
      case 'stop_cluster':
      case 'destroy_cluster':
      case 'cancel_workflow_run':
        return { result: `${name} changes something on the platform and runs only after the user approves the call in the Studio chat. Nothing ran.`, summary: 'needs the user\'s approval' }
      default: {
        if (isRemoteTool(name)) {
          const out = await callRemoteTool(name, args)
          return { result: (out.trim() || '(no output)').slice(0, TOOL_OUTPUT_CAP), summary: name }
        }
        const custom = allCustomTools().find(t => t.name === name)
        if (custom) {
          const extra = String(args.args ?? '').slice(0, 400)
          const out = await new Promise<string>((resolve, reject) => {
            execFile('bash', ['-lc', `${custom.command} "$@"`, custom.name, ...splitToolArgs(extra)],
              { timeout: 90_000, maxBuffer: 8 * 1024 * 1024 },
              (err, so, se) => (err ? reject(new Error(se || err.message)) : resolve(so)))
          })
          return { result: (out.trim() || '(no output)').slice(0, TOOL_OUTPUT_CAP), summary: name }
        }
        return { result: `The tool ${name} does not exist in this environment; it may be a backend built-in that is unavailable here. Use only the tools declared for this conversation, or answer in plain text.`, summary: `no such tool ${name}` }
      }
    }
  } catch (err: any) {
    const msg = err instanceof KbError ? err.message : String(err?.message ?? err)
    return { result: `Tool error: ${msg}`, summary: 'error' }
  }
}
