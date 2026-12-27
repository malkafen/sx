package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func (f *hostForm) renamePasswordHost(m *model, h config.Host, pw string) tea.Cmd {
	var replacement app.PasswordReplacement
	if pw != "" {
		if f.cfg == nil {
			f.err = "cannot check the login address, reopen the form"
			return nil
		}
		resolved := f.cfg.ResolveHost(h)
		replacement = app.PasswordReplacement{Value: pw, Address: app.Addr(&resolved)}
	}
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
			m.reload(f.old)
		}
		f.finishSave(m, h, "", err)
		if err == nil && stored {
			status := "password moved"
			if pw != "" {
				status = "password stored"
			}
			m.setStatus("saved "+h.Name+" ("+status+")", false)
		}
		return nil
	})
}
