package live

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/asr"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/kpl"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/platform"
)

const analysisRate = 16000

type Options struct {
	FFmpeg        string
	Resolver      platform.StreamResolver
	Sidecar       *asr.LiveSherpa
	SherpaConfig  asr.SidecarConfig
	VADDLL        string
	Settings      config.Settings
	Trace         io.Writer
	AudioTrace    io.Writer
	MeasureDevice bool
	// HighlightLog receives the explicit JSONL highlight event stream.
	// When nil no highlight log is created. Trace always receives the same
	// records as the log when both are enabled.
	HighlightLog io.Writer
	// HighlightIncludeText allows cleaned heard transcript summaries (at
	// most 48 characters) in the explicit highlight log and event objects.
	HighlightIncludeText bool
}

type Session struct {
	lastPresent       atomic.Int64
	pressureUntil     atomic.Int64
	stalls            atomic.Uint64
	freezes           atomic.Uint64
	automatic         atomic.Bool
	quality           atomic.Int32
	warming           atomic.Pointer[source]
	opts              Options
	ctx               context.Context
	cancel            context.CancelFunc
	start             time.Time
	mu                sync.RWMutex
	sources           map[string]*source
	roster            []config.Caster // desired sources, including rooms suspended in solo mode
	focus             string
	snapshots         chan struct{}
	schedule          kpl.Cache
	stopping          []<-chan struct{}
	delay             atomic.Int32
	applied           atomic.Int32
	traceMu           sync.Mutex
	trace             *json.Encoder
	meter             *deviceAudit
	pcm               chan []float32
	presentMu         sync.Mutex
	scenes            []scene
	studio            pictureStudio
	replayMu          sync.Mutex
	replay            *replayHistory
	chat              chatRadar
	heard             atomic.Int64
	renderedTo        atomic.Int64
	ready             atomic.Bool
	noHWDecode        atomic.Bool
	restart           chan chan struct{}
	generation        atomic.Uint64
	done              chan struct{}
	workers           sync.WaitGroup
	recognizerStarted bool // protected by mu
	traceRaw          io.Writer
	runID             uint64
	nextQualID        atomic.Uint64
	nextAnon          atomic.Uint64
	anon              map[string]string // session-local anonymous caster labels, protected by mu
	emittedTo         atomic.Int64
	speechRev         atomic.Uint64
	rmsRev            atomic.Uint64
	// contextEpoch advances at known content phase boundaries (BP, replay,
	// review, settlement or a revoked source) so a reversal never pairs
	// across them. rt stores the aligned timeline positions of those
	// boundaries plus incremental highlight evaluation state.
	contextEpoch    atomic.Uint64
	boundaryFeature string
	rt              highlightRuntime
	// audio and hl survive resetOutput; the audio table and heard
	// utterances are only mutated by the programme goroutine.
	audio     *audioState
	heardList []heardUtterance
	hl        *highlightState
	syncCh    chan chan struct{}
	syncInit  *sync.Once

	telemetryMu  sync.RWMutex
	activeSource string
	audioLevel   float64
	recentCuts   []CutNotice
	preview      []ProgramSpan
	committed    []ProgramSpan
	meterLU      [2]float64
	meterReady   bool

	// Steering state. skipReq is incremented by RequestSkipCurrent and
	// acknowledged on the programme goroutine through skipDone. focusMu is a
	// leaf lock that only protects the two runtime focus fields below: no
	// other lock may ever be taken while it is held, and config, roster and
	// workspace stay untouched.
	skipReq     atomic.Uint64
	skipDone    atomic.Uint64
	focusMu     sync.Mutex
	focusCaster string
	focusToken  uint64
}

type CutNotice struct {
	From           string
	To             string
	Reason         string
	JCutMs         int64
	At             time.Time
	DirectorReason string
	EvidenceMask   uint32
	CutID          uint64
}

