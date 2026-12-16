// Run from the repository root: go run ./scripts/pip-eval <external folder>
// Inputs: official.nv12 and P*.nv12 at 852x480, 5 fps (suffix .portrait.nv12
// swaps width and height). Outputs: measured bounds and per-frame composites.
package main

import (
	"encoding/csv"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/azurenigmas/intercut/internal/pip"
	"github.com/egoist/mygo/ui"
)

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func frame(buf []byte, w, h int) *ui.YUVImage {
	return &ui.YUVImage{Width: w, Height: h, Strides: [3]int{w, w}, Planes: [3][]byte{buf[:w*h], buf[w*h:]}}
}

func bounds(a, b *ui.YUVImage) image.Rectangle {
	if a == b {
		return image.Rectangle{}
	}
	minX, minY, maxX, maxY := a.Width, a.Height, -1, -1
	for i, v := range a.Planes[0] {
		if b.Planes[0][i] == v {
			continue
		}
		x, y := i%a.Width, i/a.Width
		minX = min(x, minX)
		minY = min(y, minY)
		maxX = max(x, maxX)
		maxY = max(y, maxY)
	}
	if maxX < 0 {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX+1, maxY+1)
}

func xywh(r image.Rectangle) string {
	return fmt.Sprintf("%d,%d,%d,%d", r.Min.X, r.Min.Y, r.Dx(), r.Dy())
}

const size = 852 * 480 * 3 / 2

func evaluate(path string, official []byte, out *csv.Writer) {
	name := strings.TrimSuffix(filepath.Base(path), ".nv12")
	w, h := 852, 480
	if strings.HasSuffix(name, ".portrait") {
		w, h = h, w
	}
	input, err := os.Open(path)
	check(err)
	defer input.Close()
	result, err := os.Create(path + ".render")
	check(err)
	defer result.Close()
	var tracker pip.Tracker
	for i := 0; ; i++ {
		buf := make([]byte, size)
		_, err = io.ReadFull(input, buf)
		if err == io.EOF {
			break
		}
		check(err)
		f := frame(buf, w, h)
		t := time.Duration(i) * pip.Interval
		start := time.Now()
		raw := pip.Detect(f)
		tracker.Observe(f, t, raw)
		panel := tracker.Panel(f, t)

		j := (i % (len(official) / size)) * size
		main := frame(official[j:j+size], 852, 480)
		crop := pip.VerifiedCrop(main, f, panel)
		rendered := pip.Composite(main, f, crop)
		micros := time.Since(start).Microseconds()
		dst := bounds(main, rendered)
		if crop.Valid() && dst != image.Rect(650, 10, 842, 118) || !crop.Valid() && rendered != main {
			panic(fmt.Sprintf("%s frame %d unexpected bounds %v", name, i, dst))
		}
		check(out.Write([]string{name, fmt.Sprint(i), xywh(raw), xywh(panel), xywh(pip.Pixels(crop, w, h)), xywh(dst), fmt.Sprint(micros)}))
		for _, plane := range rendered.Planes[:2] {
			_, err = result.Write(plane)
			check(err)
		}
	}
	out.Flush()
	check(out.Error())
}
func main() {
	if len(os.Args) != 2 {
		panic("expected an external evaluation directory")
	}
	dir := os.Args[1]
	files, err := filepath.Glob(filepath.Join(dir, "P*.nv12"))
	check(err)
	official, err := os.ReadFile(filepath.Join(dir, "official.nv12"))
	check(err)
	if len(files) == 0 || len(official) < size || len(official)%size != 0 {
		panic("missing samples or malformed official feed")
	}
	file, err := os.Create(filepath.Join(dir, "frames.csv"))
	check(err)
	defer file.Close()
	out := csv.NewWriter(file)
	check(out.Write([]string{"clip", "frame", "raw", "locked", "crop", "render", "microseconds"}))
	for _, path := range files {
		evaluate(path, official, out)
	}
}
