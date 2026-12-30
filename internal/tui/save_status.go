package tui

import (
	"strings"

	"github.com/malkafen/sx/internal/app"
)

// saveAtLogin saves a new address or the requested groups after a login and
// shows the outcome in the status line.
func (m *model) saveAtLogin(s *app.Session) {
	unsaved := s.Host == ""
	name, err := s.SaveAddress()
	if name != "" || unsaved && s.Host != "" || len(s.Result.GroupsAdded) > 0 {
		m.reload(s.Host)
	}
	m.loginSaveStatus(s, name, err)
}

func (m *model) loginSaveStatus(s *app.Session, name string, err error) {
	switch {
	case err != nil && !app.IsWarning(err):
		m.setStatus(err.Error(), true)
		return
	case name != "":
		m.setStatus(savedMsg(name, s.Result.JumpSaved), false)
	case len(s.Result.GroupsAdded) > 0:
		m.setStatus("added "+s.Host+" to groups "+strings.Join(s.Result.GroupsAdded, ", "), false)
	case s.Existing != "":
		m.setStatus(existingMsg(s.Existing), false)
	}
	if err != nil {
		message := err.Error()
		if m.status != "" {
			message = m.status + "; " + message
		}
		m.setStatus(message, true)
	}
}

// existingMsg is the status line when -n asked for a name but the address
// is already saved under another one.
func existingMsg(name string) string { return "already saved as " + name }

func savedMsg(name, jump string) string {
	msg := "saved as " + name
	if jump != "" {
		msg += ", jump as " + jump
	}
	return msg
}
