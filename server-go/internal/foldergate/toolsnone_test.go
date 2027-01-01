package foldergate

import "testing"

// reachesNothing is every tool with an empty entry, and why it reaches
// nothing of the shared library: a tool added with an empty entry fails
// TestEveryToolWithoutAnEntrySaysWhy until it is thought about here.
var reachesNothing = map[string]string{
	"list_libraries":         "lists the libraries the viewer may open, by name, as GET /api/config does",
	"transfer_locations":     "lists the places transfers go, by name; a library's own folders are browsed through browse_location",
	"transfer_status":        "lists the viewer's own transfers, by the labels they wrote; one from the shared library is not started while it is closed (transfer_files)",
	"cancel_transfer":        "stops one of the viewer's own transfers by its id",
	"save_transfer_location": "keeps a place the viewer names, for transfers",
	"agent_sites":            "lists the machines agents run on, not their sessions",
	"agent_stop":             "stops a session by its id and says only that it stopped",
	"start_agent_daemon":     "starts the agents' daemon on a machine",
	"launch_status_monitor":  "starts a monitor of a workflow run on the platform",
	"list_sessions":          "lists the viewer's platform sessions (workflow apps)",
	"list_storage":           "lists the viewer's platform storage",
	"run_workflow":           "runs a platform workflow",
	"pw_help":                "the pw command's own help",
	"list_workflows":         "lists platform workflows",
	"workflow_runs":          "lists platform workflow runs",
	"list_clusters":          "lists platform clusters",
	"cluster_command":        "runs a command on a platform cluster, as the person, through the platform",
	"hpc_environments":       "lists platform environments",
	"get_workflow":           "reads a platform workflow",
	"workflow_configs":       "lists a platform workflow's configurations",
	"list_github_workflows":  "lists workflows in a public repository",
	"workflow_run_detail":    "reads a platform workflow run",
	"compose_workflow":       "writes a workflow draft into the answer",
	"serve_model":            "starts a model on the platform",
	"watch_run":              "watches a platform workflow run",
	"hpc_status":             "says how platform clusters stand",
	"start_cluster":          "starts a platform cluster",
	"resume_cluster":         "resumes a platform cluster",
	"stop_cluster":           "stops a platform cluster",
	"destroy_cluster":        "removes a platform cluster",
	"cancel_workflow_run":    "stops a platform workflow run",
	"studio_docs":            "the Studio's own documents, shipped with it",
	"use_skill":              "a skill an administrator installed, from the Studio's own folder",
}

// sameAs is, for a tool that gives what a route gives, that route.
var sameAs = map[string][]string{
	"task_status":     {"GET /api/tasks", "GET /api/tasks/{id}", "GET /api/tasks/{id}/agents/{name}/output"},
	"agent_status":    {"GET /api/delegated"},
	"browse_location": {"GET /api/transfers/browse"},
	"transfer_status": {"GET /api/transfers"},
	"get_labels":      {"GET /api/tags"},
	"search_kb":       {"GET /api/search"},
}

// TestEveryToolWithoutAnEntrySaysWhy: every tool with an empty entry is
// listed above with why it reaches nothing of the shared library, and
// none listed has an entry; a tool that gives what a closed route gives is
// closed too.
func TestEveryToolWithoutAnEntrySaysWhy(t *testing.T) {
	for name, e := range Tools {
		_, listed := reachesNothing[name]
		switch {
		case e.Reach == None && !listed:
			t.Errorf("%s has an empty entry and no reason here that it reaches nothing of the shared library", name)
		case e.Reach != None && listed:
			t.Errorf("%s has an entry and is listed as reaching nothing", name)
		}
	}
	for name := range reachesNothing {
		if _, ok := Tools[name]; !ok {
			t.Errorf("%s is listed but is no tool", name)
		}
	}
	for name, routes := range sameAs {
		for _, p := range routes {
			r, ok := Routes[p]
			if !ok {
				t.Errorf("%s: no route %s", name, p)
				continue
			}
			if r.Reach != None && Tools[name].Reach == None {
				t.Errorf("%s gives what %s gives, which is closed, and has an empty entry", name, p)
			}
		}
	}
	for _, name := range []string{"task_status", "agent_sessions", "agent_steer", "agent_goal", "agent_approve", "agent_status"} {
		if e := Tools[name]; e.Target != Shared || e.Reach == None || e.What != name {
			t.Errorf("%s: %+v", name, e)
		}
	}
}
