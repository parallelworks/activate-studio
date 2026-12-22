package chat

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

// orgListing is an ACTIVATE gateway's model list with a provider the
// person's organization shares (an org: model) beside one of their own.
const orgListing = `{"data":[{"id":"me:openai/gpt-own","object":"model"},{"id":"org:openai/gpt-shared","object":"model"}]}`

// platformAllocations is the person's allocations as the platform lists
// them: one that bills AI, one spent, one for compute only and a folder.
const platformAllocations = `[{"name":"lab-ai","total":500,"used":20,"allowed":["ai"]},` +
	`{"name":"spent","total":10,"used":10,"usable":false,"unusableReason":"budget-spent"},` +
	`{"name":"cpu-only","total":100,"allowed":["compute"]},{"name":"group","total":0,"nonChargeable":true}]`

func getJSON(t *testing.T, u string, into any) {
	t.Helper()
	res, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(into); err != nil {
		t.Fatal(err)
	}
}

func listedIDs(t *testing.T, u string) []string {
	t.Helper()
	var out struct {
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	getJSON(t, u, &out)
	ids := []string{}
	for _, m := range out.Models {
		ids = append(ids, m.ID)
	}
	return ids
}

// An organization's shared providers are in the Assistant's model list as
// on the Code page, with no PW_ALLOCATION set, and the allocations that
// may bill them are listed for the composer's allocation picker (#1228).
func TestOrgModelsAreListedWithTheirAllocations(t *testing.T) {
	_, srv, gw, _ := newTestModule(t, map[string]string{"PW_GATEWAY_URL": "{gateway}/api/openai/v1", "PW_ALLOCATION": ""})
	gw.mu.Lock()
	gw.models = orgListing
	gw.api = map[string]string{"/api/allocations": platformAllocations}
	gw.mu.Unlock()

	if ids := listedIDs(t, srv.URL+"/api/chat/models"); !slices.Contains(ids, "org:openai/gpt-shared") || !slices.Contains(ids, "me:openai/gpt-own") {
		t.Errorf("the model list: %v", ids)
	}

	// Settings' pickers, for calls the Studio makes on its own, leave it out.
	if ids := listedIDs(t, srv.URL+"/api/chat/models?config=1"); slices.Contains(ids, "org:openai/gpt-shared") || !slices.Contains(ids, "me:openai/gpt-own") {
		t.Errorf("Settings' list: %v", ids)
	}

	var got struct {
		Allocations []map[string]any `json:"allocations"`
	}
	getJSON(t, srv.URL+"/api/chat/allocations", &got)
	names := []string{}
	for _, a := range got.Allocations {
		names = append(names, a["name"].(string))
	}
	if !slices.Equal(names, []string{"lab-ai", "spent", "cpu-only", "group"}) {
		t.Errorf("the allocations: %v", names)
	}

	// The allocation the deployment names comes first, so a chat bills it
	// unless the person picks another, as before.
	t.Setenv("PW_ALLOCATION", "cpu-only")
	getJSON(t, srv.URL+"/api/chat/allocations", &got)
	if ids := listedIDs(t, srv.URL+"/api/chat/models?config=1"); !slices.Contains(ids, "org:openai/gpt-shared") {
		t.Errorf("Settings' list with PW_ALLOCATION: %v", ids)
	}
	if len(got.Allocations) == 0 || got.Allocations[0]["name"] != "cpu-only" {
		t.Errorf("PW_ALLOCATION's is not first: %v", got.Allocations)
	}
}

// A turn on an organization's model bills the allocation the person picked.
func TestOrgModelTurnSendsItsAllocation(t *testing.T) {
	_, srv, gw, _ := newTestModule(t, map[string]string{"PW_GATEWAY_URL": "{gateway}/api/openai/v1", "PW_ALLOCATION": ""})
	gw.mu.Lock()
	gw.models = orgListing
	gw.mu.Unlock()
	gw.load([]reply{text("Hello.")})
	post(t, srv.URL, map[string]any{"model": "org:openai/gpt-shared", "allocation": "lab-ai", "conversationId": "c1", "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}}})
	gw.mu.Lock()
	defer gw.mu.Unlock()
	if len(gw.allocations) != 1 || gw.allocations[0] != "lab-ai" {
		t.Errorf("X-Allocation: %q", gw.allocations)
	}
}

// Without a platform to ask, there are no allocations, and no error.
func TestNoAllocationsWithoutAPlatform(t *testing.T) {
	_, srv, _, _ := newTestModule(t, nil)
	var got struct {
		Allocations []any `json:"allocations"`
	}
	getJSON(t, srv.URL+"/api/chat/allocations", &got)
	if got.Allocations == nil || len(got.Allocations) != 0 {
		t.Errorf("%v", got.Allocations)
	}
}
