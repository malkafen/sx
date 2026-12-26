package app

import (
	"fmt"

	"github.com/malkafen/sx/internal/paths"
)

func historyResult(t string, saveErr, historyErr error) error {
	if historyErr == nil {
		return saveErr
	}
	historyErr = fmt.Errorf("%s: %w", paths.Tilde(paths.HistoryFile(t)), historyErr)
	if w, ok := saveErr.(*Warning); ok {
		return &Warning{fmt.Errorf("%w, history not updated: %w", w.Err, historyErr)}
	}
	return &Warning{fmt.Errorf("history not updated: %w", historyErr)}
}
