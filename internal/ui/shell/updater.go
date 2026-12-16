package shell

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// UpdateStatus describes the lifecycle of an in-app signed update check/install.
type UpdateStatus uint8

const (
	UpdateIdle UpdateStatus = iota
	UpdateChecking
	UpdateUpToDate
	UpdateAvailable
	UpdateDownloading
	UpdateReady
	UpdateDisabled
	UpdateError
)

// UpdateSnapshot carries the latest state emitted by an UpdateService.
type UpdateSnapshot struct {
	Status     UpdateStatus
	Version    string
	Notes      string
	Date       time.Time
	Downloaded int64
	Total      int64
	Detail     string
}

// UpdateService bridges MyGo's signed auto-updater into the Settings UI.
type UpdateService interface {
	Enabled() bool
	CurrentVersion() string
	Check(ctx context.Context, onChange func(UpdateSnapshot))
	Install(ctx context.Context, onChange func(UpdateSnapshot))
	Relaunch()
}

func formatVersionTag(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return "v" + v[1:]
	}
	return "v" + v
}

func formatBytesMB(n int64) string {
	if n <= 0 {
		return "0.0 MB"
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

func updateSettings(ctx context.Context, st *State) {
	if st.Updater == nil {
		return
	}
	currentVer := formatVersionTag(st.Updater.CurrentVersion())
	if currentVer == "" {
		currentVer = buildVersion(st)
	}
	snap := st.updateState

	// Initialize disabled status once if self-update is unavailable in this build.
	if snap.Peek().Status == UpdateIdle && !st.Updater.Enabled() {
		snap.Set(UpdateSnapshot{Status: UpdateDisabled})
	}

	progress := motion.Follow(func() float32 {
		v := snap.Get()
		if v.Status == UpdateReady {
			return 1
		}
		if v.Status != UpdateDownloading || v.Total <= 0 {
			return 0
		}
		return min(1, max(0, float32(v.Downloaded)/float32(v.Total)))
	})

	statusLine := func() string {
		v := snap.Get()
		switch v.Status {
		case UpdateChecking:
			return "正在连接 GitHub Releases 检查更新…"
		case UpdateUpToDate:
			return "当前已是最新版本"
		case UpdateAvailable:
			if ver := formatVersionTag(v.Version); ver != "" {
				return "发现新版本 " + ver + "，点击即可下载并签名校验"
			}
			return "发现可用新版本"
		case UpdateDownloading:
			if v.Total > 0 {
				return fmt.Sprintf("正在下载并校验签名 · %s / %s", formatBytesMB(v.Downloaded), formatBytesMB(v.Total))
			}
			return "正在下载并校验签名…"
		case UpdateReady:
			if ver := formatVersionTag(v.Version); ver != "" {
				return ver + " 已就绪，重启 Intercut 后生效"
			}
			return "更新已就绪，重启 Intercut 后生效"
		case UpdateDisabled:
			if v.Detail != "" {
				return v.Detail
			}
			return "使用官方安装包安装后即可启用应用内签名更新"
		case UpdateError:
			if v.Detail != "" {
				return "检查失败：" + v.Detail
			}
			return "检查更新失败，请稍后重试"
		default:
			return "自动从 GitHub Releases 获取已签名版本与增量补丁"
		}
	}

	badgeText := func() string {
		v := snap.Get()
		switch v.Status {
		case UpdateAvailable:
			if ver := formatVersionTag(v.Version); ver != "" {
				return "新版本 " + ver
			}
			return "有更新"
		case UpdateReady:
			return "待重启"
		case UpdateUpToDate:
			return currentVer + " · 最新"
		default:
			return currentVer
		}
	}

	badgeTone := func() components.BadgeTone {
		switch snap.Get().Status {
		case UpdateAvailable, UpdateDownloading:
			return components.BadgeAccent
		case UpdateReady, UpdateUpToDate:
			return components.BadgeSuccess
		case UpdateError:
			return components.BadgeDanger
		default:
			return components.BadgeNeutral
		}
	}

	components.InsetWell(st.Theme, func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space04)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
					components.Label(st.Theme, "软件更新", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
					components.DynamicBadge(st.Theme, badgeText, badgeTone)
				})
				components.Label(st.Theme, statusLine, theme.TextSmall, true).
					Style(s.FontFeatures("tnum")).
					ContentTransition(motion.TextMorph)
			})

			ui.Row().Style(s.Align(s.Center), s.NoShrink(true), s.Gap(theme.Space08)).Children(func() {
				ui.DynamicOn(func() UpdateStatus { return snap.Get().Status }, func(status UpdateStatus) {
					ui.Row().Style(
						s.Align(s.Center), s.Gap(theme.Space08),
						ui.Animate(motion.Fade),
						s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
					).Children(func() {
						switch status {
						case UpdateChecking:
							loading.Ring(loading.Options{Size: 16, Color: st.Theme.Palette.Peek().Accent.Foreground}).Label("检查更新中")
						case UpdateDownloading:
							ui.Text(func() string {
								v := snap.Get()
								if v.Total <= 0 {
									return "0%"
								}
								pct := min(100, max(0, int(v.Downloaded*100/v.Total)))
								return fmt.Sprintf("%d%%", pct)
							}).Style(
								s.Font(theme.MonoFontFamily), s.FontFeatures("tnum"), s.FontWeight(s.Medium),
								s.Dynamic(func() s.Attr {
									sz := st.Theme.Settings.Get().UIFontSize
									return s.Of(
										s.FontSize(theme.TextLabel.Size(sz)),
										s.FixedLineHeight(theme.TextLabel.LineHeight(sz)),
										s.TextColor(st.Theme.Palette.Get().Accent.Foreground),
									)
								}),
							).ContentTransition(motion.RollingNumber)
						case UpdateAvailable:
							components.Button(st.Theme, components.ButtonOptions{
								Label:   "立即更新",
								Icon:    icons.ArrowUp,
								Kind:    components.PrimaryButton,
								OnClick: func() { st.Updater.Install(ctx, snap.Set) },
							})
						case UpdateReady:
							components.Button(st.Theme, components.ButtonOptions{
								Label:   "立即重启",
								Icon:    icons.Refresh,
								Kind:    components.PrimaryButton,
								OnClick: st.Updater.Relaunch,
							})
						default:
							components.Button(st.Theme, components.ButtonOptions{
								Label:    "检查更新",
								Icon:     icons.Refresh,
								Disabled: func() bool { return status == UpdateDisabled },
								OnClick:  func() { st.Updater.Check(ctx, snap.Set) },
							})
						}
					})
				})
			})
		})

		// Animated GPU progress rail while downloading/verifying an update.
		ui.Show(func() bool { return snap.Get().Status == UpdateDownloading }, func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Gap(theme.Space06), s.Padding(theme.Space04, 0, 0, 0),
				ui.Animate(motion.PageContent),
				s.Enter(s.Opacity(0), s.Y(theme.Space04)),
				s.Exit(s.Opacity(0)),
			).Children(func() {
				bar := ui.Box().Label("更新下载进度").Style(s.Width(s.Fill), s.Height(theme.Space06)).Draw(func(p *ui.Painter, r ui.Rect) {
					if r.Empty() {
						return
					}
					pal := st.Theme.Palette.Peek()
					rad := r.H * 0.5
					p.Fill(r, pal.Surface.Background, rad)
					frac := min(1, max(0, progress.Peek()))
					if w := r.W * frac; w >= 1 {
						fill := ui.Rect{X: r.X, Y: r.Y, W: max(r.H, w), H: r.H}
						p.FillGradient(fill, ui.LinearGradient{
							Angle: 90,
							From:  pal.Accent.Pressed,
							To:    pal.Accent.Foreground,
						}, rad)
					}
				})
				ui.Effect(func() { progress.Get(); st.Theme.Palette.Get(); bar.Repaint() })
			})
		})

		// Animated release-notes preview card when a newer version is available.
		ui.Show(func() bool {
			v := snap.Get()
			return v.Status == UpdateAvailable && strings.TrimSpace(v.Notes) != ""
		}, func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Gap(theme.Space08), s.Padding(theme.Space04, 0, 0, 0),
				ui.Animate(motion.PageContent),
				s.Enter(s.Opacity(0), s.Y(theme.Space06)),
				s.Exit(s.Opacity(0), s.Y(-theme.Space04)),
			).Children(func() {
				components.HairlineH(st.Theme)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					components.Label(st.Theme, "更新内容", theme.TextCaption, true).Style(s.FontWeight(s.Medium))
					components.Label(st.Theme, func() string {
						d := snap.Get().Date
						if d.IsZero() {
							return ""
						}
						return d.Format("2006-01-02")
					}, theme.TextCaption, true).Style(s.Font(theme.MonoFontFamily), s.FontFeatures("tnum"))
				})
				ui.Text(func() string { return strings.TrimSpace(snap.Get().Notes) }).Style(
					s.Width(s.Fill),
					s.Dynamic(func() s.Attr {
						sz := st.Theme.Settings.Get().UIFontSize
						return s.Of(
							s.FontSize(theme.TextSmall.Size(sz)),
							s.FixedLineHeight(theme.TextSmall.LineHeight(sz)+2),
							s.TextColor(st.Theme.Palette.Get().Text.Default),
						)
					}),
				)
			})
		})
	})
}
