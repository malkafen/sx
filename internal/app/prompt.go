package app

import (
	"strings"

	"github.com/malkafen/sx/internal/askpass"
)

// Prompt is a question ssh asks during login, shown by the TUI.
type Prompt struct {
	Text  string
	Kind  string // PromptSecret, PromptYesNo, PromptConfirm or PromptNotice
	reply chan promptReply
}

const (
	PromptSecret  = "secret"  // password, passphrase, code: hidden input
	PromptYesNo   = "yesno"   // unknown host key: answer "yes" or "no"
	PromptConfirm = "confirm" // y/n question
	PromptNotice  = "notice"  // information only (e.g. touch the security key)
)

type promptReply struct {
	text string
	ok   bool
}

// Answer replies to the prompt.
func (p *Prompt) Answer(text string) { p.send(promptReply{text, true}) }

// Refuse declines the prompt; ssh treats it as cancelled.
func (p *Prompt) Refuse() { p.send(promptReply{}) }

func (p *Prompt) send(r promptReply) {
	select {
	case p.reply <- r:
	default:
	}
}

// Event is something that happened while ssh is logging in.
type Event struct {
	Prompt *Prompt // a question for the human
	Authed bool    // login succeeded: hand the terminal over (Run)
	Exited bool    // ssh exited; call Finish
}

func (s *Session) ask(p askpass.Prompt) (string, bool, bool) {
	pr := &Prompt{Text: strings.TrimRight(p.Text, " \r\n"), reply: make(chan promptReply, 1)}
	switch {
	case p.Kind == "none":
		pr.Kind = PromptNotice
	case p.Kind == "confirm":
		pr.Kind = PromptConfirm
	case strings.Contains(p.Text, "(yes/no"):
		pr.Kind = PromptYesNo
	default:
		pr.Kind = PromptSecret
	}
	select {
	case s.events <- Event{Prompt: pr}:
	case <-s.stop:
		return "", false, true
	}
	if pr.Kind == PromptNotice {
		return "", true, true
	}
	select {
	case r := <-pr.reply:
		return r.text, r.ok, true
	case <-s.stop:
		return "", false, true
	}
}
