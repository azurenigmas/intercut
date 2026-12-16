//go:build windows

package platform

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

// HideWindow prevents console helper processes (ffmpeg, ffprobe, sherpa-onnx,
// yt-dlp, streamlink) from flashing a black terminal window when Intercut runs
// as a GUI binary.
func HideWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
