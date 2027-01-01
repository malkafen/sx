package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// ruKeys maps the letters of the Russian ЙЦУКЕН layout to what the same
// keys give in QWERTY, so that command keys work in either layout. Keys
// that give an ASCII character in both layouts are not mapped.
var ruKeys = func() map[rune]rune {
	m := map[rune]rune{}
	add := func(ru, en string) {
		e := []rune(en)
		for i, r := range []rune(ru) {
			m[r] = e[i]
		}
	}
	add("йцукенгшщзхъфывапролджэячсмитьбю", "qwertyuiop[]asdfghjkl;'zxcvbnm,.")
	add("ЙЦУКЕНГШЩЗХЪФЫВАПРОЛДЖЭЯЧСМИТЬБЮ", "QWERTYUIOP{}ASDFGHJKL:\"ZXCVBNM<>")
	return m
}()

// qwerty is k with Russian letters replaced by the QWERTY keys they are on;
// for command keys only, never for text.
func qwerty(k tea.KeyPressMsg) tea.KeyPressMsg {
	if k.Mod&tea.ModAlt != 0 {
		// Key.String prefers Text and would turn Alt shortcuts into plain commands.
		k.Text = ""
		return k
	}
	if k.Text == "" {
		return k
	}
	k.Text = strings.Map(func(r rune) rune {
		if v, ok := ruKeys[r]; ok {
			return v
		}
		return r
	}, k.Text)
	return k
}

// CSI-u can omit the physical key used for shortcuts in non-ASCII layouts.
func controlBase(k tea.KeyPressMsg) tea.KeyPressMsg {
	if k.Mod&tea.ModCtrl != 0 && k.BaseCode == 0 && k.Text == "" {
		k.BaseCode = ruKeys[k.Code]
	}
	return k
}

func keyName(k tea.KeyPressMsg) string {
	if k.String() == "ctrl+space" {
		return "ctrl+@"
	}
	return k.String()
}
