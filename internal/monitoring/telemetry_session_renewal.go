package monitoring

import "time"

// RotateSession changes only the credential binding for the same WSS session.
// Generation, series, alert windows and admission credits stay intact.
func (s *TelemetryIngress) RotateSession(node, previous, next, generation string, expires, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	binding := s.bindings[node]
	if binding == nil || binding.session != previous || binding.generation != generation || !binding.expires.After(now) || !expires.After(binding.expires) {
		return ErrTelemetrySession
	}
	binding.session, binding.expires = next, expires
	return nil
}
