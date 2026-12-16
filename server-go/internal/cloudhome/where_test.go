package cloudhome

import "testing"

func TestWhere(t *testing.T) {
	w := &Where{Cluster: "c1", Cloud: true, Home: "/home/ann", Storage: "/shared/ann", Kind: "NFS", Mount: "/shared"}
	for p, want := range map[string]bool{"~/studio-chat": true, "/home/ann/x": true, "$HOME/x": true, "/home/annie": false, "/shared/ann/x": false, "": false} {
		if got := w.AtRisk(p); got != want {
			t.Errorf("AtRisk(%q) = %v", p, got)
		}
	}
	if got := w.Lasting("studio-chat"); got != "/shared/ann/studio-chat" {
		t.Errorf("Lasting = %q", got)
	}
	shared := *w
	shared.HomeShared = true
	if shared.AtRisk("~/x") || shared.Lasting("studio-chat") != "" {
		t.Error("home on shared storage is kept")
	}
	none := *w
	none.Storage = ""
	if none.Lasting("studio-chat") != "" {
		t.Error("no storage: no lasting folder")
	}
	var unknown *Where
	if unknown.AtRisk("~/x") || unknown.Lasting("x") != "" {
		t.Error("nothing known: nothing said")
	}
	if got, want := Gone("/home/ann/studio-chat", "c1", true, w), "/home/ann/studio-chat on c1 is gone. c1 is a cloud cluster: home there is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed."; got != want {
		t.Errorf("Gone = %q", got)
	}
	if got, want := Gone("/scratch/x", "c1", false, w), "/scratch/x on c1 does not exist."; got != want {
		t.Errorf("Gone, never known = %q", got)
	}
	if got, want := StoreGone(3, "c1", w), "3 pw code sessions this Studio opened are no longer on c1. c1 is a cloud cluster: home there, where pw code keeps its sessions, is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed."; got != want {
		t.Errorf("StoreGone = %q", got)
	}
	if got, want := StoreGone(0, "box", nil), "This pw code session is no longer on box."; got != want {
		t.Errorf("StoreGone, not cloud = %q", got)
	}
}
