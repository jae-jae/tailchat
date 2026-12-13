package ui

import mygoui "github.com/egoist/mygo/ui"

// OWNER: track tv-pages. Stub from the frozen contract; replace freely.

// renderTVChannels renders the Channels section into the content area right of the
// rail (tvGroupContent items; confirm dialogs use tvGroupOverlay).
func (a *App) renderTVChannels(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {}

// tvChannelsBack handles the remote's Back while the Channels section is shown. It
// returns true when it consumed Back by closing section-local state (an
// input being edited, a confirmation, a sub-view); false lets the shell go
// back to the Messages section.
func (a *App) tvChannelsBack() bool { return false }
