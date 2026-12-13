package core

import (
	"testing"
)

func TestLinkHistory(t *testing.T) {
	a := newBackupApp(t)
	sv := a.SaveServer(ServerConfig{Name: "Libera", Host: "irc.libera.chat", Port: 6697, TLS: true, Nick: "me"})
	a.store.Update(func(c *Config) { c.Settings.Logging = true })
	say := func(nick, text string, at int64, self bool) {
		a.logEvent("Libera", Event{Type: "msg", Kind: "privmsg", Server: sv.ID, Buffer: "#c", Nick: nick, Text: text, Time: at, Self: self})
	}
	say("laura", "look: https://example.com/a.png, and www.example.org/page.", 1000, false)
	say("bob", "no links here, just http talk", 2000, false)
	say("me", "\x02bold\x02 https://example.com/a.png again", 3000, true)
	say("caleo", "(https://example.net/x?y=1&z=2)", 4000, false)
	a.logEvent("Libera", Event{Type: "event", Kind: "topic", Server: sv.ID, Buffer: "#c", Nick: "op", Text: "topic https://topic.example/", Time: 5000})
	say("laura", "other channel https://elsewhere.example/", 6000, false)
	a.logEvent("Libera", Event{Type: "msg", Server: sv.ID, Buffer: "#other", Nick: "x", Text: "https://other.example/", Time: 7000})

	r := a.LinkHistory(sv.ID, "#C")
	if !r.Logging || len(r.Links) != 4 {
		t.Fatalf("links: %+v", r)
	}
	want := []LinkItem{
		{URL: "https://elsewhere.example/", Nick: "laura", Time: 6000, Count: 1},
		{URL: "https://example.net/x?y=1&z=2", Nick: "caleo", Time: 4000, Count: 1},
		{URL: "https://example.com/a.png", Nick: "me", Time: 3000, Self: true, Count: 2},
		{URL: "https://www.example.org/page", Nick: "laura", Time: 1000, Count: 1},
	}
	for i, w := range want {
		g := r.Links[i]
		if g.URL != w.URL || g.Nick != w.Nick || g.Time != w.Time || g.Self != w.Self || g.Count != w.Count {
			t.Errorf("link %d: %+v, want %+v", i, g, w)
		}
	}
	if r.Links[2].Text != "bold https://example.com/a.png again" {
		t.Errorf("text kept its formatting: %q", r.Links[2].Text)
	}
	if got := a.LinkHistory(sv.ID, "#nothing"); len(got.Links) != 0 {
		t.Errorf("unknown channel: %+v", got)
	}
	if got := a.LinkHistory("nope", "#c"); len(got.Links) != 0 {
		t.Errorf("unknown server: %+v", got)
	}
}
