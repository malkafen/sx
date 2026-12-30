package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

// connDone offers to store a password typed by hand too. The host list
// stays in the current tenant: a session of another one may end in a tab
// not shown.
func (m *model) connDone(s *app.Session) tea.Cmd {
	r := s.Result
	t := s.Tenant()
	name := ""
	if h := m.selected(); h != nil && m.tab() == nil {
		name = h.Name
	} else if t == m.tenant {
		name = r.Host
	}
	m.reload(name)
	if !r.Authed {
		m.restoreFilter()
	}
	m.connStatus(s)
	if r.ManualPassword && r.Host != "" {
		m.offerPassword(s)
	}
	return nil
}

func (m *model) connStatus(s *app.Session) {
	r := s.Result
	label := s.Label()
	switch {
	case r.Err != nil && !app.IsWarning(r.Err) && !r.Authed:
		m.failed(label + ": " + r.Err.Error())
	case r.Err != nil && !app.IsWarning(r.Err):
		m.setStatus(r.Err.Error(), true)
	case !r.Authed:
		m.loginFailureStatus(label, r)
	case r.Lost():
		if r.Err != nil {
			m.setStatus(r.Err.Error(), true)
		}
		return
	default:
		m.closedStatus(label, s.Existing, r)
	}
	m.appendConnWarning(r.Err)
}

func (m *model) loginFailureStatus(label string, r app.Result) {
	if r.Cancelled {
		m.setStatus(label+": cancelled", false)
		return
	}
	line := r.LastLine
	if line == "" {
		line = fmt.Sprintf("exit %d", r.Code)
	}
	if r.Host == "" {
		label += " (not saved)" // before the reason: a long line gets cut
	}
	m.failed(label + ": " + line)
}

func (m *model) closedStatus(label, existing string, r app.Result) {
	switch {
	case r.Saved:
		msg := savedMsg(r.Host, r.JumpSaved)
		if r.Code != 0 {
			msg += fmt.Sprintf("; exit %d", r.Code)
		}
		m.setStatus(msg, r.Code == 255)
	case r.Code != 0:
		m.setStatus(fmt.Sprintf("%s: exit %d", label, r.Code), r.Code == 255)
	case existing != "":
		m.setStatus(existingMsg(existing), false)
	case len(r.GroupsAdded) > 0:
		m.setStatus(label+" closed; added to groups "+strings.Join(r.GroupsAdded, ", "), false)
	default:
		m.setStatus(label+" closed", false)
	}
}

func (m *model) appendConnWarning(err error) {
	if err != nil && app.IsWarning(err) {
		m.setStatus(m.status+"; "+err.Error(), true)
	}
}
