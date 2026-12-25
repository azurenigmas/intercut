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

// UpdateService bridges MyGo's signed auto-updater into the Version & Update UI.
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

func versionCapsuleText(st *State) string {
	base := buildVersion(st)
	v := st.updateState.Get()
	switch v.Status {
	case UpdateAvailable:
		if ver := formatVersionTag(v.Version); ver != "" {
			return base + " · 新版本 " + ver
		}
		return base + " · 有新版本"
	case UpdateDownloading:
		if v.Total > 0 {
			pct := min(100, max(0, int(v.Downloaded*100/v.Total)))
			return fmt.Sprintf("%s · 更新 %d%%", base, pct)
		}
		return base + " · 更新中"
	case UpdateReady:
		return base + " · 待重启"
	default:
		return base
	}
}

func versionCapsuleTone(st *State) components.BadgeTone {
	switch st.updateState.Get().Status {
	case UpdateReady:
		return components.BadgeSuccess
	case UpdateError:
		return components.BadgeDanger
	default:
		return components.BadgeAccent
	}
}

func versionCapsuleDot(st *State) bool {
	switch st.updateState.Get().Status {
	case UpdateAvailable, UpdateDownloading, UpdateReady:
		return true
	default:
		return false
	}
}

func versionDialog(ctx context.Context, st *State) {
	ui.Dialog(st.versionOpen, func(panel ui.Element) {
		c := ui.Current()
		taps := 0
		var resetTap func()
		ui.OnCleanup(func() {
			if resetTap != nil {
				resetTap()
			}
		})
		tapVersion := func() {
			if resetTap != nil {
				resetTap()
			}
			taps++
			if taps >= 5 {
				taps = 0
				st.versionOpen.Set(false)
				st.setPage(Specimen)
				return
			}
			resetTap = c.After(2*time.Second, func() {
				taps = 0
				resetTap = nil
			})
		}

		currentVer := buildVersion(st)

		panel.Label("版本与更新").Style(
			s.Width(472), s.Gap(theme.Space12), s.Padding(theme.Space20),
			ui.Animate(motion.Dialog),
			s.Enter(s.Opacity(0), s.Y(theme.Space10), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Y(theme.Space06), s.Scale(0.97)),
			s.Dynamic(func() s.Attr {
				return s.Of(
					s.Background(st.Theme.Palette.Get().Surface.Elevated),
					s.Radius(st.Theme.Controls.Get().PanelRadius),
				)
			}),
		)

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			components.DialogTitle(st.Theme, "版本与更新")
			components.IconButton(st.Theme, components.IconButtonOptions{
				Label:   "关闭版本与更新",
				Icon:    icons.X,
				Size:    components.CompactButton,
				Round:   true,
				OnClick: func() { st.versionOpen.Set(false) },
			})
		})

		// Unified identity + update card
		components.InsetWell(st.Theme, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
				if bmp := icons.AppIcon(); bmp != nil {
					ui.Image(bmp).Fit(ui.Contain).Style(s.NoShrink(true), s.Dynamic(func() s.Attr {
						d := st.Theme.Controls.Get().Height + theme.Space12
						return s.Of(s.Width(d), s.Height(d))
					}))
				}
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
					components.Label(st.Theme, "Intercut", theme.TextSubhead, false).Style(s.FontWeight(s.Semibold))
					components.BadgeButton(st.Theme, "当前版本号", currentVer, components.BadgeAccent, tapVersion)
				})
			})
			components.HairlineH(st.Theme)
			updateSection(ctx, st)
		}).Style(s.Width(s.Fill))

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End)).Children(func() {
			components.Button(st.Theme, components.ButtonOptions{
				Label:   "完成",
				Kind:    components.PrimaryButton,
				OnClick: func() { st.versionOpen.Set(false) },
			})
		})
	})
}

