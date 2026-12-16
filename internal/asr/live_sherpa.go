package asr

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/azurenigmas/intercut/internal/platform"
	"golang.org/x/net/websocket"
)

type LiveSherpa struct {
	config   SidecarConfig
	binary   string
	endpoint atomic.Pointer[string]
}

func NewLiveSherpa(config SidecarConfig, binary string) (*LiveSherpa, error) {
	for _, path := range []string{binary, config.VADModelPath, config.SenseVoiceModelPath, config.TokensPath} {
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
	}
	return &LiveSherpa{config: config, binary: binary}, nil
}

func (s *LiveSherpa) Run(ctx context.Context, report func(string)) {
	for ctx.Err() == nil {
		err := s.serve(ctx, report)
		s.endpoint.Store(nil)
		if ctx.Err() != nil {
			break
		}
		report(fmt.Sprintf("ASR 服务重启 (%v)", err))
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (s *LiveSherpa) serve(ctx context.Context, report func(string)) error {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	path, err := filepath.Abs(s.binary)
	if err != nil {
		return err
	}
	model := filepath.ToSlash(s.config.SenseVoiceModelPath)
	tokens := filepath.ToSlash(s.config.TokensPath)
	cmd := exec.CommandContext(ctx, path, "--port="+strconv.Itoa(port), "--sense-voice-model="+model, "--tokens="+tokens,
		"--sense-voice-language="+s.config.Language, "--sense-voice-use-itn=true",
		"--num-threads=2", "--num-work-threads=2", "--max-batch-size=5", "--max-utterance-length=30", "--log-file=")
	platform.HideWindow(cmd)
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case err := <-exited:
			return err
		case <-ctx.Done():
			return <-exited
		case <-timeout.C:
			_ = cmd.Process.Kill()
			<-exited
			return errors.New("ASR 健康检查超时")
		case <-tick.C:
			conn, err := net.DialTimeout("tcp4", address, 100*time.Millisecond)
			if err != nil {
				continue
			}
			conn.Close()
			ws := "ws://" + address + "/"
			s.endpoint.Store(&ws)
			report(fmt.Sprintf("ASR %s PID %d", address, cmd.Process.Pid))
			return <-exited
		}
	}
}

const LiveASRMaxSamples = 25 * 16000

var ErrLiveASRInput = errors.New("ASR PCM length is outside the supported range")
var ErrLiveASRResponse = errors.New("invalid ASR response")

func (s *LiveSherpa) Recognize(ctx context.Context, samples []float32) (string, error) {
	if len(samples) == 0 || len(samples) > LiveASRMaxSamples {
		return "", ErrLiveASRInput
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// The first closed phrases often arrive while the model is loading.
	// Wait only on the recognition worker, within the normal request budget.
	target := s.endpoint.Load()
	if target == nil {
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for target == nil {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-tick.C:
				target = s.endpoint.Load()
			}
		}
	}
	cfg, err := websocket.NewConfig(*target, "http://127.0.0.1/")
	if err != nil {
		return "", err
	}
	conn, err := cfg.DialContext(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	done := context.AfterFunc(ctx, func() { conn.Close() })
	defer done()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	conn.MaxPayloadBytes = 1 << 20
	payload := make([]byte, 8+4*len(samples))
	binary.LittleEndian.PutUint32(payload, 16000)
	binary.LittleEndian.PutUint32(payload[4:], uint32(len(samples)*4))
	for i, sample := range samples {
		binary.LittleEndian.PutUint32(payload[8+i*4:], math.Float32bits(sample))
	}
	for len(payload) > 0 {
		n := min(10240, len(payload))
		if err := websocket.Message.Send(conn, payload[:n]); err != nil {
			return "", err
		}
		payload = payload[n:]
	}
	var reply struct {
		Text string `json:"text"`
	}
	if err := websocket.JSON.Receive(conn, &reply); err != nil {
		var syntax *json.SyntaxError
		var invalid *json.UnmarshalTypeError
		if errors.As(err, &syntax) || errors.As(err, &invalid) || errors.Is(err, websocket.ErrFrameTooLarge) {
			return "", fmt.Errorf("%w: %v", ErrLiveASRResponse, err)
		}
		return "", err
	}
	return cleanASRTailNoise(reply.Text), nil
}

type LiveSpeech struct {
	Start   int64 // samples since the first VAD input
	Samples []float32
}

type SpeechDetector interface {
	Accept([]float32) []LiveSpeech
	Speaking() bool
	Close()
}
