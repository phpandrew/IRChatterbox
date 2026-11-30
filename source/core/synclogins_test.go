package core

import (
	"strings"
	"testing"
	"time"
)

func TestSyncLogins(t *testing.T) {
	fake, api := newFakeSyncServer(t)
	a, b := newBackupApp(t), newBackupApp(t)
	never := []string{"proxy-PASSWORD", "AGE-SECRET-KEY-1TESTTEST", "ClientKeyPEM"}
	a.SaveServer(ServerConfig{Name: "Libera", Host: "irc.libera.chat", Port: 6697, TLS: true, Nick: "andrew",
		Password: "srv-pass", AuthMethod: "sasl", AuthUser: "andrew_", AuthPass: "sasl-pass", Bouncer: "soju", BouncerUser: "bnc-user",
		BouncerPass: "bnc-pass", ProxyType: "socks5", ProxyHost: "127.0.0.1", ProxyPort: 9050, ProxyPass: never[0],
		EncryptionKey: never[1], ClientKey: never[2], AutoJoin: []string{"#linux", "#secret chankey"}, Perform: []string{"/mode $me +x"}})
	syncSignIn(t, a, api, "andrew@example.com")
	cats := cleanCats(nil)
	cats["servers"], cats["logins"] = true, true
	start := a.SyncStart(cats)
	if start.Error != "" {
		t.Fatal(start.Error)
	}
	for _, f := range fake.files["andrew@example.com"] {
		p, err := openSync(f.data, start.Code)
		if err != nil {
			t.Fatal(err)
		}
		plain := string(mustJSON(p))
		for _, s := range never {
			if strings.Contains(plain, s) {
				t.Errorf("synced file contains %q", s)
			}
		}
		if !strings.Contains(plain, "sasl-pass") {
			t.Error("the login wasn't synced")
		}
		if strings.Contains(string(f.data), "sasl-pass") {
			t.Error("the server could read the password")
		}
	}

	// a new device gets everything needed to sign in
	syncSignIn(t, b, api, "andrew@example.com")
	if r := b.SyncJoin(start.Code, cats); r.Error != "" {
		t.Fatal(r.Error)
	}
	got := b.store.Get().Servers
	if len(got) != 1 {
		t.Fatalf("servers on B: %+v", got)
	}
	s := got[0]
	if s.Password != "srv-pass" || s.AuthMethod != "sasl" || s.AuthUser != "andrew_" || s.AuthPass != "sasl-pass" ||
		s.BouncerUser != "bnc-user" || s.BouncerPass != "bnc-pass" || len(s.Perform) != 1 || s.AutoJoin[1] != "#secret chankey" {
		t.Fatalf("login on B: %+v", s)
	}
	if s.ProxyPass != "" || s.EncryptionKey != "" || s.ClientKey != "" {
		t.Fatalf("device-only secrets reached B: %+v", s)
	}

	// a changed password follows
	time.Sleep(2 * time.Millisecond)
	a.store.Update(func(c *Config) { c.Servers[0].AuthPass = "new-pass" })
	mustCycle(t, a, b)
	if p := b.store.Get().Servers[0].AuthPass; p != "new-pass" {
		t.Fatalf("B has %q", p)
	}

	// turning logins off on A doesn't wipe B, and B's later changes don't reach A
	a.SyncSetCategories(map[string]bool{"servers": true, "logins": false})
	mustCycle(t, a, b)
	if p := b.store.Get().Servers[0].AuthPass; p != "new-pass" {
		t.Fatalf("B lost its password: %q", p)
	}
	time.Sleep(2 * time.Millisecond)
	b.store.Update(func(c *Config) { c.Servers[0].AuthPass = "b-only" })
	mustCycle(t, b, a)
	if p := a.store.Get().Servers[0].AuthPass; p != "new-pass" {
		t.Fatalf("A took B's password with logins off: %q", p)
	}
}

// A device joining with blank logins must not wipe the device that has them.
func TestSyncLoginsBlankDeviceDoesntWin(t *testing.T) {
	_, api := newFakeSyncServer(t)
	a, b := newBackupApp(t), newBackupApp(t)
	a.SaveServer(ServerConfig{Name: "Libera", Host: "irc.libera.chat", Port: 6697, TLS: true, Nick: "andrew", AuthMethod: "sasl", AuthUser: "andrew_", AuthPass: "pw"})
	b.SaveServer(ServerConfig{Name: "Libera", Host: "irc.libera.chat", Port: 6697, TLS: true, Nick: "andrew", AuthMethod: "none"})
	cats := cleanCats(nil)
	cats["servers"], cats["logins"] = true, true
	syncSignIn(t, a, api, "andrew@example.com")
	start := a.SyncStart(cats)
	syncSignIn(t, b, api, "andrew@example.com")
	if r := b.SyncJoin(start.Code, cats); r.Error != "" {
		t.Fatal(r.Error)
	}
	// when both devices had the network, one moves over to the other's copy first, so this
	// takes a couple of rounds
	mustCycle(t, a, b, a, b, a)
	for name, app := range map[string]*App{"A": a, "B": b} {
		ss := app.store.Get().Servers
		if len(ss) != 1 || ss[0].AuthPass != "pw" || ss[0].AuthMethod != "sasl" {
			t.Fatalf("%s: %+v", name, ss)
		}
	}
}

// "Logins and passwords" does nothing without "Servers and channels".
func TestSyncLoginsNeedServers(t *testing.T) {
	sc := SyncConfig{Categories: map[string]bool{"servers": false, "logins": true}}
	if sc.catOn("logins") {
		t.Fatal("logins on without servers")
	}
	sc.Categories["servers"] = true
	if !sc.catOn("logins") {
		t.Fatal("logins off with both on")
	}
}
