package media

import "time"

// SamplesAt and SampleTime split whole seconds before scaling. Multiplying
// nanoseconds by 48000 directly overflows after about 53 hours.
func SamplesAt(d time.Duration, rate int64) int64 {
	return int64(d/time.Second)*rate + int64(d%time.Second)*rate/int64(time.Second)
}

// SampleTime rounds positive timestamps up so a round trip never loses a sample.
func SampleTime(samples, rate int64) time.Duration {
	whole, rem := samples/rate, samples%rate
	ns := rem * int64(time.Second)
	if rem > 0 {
		ns += rate - 1
	} else if rem < 0 {
		ns -= rate - 1
	}
	return time.Duration(whole)*time.Second + time.Duration(ns/rate)
}
