package sessionreg

import (
	"testing"
	"time"
)

func TestPutGetListDeleteOwnedBy(t *testing.T) {
	r := New()
	s := &Session{ID: "a", Title: "A", TransportKey: "t1", CreatedAt: time.Unix(1, 0).UTC()}
	if prev := r.Put(s); prev != nil {
		t.Fatal(prev)
	}
	if r.Get("a") != s {
		t.Fatal("get")
	}
	if r.OwnedBy("a", "t2") != nil || r.OwnedBy("a", "t1") != s {
		t.Fatal("owned")
	}
	if len(r.List()) != 1 {
		t.Fatal(r.List())
	}
	if r.Delete("a") != s || r.Get("a") != nil {
		t.Fatal("delete")
	}
}
