package ui

import mygoui "github.com/egoist/mygo/ui"

// OWNER: track tv-main. Stub from the frozen contract; replace freely.

// renderTVView renders the whole TV UI: rail, active section, overlays, hint
// bar, and applies D-pad / OK / Back keys to a.tv.nav.
func (a *App) renderTVView(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	mygoui.Column(c).Grow(1).Background(p.Bg).Children(func() {
		mygoui.Text(c, "TailChat TV").FontSize(tvFontTitle).TextColor(p.Ink)
	})
}