type Telemetry struct {
	ActiveSource string
	AudioLevel   float64
	RecentCuts   []CutNotice
	Heard        time.Duration
}

type source struct {
	admission       atomic.Pointer[admission]
	detector        content.Detector // protected by Session.mu
	lastProbe       time.Time
	lastProbePTS    int64
	previousPicture content.Signature
	gameClock       gameClock
	evidence        content.Evidence
	references      [18]referenceFrame
	nextReference   int
	level           int
	format          atomic.Pointer[ingest.Format]
	superseded      atomic.Bool
	previous        atomic.Pointer[source]
	profile         config.Caster
	pref            atomic.Pointer[config.Caster]
	retired         atomic.Bool
	ring            *ingest.Ring
	cancel          context.CancelFunc
	closed          chan struct{}
	input           atomic.Pointer[lane]
	track           atomic.Pointer[tracking]
	speech          atomic.Pointer[speechView]
	err             atomic.Pointer[string]
	transportFailed atomic.Bool
	stage           atomic.Int32
	stageAt         atomic.Int64
	retryAfter      time.Time // programme goroutine only
}

// ConnectStage describes the current lifecycle step of a source connection.
type ConnectStage int32

const (
	StageNone ConnectStage = iota
	StageResolving
	StageCapturing
	StageBuffering
	StageProbing
	StageAligning
	StageReady
	StageFailed
)

func (st ConnectStage) String() string {
	switch st {
	case StageResolving:
		return "resolving"
	case StageCapturing:
		return "capturing"
	case StageBuffering:
		return "buffering"
	case StageProbing:
		return "probing"
	case StageAligning:
		return "aligning"
	case StageReady:
		return "ready"
	case StageFailed:
		return "failed"
	default:
		return ""
	}
}

func (src *source) setStage(st ConnectStage) {
	if ConnectStage(src.stage.Swap(int32(st))) != st {
		src.stageAt.Store(time.Now().UnixMilli())
	}
}

func (src *source) retire() {
	src.retired.Store(true)
	if a := src.admission.Load(); a != nil {
		a.qual.invalidate()
	}
	src.stopPrevious()
}
func (src *source) stopPrevious() {
	if prev := src.previous.Swap(nil); prev != nil {
		prev.retired.Store(true)
		if a := prev.admission.Load(); a != nil {
			a.qual.invalidate()
		}
		prev.cancel()
	}
}
func (src *source) meta() config.Caster {
	if p := src.pref.Load(); p != nil {
		return *p
	}
	return src.profile
}

type lane struct {
	room     bool // resolved platform room, never an offline fixture or media URL
	epoch    uint64
	origin   int64 // source sample corresponding to session time zero at 16 kHz
	pcm      *ingest.PCMBuffer
	safety   atomic.Pointer[nativeSpeechView]
	envelope envelopeHistory
}

type tracking struct {
	permit    *admission
	lane      *lane
	version   uint64
	offset    float64 // stream minus stable session timeline, in 16 kHz samples
	drift     float64 // samples per session sample
	at        int64
	status    align.TrackStatus
	reference bool
}

func (t *tracking) aligned(at int64, rate int) int64 {
	t16 := float64(at) * analysisRate / float64(rate)
	return int64(t.sourceSample(t16) * float64(rate) / analysisRate)
}

func (t *tracking) sourceSample(at float64) float64 {
	return at + t.offset + (at-float64(t.at))*t.drift
}

func (t *tracking) sessionSample(native float64) float64 {
	return (native - t.offset + float64(t.at)*t.drift) / (1 + t.drift)
}
func (t *tracking) timeline(sample int64) int64 {
	return int64(t.sessionSample(float64(sample)))
}

type speechView struct {
	version   uint64
	segments  []director.Segment
	natives   []speechSpan // native 16 kHz ranges parallel to segments
	rms       []float64
	rmsOrigin int64
}

type nativeSpeechView struct {
	pauses         *pauseMap
	start, covered int64
	raw            []speechSpan
}

