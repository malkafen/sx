package tui

import (
	"errors"
	"os"

	"github.com/malkafen/sx/internal/config"
)

func (m *model) tenantResult(action, name string, err error) {
	result := action + " tenant " + name
	if err != nil {
		m.setStatus(m.status+", "+result, true)
		return
	}
	m.setStatus(result, false)
}

func (m *model) reportCurrent(saveErr, loadErr error) error {
	if saveErr == nil {
		return loadErr
	}
	if saved, _ := config.RecordedTenant(); saved == m.tenant {
		return loadErr
	}
	warning := "not saved as current (" + m.tenant + "), " + currentFailure(saveErr)
	if loadErr != nil {
		warning = "hosts.yaml not loaded, " + warning + ", " + loadErr.Error()
	}
	m.currentWarning = warning
	m.setStatus(warning, true)
	if loadErr != nil {
		return loadErr
	}
	return saveErr
}

func (m *model) restoreStatus(status string, isErr bool) {
	if m.currentWarning != "" {
		m.setStatus(m.currentWarning+", "+status, true)
		return
	}
	m.setStatus(status, isErr)
}

func currentFailure(err error) string {
	var path *os.PathError
	var link *os.LinkError
	switch {
	case errors.As(err, &path):
		return "config.yaml: " + path.Err.Error()
	case errors.As(err, &link):
		return "config.yaml: " + link.Err.Error()
	default:
		return "check config.yaml"
	}
}
