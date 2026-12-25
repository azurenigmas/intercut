package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/azurenigmas/intercut/internal/media"
)

// Highlight kinds. These are heuristics over heard programme audio, not
// verified match events, kills or outcomes.
const (
	HighlightClimax    = "climax"
	HighlightBoomerang = "boomerang"
)

// Director reasons for a committed cut. Non-MPC transitions keep their
// original mode string as the reason.
const (
	ReasonPinned        = "pinned"
	ReasonBoomerang     = "mpc-boomerang"
	ReasonContrast      = "mpc-contrast"
	ReasonComplementary = "mpc-complementary"
	ReasonClimax        = "mpc-climax"
	ReasonFairness      = "mpc-fairness"
	ReasonRelay         = "mpc-relay"
	// ReasonUserSkip and ReasonUserFocus explain a safe operator intervention.
	// The transition mode stays "mpc", so cut.reason and old mpc audits are
	// unchanged and no evidence tag or bonus is attached.
	ReasonUserSkip  = "user-skip"
	ReasonUserFocus = "user-focus"
)

// Evidence mask bits attached to a committed cut explanation.
const (
	EvidenceNone      uint32 = 0
	EvidenceBoomerang uint32 = 1 << iota
	EvidenceContrast
	EvidenceComplementary
	EvidenceClimax
	EvidenceFairness
	EvidenceRelay
	EvidencePinned
)

// HighlightPhrase locates one heard utterance of an event. All samples are
// absolute output samples (O) at 48 kHz.
type HighlightPhrase struct {
	Caster      string `json:"caster"`
	StartSample int64  `json:"start_sample"`
	EndSample   int64  `json:"end_sample"`
}

// HighlightEvent is the immutable public view of one certified highlight
// cluster. Casters are session-local anonymous labels; real caster IDs,
// qualification tokens, chat identities and transcripts never appear here.
type HighlightEvent struct {
	RunID             uint64           `json:"run_id"`
	ID                uint64           `json:"id"`
	Revision          uint64           `json:"revision"`
	Kind              string           `json:"kind"`
	OutputEpoch       uint64           `json:"output_epoch"`
	ContinuityID      uint64           `json:"continuity_id"`
	PeakSample        int64            `json:"peak_sample"`
	CoreStartSample   int64            `json:"core_start_sample"`
	CoreEndSample     int64            `json:"core_end_sample"`
	StartSample       int64            `json:"start_sample"`
	EndSample         int64            `json:"end_sample"`
	Score             float64          `json:"score"`
	EvidenceTags      []string         `json:"evidence_tags"`
	Casters           []string         `json:"casters"`
	Exported          bool             `json:"exported"`
	Exportable        bool             `json:"exportable"`
	UnavailableReason string           `json:"unavailable_reason,omitempty"`
	Setup             *HighlightPhrase `json:"setup,omitempty"`
	Payoff            *HighlightPhrase `json:"payoff,omitempty"`
	// Text is only populated when Options.HighlightIncludeText is set.
	Text string `json:"text,omitempty"`
}

func (e HighlightEvent) clone() HighlightEvent {
	out := e
	out.EvidenceTags = append([]string(nil), e.EvidenceTags...)
	out.Casters = append([]string(nil), e.Casters...)
	if e.Setup != nil {
		v := *e.Setup
		out.Setup = &v
	}
	if e.Payoff != nil {
		v := *e.Payoff
		out.Payoff = &v
	}
	return out
}

// HighlightExportResult is the receipt of a successful highlight export.
// It is filled by the export implementation after publication succeeds.
type HighlightExportResult struct {
	ID          uint64
	Kind        string
	Score       float64
	StartSample int64
	EndSample   int64
	Frames      int64
	Directory   string
}

// ErrHighlightUnavailable reports that a highlight record exists but none
// of the recorded candidates can be exported right now.
var ErrHighlightUnavailable = errors.New("no exportable highlight is available")