type speechSpan struct{ Start, End int64 }

type Status struct {
	Content         content.Kind
	Feature         string
	Confidence      float64
	Stalls, Freezes uint64
	Format          ingest.Format
	Kbps            int
	Quality         string
	EnvelopeEndMS   int64        `json:"-"`
	Envelope        [400]float32 `json:"-"`
	OffsetMS        float64      `json:"-"`
	Lost            bool         `json:"-"`
	ID              string
	Tracking        align.TrackState
	Stage           ConnectStage
	StageSinceMS    int64
	Retained        time.Duration
	Bytes           int
	Detail          string
}

func New(ctx context.Context, opts Options) *Session {
	ctx, cancel := context.WithCancel(ctx)
	s := &Session{opts: opts, ctx: ctx, cancel: cancel, start: time.Now(), snapshots: make(chan struct{}, 2), sources: make(map[string]*source),
		restart: make(chan chan struct{}), pcm: make(chan []float32, 3), done: make(chan struct{})}
	s.runID = uint64(s.start.UnixNano()) | 1
	s.replay = newReplayHistory()
	s.syncInit = &sync.Once{}
	s.syncCh = make(chan chan struct{}, 4)
	s.anon = make(map[string]string)
	s.audio = &audioState{epoch: 1, continuity: 1, content: make(map[contentKey]bool), playbacks: make(map[playbackKey]bool)}
	if opts.Trace != nil {
		s.trace = json.NewEncoder(opts.Trace)
		s.traceRaw = opts.Trace
	}
	s.hl = newHighlightState(s, opts.HighlightLog != nil, opts.HighlightIncludeText)
	s.SetDelay(opts.Settings.BufferSeconds)
	if opts.MeasureDevice {
		s.meter = &deviceAudit{}
		s.workers.Go(s.measureDevice)
	}
	s.SetQuality(opts.Settings.Quality)
	s.workers.Go(s.manageQuality)
	s.workers.Go(s.align)
	go s.program()
	return s
}

func (s *Session) Done() <-chan struct{} { return s.done }
func (s *Session) PCM() <-chan []float32 { return s.pcm }
func (s *Session) Ready() bool           { return s.ready.Load() }
func (s *Session) Close()                { s.cancel() }
func (s *Session) SetDelay(seconds int) {
	b := media.Budget(seconds)
	delay := int32(b.Delay / time.Second)
	if s.delay.Swap(delay) != delay {
		s.event("delay_requested", "seconds", delay)
	}
}
func (s *Session) Delay() int { return int(s.delay.Load()) }

// Keep the configured director delay intact across roster changes.
func (s *Session) playbackDelay() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.sources) > 0 && s.matchCountLocked() < 2 {
		return 0
	}
	// Zero is reserved for a single active source. Until configured use
	// the standard director budget, including during empty roster changes.
	return int(media.Budget(s.Delay()).Delay / time.Second)
}
func (s *Session) AppliedDelay() int { return int(s.applied.Load()) }
func (s *Session) elapsed(rate int) int64 {
	return media.SamplesAt(time.Since(s.start), int64(rate))
}

func (s *Session) event(name string, fields ...any) {
	if s.trace == nil {
		return
	}
	data := map[string]any{"event": name, "wall_ms": s.elapsed(1000)}
	for i := 0; i+1 < len(fields); i += 2 {
		data[fields[i].(string)] = fields[i+1]
	}
	s.traceMu.Lock()
	_ = s.trace.Encode(data)
	s.traceMu.Unlock()
}

func (s *Session) SetSources(casters []config.Caster) {
	// Picture takes presentMu before mu. Inspect scenes only after releasing mu.
	defer s.refreshRetired()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	s.roster = nil
	for _, c := range casters {
		if !c.Enabled || c.Muted || sourceAddress(c) == "" {
			continue
		}
		if c.Camera != nil {
			crop := *c.Camera
			c.Camera = &crop
		}
		s.roster = append(s.roster, c)
	}
	s.reconcileLocked()
}

