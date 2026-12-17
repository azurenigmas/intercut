package shell

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

const unsupportedInput = "仅支持虎牙、斗鱼、抖音、B站直播间或本地媒体文件"
const importToastPrefix = "intercut.clipboard-import:"
const importLifetime = 3500 * time.Millisecond

type importOffer struct {
	key   string
	input platform.Input
}

type sourceFlight string

// ClipboardText is called by the native window after debouncing clipboard events.
func (st *State) ClipboardText(text string) { st.clipboardText.Set(text) }

func (st *State) blockStageImport() bool {
	return st.Page.Peek() != Preferences && ui.Untrack(st.nonMatchOnly)
}

func (st *State) considerClipboard(raw string) {
	if (st.Page.Peek() != Stage && st.Page.Peek() != Preferences) || !st.ClipboardWatch.Peek() || st.blockStageImport() {
		st.offer.Set(importOffer{})
		return
	}
	libraryOnly := st.Page.Peek() == Preferences
	casters := st.Workspace.Peek().Casters
	if libraryOnly {
		casters = favorites(st.Workspace.Peek())
	}
	for _, input := range platform.RoomInputs(raw) {
		key := inputKey(input)
		if st.dismissed[key] || slices.ContainsFunc(casters, func(c config.Caster) bool { return casterKey(c) == key && (libraryOnly || c.Enabled && !c.Muted) }) {
			continue
		}
		st.closePaste()
		st.offer.Set(importOffer{key, input})
		return
	}
	st.offer.Set(importOffer{})
}

func (st *State) dismissOffer() {
	if offer := st.offer.Peek(); offer.key != "" {
		st.dismissed[offer.key] = true
		st.offer.Set(importOffer{})
	}
}

func saveError(c *ui.Context, err error) {
	c.AddToast(ui.Toast{ID: "workspace-save", Title: "工作区保存失败", Description: err.Error(), Type: "error"})
}

func submitLinks(c *ui.Context, ctx context.Context, st *State, raw string, done func(string)) {
	if strings.TrimSpace(raw) == "" || st.blockStageImport() {
		done("")
		return
	}
	libraryOnly := st.Page.Peek() == Preferences
	go func() {
		inputs := platform.ImportInputs(ctx, raw)
		if ctx.Err() != nil {
			return
		}
		c.Post(func() {
			if ctx.Err() != nil {
				return
			}
			// Short link expansion can finish after content verification.
			if !libraryOnly && ui.Untrack(st.nonMatchOnly) {
				done("")
				return
			}
			switch n, err := st.importRooms(inputs, libraryOnly); {
			case err != nil:
				saveError(c, err)
				done("")
			case len(inputs) == 0:
				if st.Page.Peek() == Stage {
					pasteMessage(st, unsupportedInput)
				} else {
					c.Toast(unsupportedInput)
				}
				done("")
			case n == 0 && !libraryOnly:
				if st.Page.Peek() == Stage {
					pasteMessage(st, "该信源已在导播列表中")
				} else {
					c.Toast("该信源已在导播列表中")
				}
				done(inputKey(inputs[0]))
			default:
				done(inputKey(inputs[0]))
			}
		})
	}()
}

func dropText(drop transfer.Drop) string {
	if files, err := drop.Data.Files(); err == nil && len(files) > 0 {
		return strings.Join(files, "\n")
	}
	if urls, err := drop.Data.URLs(); err == nil && len(urls) > 0 {
		return strings.Join(urls, "\n")
	}
	if b, err := drop.Data.Read(transfer.Text); err == nil {
		return string(b)
	}
	return ""
}

func importToasts(st *State, viewport func() ui.Size) {
	c := ui.Current()
	ui.ToastViewportBase(func(v ui.Element) {
		bar := c.TitleBar()
		v.PassThrough(true).Hidden(st.FullScreen.Get).Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Align(s.Center), s.Gap(theme.Space08),
			s.Top(func() s.Length { return s.Px(bar.Get().Height + theme.Space12) }),
		)
	}, func(t ui.ToastParts) {
		if strings.HasPrefix(t.ID, importToastPrefix) {
			if offer := st.offer.Peek(); t.ID == importToastPrefix+offer.key {
				clipboardToast(st, t, offer, viewport)
			}
			return
		}
		store := st.Theme
		if st.Page.Peek() == Stage {
			store = st.StageTheme
		}
		components.ToastCard(store, t)
	})
	type scan struct {
		on   bool
		page Page
		raw  string
	}
	ui.Watch(func() scan {
		return scan{(st.Page.Get() == Stage || st.Page.Get() == Preferences) && st.ClipboardWatch.Get(), st.Page.Get(), st.clipboardText.Get()}
	}, func(v, _ scan) {
		if !v.on {
			st.clipboardText.Set("")
		}
		st.considerClipboard(v.raw)
	})
	// Unlocking the non-match dock re-offers the link already on the clipboard.
	ui.Watch(st.nonMatchOnly, func(locked, prev bool) {
		if prev && !locked {
			st.considerClipboard(st.clipboardText.Peek())
		}
	})
	ui.Watch(st.offer.Get, func(offer, previous importOffer) {
		if previous.key != "" {
			c.CloseToast(importToastPrefix + previous.key)
		}
		if offer.key == "" {
			return
		}
		room := offer.input.Room
		c.AddToast(ui.Toast{
			ID: importToastPrefix + offer.key, Title: fmt.Sprintf("%s · %s", platformName(room.Platform), room.RoomID),
			Action: "一键导入", Timeout: -1,
			OnClose: func() {
				if st.offer.Peek() == offer {
					st.dismissOffer()
				}
			},
		})
	})
}

