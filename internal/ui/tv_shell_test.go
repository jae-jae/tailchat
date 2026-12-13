package ui

import (
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// OWNER: track tv-main.

func TestTVShellRailInitialFocusNavigationAndSectionSwitch(t *testing.T) {
	app, api, tester := newTVTestApp(t, true)
	now := time.Now().UnixMilli()
	api.mu.Lock()
	api.devices = append(api.devices,
		model.Device{DeviceID: "dev-peer-003", Name: "MacBook Air", Platform: "macos"},
		model.Device{DeviceID: "dev-peer-004", Name: "Pixel 10", Platform: "android"},
	)
	api.peers = append(api.peers, model.PeerConnStatus{
		DeviceID:  "dev-peer-003",
		Connected: true,
		PathKind:  model.ConnPathLAN,
		UpdatedAt: now,
	})
	api.mu.Unlock()
	app.state.RefreshAll()
	app.state.SetToast("", false)
	// Simulate 3 unread messages on a secondary channel so the Messages unread badge shows.
	app.state.mu.Lock()
	app.state.unreadCounts["ch-extra"] = 3
	app.state.mu.Unlock()
	tester.Frame()

	// Starts focused on first rail item (Messages).
	if app.tv.nav.Zone() != tvGroupRail || app.tv.nav.FocusedKey() != "tv-rail-messages" {
		t.Fatalf("initial focus: zone=%v key=%q, want rail/tv-rail-messages", app.tv.nav.Zone(), app.tv.nav.FocusedKey())
	}
	if app.tv.section != tvSectionMessages {
		t.Fatalf("initial section=%v, want tvSectionMessages", app.tv.section)
	}
	if app.tvCanGoBack() {
		t.Fatalf("tvCanGoBack must be false at root")
	}

	// Back at root must NOT be taken (no crash, state unchanged).
	tvPress(tester, mygoui.KeyBack)
	tvPress(tester, mygoui.KeyEscape)
	if app.tv.section != tvSectionMessages || app.tv.nav.Zone() != tvGroupRail || app.tv.nav.FocusedKey() != "tv-rail-messages" {
		t.Fatalf("Back at root mutated state: section=%v zone=%v key=%q", app.tv.section, app.tv.nav.Zone(), app.tv.nav.FocusedKey())
	}

	tvShot(t, tester, "main-dark-rail")

	// Down on rail moves through Channels -> Devices -> Pair -> Settings.
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != "tv-rail-channels" {
		t.Fatalf("after Down got %q, want tv-rail-channels", got)
	}
	// OK on rail item switches section.
	tvPress(tester, mygoui.KeyEnter)
	if app.tv.section != tvSectionChannels {
		t.Fatalf("after OK on Channels section=%v, want tvSectionChannels", app.tv.section)
	}

	// Back from non-Messages section returns to Messages.
	if !app.tvCanGoBack() {
		t.Fatalf("tvCanGoBack must be true when section != Messages")
	}
	tvPress(tester, mygoui.KeyBack)
	if app.tv.section != tvSectionMessages {
		t.Fatalf("Back from Channels section=%v, want tvSectionMessages", app.tv.section)
	}

	// Right from rail enters timeline content (prefers newest message).
	tvPress(tester, mygoui.KeyRight)
	if app.tv.nav.Zone() != tvGroupContent || app.tv.nav.FocusedKey() != "tv-msg-msg-002" {
		t.Fatalf("after Right into timeline: zone=%v key=%q", app.tv.nav.Zone(), app.tv.nav.FocusedKey())
	}

	// Back from content returns focus to the rail.
	tvPress(tester, mygoui.KeyBack)
	if app.tv.nav.Zone() != tvGroupRail {
		t.Fatalf("Back from content: zone=%v, want tvGroupRail", app.tv.nav.Zone())
	}
}

func TestTVShellLightModeAndToast(t *testing.T) {
	app, _, tester := newTVTestApp(t, false)
	app.state.SetToast("已复制到剪贴板", false)
	tester.Frame()
	if !tester.HasText("已复制到剪贴板") {
		t.Fatalf("expected toast text in TV view")
	}
	tvShot(t, tester, "main-light-rail-toast")
}

func TestTVShellPointerClickRailItem(t *testing.T) {
	app, _, tester := newTVTestApp(t, true)
	if err := tester.Click("设备"); err != nil {
		t.Fatalf("click Devices rail item: %v", err)
	}
	tester.Frame()
	if app.tv.section != tvSectionDevices {
		t.Fatalf("after click Devices section=%v, want tvSectionDevices", app.tv.section)
	}
}
