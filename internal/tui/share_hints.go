package tui

func (s *shareInfo) hints() string {
	action := "pause"
	if s.a.paused {
		action = "resume"
	}
	return "↑↓ pgup pgdn scroll · enter copy · p " + action + " · s stop · esc close"
}