// Highlight summary counters. Candidates are counted per distinct actual
// playback key; merges count distinct candidates folded into an existing
// cluster; reversal counts distinct confirmed assertion/response pairs.
type highlightSummary struct {
	CandidateCount int `json:"candidate_count"`
	MergedCount    int `json:"merged_count"`
	ReversalCount  int `json:"reversal_count"`
	RevokedCount   int `json:"revoked_count"`
	ExportedCount  int `json:"exported_count"`
	DroppedCount   int `json:"dropped_count"`
}

type highlightLogRecord struct {
	Event             string           `json:"event"`
	Op                string           `json:"op,omitempty"`
	RunID             uint64           `json:"run_id"`
	ID                uint64           `json:"id,omitempty"`
	Revision          uint64           `json:"revision,omitempty"`
	HeardSamples      int64            `json:"heard_samples"`
	Kind              string           `json:"kind,omitempty"`
	Score             float64          `json:"score,omitempty"`
	OutputEpoch       uint64           `json:"output_epoch,omitempty"`
	ContinuityID      uint64           `json:"continuity_id,omitempty"`
	PeakSample        int64            `json:"peak_sample,omitempty"`
	CoreStartSample   int64            `json:"core_start_sample,omitempty"`
	CoreEndSample     int64            `json:"core_end_sample,omitempty"`
	StartSample       int64            `json:"start_sample,omitempty"`
	EndSample         int64            `json:"end_sample,omitempty"`
	EvidenceTags      []string         `json:"evidence_tags,omitempty"`
	Casters           []string         `json:"casters,omitempty"`
	Exported          *bool            `json:"exported,omitempty"`
	Exportable        *bool            `json:"exportable,omitempty"`
	UnavailableReason string           `json:"unavailable_reason,omitempty"`
	Setup             *HighlightPhrase `json:"setup,omitempty"`
	Payoff            *HighlightPhrase `json:"payoff,omitempty"`
	Text              string           `json:"text,omitempty"`
	SupersededBy      uint64           `json:"superseded_by,omitempty"`
	WallMS            int64            `json:"wall_ms"`
}

type highlightSummaryRecord struct {
	Event          string `json:"event"`
	RunID          uint64 `json:"run_id"`
	HeardSamples   int64  `json:"heard_samples"`
	CandidateCount int    `json:"candidate_count"`
	MergedCount    int    `json:"merged_count"`
	ReversalCount  int    `json:"reversal_count"`
	RevokedCount   int    `json:"revoked_count"`
	ExportedCount  int    `json:"exported_count"`
	DroppedCount   int    `json:"dropped_count"`
	WallMS         int64  `json:"wall_ms"`
}

type highlightProtocolRecord struct {
	Event   string `json:"event"`
	Version int    `json:"version"`
	RunID   uint64 `json:"run_id"`
	WallMS  int64  `json:"wall_ms"`
}

// highlightLogger is a single-writer bounded queue. Encoding happens before
// the enqueue, outside every lock, and a full queue never blocks mixing.
type highlightLogger struct {
	mu      sync.Mutex
	ch      chan []byte
	done    chan struct{}
	w       io.Writer
	err     error
	dropped int
	closed  bool
}

func newHighlightLogger(w io.Writer) *highlightLogger {
	l := &highlightLogger{ch: make(chan []byte, 512), done: make(chan struct{}), w: w}
	go l.run()
	return l
}

func (l *highlightLogger) run() {
	defer close(l.done)
	for line := range l.ch {
		if l.w != nil {
			if _, err := l.w.Write(line); err != nil {
				l.mu.Lock()
				if l.err == nil {
					l.err = err
				}
				l.mu.Unlock()
			}
		}
	}
}

func (l *highlightLogger) enqueue(line []byte) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	select {
	case l.ch <- line:
	default:
		l.dropped++
	}
	l.mu.Unlock()
}

func (l *highlightLogger) close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		<-l.done
		return l.logError()
	}
	l.closed = true
	close(l.ch)
	l.mu.Unlock()
	<-l.done
	return l.logError()
}

