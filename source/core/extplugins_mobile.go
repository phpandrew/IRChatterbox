//go:build android || ios

package core

// Phones can't start other programs, so external plugins are a desktop feature.
func init() { externalUnavailable = true }

func (a *App) AddExternalPlugin() string { return "External plugins need the desktop app." }
