//go:build !(js && wasm)

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// desktopExportRoot returns %USERPROFILE%\Videos\Intercut.
func desktopExportRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法定位用户目录：%w", err)
	}
	return filepath.Join(home, "Videos", "Intercut"), nil
}

// newDesktopExportDir returns a fresh directory path under the desktop export
// root. The directory itself is created by media.WriteReplay.
func newDesktopExportDir(kind string) (string, error) {
	root, err := desktopExportRoot()
	if err != nil {
		return "", err
	}
	return newExportDirAt(root, kind, time.Now())
}

// newExportDirAt is the testable core with explicit root and clock. It names
// intercut-<kind>-YYYYMMDD-HHMMSS, suffixing -2..-99 when the directory or its
// ".zip" already exists. Only the root is created here; the returned directory
// path does not exist yet.
func newExportDirAt(root, kind string, now time.Time) (string, error) {
	switch kind {
	case "highlight", "replay":
	default:
		return "", fmt.Errorf("未知导出类型：%q", kind)
	}
	if root == "" {
		return "", errors.New("导出根目录为空")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	base := fmt.Sprintf("intercut-%s-%s", kind, now.Format("20060102-150405"))
	for attempt := 1; attempt <= 99; attempt++ {
		name := base
		if attempt > 1 {
			name = fmt.Sprintf("%s-%d", base, attempt)
		}
		dir := filepath.Join(root, name)
		if !exportPathTaken(dir) && !exportPathTaken(dir+".zip") {
			return dir, nil
		}
	}
	return "", fmt.Errorf("导出目录编号已用尽：%s", base)
}

// exportPathTaken treats any entry, including an unreadable one, as taken.
func exportPathTaken(path string) bool {
	_, err := os.Lstat(path)
	return err == nil || !errors.Is(err, os.ErrNotExist)
}
