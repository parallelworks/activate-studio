package foldergate

// Tools is every tool the Studio's own code runs for the assistant, pw code,
// MCP clients, an outside harness and /v1, by name, with what it does with
// the shared library. Tools reach the library by direct calls, never through
// a route, so the route table does not cover them. TestEveryToolIsInTheTable
// (internal/chat) fails for a tool missing here and for one here the Studio
// no longer has. A tool's Target is always the library its call names, or
// the chat's scope (the caller decides, and counts the shared library in
// when unsure); Shared where the tool has no choice of library.
var Tools = map[string]Entry{
	// Reading the library's files, listings, text and labels (piece 4).
	"search_kb":         {Reach: Reads, Target: Scope, Piece: 4, What: "search_kb"},
	"read_kb_file":      {Reach: Reads, Target: Scope, Piece: 4, What: "read_kb_file"},
	"read_original":     {Reach: Reads, Target: Scope, Piece: 4, What: "read_original"},
	"list_kb_dir":       {Reach: Reads, Target: Scope, Piece: 4, What: "list_kb_dir"},
	"suggest_labels":    {Reach: Reads, Target: Scope, Piece: 4, What: "suggest_labels"},
	"get_labels":        {Reach: Reads, Target: Shared, Piece: 4, What: "get_labels"},
	"show_in_viewer":    {Reach: Reads, Target: Shared, Piece: 4, What: "show_in_viewer"},
	"validate_workflow": {Reach: Reads, Target: Shared, Piece: 4, What: "validate_workflow"},
	"list_libraries":    {},
	// Query's engine (piece 8).
	"query_corpus": {Reach: Reads, Target: Scope, Piece: 8, What: "query_corpus"},
	// Changing the library's files and labels: administrators only, with
	// the Studio's account, once piece 4 has the check that what they add
	// is no more open than its folder.
	"apply_labels":         {Reach: Changes, Target: Scope, Piece: 4, What: "apply_labels"},
	"write_kb_file":        {Reach: Changes, Target: Scope, Piece: 4, What: "write_kb_file"},
	"edit_kb_file":         {Reach: Changes, Target: Scope, Piece: 4, What: "edit_kb_file"},
	"move_kb_files":        {Reach: Changes, Target: Scope, Piece: 4, What: "move_kb_files"},
	"rename_kb_file":       {Reach: Changes, Target: Scope, Piece: 4, What: "rename_kb_file"},
	"copy_kb_files":        {Reach: Changes, Target: Scope, Piece: 4, What: "copy_kb_files"},
	"delete_kb_files":      {Reach: Changes, Target: Scope, Piece: 4, What: "delete_kb_files"},
	"read_remaining_pages": {Reach: Changes, Target: Scope, Piece: 4, What: "read_remaining_pages"},
	"save_chat_to_library": {Reach: Changes, Target: Scope, Piece: 4, What: "save_chat_to_library"},
	// Transfers and agents working in the library's folders (piece 9).
	"browse_location":        {Reach: Reads, Target: Location, Piece: 9, What: "browse_location"},
	"transfer_files":         {Reach: Reads, Target: Location, Piece: 9, What: "transfer_files"},
	"transfer_locations":     {},
	"transfer_status":        {},
	"cancel_transfer":        {},
	"save_transfer_location": {},
	"delegate":               {Reach: Changes, Target: Shared, Piece: 9, What: "delegate"},
	"start_agent":            {Reach: Changes, Target: Shared, Piece: 9, What: "start_agent"},
	"agent_status":           {Reach: Reads, Target: Shared, Piece: 9, What: "agent_status"},
	// Sessions and tasks delegated before may work in the library's folders
	// as the Studio's account: their lists hold folder names, requests and
	// results, and a steer, a goal or an approval has them read on.
	"agent_sessions": {Reach: Reads, Target: Shared, Piece: 9, What: "agent_sessions"},
	"agent_steer":    {Reach: Reads, Target: Shared, Piece: 9, What: "agent_steer"},
	"agent_goal":     {Reach: Reads, Target: Shared, Piece: 9, What: "agent_goal"},
	"agent_approve":  {Reach: Reads, Target: Shared, Piece: 9, What: "agent_approve"},
	"task_status":    {Reach: Reads, Target: Shared, Piece: 9, What: "task_status"},
	// The platform, agents elsewhere and the Studio's own documents: none
	// (TestEveryToolWithoutAnEntrySaysWhy says why for each).
	"agent_sites": {}, "agent_stop": {},
	"start_agent_daemon": {}, "launch_status_monitor": {},
	"list_sessions": {}, "list_storage": {}, "run_workflow": {},
	"pw_help": {}, "list_workflows": {}, "workflow_runs": {}, "list_clusters": {},
	"cluster_command": {}, "hpc_environments": {}, "get_workflow": {},
	"workflow_configs": {}, "list_github_workflows": {}, "workflow_run_detail": {},
	"compose_workflow": {}, "serve_model": {}, "watch_run": {}, "hpc_status": {},
	"start_cluster": {}, "resume_cluster": {}, "stop_cluster": {}, "destroy_cluster": {},
	"cancel_workflow_run": {},
	"studio_docs":         {}, "use_skill": {},
}

// CustomTool is the entry of a command an administrator added in Settings:
// it runs as the Studio's account and can read anything that account can.
var CustomTool = Entry{Reach: Reads, Target: Unknown, Piece: 4, What: "a custom tool"}

// DecideTool is what the gate does with a call of the tool with entry e:
// nil lets it run. shared is whether the call is about the shared library,
// true where the caller cannot tell. With on false it is always nil.
func DecideTool(on bool, e Entry, shared, admin bool) *Refusal {
	if !on || e.Reach == None || e.Reach == Manages && e.Piece <= Built {
		return nil
	}
	if !shared && e.Target != Shared && e.Target != Unknown {
		return nil
	}
	return refusal(e, admin)
}
