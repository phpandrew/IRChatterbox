package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const extTestPlugin = `import json, sys
def out(o):
    sys.stdout.write(json.dumps(o) + "\n"); sys.stdout.flush()
for line in sys.stdin:
    m = json.loads(line)
    if m["type"] == "hello":
        out({"do": "on", "events": ["message", "join", "nonsense"]})
        out({"do": "command", "name": "/Slap"})
        out("not an object")
        sys.stdout.write("not json at all\n"); sys.stdout.flush()
    elif m["type"] == "event" and m["event"] == "message" and m["data"]["text"] == "!ping":
        out({"do": "say", "serverId": m["data"]["serverId"], "target": m["data"]["target"], "text": "pong " + m["data"]["nick"]})
        out({"do": "get", "id": 7, "what": "me", "serverId": m["data"]["serverId"]})
    elif m["type"] == "result" and m["id"] == 7:
        out({"do": "say", "target": "#c", "text": "i am " + m["data"]})
    elif m["type"] == "command":
        out({"do": "action", "serverId": m["data"]["serverId"], "target": m["data"]["channel"], "text": "slaps " + m["data"]["argv"][0]})
    elif m["type"] == "event" and m["data"].get("text") == "!die":
        sys.exit(3)
`

func TestExternalPlugin(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 isn't installed")
	}
	c := hostileConn(t)
	a := c.app
	a.mu.Lock()
	a.conns[c.cfg.ID] = c
	a.mu.Unlock()
	path := filepath.Join(t.TempDir(), "bot.py")
	os.WriteFile(path, []byte(extTestPlugin), 0o600)
	a.addExternalPlugin(path)
	a.addExternalPlugin(path) // adding the same program twice keeps one
	defer a.plugins.ext.stopAll()
	if list := a.ExternalPlugins(); len(list) != 1 || !list[0].Running || list[0].Name != "bot.py" {
		t.Fatalf("after adding: %+v", list)
	}
	sent := func(want string) bool {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case l := <-c.out:
				if strings.Contains(l, want) {
					return true
				}
			case <-time.After(50 * time.Millisecond):
			}
		}
		return false
	}
	// wait for the program to say what it listens for
	for i := 0; i < 100 && !a.plugins.ext.wants("message"); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !a.plugins.ext.wants("message") || !a.plugins.ext.wants("join") || a.plugins.ext.wants("nonsense") || a.plugins.ext.wants("raw") {
		t.Fatal("event subscriptions are wrong")
	}
	// scripts are off: external plugins still get events and commands
	c.handle(ParseMessage(":laura!u@h PRIVMSG #c :!ping"))
	if !sent("PRIVMSG #c :pong laura") {
		t.Fatal("no answer to an event")
	}
	if !sent("PRIVMSG #c :i am me") {
		t.Fatal("no answer after a get")
	}
	if got := strings.Join(a.PluginCommands(), " "); !strings.Contains(got, "slap") {
		t.Fatalf("the command isn't listed: %q", got)
	}
	if !a.plugins.RunCommand(c, "#c", "slap", "bob hard") || !sent("ACTION slaps bob") {
		t.Fatal("the command didn't run")
	}
	// bots off on this network: it hears nothing there
	c.cfg.NoBotCommands = true
	c.handle(ParseMessage(":laura!u@h PRIVMSG #c :!ping"))
	if sent2 := func() bool {
		time.Sleep(600 * time.Millisecond)
		for len(c.out) > 0 {
			if strings.Contains(<-c.out, "pong") {
				return true
			}
		}
		return false
	}(); sent2 {
		t.Fatal("answered on a network where bots are off")
	}
	c.cfg.NoBotCommands = false
	// turned off: stopped, and nothing runs
	a.SetExternalPluginEnabled(a.ExternalPlugins()[0].ID, false)
	if list := a.ExternalPlugins(); list[0].Running || list[0].Enabled || a.plugins.ext.wants("message") {
		t.Fatalf("after turning off: %+v", list)
	}
	// a program that ends is reported, not restarted in a loop
	a.SetExternalPluginEnabled(a.ExternalPlugins()[0].ID, true)
	for i := 0; i < 100 && !a.plugins.ext.wants("message"); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	c.handle(ParseMessage(":laura!u@h PRIVMSG #c :!die"))
	for i := 0; i < 100 && a.ExternalPlugins()[0].Running; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if st := a.ExternalPlugins()[0]; st.Running || !strings.Contains(st.Error, "ended") {
		t.Fatalf("after the program ended: %+v", st)
	}
	a.RemoveExternalPlugin(a.ExternalPlugins()[0].ID)
	if len(a.ExternalPlugins()) != 0 {
		t.Fatal("not removed")
	}
}

// External plugins can't arrive through a settings backup or the Plugins settings.
func TestExternalPluginsOnlyAddedByHand(t *testing.T) {
	a := newBackupApp(t)
	a.SavePlugins(PluginSettings{BotPrefix: "[Bot] "})
	if n := len(a.store.Get().ExternalPlugins); n != 0 {
		t.Fatalf("%d external plugins after SavePlugins", n)
	}
	a.store.Update(func(c *Config) {
		c.ExternalPlugins = []ExternalPlugin{{ID: "x", Name: "mine", Path: "/somewhere/mine", Enabled: false}}
	})
	r := a.ExportSettings(false, "")
	if r.Error != "" || strings.Contains(r.Data, "externalPlugins") || strings.Contains(r.Data, "/somewhere/mine") {
		t.Fatalf("backups include external plugins: %s", r.Error)
	}
	// a backup that was edited to carry one doesn't plant it
	b := newBackupApp(t)
	evil := strings.Replace(r.Data, `"app":`, `"externalPlugins":[{"id":"e","name":"evil","path":"/tmp/evil","enabled":true}],"app":`, 1)
	if !strings.Contains(evil, "evil") {
		evil = strings.Replace(r.Data, "{", `{"externalPlugins":[{"id":"e","name":"evil","path":"/tmp/evil","enabled":true}],`, 1)
	}
	if msg := b.ImportSettings(evil, ""); msg != "" {
		t.Logf("import said: %s", msg)
	}
	if n := len(b.store.Get().ExternalPlugins); n != 0 {
		t.Fatalf("an imported backup added %d external plugin(s)", n)
	}
}
