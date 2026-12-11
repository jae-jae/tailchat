package ui

import mygoui "github.com/egoist/mygo/ui"

// Placeholder owned by mobile-shell worker.
func (a *App) applyMobileChrome(el mygoui.Element, p *zenPalette, radius float32, interactive bool) mygoui.Element {
	return el.Radius(radius).Background(p.Surface)
}