func (s *Session) snapshot() []*source {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r := make([]*source, 0, len(s.sources))
	for _, src := range s.sources {
		r = append(r, src)
	}
	sort.Slice(r, func(i, j int) bool { return r[i].profile.ID < r[j].profile.ID })
	return r
}

func (s *Session) Status() []Status {
	var list []Status
	for _, src := range s.snapshot() {
		status := Status{ID: src.profile.ID, Quality: qualityLevels[src.level], Stalls: s.stalls.Load(), Freezes: s.freezes.Load()}
		s.mu.RLock()
		status.Content = src.kind()
		status.Feature, status.Confidence = src.evidence.Feature, src.evidence.Score
		s.mu.RUnlock()
		if f := src.format.Load(); f != nil {
			status.Format = *f
		}
		if t := src.track.Load(); src.accepts(t) {
			status.Tracking = t.status.State
			status.OffsetMS = t.status.OffsetMs
		}
		if lane := src.input.Load(); lane != nil {
			bins, end := lane.envelope.view()
			status.Envelope = bins
			status.EnvelopeEndMS = (end - lane.origin) / 16
		}
		if b, ok := src.ring.Bounds(); ok {
			status.Lost = !b.Sealed && time.Since(b.Arrival) > 2*time.Second
			if b.CapacityLimited {
				status.Detail = "压缩环受码率限制，留存不足 90 秒"
			}
			status.Retained = time.Duration(b.End-b.Start) * time.Second / ingest.Clock
			status.Bytes = b.Bytes
			if status.Retained > time.Second {
				status.Kbps = int(float64(b.Bytes) * .008 / status.Retained.Seconds())
			}
		}
		if err := src.err.Load(); err != nil {
			status.Detail = *err
			status.Lost = status.Lost || src.transportFailed.Load()
		}
		stage := ConnectStage(src.stage.Load())
		switch {
		case status.Lost || src.transportFailed.Load():
			stage = StageFailed
		case status.Tracking == align.StateLocked:
			stage = StageReady
		case status.Tracking != "":
			stage = StageAligning
		case stage == StageProbing && status.Content != content.Unknown:
			stage = StageReady
		}
		status.Stage = stage
		status.StageSinceMS = src.stageAt.Load()
		list = append(list, status)
	}
	return list
}

func (s *Session) Telemetry() Telemetry {
	s.telemetryMu.RLock()
	defer s.telemetryMu.RUnlock()
	return Telemetry{
		ActiveSource: s.activeSource,
		AudioLevel:   s.audioLevel,
		RecentCuts:   slices.Clone(s.recentCuts),
		Heard:        media.SampleTime(s.heard.Load(), media.LiveRate),
	}
}

func (s *Session) setActiveSource(id string) {
	s.telemetryMu.Lock()
	s.activeSource = id
	s.telemetryMu.Unlock()
}

func (s *Session) recordCut(from, to, reason string, jcutMs int64, directorReason string, mask uint32, cutID uint64) {
	s.telemetryMu.Lock()
	s.recentCuts = append(s.recentCuts, CutNotice{From: from, To: to, Reason: reason, JCutMs: jcutMs, At: time.Now(),
		DirectorReason: directorReason, EvidenceMask: mask, CutID: cutID})
	if len(s.recentCuts) > 6 {
		s.recentCuts = s.recentCuts[len(s.recentCuts)-6:]
	}
	s.telemetryMu.Unlock()
}

func (s *Session) updateAudioLevel(pcm []float32) {
	if len(pcm) == 0 {
		return
	}
	var sum float64
	step := max(2, (len(pcm)/128)&^1)
	count := 0
	for i := 0; i < len(pcm); i += step {
		v := float64(pcm[i])
		sum += v * v
		count++
	}
	if count == 0 {
		return
	}
	rms := math.Sqrt(sum / float64(count))
	db := 20 * math.Log10(max(rms, 1e-5))
	norm := max(0, min(1, (db+54)/48))
	s.telemetryMu.Lock()
	s.audioLevel = s.audioLevel*0.45 + norm*0.55
	s.telemetryMu.Unlock()
}

