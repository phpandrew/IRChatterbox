//go:build !android && !ios

package core

import (
	"path/filepath"
	"runtime"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// AddExternalPlugin lets the user pick a program with the system's file chooser, asks them to
// confirm in a system dialog, and then adds and starts it. Both steps happen outside the
// window on purpose: nothing running inside it (a script, a web page shown in a preview) can
// choose a program or say yes for the user. Returns an error to show, or "".
func (a *App) AddExternalPlugin() string {
	filters := []wruntime.FileFilter{{DisplayName: "Programs and scripts", Pattern: "*.exe;*.bat;*.cmd;*.py;*.js;*.mjs;*.rb;*.ps1;*.sh"}, {DisplayName: "All files", Pattern: "*.*"}}
	if runtime.GOOS != "windows" {
		filters = nil // programs usually have no extension there
	}
	p, err := wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{Title: "Choose the plugin program", Filters: filters})
	if err != nil {
		return err.Error()
	}
	if p == "" {
		return ""
	}
	if _, err := extCommand(p); err != nil {
		return "That file can't be used: " + err.Error()
	}
	answer, err := wruntime.MessageDialog(a.ctx, wruntime.MessageDialogOptions{
		Type:  wruntime.QuestionDialog,
		Title: "Run this program as a plugin?",
		Message: filepath.Base(p) + "\n" + p + "\n\nIRChatterbox will start this program now and every time it opens. " +
			"Unlike script plugins it is not sandboxed: it can read your files, use the network and do anything else you can. " +
			"Only add programs you wrote or trust.",
		Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No",
	})
	if err != nil || answer != "Yes" {
		return ""
	}
	a.addExternalPlugin(p)
	return ""
}