func (l *highlightLogger) droppedRecords() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dropped
}

func (l *highlightLogger) logError() error {
	l.mu.Lock()
	err, dropped := l.err, l.dropped
	l.mu.Unlock()
	if dropped > 0 {
		err = errors.Join(err, fmt.Errorf("highlight log incomplete: %d records dropped", dropped))
	}
	return err
}

// highlightState holds everything that outlives one programme plan or one
// output reset. Short mutex sections guard the index; the programme
// goroutine alone mutates pending candidates and heard utterances.
type highlightState struct {
	s       *Session
	log     *highlightLogger
	include bool
	logging bool       // Options.HighlightLog was provided
	write   sync.Mutex // serialises log and trace emission order

	mu              sync.Mutex
	clusters        []*highlightCluster
	cands           map[string]*highlightPayload
	auth            map[uint64]authEntry
	exportedContent map[string]int64 // content identity -> peak sample
	nextID          uint64
	created         int // clusters ever created, for the merge statistic
	summary         highlightSummary
	seenPlay        map[playbackKey]bool
	contentSeen     map[string]int64 // reversal content identity -> peak sample
	summarySent     bool
}

func newHighlightState(s *Session, logging bool, include bool) *highlightState {
	hl := &highlightState{s: s, include: include, logging: logging,
		auth: make(map[uint64]authEntry), exportedContent: make(map[string]int64),
		cands: make(map[string]*highlightPayload), seenPlay: make(map[playbackKey]bool),
		contentSeen: make(map[string]int64)}
	if logging && s.opts.HighlightLog != nil {
		hl.log = newHighlightLogger(s.opts.HighlightLog)
	}
	return hl
}

func (s *Session) highlightStateInit() *highlightState {
	if s.hl == nil {
		s.hl = newHighlightState(s, s.opts.HighlightLog != nil, s.opts.HighlightIncludeText)
	}
	return s.hl
}

// validDeref returns the state if the session has already been initialised,
// which keeps bare Session fixtures working without side effects.
func (s *Session) highlightStateMaybe() *highlightState { return s.hl }

func (s *Session) emitRecord(rec any) {
	s.emitRecordPair(rec, rec)
}

// emitRecordPair writes one logical record to the explicit highlight log and
// to the trace, using separate encodings so a permitted text summary can
// reach only the explicit log. Trace highlight events never carry text.
func (s *Session) emitRecordPair(logRec, traceRec any) {
	hl := s.hl
	if hl == nil || hl.log == nil && s.traceRaw == nil {
		return
	}
	var logLine, traceLine []byte
	if hl.log != nil {
		if line, err := json.Marshal(logRec); err == nil {
			logLine = append(line, '\n')
		}
	}
	if s.traceRaw != nil {
		if line, err := json.Marshal(traceRec); err == nil {
			traceLine = append(line, '\n')
		}
	}
	hl.write.Lock()
	defer hl.write.Unlock()
	if hl.log != nil && logLine != nil {
		hl.log.enqueue(logLine)
	}
	if s.traceRaw != nil && traceLine != nil {
		s.traceMu.Lock()
		_, _ = s.traceRaw.Write(traceLine)
		s.traceMu.Unlock()
	}
}

func (s *Session) emitHighlightProtocol() {
	rec := highlightProtocolRecord{Event: "highlight_protocol", Version: 1, RunID: s.runID, WallMS: s.elapsed(1000)}
	s.emitRecord(rec)
}

func (s *Session) emitHighlightSummary() {
	hl := s.hl
	if hl == nil {
		return
	}
	hl.mu.Lock()
	if hl.summarySent {
		hl.mu.Unlock()
		return
	}
	hl.summarySent = true
	sum := hl.summary
	hl.mu.Unlock()
	// dropped_count reports lost log records, never natural metadata
	// expiry: retention expiry has its own expire events.
	dropped := 0
	if hl.log != nil {
		dropped = hl.log.droppedRecords()
	}
	rec := highlightSummaryRecord{Event: "highlight_summary", RunID: s.runID, HeardSamples: s.heard.Load(),
		CandidateCount: sum.CandidateCount, MergedCount: sum.MergedCount, ReversalCount: sum.ReversalCount,
		RevokedCount: sum.RevokedCount, ExportedCount: sum.ExportedCount, DroppedCount: dropped, WallMS: s.elapsed(1000)}
	s.emitRecord(rec)
}

