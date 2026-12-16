package content

import "time"

type Kind string

const (
	Unknown  Kind = "UNKNOWN"
	Match    Kind = "MATCH_COSTREAM"
	NonMatch Kind = "NON_MATCH"
	Enter         = .80
	Hold          = .68
	Expiry        = 12 * time.Second
)

// Detector belongs to exactly one media epoch. Never count a repeated
// thumbnail, nor allow historical confirmations to survive a probe outage.
type Detector struct {
	Kind         Kind
	Since        time.Duration // first verified frame of the current admission
	last, start  time.Duration
	seen         bool
	hits, misses int
}

func (d *Detector) Observe(at time.Duration, e Evidence) Kind {
	if d.seen && at-d.last < time.Second {
		return d.Kind
	}
	if d.seen && at-d.last >= Expiry {
		*d = Detector{}
	}
	d.seen, d.last = true, at
	if e.Score >= Enter || d.Kind == Match && e.Score >= Hold {
		d.misses = 0
		if d.hits == 0 {
			d.start = at
		}
		d.hits++
		if d.Kind != Match && d.hits >= 2 {
			d.Kind, d.Since = Match, d.start
		}
	} else {
		d.hits = 0
		if d.misses == 0 {
			d.start = at
		}
		d.misses++
		if d.misses >= 2 && at-d.start >= 2*time.Second {
			d.Kind = NonMatch
		}
	}
	if d.Kind == "" {
		d.Kind = Unknown
	}
	return d.Kind
}
