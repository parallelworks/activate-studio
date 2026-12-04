package agentsites

import (
	"context"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/cloudhome"
)

// On a cloud cluster with storage that outlives it, agents work in a folder
// of the person's own there; elsewhere, and on this computer, under home.
func TestAgentsWorkOnStorageThatOutlivesACloudCluster(t *testing.T) {
	where := map[string]*cloudhome.Where{
		"cloud1":  {Cloud: true, Home: "/home/ann", Storage: "/shared/ann", Kind: "NFS", Mount: "/shared"},
		"cloud2":  {Cloud: true, Home: "/home/ann"},
		"onprem":  {Cloud: false, Home: "/home/ann", Storage: "/shared/ann"},
		"nfshome": {Cloud: true, Home: "/home/ann", HomeShared: true, Storage: "/shared/ann"},
	}
	s := &Sites{CloudWhere: func(_ context.Context, site, _ string) *cloudhome.Where { return where[site] }}
	for site, want := range map[string]string{"cloud1": "/shared/ann/studio-agents", "cloud2": "~/studio-agents", "onprem": "~/studio-agents",
		"nfshome": "~/studio-agents", "unknown": "~/studio-agents", Local: "~/studio-agents"} {
		if got := s.agentsHome(context.Background(), site, "k"); got != want {
			t.Errorf("%s: %q, want %q", site, got, want)
		}
	}
	if got := (&Sites{}).agentsHome(context.Background(), "cloud1", "k"); got != "~/studio-agents" {
		t.Errorf("nothing known: %q", got)
	}
}