func boolRef(v bool) *bool { return &v }

// emitHighlight publishes one logical change of a cluster. The caller
// passes the already incremented revision. A superseded record names the
// cluster that kept the merged content.
func (s *Session) emitHighlight(op string, c highlightSnapshot, heard int64, supersededBy uint64) {
	rec := highlightLogRecord{Event: "highlight", Op: op, RunID: s.runID, ID: c.id, Revision: c.revision, HeardSamples: heard,
		Kind: c.kind, Score: c.score, OutputEpoch: c.epoch, ContinuityID: c.continuity, PeakSample: c.peak,
		CoreStartSample: c.coreStart, CoreEndSample: c.coreEnd, StartSample: c.start, EndSample: c.end,
		EvidenceTags: append([]string(nil), c.tags...), Casters: append([]string(nil), c.casters...),
		Exported: boolRef(c.exported), Exportable: boolRef(c.exportable), UnavailableReason: c.unavailable,
		Setup: c.setup, Payoff: c.payoff, SupersededBy: supersededBy, WallMS: s.elapsed(1000)}
	if s.hl != nil && s.hl.include && c.text != "" {
		// The cleaned transcript summary is allowed only in the explicit
		// highlight log. The trace record keeps the same fields minus text.
		logRec := rec
		logRec.Text = c.text
		traceRec := rec
		traceRec.Text = ""
		s.emitRecordPair(logRec, traceRec)
		return
	}
	rec.Text = ""
	s.emitRecord(rec)
}

// highlightMediaUsable reports the media/qualification prechecks without the
// content de-duplication rule. Content de-duplication must only consider
// instances that are themselves exportable, otherwise an unusable newer
// replay of the same sentence would suppress an older complete instance.
func (s *Session) highlightMediaUsable(hl *highlightState, c highlightSnapshot, H int64) (bool, string) {
	if c.exported {
		return false, "already-exported"
	}
	ok, reason := s.exportPrecheck(c, H)
	if !ok {
		return false, reason
	}
	if hl.isExportedContent(c.content) {
		return false, "already-exported"
	}
	return true, ""
}

// usableHighlightSnapshots applies the media prechecks once per snapshot and
// returns the newest usable peak per content identity. Only instances that
// already passed the media precheck participate in content de-duplication.
func (s *Session) usableHighlightSnapshots(hl *highlightState, snaps []highlightSnapshot, H int64) ([]bool, []string, map[string]int64) {
	usable := make([]bool, len(snaps))
	reasons := make([]string, len(snaps))
	best := make(map[string]int64)
	for i, c := range snaps {
		ok, reason := s.highlightMediaUsable(hl, c, H)
		if !ok {
			reasons[i] = reason
			continue
		}
		usable[i] = true
		if c.content != "" {
			if prev, exists := best[c.content]; !exists || c.peak > prev {
				best[c.content] = c.peak
			}
		}
	}
	return usable, reasons, best
}