func sourceAddress(caster config.Caster) string {
	if caster.URL != "" {
		return caster.URL
	}
	return caster.SamplePath
}

func (s *Session) capture(ctx context.Context, src *source) {
	input, err := platform.ParseInput(sourceAddress(src.profile))
	if err != nil {
		s.sourceError(src, "input", err)
		return
	}
	input.Quality = qualityLevels[src.level]
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		src.setStage(StageResolving)
		stream, err := s.opts.Resolver.Resolve(ctx, input)
		input.FailedResolver = ""
		if err == nil {
			captureStart := time.Now()
			room := input.Room.Platform != "" && !stream.File
			if room {
				s.schedule.Current(s.ctx, captureStart, s.workers.Go)
			}
			src.err.Store(nil)
			src.transportFailed.Store(false)
			src.setStage(StageCapturing)
			s.event("resolved", "source", src.profile.ID, "resolver", stream.Resolver)
			capture := ingest.Capture{Format: func(f ingest.Format) { src.format.Store(&f) }, FFmpeg: s.opts.FFmpeg, Ring: src.ring}
			err = capture.Run(ctx, stream, func(epochCtx context.Context, epoch uint64) {
				src.setStage(StageBuffering)
				first, err := src.ring.Wait(epochCtx, epoch)
				if err != nil {
					return
				}
				b, ok := src.ring.Bounds()
				if !ok || b.Epoch != epoch {
					return
				}
				arrival := s.elapsed(analysisRate)
				l := &lane{room: room, epoch: epoch, origin: first*analysisRate/ingest.Clock - arrival, pcm: ingest.NewPCMBuffer(1, 120*analysisRate)}
				reader, err := src.ring.Open(epochCtx, epoch, first)
				if err != nil {
					return
				}
				if !s.beginLane(epochCtx, src, l) {
					return
				}
				src.setStage(StageProbing)
				inspectCtx, stopInspect := context.WithCancel(epochCtx)
				inspected := make(chan struct{})
				go func() { defer close(inspected); s.inspectContent(inspectCtx, src, l, first) }()
				defer func() { stopInspect(); <-inspected }()
				s.event("epoch", "source", src.profile.ID, "epoch", epoch, "first_pts", first)
				_ = ingest.DecodeAudio(epochCtx, s.opts.FFmpeg, reader, analysisRate, 1, func(p ingest.PCM) bool {
					l.pcm.Add(p)
					l.envelope.add(p.Start, p.Samples)
					return true
				})
			})
			s.endLane(src)
			if stream.File && err == io.EOF {
				return
			}
			if err != nil && !stream.File {
				if time.Since(captureStart) > 30*time.Second {
					input.Retry = 0
				}
				input.Retry++
			}
			if (input.Room.Platform == platform.Douyu || input.Retry%4 == 0) && err != nil && time.Since(captureStart) < 8*time.Second {
				input.FailedResolver = stream.Resolver
			}
		}
		if ctx.Err() != nil {
			return
		}
		s.sourceError(src, "capture", err)
		if time.Since(start) > 10*time.Second {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(8*time.Second, backoff*2)
	}
}

func (s *Session) sourceError(src *source, stage string, err error) {
	if stage == "capture" || stage == "input" {
		src.transportFailed.Store(true)
	}
	src.setStage(StageFailed)
	info := fmt.Sprintf("%s: %v", stage, err)
	if stage == "capture" && err == io.EOF {
		info = "直播流已断开，正在重连"
	}
	src.err.Store(&info)
	s.event("source_error", "source", src.profile.ID, "stage", stage, "message", info)
}
