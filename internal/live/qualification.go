package live

import (
	"sync/atomic"
)

// qualification is a lightweight validity token for one admission of a
// source. A new token is allocated for every admission, so an old instance
// of the same caster or room can never inherit heard history, pending
// candidates or an in-flight export. Index entries, audio spans and chat
// buckets hold only this token and anonymous labels; never the source,
// lane, decoder or ring.
type qualification struct {
	id       uint64
	alive    atomic.Bool
	caster   string // real caster ID, kept internal
	label    string // session-local anonymous label used in exposed data
	roomKey  string // canonical platform:room, used to collapse duplicates
	official bool
}

func (q *qualification) valid() bool { return q != nil && q.alive.Load() }

// newQualificationLocked allocates a token for src. Caller holds Session.mu.
func (s *Session) newQualificationLocked(src *source) *qualification {
	meta := src.meta()
	id := s.nextQualID.Add(1)
	roomKey := meta.Key()
	if meta.URL == "" && meta.SamplePath == "" && meta.RoomID == "" {
		// Fixtures without any address still need distinct rooms.
		roomKey = "caster:" + src.profile.ID
	}
	q := &qualification{id: id, caster: src.profile.ID, roomKey: roomKey, official: meta.IsOfficial}
	q.label = s.anonLabelLocked(src.profile.ID)
	q.alive.Store(true)
	return q
}

// anonLabelLocked assigns a stable session-local anonymous number to a
// caster. Exposed highlight data must use these labels instead of IDs.
func (s *Session) anonLabelLocked(id string) string {
	if label := s.anon[id]; label != "" {
		return label
	}
	if s.anon == nil {
		s.anon = make(map[string]string)
	}
	label := "c" + itoa(int(s.nextAnon.Add(1)))
	if s.anon[id] != "" {
		return s.anon[id]
	}
	s.anon[id] = label
	return label
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// invalidate kills the qualification token of this source instance.
func (q *qualification) invalidate() {
	if q != nil {
		q.alive.Store(false)
	}
}

// permission returns the current qualification token of a tracking snapshot.
func (t *tracking) qualification() *qualification {
	if t == nil || t.permit == nil {
		return nil
	}
	return t.permit.qual
}
