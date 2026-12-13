package core

// External plugins: programs you choose (Settings → Plugins) that IRChatterbox starts and talks
// to over their standard input and output, one JSON object per line. They get the same events
// and can do the same things as JavaScript plugins, in any language. Unlike scripts they are
// not sandboxed: a program can do anything you can, so each one is added by hand through the
// system's file chooser and a confirmation (extplugins_desktop.go), never by a script, a
// settings backup or sync.
//
// IRChatterbox → plugin:
//   {"type":"hello","app":"IRChatterbox","version":"0.8.5","protocol":1,"prefix":"[Bot] "}
//   {"type":"event","event":"message","data":{…}}     (the same fields as JavaScript events)
//   {"type":"command","data":{"command":"slap","args":"bob","argv":["bob"],"channel":"#c",…}}
//   {"type":"result","id":7,"data":…}                 (the answer to a "get")
// plugin → IRChatterbox:
//   {"do":"on","events":["message","join"]}           listen for events
//   {"do":"command","name":"slap"}                    add /slap
//   {"do":"say"|"action"|"notice","serverId":"…","target":"#c","text":"…"}
//   {"do":"raw","serverId":"…","line":"MODE #c +m"}
//   {"do":"run","serverId":"…","target":"#c","command":"/join #test"}
//   {"do":"log","text":"…"}   {"do":"notify","title":"…","body":"…"}
//   {"do":"get","id":7,"what":"me"|"channels"|"users","serverId":"…","channel":"#c"}

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// ExternalPlugin is one program from Settings.
type ExternalPlugin struct {
	ID      string `json:"id"`
	Name    string `json:"name"` // the file's name, for display
	Path    string `json:"path"` // the program, or a script run with its interpreter (extCommand)
	Enabled bool   `json:"enabled"`
}

// ExternalPluginStatus is what Settings shows.
type ExternalPluginStatus struct {
	ExternalPlugin
	Running bool   `json:"running"`
	Error   string `json:"error"` // why it isn't running, when it should be
}

// externalUnavailable is set where programs can't be started (phones, extplugins_mobile.go).
var externalUnavailable bool

const (
	extProtocol = 1
	extMaxLine  = 256 * 1024
)

type extManager struct {
	p      *Plugins
	mu     sync.Mutex
	procs  []*extProc
	errors map[string]string // plugin ID → why it stopped or didn't start
}

type extProc struct {
	m    *extManager
	cfg  ExternalPlugin
	cmd  *exec.Cmd
	in   chan []byte // lines for the program
	quit chan struct{}
	once sync.Once

	mu       sync.Mutex
	events   map[string]bool
	commands map[string]bool
	dropped  bool // told the user once that the program isn't keeping up
	errLines int  // stderr lines shown this minute
	errSince time.Time
}

func newExtManager(p *Plugins) *extManager { return &extManager{p: p, errors: map[string]string{}} }

// extCommand works out how to start path: directly, or through the interpreter for common
// script types (found on PATH).
func extCommand(path string) (*exec.Cmd, error) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("the file is missing")
	}
	interp := map[string][]string{
		".py": {"python3", "python", "py"}, ".js": {"node"}, ".mjs": {"node"}, ".rb": {"ruby"}, ".sh": {"sh", "bash"},
		".ps1": {"pwsh", "powershell"},
	}[strings.ToLower(filepath.Ext(path))]
	if runtime.GOOS == "windows" && strings.EqualFold(filepath.Ext(path), ".py") {
		interp = []string{"py", "python", "python3"}
	}
	var cmd *exec.Cmd
	if interp == nil {
		cmd = exec.Command(path)
	} else {
		found := ""
		for _, name := range interp {
			if p, err := exec.LookPath(name); err == nil {
				found = p
				break
			}
		}
		if found == "" {
			return nil, fmt.Errorf("%s isn't installed (or isn't on the PATH), and this file needs it", interp[0])
		}
		args := []string{path}
		if strings.EqualFold(filepath.Ext(path), ".ps1") {
			args = []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", path}
		}
		cmd = exec.Command(found, args...)
	}
	cmd.Dir = filepath.Dir(path)
	cmd.Env = append(os.Environ(), "IRCHATTERBOX_VERSION="+appVersion, "PYTHONUNBUFFERED=1")
	hideChildWindow(cmd)
	return cmd, nil
}

// restart stops every external plugin and starts the enabled ones again.
func (m *extManager) restart() {
	m.stopAll()
	if externalUnavailable {
		return
	}
	for _, cfg := range m.p.app.store.Get().ExternalPlugins {
		if cfg.Enabled {
			m.start(cfg)
		}
	}
	m.p.app.emitUI("extplugins", nil)
}

func (m *extManager) stopAll() {
	m.mu.Lock()
	procs := m.procs
	m.procs = nil
	m.errors = map[string]string{}
	m.mu.Unlock()
	for _, x := range procs {
		x.stop()
	}
}

