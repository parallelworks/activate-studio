package bridge

import (
	"net/http/httptest"
	"testing"
)

func TestBridge(t *testing.T) {
	t.Setenv("STUDIO_BRIDGE_SECRET", "")
	RegisterPrivatePrefix("/internal/gufi-vt")
	if !IsPrivate("/internal/gufi-vt") || IsPrivate("/api/kb/tree") {
		t.Fatal("prefix")
	}
	if Secret() == "" {
		t.Fatal("no secret")
	}
	r := httptest.NewRequest("POST", "/internal/gufi-vt", nil)
	if Authorized(r) {
		t.Fatal("no secret authorized")
	}
	r.Header.Set(Header, "wrong")
	if Authorized(r) {
		t.Fatal("wrong secret authorized")
	}
	Sign(r)
	if !Authorized(r) {
		t.Fatal("signed refused")
	}
}