// Highlights returns a deep copy of the certified index sorted by peak
// sample descending. The returned slices never alias internal state.
func (s *Session) Highlights() []HighlightEvent {
	hl := s.highlightStateMaybe()
	if hl == nil {
		return nil
	}
	snaps := hl.snapshots()
	if len(snaps) == 0 {
		return nil
	}
	H := s.heardUpper()
	usable, reasons, bestByContent := s.usableHighlightSnapshots(hl, snaps, H)
	out := make([]HighlightEvent, 0, len(snaps))
	for i, c := range snaps {
		ev := c.event(s.runID)
		ok := usable[i]
		reason := reasons[i]
		if ok && c.content != "" && bestByContent[c.content] > c.peak {
			ok, reason = false, "duplicate-content"
		}
		ev.Exportable = ok
		if ok {
			ev.UnavailableReason = ""
		} else {
			ev.UnavailableReason = reason
		}
		if hl.include {
			ev.Text = c.text
		}
		out = append(out, ev)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].PeakSample != out[j].PeakSample {
			return out[i].PeakSample > out[j].PeakSample
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// withExportState fills the export precheck fields of a snapshot before it
// is written to the log.
func (s *Session) withExportState(snap highlightSnapshot, H int64) highlightSnapshot {
	if snap.exported {
		snap.exportable, snap.unavailable = false, "already-exported"
		return snap
	}
	ok, reason := s.exportStateFor(snap.id, H)
	snap.exportable, snap.unavailable = ok, reason
	return snap
}

// exportStateFor computes the exported state of one event for log records.
func (s *Session) exportStateFor(id uint64, H int64) (bool, string) {
	hl := s.highlightStateMaybe()
	if hl == nil {
		return false, "unavailable"
	}
	snaps := hl.snapshots()
	usable, reasons, best := s.usableHighlightSnapshots(hl, snaps, H)
	for i, c := range snaps {
		if c.id != id {
			continue
		}
		if !usable[i] {
			return false, reasons[i]
		}
		if c.content != "" && best[c.content] > c.peak {
			return false, "duplicate-content"
		}
		return true, ""
	}
	return false, "revoked"
}

// authorizeHighlight is the single boundary between revocation and final
// publication. Once it returns true the snapshot counts as delivered; a
// later revoke never deletes user files. Before it returns true a revoke
// aborts the export.
func (s *Session) authorizeHighlight(id, revision uint64) bool {
	return s.authorizeHighlightAfterFailures(id, revision, nil)
}

func (s *Session) authorizeHighlightAfterFailures(id, revision uint64, failed map[uint64]uint64) bool {
	hl := s.highlightStateMaybe()
	if hl == nil {
		return false
	}
	H := s.heardUpper()
	hl.mu.Lock()
	c := hl.findLocked(id)
	if c == nil || c.revision != revision || !hl.depsAlive(c) || c.exported {
		hl.mu.Unlock()
		return false
	}
	content := c.members[c.rep].content
	if content != "" {
		if _, done := hl.exportedContent[content]; done {
			hl.mu.Unlock()
			return false
		}
	}
	if c.members[c.rep].coreEnd > H {
		hl.mu.Unlock()
		return false
	}
	// Only a newer instance that is itself exportable may suppress an older
	// duplicate. Collect the newer snapshots under the lock, then run the
	// media prechecks outside it.
	var others []highlightSnapshot
	if content != "" {
		for _, other := range hl.clusters {
			if other == c || !hl.depsAlive(other) {
				continue
			}
			m := other.members[other.rep]
			if m.content == content && m.peak > c.members[c.rep].peak {
				// A newer instance already found unusable by an export
				// attempt must not suppress this older complete instance.
				if failed[other.id] == other.revision {
					continue
				}
				others = append(others, other.snapshot(other.revision, false))
			}
		}
	}
	coreStart, coreEnd := c.members[c.rep].coreStart, c.members[c.rep].coreEnd
	candidate := c.snapshot(revision, hl.include)
	hl.mu.Unlock()
	for _, other := range others {
		if ok, _ := s.exportPrecheck(other, H); ok {
			return false
		}
	}
	// The core must consist of still valid sources, including both sides of
	// every crossfade it overlaps, with no media gap. Context around the core
	// is chosen later by the export implementation and re-checked there.
	if !s.audioRangeAllowed(coreStart, coreEnd) {
		return false
	}
	hl.mu.Lock()
	defer hl.mu.Unlock()
	c = hl.findLocked(id)
	if c == nil || c.revision != revision || !hl.depsAlive(c) || c.exported {
		return false
	}
	if c.members[c.rep].coreEnd > H || c.members[c.rep].coreStart != coreStart || c.members[c.rep].coreEnd != coreEnd {
		return false
	}
	if content != "" {
		if _, done := hl.exportedContent[content]; done {
			return false
		}
	}
	if hl.auth == nil {
		hl.auth = make(map[uint64]authEntry)
	}
	hl.auth[id] = authEntry{revision: revision, content: c.members[c.rep].content, peak: c.members[c.rep].peak,
		snap: candidate}
	return true
}

type authEntry struct {
	revision uint64
	content  string
	peak     int64
	snap     highlightSnapshot
}

// markHighlightExported records a successful publication. It accepts either
// the current revision or a previously authorised one.
func (s *Session) markHighlightExported(id, revision uint64) {
	hl := s.highlightStateMaybe()
	if hl == nil {
		return
	}
	var snap highlightSnapshot
	var emit bool
	hl.mu.Lock()
	auth, authorized := hl.auth[id]
	if hl.exportedContent == nil {
		hl.exportedContent = make(map[string]int64)
	}
	c := hl.findLocked(id)
	if c != nil && !c.exported {
		ok := c.revision == revision || authorized && auth.revision == revision
		if ok {
			c.exported = true
			c.frozenIdent = c.members[c.rep].ident
			c.revision++
			if m := c.members[c.rep]; m.content != "" {
				hl.exportedContent[m.content] = m.peak
			}
			hl.summary.ExportedCount++
			snap = c.snapshot(c.revision, hl.include)
			snap.exportable = false
			snap.unavailable = "already-exported"
			emit = true
		}
	} else if c == nil && authorized && auth.revision == revision && auth.content != "" {
		// The event was revoked after authorization: the delivered snapshot
		// still counts as exported for content de-duplication and audit.
		hl.exportedContent[auth.content] = auth.peak
		hl.summary.ExportedCount++
		snap = auth.snap
		// The terminal revoke already advanced the published revision.
		snap.revision = max(snap.revision+2, revision+2)
		snap.exported = true
		snap.exportable = false
		snap.unavailable = "already-exported"
		emit = true
	}
	delete(hl.auth, id)
	hl.mu.Unlock()
	if emit {
		s.emitHighlight("exported", snap, s.heardUpper(), 0)
	}
}

// HighlightLogError reports an incomplete explicit highlight log or write
// failure. Nil when no explicit log was configured.
func (s *Session) HighlightLogError() error {
	hl := s.highlightStateMaybe()
	if hl == nil || hl.log == nil {
		return nil
	}
	return hl.log.logError()
}

// HighlightLoggerClosed drains and closes the explicit log. It is called at
// session end and is safe to call more than once.
func (s *Session) closeHighlightLog() error {
	hl := s.highlightStateMaybe()
	if hl == nil || hl.log == nil {
		return nil
	}
	return hl.log.close()
}

// SyncHighlights asks the programme thread to settle certification up to the
// current valid heard cursor. It does not wait for future highlights.
func (s *Session) SyncHighlights(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ch := s.syncChan()
	if ch == nil {
		return errors.New("highlight session is not running")
	}
	done := make(chan struct{})
	select {
	case ch <- done:
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return errors.New("session has stopped")
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		select {
		case <-done:
			return nil
		default:
			return errors.New("session has stopped before settling")
		}
	}
}

func (s *Session) syncChan() chan chan struct{} {
	if s.syncInit != nil {
		s.syncInit.Do(func() { s.syncCh = make(chan chan struct{}, 4) })
		return s.syncCh
	}
	return s.syncCh
}

// heardUpper returns the current valid heard upper bound H: the smaller of
// the generation-checked picture progress and the PCM actually emitted.
func (s *Session) heardUpper() int64 {
	return min(s.heard.Load(), s.emittedTo.Load())
}

// highlightSecretASCII are case-insensitive markers that indicate links,
// handles, accounts or credentials. Any match drops the whole summary because
// a partial redaction cannot prove the remainder is safe.
var highlightSecretASCII = []string{
	"http", "https", "ftp://", "://", "www.", "mailto:", "email", "e-mail",
	"token", "cookie", "password", "passwd", "pwd", "passcode", "bearer",
	"secret", "credential", "authorization", "api_key", "apikey", "api key",
	"access_key", "accesskey", "private_key", "username", "user id", "userid",
	"account", "login", "signin", "sign in", "wxid", "qq号", "qq:",
	"@", "＠", "{{", "}}", "${", "%7b", "%40", "=", "_", "\\", "<", ">",
}

// highlightSecretCJK are Chinese account/credential terms that never belong
// in an anonymous highlight summary.
var highlightSecretCJK = []string{
	"账号", "帐号", "账户", "帐户", "密码", "口令", "验证码", "手机号", "电话号码",
	"身份证", "银行卡", "收款码", "微信", "邮箱", "邮件地址", "网址", "链接",
	"二维码", "登录", "登陆", "密钥", "凭证", "授权码", "私聊", "加群",
	"帳號", "賬號", "帳戶", "賬戶", "密碼", "驗證碼", "手機號", "電話號碼",
	"身份證", "銀行卡", "收款碼", "郵箱", "郵件地址", "網址", "連結", "鏈接",
	"二維碼", "登錄", "登入", "密鑰", "憑證", "授權碼",
}

// sanitizeHighlightText limits a heard transcript summary to 48 runes and
// removes control characters, links, handles, accounts and credential-like
// tokens. Anything suspicious is dropped entirely.
func sanitizeHighlightText(text string) string {
	if text == "" || !utf8.ValidString(text) {
		return ""
	}
	var out []rune
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\n' || r == '\t' || r == '\r' || r == '\u3000' {
			r = ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ""
		}
		switch r {
		case '《', '》':
			return ""
		}
		out = append(out, r)
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return ""
	}
	if highlightTextUnsafe(s) {
		return ""
	}
	runes = []rune(s)
	if len(runes) > 48 {
		s = strings.TrimSpace(string(runes[:48]))
	}
	return s
}