func classifyUpdateError(detail string) (summary, hint string) {
	lower := strings.ToLower(detail)
	switch {
	case strings.Contains(lower, "404") || strings.Contains(lower, "not found"):
		return "暂未找到已发布的更新", "当前仓库可能尚未发布正式版本，或更新源暂不可用。"
	case strings.Contains(lower, "no response") || strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded"):
		return "连接更新服务器超时", "请检查网络连接或代理设置后重试。"
	case strings.Contains(lower, "tls") || strings.Contains(lower, "certificate") || strings.Contains(lower, "x509"):
		return "安全连接验证失败", "请检查系统时间或网络代理证书设置。"
	case strings.Contains(lower, "403") || strings.Contains(lower, "429") || strings.Contains(lower, "rate limit"):
		return "请求被限制或拒绝", "请稍后再试。"
	case strings.Contains(lower, "no such host") || strings.Contains(lower, "connection refused") || strings.Contains(lower, "network") || strings.Contains(lower, "eof"):
		return "无法连接更新服务器", "请确认网络连接正常后重试。"
	default:
		return "检查更新失败", "请稍后重试，或展开详情查看完整信息。"
	}
}

func updateSection(ctx context.Context, st *State) {
	if st.Updater == nil {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space02)).Children(func() {
				components.Label(st.Theme, "软件更新", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
				components.Label(st.Theme, "当前版本未启用自动更新", theme.TextSmall, true)
			})
		})
		return
	}

	snap := st.updateState
	// Probe once per mount because MyGo Updater.Enabled() checks directory writability.
	disabled := snap.Peek().Status == UpdateIdle && !st.Updater.Enabled()
	displaySnap := func() UpdateSnapshot {
		v := snap.Get()
		if v.Status == UpdateIdle && disabled {
			v.Status = UpdateDisabled
		}
		return v
	}
	errorOpen := ui.NewSignal(false)
	ui.Watch(func() UpdateStatus { return displaySnap().Status }, func(next, _ UpdateStatus) {
		if next != UpdateError {
			errorOpen.Set(false)
		}
	})

	progress := motion.Follow(func() float32 {
		v := displaySnap()
		if v.Status == UpdateReady {
			return 1
		}
		if v.Status != UpdateDownloading || v.Total <= 0 {
			return 0
		}
		return min(1, max(0, float32(v.Downloaded)/float32(v.Total)))
	})

	statusLine := func() string {
		v := displaySnap()
		switch v.Status {
		case UpdateChecking:
			return "正在检查更新…"
		case UpdateUpToDate:
			return "当前已是最新版本"
		case UpdateAvailable:
			if ver := formatVersionTag(v.Version); ver != "" {
				return "发现新版本 " + ver
			}
			return "发现可用新版本"
		case UpdateDownloading:
			if v.Total > 0 {
				return fmt.Sprintf("正在下载 · %s / %s", formatBytesMB(v.Downloaded), formatBytesMB(v.Total))
			}
			return "正在下载更新…"
		case UpdateReady:
			if ver := formatVersionTag(v.Version); ver != "" {
				return ver + " 已就绪，重启后生效"
			}
			return "更新已就绪，重启后生效"
		case UpdateDisabled:
			if v.Detail != "" {
				return v.Detail
			}
			return "当前版本未启用自动更新"
		case UpdateError:
			if v.Detail != "" {
				summary, hint := classifyUpdateError(v.Detail)
				return summary + "。" + hint
			}
			return "检查更新失败，请稍后重试"
		default:
			return "检查是否有新版本"
		}
	}

	badgeText := func() string {
		v := displaySnap()
		switch v.Status {
		case UpdateAvailable:
			if ver := formatVersionTag(v.Version); ver != "" {
				return "新版本 " + ver
			}
			return "有更新"
		case UpdateReady:
			return "待重启"
		case UpdateUpToDate:
			return "最新"
		default:
			return ""
		}
	}

	badgeTone := func() components.BadgeTone {
		switch displaySnap().Status {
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

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space12)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space02)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
				components.Label(st.Theme, "软件更新", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
				ui.Show(func() bool { return badgeText() != "" }, func() {
					components.DynamicBadge(st.Theme, badgeText, badgeTone)
				})
			})
			ui.Text(statusLine).Style(
				s.Width(s.Fill),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					sz := st.Theme.Settings.Get().UIFontSize
					col := st.Theme.Palette.Get().Text.Muted
					if displaySnap().Status == UpdateError {
						col = st.Theme.Palette.Get().Status.Danger.Foreground
					}
					return s.Of(
						s.FontSize(theme.TextSmall.Size(sz)),
						s.FixedLineHeight(theme.TextSmall.LineHeight(sz)+2),
						s.TextColor(col),
					)
				}),
			).ContentTransition(motion.TextMorph)
		})

		ui.Row().Style(s.Align(s.Center), s.NoShrink(true), s.Gap(theme.Space08)).Children(func() {
			ui.DynamicOn(func() UpdateStatus { return displaySnap().Status }, func(status UpdateStatus) {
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
							v := displaySnap()
							if v.Total <= 0 {
								return "0%"
							}
							pct := min(100, max(0, int(v.Downloaded*100/v.Total)))
							return fmt.Sprintf("%d%%", pct)
						}).Style(
							s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"), s.FontWeight(s.Medium),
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
							Kind:    components.PrimaryButton,
							OnClick: func() { st.Updater.Install(ctx, snap.Set) },
						})
					case UpdateReady:
						components.Button(st.Theme, components.ButtonOptions{
							Label:   "立即重启",
							Kind:    components.PrimaryButton,
							OnClick: st.Updater.Relaunch,
						})
					case UpdateError:
						components.Button(st.Theme, components.ButtonOptions{
							Label:   "重试",
							Tooltip: "重新检查更新",
							OnClick: func() { st.Updater.Check(ctx, snap.Set) },
						})
					default:
						components.Button(st.Theme, components.ButtonOptions{
							Label:    "检查更新",
							Disabled: func() bool { return status == UpdateDisabled },
							OnClick:  func() { st.Updater.Check(ctx, snap.Set) },
						})
					}
				})
			})
		})
	})

	// Animated GPU progress rail while downloading an update.
	ui.Show(func() bool { return displaySnap().Status == UpdateDownloading }, func() {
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

	// Expandable raw error details for troubleshooting without single-line truncation.
	ui.Show(func() bool {
		v := displaySnap()
		return v.Status == UpdateError && strings.TrimSpace(v.Detail) != ""
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space06)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				components.Button(st.Theme, components.ButtonOptions{
					Label: "错误详情",
					Text: func() string {
						if errorOpen.Get() {
							return "收起详情"
						}
						return "查看详情"
					},
					TrailingIconFunc: func() icons.Name {
						if errorOpen.Get() {
							return icons.ChevronUp
						}
						return icons.ChevronDown
					},
					Kind:    components.SubtleButton,
					Size:    components.CompactButton,
					OnClick: func() { errorOpen.Set(!errorOpen.Peek()) },
				})
				ui.Show(errorOpen.Get, func() {
					components.Button(st.Theme, components.ButtonOptions{
						Label:   "复制详情",
						Kind:    components.SubtleButton,
						Size:    components.CompactButton,
						Tooltip: "复制完整错误信息",
						OnClick: func() {
							c := ui.Current()
							c.Clipboard().SetText(snap.Peek().Detail)
							c.Toast("已复制错误详情")
						},
					})
				})
			})
			ui.Show(errorOpen.Get, func() {
				ui.Box().Style(
					s.Width(s.Fill),
					s.Padding(theme.Space08, theme.Space10),
					s.BorderWidth(theme.Rim),
					ui.Animate(motion.Fade),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					s.Dynamic(func() s.Attr {
						p := st.Theme.Palette.Get()
						return s.Of(
							s.Radius(st.Theme.Controls.Get().InnerRadius),
							s.Background(p.Surface.Background),
							s.BorderColor(p.Border.Subtle),
						)
					}),
				).Children(func() {
					ui.Text(func() string { return strings.TrimSpace(displaySnap().Detail) }).Style(
						s.Width(s.Fill),
						s.Font(theme.MonoFontFamily),
						s.Dynamic(func() s.Attr {
							sz := st.Theme.Settings.Get().UIFontSize
							return s.Of(
								s.FontSize(theme.TextCaption.Size(sz)),
								s.FixedLineHeight(theme.TextCaption.LineHeight(sz)+2),
								s.TextColor(st.Theme.Palette.Get().Text.Muted),
							)
						}),
					)
				})
			})
		})
	})

	// Animated release-notes preview card when a newer version is available.
	ui.Show(func() bool {
		v := displaySnap()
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
					d := displaySnap().Date
					if d.IsZero() {
						return ""
					}
					return d.Format("2006-01-02")
				}, theme.TextCaption, true).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
			})
			ui.Text(func() string { return strings.TrimSpace(displaySnap().Notes) }).Style(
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
}
