package core

import (
	"regexp"
	"sort"
	"strings"
)

// Key bindings: a key combination runs a command or types text. They come from three places:
// Settings → Shortcuts (Config.KeyBindings, which win), JavaScript plugins (bind("Ctrl+F2", fn))
// and mIRC scripts' function-key aliases (alias F2 / sF2 / cF2). The window catches the key
// and asks here to run it.

// KeyBinding is one binding from Settings.
type KeyBinding struct {
	Keys   string `json:"keys"`   // normalised: "Ctrl+Alt+Shift+F2"
	Action string `json:"action"` // "command": runs Text as if typed and sent; "insert": types Text into the message box
	Text   string `json:"text"`
}

var keyNames = map[string]string{
	"insert": "Insert", "ins": "Insert", "delete": "Delete", "del": "Delete", "home": "Home", "end": "End",
	"pageup": "PageUp", "pgup": "PageUp", "pagedown": "PageDown", "pgdn": "PageDown",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right", "space": "Space",
}
var fKeyRe = regexp.MustCompile(`^f([1-9]|1[0-9]|2[0-4])$`)

// normKeys turns "ctrl + shift+f2" into "Ctrl+Shift+F2", or "" when it isn't a combination
// that can be bound: a function key (alone or with modifiers), or any other key with Ctrl or
// Alt. Plain letters and Shift+letter are typing, not shortcuts.
func normKeys(s string) string {
	var ctrl, alt, shift bool
	key := ""
	for _, part := range strings.Split(s, "+") {
		p := strings.ToLower(strings.TrimSpace(part))
		switch p {
		case "":
			return ""
		case "ctrl", "control", "cmd", "meta":
			ctrl = true
		case "alt", "option":
			alt = true
		case "shift":
			shift = true
		default:
			if key != "" {
				return ""
			}
			switch {
			case fKeyRe.MatchString(p):
				key = strings.ToUpper(p)
			case keyNames[p] != "":
				key = keyNames[p]
			case len(p) == 1 && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= '0' && p[0] <= '9'):
				key = strings.ToUpper(p)
			default:
				return ""
			}
		}
	}
	if key == "" || (key[0] != 'F' || len(key) == 1) && !ctrl && !alt {
		return ""
	}
	out := ""
	if ctrl {
		out += "Ctrl+"
	}
	if alt {
		out += "Alt+"
	}
	if shift {
		out += "Shift+"
	}
	return out + key
}

// SaveKeyBindings stores the bindings from Settings (bad or duplicate combinations dropped).
func (a *App) SaveKeyBindings(list []KeyBinding) {
	clean := []KeyBinding{}
	seen := map[string]bool{}
	for _, b := range list {
		b.Keys = normKeys(b.Keys)
		b.Text = strings.NewReplacer("\r", "", "\n", " ").Replace(b.Text)
		if b.Action != "insert" {
			b.Action = "command"
			b.Text = strings.TrimSpace(b.Text) // typed text keeps its spaces ("brb " + what you type next)
		}
		if b.Keys == "" || strings.TrimSpace(b.Text) == "" || seen[b.Keys] || len(b.Text) > 2000 {
			continue
		}
		seen[b.Keys] = true
		clean = append(clean, b)
		if len(clean) == 200 {
			break
		}
	}
	a.store.Update(func(c *Config) { c.KeyBindings = clean })
	a.pushConfig()
}

// mircKeyAlias maps a combination to mIRC's alias name for it: F2 → f2, Shift+F2 → sf2,
// Ctrl+F2 → cf2. mIRC has no names for other combinations.
func mircKeyAlias(keys string) string {
	switch {
	case strings.HasPrefix(keys, "Ctrl+F") && fKeyRe.MatchString(strings.ToLower(keys[5:])):
		return "c" + strings.ToLower(keys[5:])
	case strings.HasPrefix(keys, "Shift+F") && fKeyRe.MatchString(strings.ToLower(keys[6:])):
		return "s" + strings.ToLower(keys[6:])
	case fKeyRe.MatchString(strings.ToLower(keys)):
		return strings.ToLower(keys)
	}
	return ""
}

var mircKeyAliasRe = regexp.MustCompile(`^([sc]?)f([1-9]|1[0-2])$`)

// ScriptKeys lists the combinations plugins have bound, so the window knows which keys to catch.
func (a *App) ScriptKeys() []string {
	p := a.plugins
	if scriptsUnavailable != "" || !a.store.Get().Plugins.ScriptsEnabled {
		return []string{}
	}
	set := map[string]bool{}
	p.mu.Lock()
	scripts := append([]*script(nil), p.scripts...)
	p.mu.Unlock()
	for _, s := range scripts {
		for _, k := range s.keyList() {
			set[k] = true
		}
	}
	for _, name := range p.mirc.aliasNames() {
		if m := mircKeyAliasRe.FindStringSubmatch(strings.ToLower(name)); m != nil {
			set[map[string]string{"": "", "s": "Shift+", "c": "Ctrl+"}[m[1]]+"F"+m[2]] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// RunScriptKey runs what plugins bound to keys, in the window (server, buffer) that has the
// focus. Reports whether anything was bound.
func (a *App) RunScriptKey(server, buffer, keys string) bool {
	keys = normKeys(keys)
	c := a.conn(server)
	p := a.plugins
	if keys == "" || c == nil || scriptsUnavailable != "" || !a.store.Get().Plugins.ScriptsEnabled {
		return false
	}
	p.mu.Lock()
	scripts := append([]*script(nil), p.scripts...)
	p.mu.Unlock()
	for _, s := range scripts {
		if fn, ok := s.keyFor(keys); ok {
			e := map[string]any{
				"keys": keys, "channel": buffer, "target": buffer, "server": c.cfg.Name, "serverId": c.cfg.ID,
				"me": c.Nick(), "isChannel": c.isChannel(buffer),
			}
			s.enqueue(job{fn: fn, args: []any{e}, conn: c, target: buffer})
			return true
		}
	}
	if name := mircKeyAlias(keys); name != "" {
		return p.mirc.runAlias(c, buffer, name, "")
	}
	return false
}
