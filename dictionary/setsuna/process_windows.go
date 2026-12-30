package setsuna

import (
	"os/exec"
	"syscall"
)

const engineName = "setsuna-engine.exe"

// createNoWindow is CREATE_NO_WINDOW.
const createNoWindow = 0x08000000

// hideWindow keeps the console of cmd from showing over a graphical editor.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
