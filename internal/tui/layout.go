package tui

import tea "github.com/charmbracelet/bubbletea"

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
func qwerty(k tea.KeyMsg) tea.KeyMsg {
	if k.Type != tea.KeyRunes || k.Paste {
		return k
	}
	var rs []rune
	for i, r := range k.Runes {
		if e, ok := ruKeys[r]; ok {
			if rs == nil {
				rs = append([]rune(nil), k.Runes...)
			}
			rs[i] = e
		}
	}
	if rs != nil {
		k.Runes = rs
	}
	return k
}
