package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
	"tailchat/internal/updater"
)

func newTVPagesHarness(t *testing.T, dark bool, sec tvSection, seed func(*mockAppAPI)) (*App, *mockAppAPI, *mygoui.Tester) {
	t.Helper()
	api := newMockAppAPI()
	if dark {
		api.config.Theme = model.ThemeDark
	} else {
		api.config.Theme = model.ThemeLight
	}
	if seed != nil {
		seed(api)
	}
	state := NewState(api)
	state.RefreshAll()
	app := NewApp(state)
	app.SetMobileStyle(MobileStyleAndroidTV)
	app.runAsync = func(fn func()) { fn() }
	app.tv.section = sec

	var tester *mygoui.Tester
	view := func(c *mygoui.Context) {
		svc := c.Services()
		app.state.SetInvalidate(svc.Invalidate)
		app.drainPendingAsync()

		snap := app.state.Snapshot()
		_, isDark := app.effectiveTheme(snap)
		c.SetTheme(zenTheme(isDark))
		p := zenPal(c)

		// Apply remote keys at the top of the frame before rendering.
		switch {
		case c.Shortcut(0, mygoui.KeyBack), c.Shortcut(0, mygoui.KeyEscape):
			if !tvHarnessHandleBack(app) {
				app.tv.section = tvSectionMessages
			}
		case !c.FocusTakesText() && !app.tv.pairInputEditing && tvDraftVal(app, tvDevNameEditingKey) != "1":
			switch {
			case c.Shortcut(0, mygoui.KeyUp):
				app.tv.nav.Move(tvUp)
			case c.Shortcut(0, mygoui.KeyDown):
				app.tv.nav.Move(tvDown)
			case c.Shortcut(0, mygoui.KeyLeft):
				app.tv.nav.Move(tvLeft)
			case c.Shortcut(0, mygoui.KeyRight):
				app.tv.nav.Move(tvRight)
			case c.Shortcut(0, mygoui.KeyEnter):
				app.tv.nav.Select()
			}
		}

		app.tv.nav.beginFrame()

		mygoui.Box(c).Fill().Background(p.Bg).Children(func() {
			mygoui.Row(c).Fill().Children(func() {
				renderTVTestRail(c, app, snap, p)
				mygoui.Box(c).Width(1).FillHeight().Background(p.Border)
				mygoui.Box(c).Grow(1).MinWidth(0).FillHeight().Children(func() {
					switch app.tv.section {
					case tvSectionChannels:
						app.renderTVChannels(c, snap, p)
					case tvSectionDevices:
						app.renderTVDevices(c, snap, p)
					case tvSectionPair:
						app.renderTVPair(c, snap, p)
					case tvSectionSettings:
						app.renderTVSettings(c, snap, p)
					default:
						mygoui.Column(c).Fill().Padding(tvSafeY, tvSafeX, tvSafeY+tvHintBarH, 28).Children(func() {
							mygoui.Text(c, "Messages").FontSize(tvFontTitle).Bold().TextColor(p.Ink)
						})
					}
				})
			})
			renderTVTestHintBar(c, snap, p)
		})

		if app.tv.nav.endFrame() {
			c.Invalidate()
		}
	}

	tester = mygoui.NewTester(view, 960, 540)
	tester.Frame()
	return app, api, tester
}

func tvHarnessHandleBack(a *App) bool {
	switch a.tv.section {
	case tvSectionChannels:
		return a.tvChannelsBack()
	case tvSectionDevices:
		return a.tvDevicesBack()
	case tvSectionPair:
		return a.tvPairBack()
	case tvSectionSettings:
		return a.tvSettingsBack()
	default:
		return false
	}
}

