package live

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/pip"
	"github.com/egoist/mygo/ui"
)

// Reuse the programme's indexed TS/locked-track fixtures. Only the decoded
// video inputs are replaced; exercise the real Picture and replay paths.
func TestPiPRealPresentation(t *testing.T) {
	dir := os.Getenv("INTERCUT_PIP_EVAL")
	if dir == "" {
		t.Skip("set INTERCUT_PIP_EVAL to the external pip-eval folder")
	}
	t.Chdir("../..")
	paths, err := filepath.Glob(filepath.Join(dir, "P*.nv12"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no clips found %v", err)
	}
	const size = 852 * 480 * 3 / 2
	official, err := os.ReadFile(filepath.Join(dir, "official.nv12"))
	if err != nil || len(official) < size {
		t.Fatalf("official input %v", err)
	}
	count := 0
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			s := testProgramme(t, 12).session
			s.SetVisualMode(config.ModePiP)
			ref := decodedSlot(s.sources["ref"], media.LiveRate)
			cam := decodedSlot(s.sources["a"], media.LiveRate)
			s.scenes = []scene{{slot: cam}}
			s.studio.main = ref
			s.studio.timeline = media.LiveRate
			open := func(name string) *os.File {
				f, err := os.Open(name)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { f.Close() })
				return f
			}
			src, want := open(path), open(path+".render")
			makeFrame := func(b []byte, pts int64, portrait bool) ingest.Frame {
				w, h := 852, 480
				if portrait {
					w, h = h, w
				}
				return ingest.Frame{PTS: pts, Image: &ui.YUVImage{Width: w, Height: h, Strides: [3]int{w, w}, Planes: [3][]byte{b[:w*h], b[w*h:]}}}
			}
			for i := 0; ; i++ {
				buf := make([]byte, size)
				if _, err := io.ReadFull(src, buf); err == io.EOF {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				expected := make([]byte, size)
				if _, err := io.ReadFull(want, expected); err != nil {
					t.Fatal(err)
				}
				j := i % (len(official) / size) * size
				main := official[j : j+size]
				pts := ingest.Clock + int64(i)*ingest.Clock/5
				at := time.Second + time.Duration(i)*pip.Interval
				ref.video <- makeFrame(main, pts, false)
				cam.video <- makeFrame(buf, pts, strings.Contains(path, ".portrait."))
				s.Picture(at)
				s.workers.Wait()
				got, _ := s.Picture(at)
				matched := !bytes.Equal(main, expected)
				if matched {
					count++
				}
				if got.PictureSource != "ref" || got.Source != "a" || got.Camera != nil || got.Composited != matched || got.CameraMissing == matched || got.Frame.Image == nil ||
					!bytes.Equal(got.Frame.Image.Planes[0], expected[:852*480]) || !bytes.Equal(got.Frame.Image.Planes[1], expected[852*480:]) {
					t.Fatalf("frame %d mismatch source %s, camera %v want %v", i, got.PictureSource, got.Composited, matched)
				}
				if history := s.replay.scenes; len(history) == 0 || (history[len(history)-1].camera.ring != nil) != matched {
					t.Fatal("replay diverged from live")
				}
			}
		})
	}
	if count == 0 {
		t.Fatal("no overlays, check model and runtime")
	}
	t.Logf("%d clips, %d rendered samples", len(paths), count)
}
