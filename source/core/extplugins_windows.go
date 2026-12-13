package core

import (
	"os/exec"
	"syscall"
)

// hideChildWindow keeps a console program from flashing a terminal window.
func hideChildWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
