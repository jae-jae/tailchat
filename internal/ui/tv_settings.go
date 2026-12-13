package ui

import mygoui "github.com/egoist/mygo/ui"

// OWNER: track tv-pages. Stub from the frozen contract; replace freely.

// renderTVSettings renders the Settings section into the content area right of the
// rail (tvGroupContent items; confirm dialogs use tvGroupOverlay).
func (a *App) renderTVSettings(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {}

// tvSettingsBack handles the remote's Back while the Settings section is shown. It
// returns true when it consumed Back by closing section-local state (an
// input being edited, a confirmation, a sub-view); false lets the shell go
// back to the Messages section.
func (a *App) tvSettingsBack() bool { return false }
