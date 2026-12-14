package history

import "testing"

func TestPushStorage(t *testing.T) {
	s := testStore(t)
	key := func() (string, string, error) { return "private", "public", nil }
	if _, _, err := s.PushKeys(key); err != nil {
		t.Fatal(err)
	}
	p := PushSubscription{Endpoint: "synthetic", Host: "test.example.ts.net", Login: "test@example.com"}
	if err := s.Subscribe(p); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"push_keys", "push_subscriptions"} {
		if _, err := s.Query(t.Context(), "SELECT * FROM "+table); err == nil {
			t.Fatal("query exposed push credentials")
		}
	}
	if subs, err := s.PushSubscriptions(""); err != nil || len(subs) != 0 {
		t.Fatal("remote access is off", subs, err)
	}
	execSQL(t, s.db, "UPDATE settings SET remote_enabled=1,remote_host='test.example.ts.net',remote_login='test@example.com'")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if private, public, err := reopened.PushKeys(func() (string, string, error) { panic("replaced keys") }); err != nil || private != "private" || public != "public" {
		t.Fatal("keys changed", err)
	}
	if subs, err := reopened.PushSubscriptions(""); err != nil || len(subs) != 1 || subs[0] != p {
		t.Fatal(subs, err)
	}
	execSQL(t, reopened.db, "UPDATE settings SET remote_login='someone@example.com'")
	if subs, err := reopened.PushSubscriptions(""); err != nil || len(subs) != 0 {
		t.Fatal("remote login changed", subs, err)
	}
}
