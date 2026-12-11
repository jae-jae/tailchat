package ui

import mygoui "github.com/egoist/mygo/ui"

// Placeholder owned by mobile-shell worker.
func (a *App) renderMobileView(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	mygoui.Column(c).Fill().Background(p.Bg).Children(func() {
		a.renderMobileDevicesTab(c, snap, p)
		a.renderMobileSettingsTab(c, snap, p)
		a.renderMobileQRSheet(c, snap, p)
	})
}