func highlightTextUnsafe(s string) bool {
	// Check full-width punctuation, digits and letters as their ASCII
	// equivalents. Preserve the original typography in accepted summaries.
	s = strings.Map(func(r rune) rune {
		if r >= '！' && r <= '～' {
			r -= 0xfee0
		}
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
	for _, marker := range highlightSecretASCII {
		if strings.Contains(s, strings.ReplaceAll(marker, " ", "")) {
			return true
		}
	}
	for _, marker := range highlightSecretCJK {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return containsDomainLike(s) || containsLongDigitRun(s, 5)
}

// Include internationalized labels. Allow ordinary decimal numbers.
func containsDomainLike(s string) bool {
	runes := []rune(s)
	for i, r := range runes {
		if r != '.' && r != '｡' {
			continue
		}
		left := 0
		for j := i - 1; j >= 0; j-- {
			c := runes[j]
			if unicode.IsLetter(c) || unicode.IsDigit(c) || c == '-' {
				left++
				continue
			}
			break
		}
		right := 0
		for j := i + 1; j < len(runes); j++ {
			c := runes[j]
			if unicode.IsLetter(c) {
				right++
				continue
			}
			break
		}
		if left >= 1 && right >= 2 {
			return true
		}
	}
	return false
}

// containsLongDigitRun rejects account/phone/QQ-like numeric identifiers.
func containsLongDigitRun(s string, limit int) bool {
	run := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			run++
			if run >= limit {
				return true
			}
			continue
		}
		run = 0
	}
	return false
}

// highlightRetention bounds how long a metadata entry lives after its peak
// passed the heard cursor.
const highlightRetention = 120 * media.LiveRate

// highlightMaxClusters caps the active index.
const highlightMaxClusters = 64

// highlightMergeSamples is the 8 second clustering radius in output samples.
const highlightMergeSamples = 8 * media.LiveRate
