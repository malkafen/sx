package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func (f *hostForm) renamePasswordHost(m *model, h config.Host, replacement app.PasswordReplacement) tea.Cmd {
	title := "rename " + f.old + " to " + h.Name
	pending := newPrompt(title, "master password", true)
	pending.busy = true
	m.ov = pending
	var stored bool
	return m.askMaster(title, func(master string) error {
		var err error
		stored, err = app.RenamePasswordHost(f.tenant, master, f.orig, h, replacement)
		return err
	}, func(m *model, err error) tea.Cmd {
		m.ov = f
		if err != nil && !app.IsWarning(err) {
			m.reloadForReview(f.old)
		}
		f.finishSave(m, h, app.PasswordReplacement{}, err)
		if err == nil && stored {
			status := "password moved"
			if replacement.Value != "" {
				status = "password stored"
			}
			m.setStatus("saved "+h.Name+" ("+status+")", false)
		}
		return nil
	})
}