func (m *extManager) fail(id, why string) {
	m.mu.Lock()
	m.errors[id] = why
	m.mu.Unlock()
}

func (m *extManager) start(cfg ExternalPlugin) {
	cmd, err := extCommand(cfg.Path)
	if err != nil {
		m.fail(cfg.ID, err.Error())
		return
	}
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	stderr, err3 := cmd.StderrPipe()
	if err1 != nil || err2 != nil || err3 != nil {
		m.fail(cfg.ID, "couldn't set up the connection to the program")
		return
	}
	if err := cmd.Start(); err != nil {
		m.fail(cfg.ID, "couldn't start: "+err.Error())
		return
	}
	x := &extProc{m: m, cfg: cfg, cmd: cmd, in: make(chan []byte, 512), quit: make(chan struct{}),
		events: map[string]bool{}, commands: map[string]bool{}}
	m.mu.Lock()
	m.procs = append(m.procs, x)
	m.mu.Unlock()
	x.send(map[string]any{"type": "hello", "app": "IRChatterbox", "version": appVersion, "protocol": extProtocol,
		"prefix": m.p.app.store.Get().Plugins.BotPrefix})

	go func() { // what we tell the program
		defer stdin.Close()
		for {
			select {
			case <-x.quit:
				return
			case line := <-x.in:
				if _, err := stdin.Write(append(line, '\n')); err != nil {
					return
				}
			}
		}
	}()
	go func() { // what the program asks for
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), extMaxLine)
		for sc.Scan() {
			x.handle(sc.Bytes())
		}
		io.Copy(io.Discard, stdout) // a line that was too long: keep the pipe drained
	}()
	go func() { // its error output goes to the server window, a few lines a minute
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64*1024), extMaxLine)
		for sc.Scan() {
			x.mu.Lock()
			if time.Since(x.errSince) > time.Minute {
				x.errSince, x.errLines = time.Now(), 0
			}
			x.errLines++
			n := x.errLines
			x.mu.Unlock()
			if n <= 10 {
				x.log(truncate(sc.Text(), 400))
			}
		}
	}()
	go func() {
		err := cmd.Wait()
		select {
		case <-x.quit: // we stopped it
			return
		default:
		}
		why := "the program ended"
		if err != nil {
			why = "the program ended: " + err.Error()
		}
		m.fail(cfg.ID, why)
		m.mu.Lock()
		for i, o := range m.procs {
			if o == x {
				m.procs = append(m.procs[:i:i], m.procs[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
		x.stop()
		x.log(why + ". Type /reload to start it again.")
		m.p.app.emitUI("extplugins", nil)
	}()
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func (x *extProc) stop() {
	x.once.Do(func() {
		close(x.quit)
		if x.cmd.Process != nil {
			x.cmd.Process.Kill()
		}
	})
}

func (x *extProc) log(text string) {
	if c := x.m.p.firstConnected(); c != nil {
		c.info("", "plugin", "["+x.cfg.Name+"] "+text)
	}
}

// send queues one message for the program. A program that stops reading loses messages
// rather than holding up the chat.
func (x *extProc) send(v any) {
	b, err := json.Marshal(v)
	if err != nil || len(b) > extMaxLine {
		return
	}
	select {
	case x.in <- b:
	case <-x.quit:
	default:
		x.mu.Lock()
		first := !x.dropped
		x.dropped = true
		x.mu.Unlock()
		if first {
			x.log("isn't keeping up with events, so some were skipped")
		}
	}
}

type extMsg struct {
	Do       string   `json:"do"`
	Events   []string `json:"events"`
	Name     string   `json:"name"`
	ServerID string   `json:"serverId"`
	Target   string   `json:"target"`
	Text     string   `json:"text"`
	Line     string   `json:"line"`
	Command  string   `json:"command"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	ID       any      `json:"id"`
	What     string   `json:"what"`
	Channel  string   `json:"channel"`
}

// conn finds the connection a request is for: the server it names, or the only one connected.
func (x *extProc) conn(serverID string) *Conn {
	a := x.m.p.app
	if serverID != "" {
		return a.conn(serverID)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var only *Conn
	for _, c := range a.conns {
		if c.Status() == "connected" {
			if only != nil {
				return nil // more than one: the program has to say which
			}
			only = c
		}
	}
	return only
}

func (x *extProc) handle(line []byte) {
	var m extMsg
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch m.Do {
	case "on":
		x.mu.Lock()
		for _, e := range m.Events {
			for _, known := range pluginEvents {
				if e == known && e != "load" {
					x.events[e] = true
				}
			}
		}
		x.mu.Unlock()
	case "command":
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(m.Name), "/"))
		if name == "" || strings.ContainsAny(name, " \t\r\n") || len(name) > 32 {
			return
		}
		x.mu.Lock()
		if len(x.commands) < 100 {
			x.commands[name] = true
		}
		x.mu.Unlock()
	case "say", "action", "notice":
		c := x.conn(m.ServerID)
		if c == nil || m.Target == "" || strings.TrimSpace(m.Text) == "" {
			return
		}
		switch m.Do {
		case "say":
			c.Say(m.Target, m.Text, true)
		case "action":
			c.Action(m.Target, m.Text)
		default:
			c.Notice(m.Target, m.Text)
		}
	case "raw":
		if c := x.conn(m.ServerID); c != nil && strings.TrimSpace(m.Line) != "" {
			c.SendRaw(m.Line)
		}
	case "run":
		if c := x.conn(m.ServerID); c != nil && strings.HasPrefix(strings.TrimSpace(m.Command), "/") {
			x.m.p.app.runCommandFrom(c, m.Target, strings.TrimSpace(m.Command), true)
		}
	case "log":
		x.log(truncate(m.Text, 1000))
	case "notify":
		x.m.p.app.pushToast(truncate(m.Title, 120), truncate(m.Body, 400), nil, false)
	case "get":
		var data any
		c := x.conn(m.ServerID)
		switch m.What {
		case "me":
			if c != nil {
				data = c.Nick()
			}
		case "channels":
			ch := []string{}
			if c != nil {
				ch = c.Channels()
				sort.Strings(ch)
			}
			data = ch
		case "users":
			u := []User{}
			if c != nil {
				if got := c.Users(m.Channel); got != nil {
					u = got
				}
			}
			data = u
		}
		x.send(map[string]any{"type": "result", "id": m.ID, "data": data})
	}
}

// wants reports whether any external plugin listens for event.
func (m *extManager) wants(event string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.procs {
		x.mu.Lock()
		on := x.events[event]
		x.mu.Unlock()
		if on {
			return true
		}
	}
	return false
}

func (m *extManager) dispatch(event string, data map[string]any) {
	m.mu.Lock()
	procs := append([]*extProc(nil), m.procs...)
	m.mu.Unlock()
	for _, x := range procs {
		x.mu.Lock()
		on := x.events[event]
		x.mu.Unlock()
		if on {
			x.send(map[string]any{"type": "event", "event": event, "data": data})
		}
	}
}

// runCommand passes /name to the external plugin that added it.
func (m *extManager) runCommand(c *Conn, buffer, name, args string) bool {
	name = strings.ToLower(name)
	m.mu.Lock()
	procs := append([]*extProc(nil), m.procs...)
	m.mu.Unlock()
	for _, x := range procs {
		x.mu.Lock()
		has := x.commands[name]
		x.mu.Unlock()
		if has {
			x.send(map[string]any{"type": "command", "data": map[string]any{
				"command": name, "args": args, "argv": strings.Fields(args), "channel": buffer, "target": buffer,
				"server": c.cfg.Name, "serverId": c.cfg.ID, "me": c.Nick(), "isChannel": c.isChannel(buffer),
			}})
			return true
		}
	}
	return false
}

func (m *extManager) commandNames() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []string{}
	for _, x := range m.procs {
		x.mu.Lock()
		for name := range x.commands {
			out = append(out, name)
		}
		x.mu.Unlock()
	}
	return out
}

// ---------- Settings ----------

// ExternalPlugins lists the programs from Settings and whether each is running.
func (a *App) ExternalPlugins() []ExternalPluginStatus {
	m := a.plugins.ext
	out := []ExternalPluginStatus{}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, cfg := range a.store.Get().ExternalPlugins {
		st := ExternalPluginStatus{ExternalPlugin: cfg}
		for _, x := range m.procs {
			if x.cfg.ID == cfg.ID {
				st.Running = true
			}
		}
		if cfg.Enabled && !st.Running {
			st.Error = m.errors[cfg.ID]
		}
		out = append(out, st)
	}
	return out
}

// addExternalPlugin stores a program the user chose and confirmed, and starts it.
func (a *App) addExternalPlugin(path string) {
	a.store.Update(func(c *Config) {
		for _, e := range c.ExternalPlugins {
			if normPath(e.Path) == normPath(path) {
				return
			}
		}
		c.ExternalPlugins = append(c.ExternalPlugins, ExternalPlugin{ID: newID(), Name: filepath.Base(path), Path: path, Enabled: true})
	})
	a.plugins.ext.restart()
}

// SetExternalPluginEnabled turns one of the listed programs on or off.
func (a *App) SetExternalPluginEnabled(id string, on bool) {
	a.store.Update(func(c *Config) {
		for i := range c.ExternalPlugins {
			if c.ExternalPlugins[i].ID == id {
				c.ExternalPlugins[i].Enabled = on
			}
		}
	})
	a.plugins.ext.restart()
}

// RemoveExternalPlugin stops a program and takes it off the list (the file stays).
func (a *App) RemoveExternalPlugin(id string) {
	a.store.Update(func(c *Config) {
		keep := c.ExternalPlugins[:0:0]
		for _, e := range c.ExternalPlugins {
			if e.ID != id {
				keep = append(keep, e)
			}
		}
		c.ExternalPlugins = keep
	})
	a.plugins.ext.restart()
}
