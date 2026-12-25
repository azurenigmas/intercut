//go:build !(js && wasm)

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// runFlags is the parsed command line after defaults. Keeping validation in
// one place lets the CLI reject conflicting modes and destinations before any
// capture, file or window is created.
type runFlags struct {
	configPath      string
	tracePath       string
	compare         bool
	checkRoom       string
	replay          bool
	noOfficial      bool
	replayDuration  time.Duration
	silent          bool
	exportReplay    string
	clipLength      time.Duration
	clipAt          time.Duration
	chatStdin       bool
	headless        bool
	highlightLog    string
	exportHighlight string
	includeText     bool
	clipLengthSet   bool
	clipAtSet       bool
}

func (f runFlags) highlightMode() bool { return f.exportHighlight != "" }

func (f runFlags) headlessMode() bool {
	return f.headless || f.replay || f.tracePath != "" || f.exportReplay != "" || f.chatStdin ||
		f.highlightLog != "" || f.exportHighlight != ""
}

func validateRunFlags(f runFlags) error {
	checkMode := f.checkRoom != "" || f.compare
	if checkMode {
		if f.replay || f.tracePath != "" || f.exportReplay != "" || f.exportHighlight != "" ||
			f.highlightLog != "" || f.includeText || f.chatStdin {
			return errors.New("查房或登录对比不能与回放、日志或导出模式混用")
		}
	}
	if f.exportReplay != "" && f.exportHighlight != "" {
		return errors.New("回看导出与高能导出不能同时使用")
	}
	if f.includeText && f.highlightLog == "" && f.exportHighlight == "" {
		return errors.New("-highlight-include-text 须同时指定 -highlight-log 或 -export-highlight")
	}
	if f.highlightMode() {
		if f.clipAt < 0 {
			return errors.New("高能导出的 -clip-at 不能为负数")
		}
		if f.clipLengthSet {
			return errors.New("高能导出不能同时指定 -clip-length")
		}
	}
	if f.exportReplay != "" {
		if f.clipLength < time.Second || f.clipLength > time.Minute || (f.clipAt != 0 && f.clipAt < f.clipLength) {
			return errors.New("回看片段须为 1–60 秒，自动导出位置不能早于片段长度")
		}
	}
	if f.replay && f.clipAt < 0 {
		return errors.New("-clip-at 不能为负数")
	}
	return nil
}

type outputPath struct {
	label string
	path  string
}

// validateOutputPaths rejects collisions between trace, derived PCM trace,
// export directories, their ZIP siblings and the independent highlight log.
// It also requires every export destination and the log file to be new.
func validateOutputPaths(f runFlags) error {
	var outputs []outputPath
	if f.tracePath != "" {
		outputs = append(outputs, outputPath{"trace", f.tracePath})
		if f.replay {
			audio := strings.TrimSuffix(f.tracePath, filepath.Ext(f.tracePath)) + ".f32le"
			outputs = append(outputs, outputPath{"节目 PCM trace", audio})
		}
	}
	if f.exportReplay != "" {
		outputs = append(outputs, outputPath{"回看导出目录", f.exportReplay},
			outputPath{"回看导出 ZIP", f.exportReplay + ".zip"})
	}
	if f.exportHighlight != "" {
		outputs = append(outputs, outputPath{"高能导出目录", f.exportHighlight},
			outputPath{"高能导出 ZIP", f.exportHighlight + ".zip"})
	}
	if f.highlightLog != "" {
		outputs = append(outputs, outputPath{"高能日志", f.highlightLog})
	}
	if len(outputs) == 0 {
		return nil
	}
	type resolved struct {
		outputPath
		abs string
	}
	list := make([]resolved, 0, len(outputs))
	for _, out := range outputs {
		abs, err := filepath.Abs(out.path)
		if err != nil {
			return fmt.Errorf("%s路径无效 %s：%w", out.label, out.path, err)
		}
		list = append(list, resolved{out, filepath.Clean(abs)})
	}
	for i := range list {
		for j := i + 1; j < len(list); j++ {
			if pathsCollide(list[i].abs, list[j].abs) {
				return fmt.Errorf("%s与%s路径冲突：%s", list[i].label, list[j].label, list[i].abs)
			}
		}
	}
	for _, out := range outputs {
		switch out.label {
		case "高能日志":
			if _, err := os.Lstat(out.path); err == nil {
				return fmt.Errorf("高能日志必须使用新文件：%s", out.path)
			} else if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("检查高能日志路径失败 %s：%w", out.path, err)
			}
		case "回看导出目录", "回看导出 ZIP", "高能导出目录", "高能导出 ZIP":
			if _, err := os.Lstat(out.path); err == nil {
				return fmt.Errorf("%s已存在：%s", out.label, out.path)
			} else if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("检查%s失败 %s：%w", out.label, out.path, err)
			}
		}
	}
	return nil
}

func pathsCollide(a, b string) bool {
	eq := func(x, y string) bool {
		if runtime.GOOS == "windows" {
			return strings.EqualFold(x, y)
		}
		return x == y
	}
	if eq(a, b) {
		return true
	}
	return pathWithin(a, b, eq) || pathWithin(b, a, eq)
}

func pathWithin(parent, child string, eq func(string, string) bool) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil || rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !eq(rel, "..")
}
