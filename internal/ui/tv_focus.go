package ui

// TV remote focus controller.
//
// Android TV has no pointer: the D-pad moves one visible focus around the
// screen. MyGo's own focus (Tab order + FocusGroup) does not move across
// regions by direction, so the TV shell keeps its own model here and draws
// the focus itself.
//
// Each frame, every focusable thing on screen registers itself with Item,
// giving its group (rail / content / overlay), a stable key and a grid
// position (row, col). Rows go top to bottom, cols left to right inside a
// row; rows and cols need not be dense. Movement:
//
//   - Up/Down go to the nearest row above/below in the same group, to the
//     item whose col is nearest the current col.
//   - Left/Right go to the nearest col in the same row. Left past the first
//     content col goes to the rail; Right from the rail enters the content
//     at the item it had last (else PreferContent's key, else the first).
//   - While any overlay item is registered, focus is trapped in the overlay
//     group; when the overlay goes away focus returns where it was.
//
// Keys are applied to the items of the previous frame (Move/Select are
// called at the top of a frame, before rendering), so Item can report the
// focused state of an item while it renders.

type tvGroup uint8

const (
	tvGroupRail tvGroup = iota
	tvGroupContent
	tvGroupOverlay
)

type tvDir uint8

const (
	tvUp tvDir = iota
	tvDown
	tvLeft
	tvRight
)

type tvItem struct {
	group    tvGroup
	key      string
	row, col int
	onSelect func()
}

type tvPos struct {
	key      string
	row, col int
}

type tvNav struct {
	// zone is the group the focus is in.
	zone tvGroup
	// last is the focused item of each group, kept while focus is elsewhere.
	last [3]tvPos
	has  [3]bool
	// zoneBeforeOverlay is where focus returns when an overlay closes.
	zoneBeforeOverlay tvGroup

	prefer string // content entry key when content has no remembered focus
	scope  string // what the content area shows (SetContentScope)

	items []tvItem // items of the last finished frame
	cur   []tvItem // items registered in the frame being built
	moved bool
	init  bool
}

// beginFrame starts registering this frame's items.
func (n *tvNav) beginFrame() {
	n.cur = n.cur[:0]
	n.prefer = ""
}

// Item registers a focusable item and reports whether it holds the focus.
// onSelect runs when OK/Enter is pressed on it; it may be nil.
func (n *tvNav) Item(g tvGroup, key string, row, col int, onSelect func()) bool {
	n.cur = append(n.cur, tvItem{group: g, key: key, row: row, col: col, onSelect: onSelect})
	return n.zone == g && n.has[g] && n.last[g].key == key
}

// PreferContent names the content item that Right from the rail enters when
// the content has no remembered focus (e.g. the newest message).
func (n *tvNav) PreferContent(key string) { n.prefer = key }

// SetContentScope names what the content area shows (e.g. the section). When
// it changes, the remembered content focus belongs to another page and is
// forgotten, so the new page is entered at its preferred/first item.
func (n *tvNav) SetContentScope(scope string) {
	if scope == n.scope {
		return
	}
	n.scope = scope
	n.has[tvGroupContent] = false
	if n.zone == tvGroupContent {
		// Keep the zone: the new page's entry item is picked at endFrame.
		n.moved = true
	}
}

// endFrame commits the frame's items, re-validates the focus against them
// and reports whether the focus changed (the caller then redraws).
func (n *tvNav) endFrame() bool {
	n.items = append(n.items[:0], n.cur...)
	before := n.zone
	beforeKey := n.FocusedKey()

	hasOverlay := n.groupHas(tvGroupOverlay)
	switch {
	case hasOverlay && n.zone != tvGroupOverlay:
		n.zoneBeforeOverlay = n.zone
		n.zone = tvGroupOverlay
		n.has[tvGroupOverlay] = false
	case !hasOverlay && n.zone == tvGroupOverlay:
		n.zone = n.zoneBeforeOverlay
		n.has[tvGroupOverlay] = false
	}
	if !n.init && n.groupHas(tvGroupRail) {
		n.init = true
		n.zone = tvGroupRail
	}
	if n.zone == tvGroupContent && !n.groupHas(tvGroupContent) && n.groupHas(tvGroupRail) {
		n.zone = tvGroupRail
	}
	for g := tvGroupRail; g <= tvGroupOverlay; g++ {
		n.revalidate(g)
	}
	n.moved = false
	return n.zone != before || n.FocusedKey() != beforeKey
}

// revalidate keeps group g's remembered focus on an item that still exists,
// falling back to the nearest row, else the group's first item.
func (n *tvNav) revalidate(g tvGroup) {
	if !n.groupHas(g) {
		return
	}
	if n.has[g] {
		if _, ok := n.find(g, n.last[g].key); ok {
			return
		}
		if it, ok := n.nearest(g, n.last[g].row, n.last[g].col); ok {
			n.set(it)
			return
		}
	}
	if g == tvGroupContent && n.prefer != "" {
		if it, ok := n.find(g, n.prefer); ok {
			n.set(it)
			return
		}
	}
	if it, ok := n.first(g); ok {
		n.set(it)
	}
}

