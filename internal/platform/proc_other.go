//go:build !windows

package platform

import "os/exec"

func HideWindow(*exec.Cmd) {}
