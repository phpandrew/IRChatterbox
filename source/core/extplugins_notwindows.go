//go:build !windows

package core

import "os/exec"

func hideChildWindow(cmd *exec.Cmd) {}