// Zone reports the group holding the focus.
func (n *tvNav) Zone() tvGroup { return n.zone }

// FocusedKey reports the key of the focused item ("" for none).
func (n *tvNav) FocusedKey() string {
	if !n.has[n.zone] {
		return ""
	}
	return n.last[n.zone].key
}

// Moved reports whether a key moved the focus since the last endFrame: the
// renderer then scrolls the focused item into view.
func (n *tvNav) Moved() bool { return n.moved }

// Focus puts the focus on an item of the last frame.
func (n *tvNav) Focus(g tvGroup, key string) {
	if it, ok := n.find(g, key); ok {
		n.set(it)
		if g != tvGroupOverlay || n.groupHas(tvGroupOverlay) {
			n.zone = g
		}
		n.moved = true
		return
	}
	// Not on screen yet (e.g. a page that renders next frame): remember it.
	n.last[g] = tvPos{key: key}
	n.has[g] = true
	n.zone = g
	n.moved = true
}

// Move moves the focus one step; it reports whether it moved.
func (n *tvNav) Move(d tvDir) bool {
	g := n.zone
	if !n.has[g] {
		if it, ok := n.first(g); ok {
			n.set(it)
			n.moved = true
			return true
		}
		return false
	}
	cur := n.last[g]
	switch d {
	case tvUp, tvDown:
		bestRow, found := 0, false
		for _, it := range n.items {
			if it.group != g {
				continue
			}
			if (d == tvUp && it.row < cur.row && (!found || it.row > bestRow)) ||
				(d == tvDown && it.row > cur.row && (!found || it.row < bestRow)) {
				bestRow, found = it.row, true
			}
		}
		if !found {
			return false
		}
		if it, ok := n.nearestInRow(g, bestRow, cur.col); ok {
			n.set(it)
			n.moved = true
			return true
		}
		return false
	case tvLeft, tvRight:
		var best tvItem
		found := false
		for _, it := range n.items {
			if it.group != g || it.row != cur.row {
				continue
			}
			if (d == tvLeft && it.col < cur.col && (!found || it.col > best.col)) ||
				(d == tvRight && it.col > cur.col && (!found || it.col < best.col)) {
				best, found = it, true
			}
		}
		if found {
			n.set(best)
			n.moved = true
			return true
		}
		if d == tvLeft && g == tvGroupContent && n.groupHas(tvGroupRail) {
			n.zone = tvGroupRail
			n.revalidate(tvGroupRail)
			n.moved = true
			return true
		}
		if d == tvRight && g == tvGroupRail && n.groupHas(tvGroupContent) {
			n.zone = tvGroupContent
			n.revalidate(tvGroupContent)
			n.moved = true
			return true
		}
	}
	return false
}

// Select runs the focused item's action; it reports whether there was one.
func (n *tvNav) Select() bool {
	if !n.has[n.zone] {
		return false
	}
	it, ok := n.find(n.zone, n.last[n.zone].key)
	if !ok || it.onSelect == nil {
		return false
	}
	it.onSelect()
	return true
}

func (n *tvNav) set(it tvItem) {
	n.last[it.group] = tvPos{key: it.key, row: it.row, col: it.col}
	n.has[it.group] = true
}

func (n *tvNav) groupHas(g tvGroup) bool {
	for _, it := range n.items {
		if it.group == g {
			return true
		}
	}
	return false
}

func (n *tvNav) find(g tvGroup, key string) (tvItem, bool) {
	for _, it := range n.items {
		if it.group == g && it.key == key {
			return it, true
		}
	}
	return tvItem{}, false
}

func (n *tvNav) first(g tvGroup) (tvItem, bool) {
	var best tvItem
	found := false
	for _, it := range n.items {
		if it.group != g {
			continue
		}
		if !found || it.row < best.row || (it.row == best.row && it.col < best.col) {
			best, found = it, true
		}
	}
	return best, found
}

// nearest finds the item of g closest to (row, col), rows first.
func (n *tvNav) nearest(g tvGroup, row, col int) (tvItem, bool) {
	bestRow, found := 0, false
	for _, it := range n.items {
		if it.group != g {
			continue
		}
		if !found || absInt(it.row-row) < absInt(bestRow-row) {
			bestRow, found = it.row, true
		}
	}
	if !found {
		return tvItem{}, false
	}
	return n.nearestInRow(g, bestRow, col)
}

func (n *tvNav) nearestInRow(g tvGroup, row, col int) (tvItem, bool) {
	var best tvItem
	found := false
	for _, it := range n.items {
		if it.group != g || it.row != row {
			continue
		}
		if !found || absInt(it.col-col) < absInt(best.col-col) ||
			(absInt(it.col-col) == absInt(best.col-col) && it.col < best.col) {
			best, found = it, true
		}
	}
	return best, found
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
