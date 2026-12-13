package ui

import "testing"

// registerTimeline registers a rail of 5 items and a content area of rows,
// each row holding cols items, then ends the frame.
func registerFrame(n *tvNav, railItems int, rows [][]int, selected *string) {
	n.beginFrame()
	for i := 0; i < railItems; i++ {
		key := "rail-" + itoa(i)
		n.Item(tvGroupRail, key, i, 0, func() { *selected = key })
	}
	for r, cols := range rows {
		for _, col := range cols {
			key := "c-" + itoa(r) + "-" + itoa(col)
			n.Item(tvGroupContent, key, r, col, func() { *selected = key })
		}
	}
	n.endFrame()
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}

func TestTVNavStartsOnFirstRailItem(t *testing.T) {
	var n tvNav
	var sel string
	registerFrame(&n, 5, [][]int{{0, 1}, {0}}, &sel)
	if n.Zone() != tvGroupRail || n.FocusedKey() != "rail-0" {
		t.Fatalf("zone=%v key=%q, want rail/rail-0", n.Zone(), n.FocusedKey())
	}
}

func TestTVNavRailUpDownAndSelect(t *testing.T) {
	var n tvNav
	var sel string
	registerFrame(&n, 5, nil, &sel)
	n.Move(tvDown)
	n.Move(tvDown)
	if got := n.FocusedKey(); got != "rail-2" {
		t.Fatalf("after 2x down got %q", got)
	}
	n.Move(tvUp)
	n.Move(tvUp)
	n.Move(tvUp) // clamps at the top
	if got := n.FocusedKey(); got != "rail-0" {
		t.Fatalf("after 3x up got %q", got)
	}
	n.Move(tvDown)
	if !n.Select() || sel != "rail-1" {
		t.Fatalf("select ran %q", sel)
	}
}

func TestTVNavRightEntersContentLeftReturnsToRail(t *testing.T) {
	var n tvNav
	var sel string
	rows := [][]int{{0, 1, 2}, {0, 1}, {0}}
	registerFrame(&n, 5, rows, &sel)
	n.Move(tvDown) // rail-1
	n.Move(tvRight)
	if n.Zone() != tvGroupContent || n.FocusedKey() != "c-0-0" {
		t.Fatalf("enter content: zone=%v key=%q", n.Zone(), n.FocusedKey())
	}
	n.Move(tvRight)
	n.Move(tvRight)
	n.Move(tvRight) // clamps at the row's end
	if got := n.FocusedKey(); got != "c-0-2" {
		t.Fatalf("row walk got %q", got)
	}
	n.Move(tvDown) // row 1 has cols 0,1: nearest to col 2 is col 1
	if got := n.FocusedKey(); got != "c-1-1" {
		t.Fatalf("down nearest col got %q", got)
	}
	n.Move(tvLeft)
	n.Move(tvLeft) // past col 0 goes to the rail, at the item it left
	if n.Zone() != tvGroupRail || n.FocusedKey() != "rail-1" {
		t.Fatalf("back to rail: zone=%v key=%q", n.Zone(), n.FocusedKey())
	}
	n.Move(tvRight) // content remembers its focus
	if got := n.FocusedKey(); got != "c-1-0" {
		t.Fatalf("content memory got %q", got)
	}
}

func TestTVNavPreferredContentEntry(t *testing.T) {
	var n tvNav
	var sel string
	n.beginFrame()
	n.Item(tvGroupRail, "rail-0", 0, 0, nil)
	for r := 0; r < 4; r++ {
		n.Item(tvGroupContent, "m"+itoa(r), r, 0, nil)
	}
	n.PreferContent("m3") // e.g. the newest message at the bottom of a timeline
	n.endFrame()
	_ = sel
	n.Move(tvRight)
	if got := n.FocusedKey(); got != "m3" {
		t.Fatalf("preferred entry got %q", got)
	}
}