func renderTVTestRail(c *mygoui.Context, a *App, snap ViewSnapshot, p *zenPalette) {
	items := []struct {
		sec   tvSection
		key   string
		label string
		icon  *mygoui.SVG
	}{
		{tvSectionMessages, "rail-messages", tvText(snap.Locale, "Messages", "消息"), iconHash},
		{tvSectionChannels, "rail-channels", tvText(snap.Locale, "Channels", "频道"), iconHash},
		{tvSectionDevices, "rail-devices", tvText(snap.Locale, "Devices", "设备"), iconSmartphone},
		{tvSectionPair, "rail-pair", tvText(snap.Locale, "Pair", "配对新设备"), iconQRCode},
		{tvSectionSettings, "rail-settings", tvText(snap.Locale, "Settings", "设置"), iconSettings},
	}

	mygoui.Column(c).
		Width(tvRailW-1).
		FillHeight().
		Padding(tvSafeY, 12, tvSafeY+tvHintBarH, 20).
		Gap(6).
		Background(p.Surface).
		Children(func() {
			mygoui.Row(c).Gap(8).AlignItems(mygoui.Center).Padding(0, 6, 14, 6).Children(func() {
				mygoui.Box(c).Size(24, 24).Radius(7).Background(p.AccentSolid)
				mygoui.Text(c, "TailChat").FontSize(16).Bold().TextColor(p.Ink)
			})
			for i, it := range items {
				sec := it.sec
				focused := a.tv.nav.Item(tvGroupRail, it.key, i, 0, func() {
					a.tv.section = sec
				})
				active := a.tv.section == sec
				bg := mygoui.RGBA(0, 0, 0, 0)
				fg := p.InkSecondary
				if active {
					bg = p.AccentSoft
					fg = p.Accent
				}
				el := mygoui.Row(c.Key(it.key)).
					FillWidth().
					Height(40).
					Padding(0, 12).
					Gap(10).
					Radius(10).
					Background(bg).
					AlignItems(mygoui.Center).
					Children(func() {
						mygoui.Icon(c, it.icon).Size(16, 16).TextColor(fg)
						mygoui.Text(c, it.label).FontSize(15).FontWeight(600).TextColor(fg).SingleLine()
					})
				if focused {
					tvFocusStyle(el, p, true)
				}
			}
		})
}

func renderTVTestHintBar(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	mygoui.Row(c).
		Absolute().
		Left(0).Right(0).Bottom(0).
		Height(tvHintBarH).
		Padding(0, tvSafeX, 6, 28).
		Gap(16).
		AlignItems(mygoui.Center).
		Children(func() {
			mygoui.Text(c, tvText(snap.Locale, "↑↓ Navigate   ← Menu   OK Select   Back Return", "↑↓ 移动   ← 菜单   OK 确认   返回 上一页")).
				FontSize(tvFontMeta).
				TextColor(p.InkMuted)
		})
}

func seedTVChannels(api *mockAppAPI) {
	now := time.Now().UnixMilli()
	api.channels = append(api.channels,
		model.Channel{
			ChannelID: "ch-movies",
			Name:      "客厅电影",
			Members:   []string{"dev-self-001", "dev-peer-002"},
			CreatedAt: now - 60_000,
			UpdatedAt: now - 60_000,
		},
		model.Channel{
			ChannelID: "ch-music",
			Name:      "音乐分享",
			Members:   []string{"dev-peer-002"},
			CreatedAt: now - 30_000,
			UpdatedAt: now - 30_000,
		},
	)
}

func seedTVDevices(api *mockAppAPI) {
	now := time.Now().UnixMilli()
	api.identity.DeviceName = "客厅电视"
	api.identity.Platform = "android"
	api.config.DeviceName = "客厅电视"
	api.devices = []model.Device{
		{
			DeviceID:   "dev-self-001",
			Name:       "客厅电视",
			Platform:   "android",
			IsSelf:     true,
			LastSeenAt: now,
		},
		{
			DeviceID:   "dev-peer-002",
			Name:       "iPhone 17 Pro",
			Platform:   "ios",
			LastSeenAt: now - 2*60_000,
		},
		{
			DeviceID:   "dev-peer-003",
			Name:       "MacBook Air",
			Platform:   "macos",
			LastSeenAt: now - 15*60_000,
		},
		{
			DeviceID:   "dev-peer-004",
			Name:       "家庭 NAS",
			Platform:   "linux",
			LastSeenAt: now - 4*3600_000,
		},
	}
	api.peers = []model.PeerConnStatus{
		{
			DeviceID:  "dev-peer-002",
			Connected: true,
			PathKind:  model.ConnPathLAN,
			LatencyMs: 1.8,
			UpdatedAt: now,
		},
		{
			DeviceID:  "dev-peer-003",
			Connected: true,
			PathKind:  model.ConnPathDERP,
			LatencyMs: 38.5,
			UpdatedAt: now,
		},
	}
}

