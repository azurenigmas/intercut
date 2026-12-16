package pip

import (
	"os"
	"testing"
)

func TestYuNetBoundInference(t *testing.T) {
	t.Chdir("../..")
	for _, name := range []string{"data/models/face_detection_yunet_2023mar.onnx", "data/sidecar/runtime/bin/onnxruntime.dll"} {
		if _, err := os.Stat(name); os.IsNotExist(err) {
			t.Skip("local YuNet assets")
		}
	}
	n := loadYuNet()
	if n == nil {
		t.Fatal("YuNet session missing")
	}
	defer n.session.Close()
	if !n.session.Run() {
		t.Fatal("YuNet CPU inference failed")
	}
}
