package chat

import (
	"context"
	"net/http"
	"testing"
)

// A page that went away while a message of piko's view was on its way
// asks, as it loads again, what the chat keeps of it, by its name
// (sendId): sent, kept as not sent, still on its way, or nothing.

func sendsKept(t *testing.T, p *stoppedPiko, ids string) map[string]any {
	t.Helper()
	code, out, _ := send(t, http.MethodGet, p.base+"/api/chat/pwcode/"+p.conv+"/sends?ids="+ids, "")
	if code != 200 {
		t.Fatalf("sends: %d %v", code, out)
	}
	return out
}

// One the daemon took is sent; a name the chat never had is nothing.
func TestTheChatSaysAMessageThePikoTookIsSent(t *testing.T) {
	p := newStoppedPiko(t, true, false)
	if code, out := p.post(t, context.Background(), "/messages", `{"text":"it went","sendId":"1766700000101-0.5"}`); code != 200 {
		t.Fatalf("the message: %d %v", code, out)
	}
	out := sendsKept(t, p, "1766700000101-0.5,1766700000102-0.5")
	if out["1766700000101-0.5"] != "sent" || out["1766700000102-0.5"] != "none" || len(out) != 2 {
		t.Fatalf("sends %v", out)
	}
}

// One whose page went away while piko started is kept as not sent; one
// still on its way is said to be.
func TestTheChatSaysAMessageWhosePageWentAwayIsKept(t *testing.T) {
	p := newStoppedPiko(t, false, false)
	ctx, cancel := context.WithCancel(context.Background())
	go p.post(t, ctx, "/messages", `{"text":"keep this one","sendId":"1766700000103-0.5"}`)
	until(t, "the page to read that piko is starting", func() bool { return p.isStarting(t) })
	// Still on its way: a page that asks now is told so, not that the chat
	// has nothing of it.
	if got := sendsKept(t, p, "1766700000103-0.5")["1766700000103-0.5"]; got != "going" {
		t.Fatalf("while piko starts: %v", got)
	}
	cancel()
	until(t, "the message kept as not sent", func() bool {
		return sendsKept(t, p, "1766700000103-0.5")["1766700000103-0.5"] == "kept"
	})
}