func TestTVPagesChannelsSwitchAndJoin(t *testing.T) {
	app, api, tester := newTVPagesHarness(t, true, tvSectionChannels, seedTVChannels)

	// Mark an unread message on ch-movies so the unread badge renders.
	api.emit(model.AppEvent{
		Type:      model.EventMessageAdded,
		ChannelID: "ch-movies",
		Message: &model.Message{
			MsgID:          "msg-movie-1",
			ChannelID:      "ch-movies",
			AuthorDeviceID: "dev-peer-002",
			AuthorName:     "iPhone 16",
			Kind:           model.MessageKindText,
			TextBody:       "今晚看什么？",
			CreatedAt:      time.Now().UnixMilli(),
		},
	})
	tester.Frame()

	// Move focus into content (row 0 = 默认频道).
	tvPress(tester, mygoui.KeyRight)
	if app.tv.nav.Zone() != tvGroupContent || app.tv.nav.FocusedKey() != "tv-ch-joined-default" {
		t.Fatalf("expected focus on default channel, got zone=%v key=%q", app.tv.nav.Zone(), app.tv.nav.FocusedKey())
	}

	if !tester.HasText("默认频道") || !tester.HasText("客厅电影") || !tester.HasText("音乐分享") {
		t.Fatalf("expected joined and other channels to render; texts=%v", tester.Texts())
	}
	tvShot(t, tester, "pages-channels-dark")

	// Move down to 客厅电影 and press OK -> switches active channel & returns to Messages.
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != "tv-ch-joined-ch-movies" {
		t.Fatalf("expected focus on ch-movies, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if got := app.state.ActiveChannelID(); got != "ch-movies" {
		t.Fatalf("active channel = %q, want ch-movies", got)
	}
	if app.tv.section != tvSectionMessages {
		t.Fatalf("section = %v, want tvSectionMessages", app.tv.section)
	}

	// Switch back to Channels and test Join on an other-channel row (音乐分享).
	app.tv.section = tvSectionChannels
	tester.Frame()
	if app.tv.nav.Zone() != tvGroupContent {
		tvPress(tester, mygoui.KeyRight)
	}
	tvPress(tester, mygoui.KeyDown) // to ch-music (other channel)
	if got := app.tv.nav.FocusedKey(); got != "tv-ch-other-ch-music" {
		t.Fatalf("expected focus on ch-music join row, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)

	snap := app.state.Snapshot()
	foundJoined := false
	for _, ch := range snap.JoinedChannels {
		if ch.ChannelID == "ch-music" {
			foundJoined = true
			break
		}
	}
	if !foundJoined {
		t.Fatalf("expected ch-music in JoinedChannels after Join, got %+v", snap.JoinedChannels)
	}
	if got := app.state.ActiveChannelID(); got != "ch-music" {
		t.Fatalf("expected active channel switched to ch-music after Join, got %q", got)
	}
	if app.tvChannelsBack() {
		t.Fatalf("tvChannelsBack() should return false")
	}

	// Light mode screenshot.
	_, _, lightTester := newTVPagesHarness(t, false, tvSectionChannels, seedTVChannels)
	tvPress(lightTester, mygoui.KeyRight)
	tvShot(t, lightTester, "pages-channels-light")
}

func TestTVPagesDevicesRevokeConfirmAndRename(t *testing.T) {
	app, api, tester := newTVPagesHarness(t, true, tvSectionDevices, seedTVDevices)

	// Enter content at row 0 (This TV).
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-dev-self" {
		t.Fatalf("expected focus on tv-dev-self, got %q", got)
	}
	tvShot(t, tester, "pages-devices-dark")

	// Rename this TV: OK -> type -> Enter saves; also verify Back cancels.
	tvPress(tester, mygoui.KeyEnter)
	if tvDraftVal(app, tvDevNameEditingKey) != "1" {
		t.Fatalf("expected dev name editing to open")
	}
	// Cancel with Back first.
	tvPress(tester, mygoui.KeyBack)
	if tvDraftVal(app, tvDevNameEditingKey) != "" {
		t.Fatalf("expected Back to cancel dev name editing")
	}

	// Rename and submit with Enter.
	tvPress(tester, mygoui.KeyEnter)
	for range len("客厅电视") {
		tester.Key(0, mygoui.KeyBackspace)
	}
	tester.Type("卧室电视")
	tvPress(tester, mygoui.KeyEnter)
	if got := api.Config().DeviceName; got != "卧室电视" {
		t.Fatalf("DeviceName = %q, want 卧室电视", got)
	}

	// Move down to iPhone 17 Pro and press OK -> opens confirm overlay.
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != "tv-dev-dev-peer-002" {
		t.Fatalf("expected focus on dev-peer-002, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if app.tv.confirmKey != "revoke:dev-peer-002" || !app.tv.openedOverlay {
		t.Fatalf("expected confirm overlay open, confirmKey=%q openedOverlay=%v", app.tv.confirmKey, app.tv.openedOverlay)
	}
	if app.tv.nav.Zone() != tvGroupOverlay || app.tv.nav.FocusedKey() != "tv-confirm-cancel" {
		t.Fatalf("expected focus trapped in overlay on cancel, zone=%v key=%q", app.tv.nav.Zone(), app.tv.nav.FocusedKey())
	}
	// Verify focus trap: Up/Left cannot escape overlay.
	tvPress(tester, mygoui.KeyLeft)
	tvPress(tester, mygoui.KeyUp)
	if app.tv.nav.Zone() != tvGroupOverlay {
		t.Fatalf("overlay focus trap escaped to zone %v", app.tv.nav.Zone())
	}
	tvShot(t, tester, "pages-devices-confirm-dark")

	// Press OK on 取消 -> closes overlay without revoking.
	tvPress(tester, mygoui.KeyEnter)
	if app.tv.confirmKey != "" || app.tv.openedOverlay {
		t.Fatalf("expected 取消 to close confirm overlay")
	}
	if len(api.revokedIDs) != 0 {
		t.Fatalf("expected no revocations after 取消, got %v", api.revokedIDs)
	}

	// Re-open confirm overlay and verify Back closes it (tvDevicesBack returns true).
	tvPress(tester, mygoui.KeyEnter)
	if !app.tvDevicesBack() {
		t.Fatalf("tvDevicesBack() should return true when confirm overlay is open")
	}
	tester.Frame()
	if app.tv.confirmKey != "" || app.tv.openedOverlay {
		t.Fatalf("expected tvDevicesBack to clear confirm overlay")
	}

	// Re-open via Back key through harness, then Right to 移除 and OK -> revokes device.
	tvPress(tester, mygoui.KeyEnter)
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-confirm-revoke" {
		t.Fatalf("expected focus on tv-confirm-revoke, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if len(api.revokedIDs) != 1 || api.revokedIDs[0] != "dev-peer-002" {
		t.Fatalf("revokedIDs = %v, want [dev-peer-002]", api.revokedIDs)
	}
	if app.tv.confirmKey != "" || app.tv.openedOverlay {
		t.Fatalf("expected overlay closed after revoke")
	}

	// Light mode screenshots (list + confirm).
	_, _, lightTester := newTVPagesHarness(t, false, tvSectionDevices, seedTVDevices)
	tvPress(lightTester, mygoui.KeyRight)
	tvShot(t, lightTester, "pages-devices-light")
	tvPress(lightTester, mygoui.KeyDown)
	tvPress(lightTester, mygoui.KeyEnter)
	tvShot(t, lightTester, "pages-devices-confirm-light")
}

func TestTVPagesPairQRAndJoinInput(t *testing.T) {
	app, api, tester := newTVPagesHarness(t, true, tvSectionPair, seedTVDevices)

	if app.pairCode == "" || app.pairingQRBitmap() == nil {
		t.Fatalf("expected pairing code and QR bitmap to be generated, code=%q", app.pairCode)
	}
	if !tester.HasText(app.pairCode) {
		t.Fatalf("expected pairing code text rendered; texts=%v", tester.Texts())
	}

	// Focus enters content on Refresh QR.
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-pair-refresh" {
		t.Fatalf("expected focus on tv-pair-refresh, got %q", got)
	}
	tvShot(t, tester, "pages-pair-dark")

	// Pressing OK on Refresh QR regenerates pairing code.
	oldCode := app.pairCode
	tvPress(tester, mygoui.KeyEnter)
	if app.pairCode == "" || app.pairCode == oldCode {
		t.Fatalf("expected Refresh QR to generate a new pairing code; old=%q new=%q", oldCode, app.pairCode)
	}

	// Move Right to 输入配对码 and press OK -> enters editing.
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-pair-enter-code" {
		t.Fatalf("expected focus on tv-pair-enter-code, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if !app.tv.pairInputEditing {
		t.Fatalf("expected pairInputEditing = true after OK on 输入配对码")
	}
	tvShot(t, tester, "pages-pair-input-dark")

	// Back leaves editing without leaving Pair section.
	tvPress(tester, mygoui.KeyBack)
	if app.tv.pairInputEditing {
		t.Fatalf("expected Back to exit pairInputEditing")
	}
	if app.tv.section != tvSectionPair {
		t.Fatalf("expected Back from pairInputEditing to stay on tvSectionPair, got %v", app.tv.section)
	}

	// Re-enter editing, type a valid pairing code and press Enter -> joins.
	tvPress(tester, mygoui.KeyEnter)
	tok := model.PairingToken{
		Version:     1,
		GroupID:     "grp-remote",
		HostDevID:   "dev-remote-host",
		HostName:    "Phone",
		TailcatAddr: "tc-remote",
		PairingPort: model.DefaultPairingPort,
		Secret:      "sec-123",
		ExpiresAt:   time.Now().Add(5 * time.Minute).UnixMilli(),
	}
	rawJSON, _ := json.Marshal(tok)
	_ = rawJSON
	encoded, err := tok.Encode()
	if err != nil {
		t.Fatalf("encode token: %v", err)
	}
	tester.Type(encoded)
	tvPress(tester, mygoui.KeyEnter)
	if len(api.joinedCodes) != 1 || api.joinedCodes[0] != encoded {
		t.Fatalf("joinedCodes = %v, want [%q]", api.joinedCodes, encoded)
	}
	if app.tv.pairInputEditing {
		t.Fatalf("expected pairInputEditing cleared after successful join")
	}

	// Light mode screenshot.
	_, _, lightTester := newTVPagesHarness(t, false, tvSectionPair, seedTVDevices)
	tvPress(lightTester, mygoui.KeyRight)
	tvShot(t, lightTester, "pages-pair-light")
}

func TestTVPagesSettingsThemeAndCycles(t *testing.T) {
	app, api, tester := newTVPagesHarness(t, true, tvSectionSettings, func(m *mockAppAPI) {
		m.config.DownloadDir = "/storage/emulated/0/Download/TailChat"
		m.config.AutoDownloadMaxBytes = 20 * 1024 * 1024
	})

	// Enter content at row 0 (Theme).
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-set-theme" {
		t.Fatalf("expected focus on tv-set-theme, got %q", got)
	}
	tvShot(t, tester, "pages-settings-dark")

	// Starts Dark -> OK cycles to Auto -> Light -> Dark.
	if got := api.Config().Theme; got != model.ThemeDark {
		t.Fatalf("initial theme = %q, want dark", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if got := api.Config().Theme; got != model.ThemeAuto {
		t.Fatalf("after 1st OK theme = %q, want auto", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if got := api.Config().Theme; got != model.ThemeLight {
		t.Fatalf("after 2nd OK theme = %q, want light", got)
	}
	tvShot(t, tester, "pages-settings-light")
	tvPress(tester, mygoui.KeyEnter)
	if got := api.Config().Theme; got != model.ThemeDark {
		t.Fatalf("after 3rd OK theme = %q, want dark", got)
	}

	// Row 1: Language (starts zh -> auto -> en -> zh).
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != "tv-set-language" {
		t.Fatalf("expected focus on tv-set-language, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if got := api.Config().Language; got != model.LanguageAuto {
		t.Fatalf("after language OK got %q, want auto", got)
	}

	// Row 2: LAN Direct toggle.
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != "tv-set-lan" {
		t.Fatalf("expected focus on tv-set-lan, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if !api.Config().DirectListenDisabled {
		t.Fatalf("expected DirectListenDisabled toggled to true")
	}

	// Row 3: Auto-download threshold (20 MB -> 50 MB).
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != "tv-set-autodl" {
		t.Fatalf("expected focus on tv-set-autodl, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if got := api.Config().AutoDownloadMaxBytes; got != 50*1024*1024 {
		t.Fatalf("AutoDownloadMaxBytes = %d, want 50MB", got)
	}

	// Row 4: Download directory (read-only display).
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != "tv-set-dldir" {
		t.Fatalf("expected focus on tv-set-dldir, got %q", got)
	}
	if !tester.HasText("/storage/emulated/0/Download/TailChat") {
		t.Fatalf("expected read-only download dir displayed")
	}

	// Row 5: Update check (isAndroidUpdateUI is true on TV).
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != "tv-set-update" {
		t.Fatalf("expected focus on tv-set-update, got %q", got)
	}
	checked := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"tag_name":"v9.9.9","html_url":"https://example.invalid/v9.9.9","assets":[{"name":"tailchat-9.9.9.apk","browser_download_url":"https://example.invalid/tailchat-9.9.9.apk","size":1024}]}`)
		select {
		case checked <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()
	mgr := updater.NewManager(updater.Options{
		Repo:       "jae-jae/tailchat",
		APIBase:    srv.URL,
		Platform:   "android",
		HTTPClient: srv.Client(),
	})
	app.state.SetUpdater(mgr)
	tester.Frame()
	tvPress(tester, mygoui.KeyEnter)
	select {
	case <-checked:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected update check to run on OK")
	}

	// Row 6: About.
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != "tv-set-about" {
		t.Fatalf("expected focus on tv-set-about, got %q", got)
	}
	if app.tvSettingsBack() {
		t.Fatalf("tvSettingsBack() should return false")
	}
}