func clipboardToast(st *State, t ui.ToastParts, offer importOffer, viewport func() ui.Size) {
	c := ui.Current()
	remaining := importLifetime
	since := c.Now()
	var stop func()
	var hovered, focused bool
	var progress ui.Element
	expire := func() {
		if st.offer.Peek() == offer {
			st.dismissOffer()
		}
	}
	stop = c.After(remaining, expire)
	pause := func() {
		if st.offer.Peek() != offer {
			return
		}
		if (hovered || focused) && stop != nil {
			stop()
			stop = nil
			remaining = max(0, remaining-c.Now().Sub(since))
		} else if !hovered && !focused && stop == nil {
			since = c.Now()
			stop = c.After(remaining, expire)
		}
		progress.Repaint()
	}
	ui.OnCleanup(func() {
		if stop != nil {
			stop()
		}
	})
	// Move the existing toast instead of remounting it: focus and the remaining
	// timeout belong to this offer, independent of the dock's position.
	size := t.Root.Size()
	bar := c.TitleBar()
	components.NoticePanel(t.Root, st.StageTheme).Style(
		s.Dynamic(func() s.Attr {
			if !st.centerImport() {
				return s.Position(s.Relative)
			}
			bounds := viewport()
			card := size.Get()
			title := theme.TextDisplay.LineHeight(st.StageTheme.Settings.Get().UIFontSize)
			top := (bounds.Height+title+theme.Space12-card.Height)/2 - bar.Get().Height - theme.Space12
			return s.Of(s.Position(s.Absolute), s.Top(top), s.Left((bounds.Width-card.Width)/2))
		}),
		s.Overflow(s.Clip), s.Direction(s.Vertical),
	).OnHover(func(in bool) { hovered = in; pause() }).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
			ui.Icon(icons.Link.SVG()).Style(
				ui.Animate(motion.Flight(sourceFlight(offer.key), motion.Panel)),
				s.Dynamic(func() s.Attr {
					sz := st.StageTheme.Controls.Get().InlineIcon + 1
					return s.Of(s.Width(sz), s.Height(sz), s.TextColor(st.StageTheme.Palette.Get().Accent.Foreground))
				}),
			)
			components.NoticeTitle(st.StageTheme, t.Title)
			components.Button(st.StageTheme, components.ButtonOptions{
				Label: t.Action, Kind: components.PrimaryButton, Size: components.CompactButton,
				OnClick: func() {
					if st.offer.Peek() != offer || !st.ClipboardWatch.Peek() {
						return
					}
					// Native clipboard notifications are debounced. Recheck before
					// committing if the clipboard changed during that interval.
					if st.ScanClipboard != nil {
						raw := c.Clipboard().Text()
						if raw != st.clipboardText.Peek() {
							st.ClipboardText(raw)
							return
						}
					}
					st.importFlight.Set(offer.key)
					if n, err := st.importRooms([]platform.Input{offer.input}, st.Page.Peek() == Preferences); err != nil || n == 0 {
						st.importFlight.Set("")
						if err != nil {
							saveError(c, err)
							return
						}
						st.dismissOffer()
						return
					}
					st.dismissOffer()
					c.After(motion.Scene, func() {
						if st.importFlight.Peek() == offer.key {
							st.importFlight.Set("")
						}
					})
				},
			}).OnFocus(func(in bool) { focused = in; pause() })
			t.CloseButton().Label("关闭导入提示").Style(
				s.Dynamic(func() s.Attr {
					m := st.Theme.Controls.Get()
					return s.Of(s.Width(m.InlineHeight), s.Height(m.InlineHeight), s.Radius(m.InlineHeight/2))
				}),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				ui.Animate(motion.Control),
				s.Dynamic(func() s.Attr {
					p := st.StageTheme.Palette.Get()
					return s.Of(
						s.TextColor(p.Stage.Icon),
						s.Hover(s.Background(p.Ghost.Hover), s.TextColor(p.Stage.Text)),
					)
				}),
			).OnFocus(func(in bool) { focused = in; pause() }).Children(func() {
				ui.Icon(icons.X.SVG()).Style(s.Dynamic(func() s.Attr {
					sz := st.StageTheme.Controls.Get().InlineIcon + 1
					return s.Of(s.Width(sz), s.Height(sz))
				}))
			})
		})
		progress = ui.Box().Style(s.Width(s.Fill), s.Height(theme.Rim)).PassThrough(true).
			Draw(func(p *ui.Painter, r ui.Rect) {
				left := remaining
				if stop != nil {
					left -= p.Now().Sub(since)
					if left > 0 && !p.Preferences().ReduceMotion {
						p.AnimationFrameRate(30)
					}
				}
				r.W *= float32(max(0, left)) / float32(importLifetime)
				p.Fill(r, st.StageTheme.Palette.Peek().Accent.Foreground.Alpha(0.75), 0)
			})
	})
}
