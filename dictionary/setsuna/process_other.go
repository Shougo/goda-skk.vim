//go:build !windows

package setsuna

import "os/exec"

const engineName = "setsuna-engine"

// hideWindow is for MS-Windows.
func hideWindow(*exec.Cmd) {}