func TestTVNavFocusSurvivesVanishedItem(t *testing.T) {
	var n tvNav
	var sel string
	registerFrame(&n, 1, [][]int{{0}, {0}, {0}, {0}}, &sel)
	n.Move(tvRight)
	n.Move(tvDown)
	n.Move(tvDown) // c-2-0
	// Next frame, row 2 is gone (message deleted): focus goes to the nearest row.
	n.beginFrame()
	n.Item(tvGroupRail, "rail-0", 0, 0, nil)
	n.Item(tvGroupContent, "c-0-0", 0, 0, nil)
	n.Item(tvGroupContent, "c-1-0", 1, 0, nil)
	n.Item(tvGroupContent, "c-3-0", 3, 0, nil)
	n.endFrame()
	if got := n.FocusedKey(); got != "c-1-0" && got != "c-3-0" {
		t.Fatalf("vanished focus fell to %q", got)
	}
}

func TestTVNavOverlayTrapsFocusAndRestores(t *testing.T) {
	var n tvNav
	var sel string
	registerFrame(&n, 2, [][]int{{0, 1}}, &sel)
	n.Move(tvRight) // c-0-0
	n.beginFrame()
	n.Item(tvGroupRail, "rail-0", 0, 0, nil)
	n.Item(tvGroupContent, "c-0-0", 0, 0, nil)
	n.Item(tvGroupOverlay, "ok", 0, 0, func() { sel = "ok" })
	n.Item(tvGroupOverlay, "cancel", 0, 1, func() { sel = "cancel" })
	n.endFrame()
	if n.Zone() != tvGroupOverlay || n.FocusedKey() != "ok" {
		t.Fatalf("overlay entry: zone=%v key=%q", n.Zone(), n.FocusedKey())
	}
	n.Move(tvLeft) // cannot leave an overlay
	n.Move(tvUp)
	if n.Zone() != tvGroupOverlay || n.FocusedKey() != "ok" {
		t.Fatalf("overlay trap broke: zone=%v key=%q", n.Zone(), n.FocusedKey())
	}
	n.Move(tvRight)
	if !n.Select() || sel != "cancel" {
		t.Fatalf("overlay select got %q", sel)
	}
	// Overlay closes: focus returns to where it was.
	registerFrame(&n, 2, [][]int{{0, 1}}, &sel)
	if n.Zone() != tvGroupContent || n.FocusedKey() != "c-0-0" {
		t.Fatalf("restore after overlay: zone=%v key=%q", n.Zone(), n.FocusedKey())
	}
}

func TestTVNavIsFocusedDuringRender(t *testing.T) {
	var n tvNav
	var sel string
	registerFrame(&n, 2, [][]int{{0}}, &sel)
	n.beginFrame()
	if !n.Item(tvGroupRail, "rail-0", 0, 0, nil) {
		t.Fatalf("Item must report the focused item while rendering")
	}
	if n.Item(tvGroupRail, "rail-1", 1, 0, nil) {
		t.Fatalf("Item reported an unfocused item as focused")
	}
	n.endFrame()
	if n.Moved() {
		t.Fatalf("Moved must be false on a frame without movement")
	}
	n.Move(tvDown)
	if !n.Moved() {
		t.Fatalf("Moved must be true right after a move until the next endFrame")
	}
}

func TestTVNavFocusExplicit(t *testing.T) {
	var n tvNav
	var sel string
	registerFrame(&n, 3, [][]int{{0}, {0}}, &sel)
	n.Focus(tvGroupContent, "c-1-0")
	if n.Zone() != tvGroupContent || n.FocusedKey() != "c-1-0" {
		t.Fatalf("explicit focus: zone=%v key=%q", n.Zone(), n.FocusedKey())
	}
}

func TestTVNavContentScopeChangeForgetsContentFocus(t *testing.T) {
	var n tvNav
	frame := func(scope string, keys []string, prefer string) {
		n.beginFrame()
		n.SetContentScope(scope)
		n.Item(tvGroupRail, "rail-0", 0, 0, nil)
		for i, k := range keys {
			n.Item(tvGroupContent, k, i, 0, nil)
		}
		if prefer != "" {
			n.PreferContent(prefer)
		}
		n.endFrame()
	}
	frame("channels", []string{"ch-a", "ch-b"}, "")
	n.Move(tvRight)
	if got := n.FocusedKey(); got != "ch-a" {
		t.Fatalf("channels entry got %q", got)
	}
	n.Move(tvLeft)
	// Section switches to messages: the channels focus must not leak in.
	frame("messages", []string{"m1", "m2", "m3"}, "m3")
	n.Move(tvRight)
	if got := n.FocusedKey(); got != "m3" {
		t.Fatalf("after scope change Right entered %q, want preferred m3", got)
	}
}
