package pip

import (
	"crypto/sha256"
	"fmt"
	"image"
	"math"
	"os"
	"sync"

	"github.com/azurenigmas/intercut/internal/ort"
)

// The CPU session and its buffers live for the process, like the loaded DLL.
// One serial inference lane bounds CPU and memory even on rapid speaker changes.
var engine = sync.OnceValue(loadYuNet)

type network struct {
	mu      sync.Mutex
	input   []float32
	outputs [9][]float32
	session *ort.Session
}

func loadYuNet() *network {
	model, err := os.ReadFile("data/models/face_detection_yunet_2023mar.onnx")
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(model)) != "8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4" {
		return nil
	}
	n := &network{input: make([]float32, 3*640*640)}
	inputs := []ort.Tensor{{Name: "input", Data: n.input, Shape: []int64{1, 3, 640, 640}}}
	outputs := make([]ort.Tensor, len(n.outputs))
	for i := range n.outputs {
		stride := 8 << (i % 3)
		count := int64((640 / stride) * (640 / stride))
		depth := int64(1)
		if i >= 6 {
			depth = 4
		}
		n.outputs[i] = make([]float32, count*depth)
		name := fmt.Sprintf("%s_%d", []string{"cls", "obj", "bbox"}[i/3], stride)
		outputs[i] = ort.Tensor{Name: name, Data: n.outputs[i], Shape: []int64{1, count, depth}}
	}
	session, err := ort.Open("data/sidecar/runtime/bin/onnxruntime.dll", model, inputs, outputs)
	if err != nil {
		return nil
	}
	n.session = session
	return n
}

// Pack all four corners into one YuNet input, with space between rows.
// Use source pixel coordinates after decoding the stride 8/16/32 heads.
func faces(img frame, detail bool) []face {
	n := engine()
	if n == nil {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	clear(n.input)
	w, h := img.Width, img.Height
	scale := float64(min(w, h)) / 944
	tw, th := min(312, int(.39*float64(w)/scale)), min(312, int(.43*float64(h)/scale))
	corners, tile := 4, 320
	if detail {
		tw, th, tile, corners = 640, 640, 640, 1
		size := min(w, h) / 3 &^ 1
		scale = float64(size) / 640
		tmp := *img
		tmp.Width, tmp.Height = 640, 640
		for p := range 2 {
			tmp.Strides[p] = 640
			tmp.Planes[p] = make([]byte, 640*640>>p)
			scalePlane(tmp.Planes[p], 640, image.Rect(0, 0, 640, 640), img.Planes[p], img.Strides[p], image.Rect(w-size, 0, w, size), p)
		}
		img = &tmp
	}
	for corner := range corners {
		ox, oy := (corner%2)*(w-int(math.Ceil(float64(tw)*scale))), (corner/2)*(h-int(math.Ceil(float64(th)*scale)))
		sample := scale
		if detail {
			sample = 1
		}
		for y := range th {
			sy := oy + int(float64(y)*sample)
			for x := range tw {
				sx := ox + int(float64(x)*sample)
				k := sy/2*img.Strides[1] + sx&^1
				u, v := int(img.Planes[1][k])-128, int(img.Planes[1][k+1])-128
				l := 298 * (int(img.Planes[0][sy*img.Strides[0]+sx]) - 16)
				j := (corner/2*320+y)*640 + corner%2*320 + x
				n.input[j] = float32(min(255, max(0, (l+541*u)>>8)))
				n.input[j+640*640] = float32(min(255, max(0, (l-55*u-136*v)>>8)))
				n.input[j+2*640*640] = float32(min(255, max(0, (l+459*v)>>8)))
			}
		}
	}
	if !n.session.Run() {
		return nil
	}
	var out []face
	for level := range 3 {
		step := 8 << level
		for j, c := range n.outputs[level] {
			score := c * n.outputs[level+3][j]
			if score < .55*.55 {
				continue
			}
			b := n.outputs[level+6][4*j:]
			x := (float64(j%(640/step)) + float64(b[0])) * float64(step)
			y := (float64(j/(640/step)) + float64(b[1])) * float64(step)
			right, bottom := int(x)/tile, int(y)/tile
			if x < 0 || x >= 640 || y < 0 || y >= 640 || x-float64(right*tile) >= float64(tw) || y-float64(bottom*tile) >= float64(th) {
				continue
			}
			cx := float64(right*(w-int(math.Ceil(float64(tw)*scale)))) + (x-float64(right*tile))*scale
			cy := float64(bottom*(h-int(math.Ceil(float64(th)*scale)))) + (y-float64(bottom*tile))*scale
			if detail {
				cx += float64(w - (min(w, h) / 3 &^ 1))
			}
			out = append(out, decodeFace(cx, cy, scale*float64(step), b, score))
		}
	}
	return out
}
