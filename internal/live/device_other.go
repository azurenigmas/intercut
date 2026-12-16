//go:build !windows

package live

func (s *Session) measureDevice() { s.event("device_error", "detail", "WASAPI requires Windows") }
