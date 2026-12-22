package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"github.com/azurenigmas/intercut/internal/content"
)

func TestProbeEpochs(t *testing.T) {
	var input, output bytes.Buffer
	frame := make([]byte, content.Width*content.Height)
	for _, pair := range [][2]uint64{{1, 0}, {1, 1}, {1, 2}, {1, 2}, {1, 15}, {1, 16}, {1, 17}, {2, 18}, {2, 19}, {2, 20}, {2, 1}} {
		pair[1] *= 1_000_000
		if err := binary.Write(&input, binary.BigEndian, pair); err != nil {
			t.Fatal(err)
		}
		input.Write(frame)
	}
	if err := run(&input, &output); err != io.EOF {
		t.Fatal(err)
	}
	if !bytes.Equal(output.Bytes(), []byte{0, 0, 2, 2, 0, 0, 2, 0, 0, 2, 0}) {
		t.Fatal(output.Bytes())
	}
}

func TestTruncatedFrame(t *testing.T) {
	var output bytes.Buffer
	if err := run(bytes.NewReader(make([]byte, 100)), &output); err != io.ErrUnexpectedEOF || output.Len() != 0 {
		t.Fatal(err, output.Len())
	}
}

func TestRunFrameEpochsAndBlankClock(t *testing.T) {
	var input, output bytes.Buffer
	frame := make([]byte, content.Width*content.Height)
	for _, pair := range [][2]uint64{{1, 0}, {1, 1}, {1, 2}, {2, 3}} {
		pair[1] *= 1_000_000
		if err := binary.Write(&input, binary.BigEndian, pair); err != nil {
			t.Fatal(err)
		}
		input.Write(frame)
	}
	if err := runFrame(&input, &output); err != io.EOF {
		t.Fatal(err)
	}
	if output.Len() != 4*8 {
		t.Fatalf("expected 32 bytes, got %d", output.Len())
	}
	// Third frame becomes NonMatch (2), epoch reset on fourth clears back to Unknown (0).
	got := []byte{output.Bytes()[0], output.Bytes()[8], output.Bytes()[16], output.Bytes()[24]}
	if !bytes.Equal(got, []byte{0, 0, 2, 0}) {
		t.Fatalf("unexpected kinds: %v", got)
	}
	for i := 0; i < 4; i++ {
		if output.Bytes()[i*8+1] != 0 {
			t.Fatalf("blank frame should have clockFlags=0, got %d", output.Bytes()[i*8+1])
		}
	}
}

func TestRunFrameTruncated(t *testing.T) {
	var output bytes.Buffer
	if err := runFrame(bytes.NewReader(make([]byte, 100)), &output); err != io.ErrUnexpectedEOF || output.Len() != 0 {
		t.Fatal(err, output.Len())
	}
}
