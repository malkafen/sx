package tui

func (m *model) placePinnedGuest(cur *tab, p *pane) (changed []*tab, addedHere bool) {
	for _, t := range m.tabs {
		if t == p.t || t.root == nil {
			continue
		}
		if t.root.find(p) == nil {
			m.insertGuest(t, p)
			if t == cur {
				addedHere = true
			}
		} else if t.zoom {
			t.zoom = false
		} else {
			continue
		}
		changed = append(changed, t)
	}
	return changed, addedHere
}

func (m *model) showPinnedGuest(cur *tab, p *pane, addedHere bool) {
	if cur == nil || cur == p.t || cur.root == nil || cur.root.find(p) == nil {
		return
	}
	if addedHere {
		cur.focus = p
	}
	m.guest = p
	select {
	case p.shown <- struct{}{}:
	default:
	}
	m.relayout(cur)
}
