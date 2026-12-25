//go:build !(js && wasm)

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/azurenigmas/intercut/internal/asr"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/ui/shell"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/azurenigmas/intercut/internal/ui/window"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/audio"
)

func runDesktop(path, rosterPath string, ws config.Workspace, silent bool) error {
	roster, err := shell.LoadRoster(rosterPath)
	if err != nil {
		log.Printf("主播库：%v", err)
		roster, _ = shell.LoadRoster("")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var win *mygo.Window
	var session *live.Session
	var failure error
	var starting bool
	var startToken int
	var playing, muted atomic.Bool
	var pumpDone chan struct{}

	mygo.App.WhenReady(func() {
		startDragHelperWarmup()
		win, _ = window.Open(window.Options{
			Theme: theme.DefaultSettings(), Workspace: ws, Roster: roster, Clipboard: true,
			Configure: func(st *shell.State) {
				st.SilentMode = silent
				st.Accounts = &desktopAccounts{host: func() *mygo.Window { return win }, update: func(fn func()) { win.Update(fn) }}
				st.Updater = newDesktopUpdater(func(fn func()) { win.Update(fn) })
				st.Schedule = newDesktopSchedule(func(fn func()) { win.Update(fn) })
				st.Save = func(ws config.Workspace) error { return config.Save(path, ws) }
				st.Apply = func(ws config.Workspace) {
					if session != nil {
						session.SetQuality(ws.Settings.Quality)
						session.SetDelay(ws.Settings.BufferSeconds)
						session.SetVisualMode(ws.Settings.VisualMode)
						session.SetSources(ws.Casters)
					}
				}
				st.Refresh = func() {
					if session != nil {
						session.RequestRefresh()
						return
					}
					// A failed start (for example a missing FFmpeg) retries on refresh.
					if failure != nil && !starting {
						failure = nil
						st.Problem.Set("")
						st.Playback(playing.Load(), muted.Load())
					}
				}
				st.Replay = func() shell.ReplayService {
					if session == nil {
						return nil
					}
					return session
				}
				st.Post = func(fn func()) {
					win.Update(func() {
						if ctx.Err() == nil {
							fn()
						}
					})
				}
				st.NewExportDir = newDesktopExportDir
				st.OpenPath = func(path string) error { return mygo.Shell.OpenPath(path) }
				st.Playback = func(on, mute bool) {
					muted.Store(mute || silent)
					if !on {
						// Leaving the stage pauses playback without tearing down
						// an established session; a start still in flight is
						// invalidated so it cannot land late.
						playing.Store(false)
						if starting {
							startToken++
							starting = false
						}
						return
					}
					if !playing.Load() && session != nil {
						session.RequestRefresh()
					}
					playing.Store(true)
					if session != nil || starting || failure != nil {
						return
					}
					starting = true
					startToken++
					token := startToken
					go func() {
						opts, err := desktopLiveOptions()
						win.Update(func() {
							if ctx.Err() != nil || token != startToken {
								return
							}
							starting = false
							if err != nil {
								failure = err
								st.Problem.Set(failure.Error())
								return
							}
							if !playing.Load() {
								// Cancelled before options resolved: leave failure
								// untouched and start fresh on the next play.
								return
							}
							failure = nil
							current := st.Workspace.Peek()
							opts.Settings = current.Settings
							session = live.New(ctx, opts)
							session.SetSources(current.Casters)
							pumpDone = make(chan struct{})
							go func() {
								defer close(pumpDone)
								presentDesktop(ctx, win, st, session, &playing, &muted, silent)
							}()
						})
					}()
				}
			},
		})
		win.OnClosed(mygo.App.Quit)
	})
	mygo.App.OnQuit(cancel)
	err = mygo.App.Run()
	cancel()
	if pumpDone != nil {
		<-pumpDone
	}
	if session != nil {
		select {
		case <-session.Done():
		case <-time.After(3 * time.Second):
		}
	}
	return err
}

func findTool(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	bundled := filepath.Join("data", "sidecar", "ffmpeg", name+".exe")
	if info, err := os.Stat(bundled); err == nil && !info.IsDir() {
		return bundled, nil
	}
	return "", fmt.Errorf("未在 PATH 或 data/sidecar/ffmpeg 找到 %s", name)
}

func desktopLiveOptions() (live.Options, error) {
	ffmpeg, err := findTool("ffmpeg")
	if err != nil {
		return live.Options{}, fmt.Errorf("找不到 FFmpeg：%w", err)
	}
	ffprobe, err := findTool("ffprobe")
	if err != nil {
		return live.Options{}, fmt.Errorf("找不到 FFprobe：%w", err)
	}
	sc, recognizer := desktopRecognizer()
	return live.Options{
		FFmpeg: ffmpeg, Resolver: roomResolver(ffprobe), Sidecar: recognizer,
		SherpaConfig: sc, VADDLL: vadDLLPath(),
	}, nil
}

func desktopRecognizer() (asr.SidecarConfig, *asr.LiveSherpa) {
	sc, err := asr.DefaultSidecarConfig()
	if err != nil {
		log.Printf("语音识别组件未就绪：%v", err)
		return sc, nil
	}
	recognizer, err := asr.NewLiveSherpa(sc, "data/sidecar/runtime/bin/sherpa-onnx-offline-websocket-server.exe")
	if err != nil {
		log.Printf("ASR 服务未就绪：%v", err)
	}
	return sc, recognizer
}

func vadDLLPath() string {
	path := "data/sidecar/sherpa-onnx/lib/sherpa-onnx-c-api.dll"
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

type silentClock struct {
	available, position int64
	remainder           int64
	last                time.Time
}

func (s *silentClock) tick(now time.Time) time.Duration {
	if !s.last.IsZero() {
		samples := now.Sub(s.last).Nanoseconds()*media.LiveRate + s.remainder
		s.position = min(s.available, s.position+samples/int64(time.Second))
		s.remainder = samples % int64(time.Second)
		if s.position == s.available {
			s.remainder = 0
		}
	}
	s.last = now
	return media.SampleTime(s.position, media.LiveRate)
}

func presentDesktop(ctx context.Context, win *mygo.Window, st *shell.State, session *live.Session,
	playing, muted *atomic.Bool, silent bool) {
	var player *audio.Player
	var decoder *media.LiveDecoder
	closeOutput := func() {
		if player != nil {
			player.SetVolume(0)
			player.Pause()
			decoder.Close()
			player.Close()
			player = nil
			decoder = nil
		}
	}
	defer closeOutput()
	openOutput := func() {
		if silent {
			return
		}
		decoder = media.NewLiveDecoder(ctx, session.PCM())
		player = audio.NewPlayer(decoder)
		player.SetVolume(0)
	}
	openOutput()
	var generation uint64
	var base int64
	// 16 ms polls drift against 30/60 fps (62.5 Hz), periodically holding a
	// frame for an extra tick. Oversample the audio clock only while playing.
	const idleTick = time.Second / 30
	tick := time.NewTicker(idleTick)
	defer tick.Stop()
	var clock silentClock
	var pcm <-chan []float32
	var pending atomic.Bool
	var lastStatus time.Time
	var statuses []live.Status
	var active, wasMuted bool
	var wasStage, lastDiag bool
	var lastDirect bool
	var lastDelay int
	for {
		select {
		case <-ctx.Done():
			return
		case block, ok := <-pcm:
			if !ok {
				pcm = nil
				continue
			}
			clock.available += int64(len(block) / media.LiveChannels)
			if clock.available-clock.position >= media.LiveRate/4 {
				pcm = nil
			}
		case <-tick.C:
			now := time.Now()
			want := playing.Load()
			if next := session.Generation(); next != generation {
				closeOutput()
				pcm = nil
				clock = silentClock{}
				active = false
				tick.Reset(idleTick)
				var ok bool
				base, ok = session.RestartOutput()
				if !ok {
					return
				}
				generation = next
				openOutput()
				continue
			}
			mute := muted.Load()
			ready := session.Ready()
			run := want && ready
			if player != nil {
				if mute != wasMuted || run != active {
					volume := 1.0
					if mute || !run {
						volume = 0
					}
					player.SetVolume(volume)
					wasMuted = mute
				}
				if run && !active {
					player.Play()
				} else if !run && active {
					player.Pause()
				}
			}
			if run != active {
				if run {
					tick.Reset(time.Second / 120)
				} else {
					tick.Reset(idleTick)
				}
			}
			active = run
			if !active {
				pcm = nil
				clock.last = time.Time{}
			}
			if now.Sub(lastStatus) >= 250*time.Millisecond {
				lastStatus = now
				stageVisible := st.StageVisible()
				diag := st.DiagnosticsEnabled()
				if stageVisible {
					current := session.Status()
					statusChanged := !slices.Equal(statuses, current)
					// Timeline history and level data are only computed when
					// technical diagnostics are on; controls still receive the
					// direct flag and applied delay every tick.
					var monitor live.ProgramMonitor
					if diag {
						monitor = session.Monitor()
					} else {
						monitor = session.ControlMonitor()
					}
					wake := !wasStage || diag != lastDiag
					controlChanged := monitor.Direct != lastDirect || monitor.AppliedDelay != lastDelay
					lastDirect, lastDelay = monitor.Direct, monitor.AppliedDelay
					if wake || statusChanged || (run && diag) || controlChanged {
						statuses = current
						epoch := generation
						delivered := monitor
						win.Update(func() {
							if ctx.Err() == nil && epoch == session.Generation() && st.Page.Peek() == shell.Stage {
								st.UpdateMonitor(current, delivered)
							}
						})
					}
				}
				wasStage, lastDiag = stageVisible, diag
			}
			if !active || pending.Load() {
				continue
			}

			var at time.Duration
			var delivered int64
			if silent {
				if clock.available-clock.position < media.LiveRate/4 {
					pcm = session.PCM()
				}
				at, delivered = clock.tick(now), clock.available
			} else {
				at, delivered = player.Position(), decoder.Delivered()
			}
			at += media.SampleTime(base, media.LiveRate)
			delivered += base
			epoch := generation
			frame, changed := session.PictureForGeneration(epoch, at)
			if changed && frame.Frame.Image != nil {
				pending.Store(true)
				win.Update(func() {
					defer pending.Store(false)
					if ctx.Err() == nil && st.Page.Peek() == shell.Stage && playing.Load() && epoch == session.Generation() {
						st.Present(frame)
						session.RecordPresentation(frame, delivered)
					}
				})
			}
		}
	}
}
