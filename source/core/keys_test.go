package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormKeys(t *testing.T) {
	for in, want := range map[string]string{
		"f2": "F2", "shift+F2": "Shift+F2", "ctrl + alt+g": "Ctrl+Alt+G", "Alt+1": "Alt+1", "SHIFT+CTRL+f12": "Ctrl+Shift+F12",
		"ctrl+pageup": "Ctrl+PageUp", "cmd+k": "Ctrl+K",
		// not bindable: typing, two keys, nonsense
		"g": "", "shift+g": "", "ctrl+": "", "ctrl+a+b": "", "ctrl+enter": "", "": "", "f25": "", "ctrl": "",
	} {
		if got := normKeys(in); got != want {
			t.Errorf("normKeys(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"F2": "f2", "Shift+F2": "sf2", "Ctrl+F12": "cf12", "Alt+F2": "", "Ctrl+G": ""} {
		if got := mircKeyAlias(in); got != want {
			t.Errorf("mircKeyAlias(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSaveKeyBindings(t *testing.T) {
	a := newBackupApp(t)
	a.SaveKeyBindings([]KeyBinding{
		{Keys: "ctrl+shift+j", Action: "command", Text: "/join #help"},
		{Keys: "Ctrl+Shift+J", Action: "insert", Text: "duplicate"},
		{Keys: "g", Action: "command", Text: "/quit"},
		{Keys: "F5", Action: "weird", Text: " hello\nthere "},
		{Keys: "F6", Text: ""},
	})
	got := a.store.Get().KeyBindings
	if len(got) != 2 || got[0] != (KeyBinding{"Ctrl+Shift+J", "command", "/join #help"}) || got[1] != (KeyBinding{"F5", "command", "hello there"}) {
		t.Fatalf("saved: %+v", got)
	}
}

// Plugins bind keys: bind() in JavaScript, function-key aliases in mIRC scripts.
func TestScriptKeys(t *testing.T) {
	c := hostileConn(t)
	a := c.app
	a.mu.Lock()
	a.conns[c.cfg.ID] = c
	a.mu.Unlock()
	a.store.Update(func(cf *Config) { cf.Plugins.ScriptsEnabled = true })
	dir := a.plugins.pluginDir()
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "k.js"), []byte(`bind("ctrl+alt+g", function (e) { say(e.channel, "js " + e.keys); });`), 0o644)
	os.WriteFile(filepath.Join(dir, "k.mrc"), []byte("alias F2 { msg $chan mirc f2 }\nalias sF3 { msg $chan mirc sf3 }\nalias hello { echo hi }\n"), 0o644)
	if msg := a.plugins.LoadScripts(); strings.Contains(msg, "error") {
		t.Fatal(msg)
	}
	defer a.plugins.LoadScripts() // stops the scripts
	if got := strings.Join(a.ScriptKeys(), " "); got != "Ctrl+Alt+G F2 Shift+F3" {
		t.Fatalf("ScriptKeys: %q", got)
	}
	sent := func(want string) bool {
		deadline := time.Now().Add(2 * time.Second)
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
	if !a.RunScriptKey("s1", "#c", "Ctrl+Alt+G") || !sent("PRIVMSG #c :js Ctrl+Alt+G") {
		t.Fatal("the JavaScript binding didn't run")
	}
	if !a.RunScriptKey("s1", "#c", "f2") || !sent("PRIVMSG #c :mirc f2") {
		t.Fatal("alias F2 didn't run")
	}
	if !a.RunScriptKey("s1", "#c", "Shift+F3") || !sent("PRIVMSG #c :mirc sf3") {
		t.Fatal("alias sF3 didn't run")
	}
	if a.RunScriptKey("s1", "#c", "F9") || a.RunScriptKey("s1", "#c", "g") {
		t.Fatal("an unbound key ran something")
	}
}
