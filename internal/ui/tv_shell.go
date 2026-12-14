package ui

import (
	"fmt"
	"strings"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// OWNER: track tv-main.

var (
	tvIconMessageCircle = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M7.9 20A9 9 0 1 0 4 16.1L2 22Z"/></svg>`))

	tvIconMessageSquare = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/></svg>`))

	tvIconChevronLeft = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="m15 18-6-6 6-6"/></svg>`))

	tvIconChevronRight = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="m9 18 6-6-6-6"/></svg>`))

	tvIconRotateCw = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-9-9c2.52 0 4.93 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/></svg>`))

	tvIconKeyboard = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="20" height="16" x="2" y="4" rx="2"/><path d="M6 8h.01"/><path d="M10 8h.01"/><path d="M14 8h.01"/><path d="M18 8h.01"/><path d="M8 12h.01"/><path d="M12 12h.01"/><path d="M16 12h.01"/><path d="M7 16h10"/></svg>`))
)

type tvLocalKey struct{}

type tvLocalState struct {
	composerRef         mygoui.Handle
	timelineScroll      mygoui.ScrollState
	lastChannelID       string
	lastTailID          string
	scrolledInit        bool
	pendingEnterContent bool

	viewerActionBar     bool
	viewerSlideshow     bool
	viewerSlideshowLast time.Time
	viewerRotateDeg     int
	viewerInfoOpen      bool
}

func tvLocal(c *mygoui.Context) *tvLocalState {
	p := mygoui.Local(c.Root(), tvLocalKey{}, func() *tvLocalState {
		return &tvLocalState{}
	})
	return *p
}

func tvRailKey(sec tvSection) string {
	switch sec {
	case tvSectionMessages:
		return "tv-rail-messages"
	case tvSectionChannels:
		return "tv-rail-channels"
	case tvSectionDevices:
		return "tv-rail-devices"
	case tvSectionPair:
		return "tv-rail-pair"
	case tvSectionSettings:
		return "tv-rail-settings"
	default:
		return "tv-rail-messages"
	}
}

// renderTVView renders the whole TV UI: rail, active section, overlays, hint
// bar, and applies D-pad / OK / Back keys to a.tv.nav.
func (a *App) renderTVView(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	a.syncPairingEventState(snap)
	st := tvLocal(c)

	// Apply D-pad / OK keys against the previous frame's registered items.
	editingText := a.tv.composerEditing || a.tv.pairInputEditing || c.FocusTakesText()
	if !editingText {
		if a.tv.viewerOpen {
			a.handleTVViewerKeys(c, st)
		} else {
			if c.Shortcut(0, mygoui.KeyUp) {
				a.tv.nav.Move(tvUp)
			}
			if c.Shortcut(0, mygoui.KeyDown) {
				a.tv.nav.Move(tvDown)
			}
			if c.Shortcut(0, mygoui.KeyLeft) {
				a.tv.nav.Move(tvLeft)
			}
			if c.Shortcut(0, mygoui.KeyRight) {
				a.tv.nav.Move(tvRight)
			}
			if c.Shortcut(0, mygoui.KeyEnter) && !c.ShortcutRepeated() {
				a.tv.nav.Select()
			}
		}
	}

	a.tv.nav.beginFrame()
	// A new section (or another channel's timeline) must not inherit the
	// previous page's remembered content focus.
	a.tv.nav.SetContentScope(fmt.Sprintf("%d:%s", a.tv.section, snap.ActiveChannelID))

	root := mygoui.Box(c.Key("tv-root")).
		Fill().
		Background(p.Bg)

	root.Children(func() {
		mygoui.Row(c).Fill().Children(func() {
			a.renderTVRail(c, snap, p, st)

			mygoui.Column(c).
				Grow(1).
				MinWidth(0).
				FillHeight().
				Padding(20, 18, tvHintBarH+10, 12).
				Children(func() {
					switch a.tv.section {
					case tvSectionMessages:
						a.renderTVMessages(c, snap, p)
					case tvSectionChannels:
						mygoui.Column(c).Padding(0, 18).Grow(1).FillWidth().Children(func() {
							a.renderTVChannels(c, snap, p)
						})
					case tvSectionDevices:
						mygoui.Column(c).Padding(0, 18).Grow(1).FillWidth().Children(func() {
							a.renderTVDevices(c, snap, p)
						})
					case tvSectionPair:
						mygoui.Column(c).Padding(0, 18).Grow(1).FillWidth().Children(func() {
							a.renderTVPair(c, snap, p)
						})
					case tvSectionSettings:
						mygoui.Column(c).Padding(0, 18).Grow(1).FillWidth().Children(func() {
							a.renderTVSettings(c, snap, p)
						})
					}
				})
		})

		if a.tv.viewerOpen {
			a.renderTVViewer(c, snap, p)
		} else {
			a.renderTVHintBar(c, snap, p, st)
		}

		if snap.ToastText != "" {
			a.renderTVToast(c, snap, p)
		}
	})

	changed := a.tv.nav.endFrame()
	if st.pendingEnterContent {
		st.pendingEnterContent = false
		if a.tv.nav.Move(tvRight) {
			changed = true
		}
	}
	if changed {
		a.invalidate()
	}

	// Register Back/Escape ONLY when there is something to go back to;
	// at root, leave Back unregistered so Android sends the app to background.
	if a.tvCanGoBack() {
		handleBack := func() {
			a.tvHandleBack(st)
		}
		c.OnShortcut(0, mygoui.KeyBack, handleBack)
		c.OnShortcut(0, mygoui.KeyEscape, handleBack)
	}
}

func (a *App) renderTVRail(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, st *tvLocalState) {
	loc := snap.Locale

	unreadTotal := 0
	for _, n := range snap.UnreadCounts {
		if n > 0 {
			unreadTotal += n
		}
	}

	rail := mygoui.Column(c.Key("tv-rail")).
		Width(tvRailW).
		Shrink(0).
		FillHeight().
		Background(p.Surface).
		BorderWidth(0, 1, 0, 0).
		BorderColor(p.Border).
		Padding(20, 12, tvHintBarH+12, 22)

	rail.Children(func() {
		// Brand header.
		mygoui.Row(c).
			Gap(8).
			AlignItems(mygoui.Center).
			Margin(0, 0, 18, 0).
			Children(func() {
				mygoui.Row(c).
					Size(24, 24).
					Radius(6).
					Background(p.AccentSolid).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Shrink(0).
					Children(func() {
						mygoui.Icon(c, tvIconMessageCircle).Size(14, 14).TextColor(p.SelfBubbleInk)
					})
				mygoui.Text(c, "TailChat").
					FontSize(14.5).
					Bold().
					TextColor(p.Ink).
					NoWrap()
			})

		// 5 Navigation items.
		items := []struct {
			sec   tvSection
			label string
			icon  *mygoui.SVG
			badge int
		}{
			{tvSectionMessages, tvText(loc, "Messages", "消息"), tvIconMessageSquare, unreadTotal},
			{tvSectionChannels, tvText(loc, "Channels", "频道"), iconHash, 0},
			{tvSectionDevices, tvText(loc, "Devices", "设备"), iconLaptop, 0},
			{tvSectionPair, tvText(loc, "Pair Device", "配对新设备"), iconQRCode, 0},
			{tvSectionSettings, tvText(loc, "Settings", "设置"), iconSettings, 0},
		}

		mygoui.Column(c).Gap(5).FillWidth().Children(func() {
			for i, it := range items {
				sec := it.sec
				key := tvRailKey(sec)
				activate := func() {
					a.tv.composerEditing = false
					a.tv.pairInputEditing = false
					a.tv.actionMsgID = ""
					a.tv.section = sec
					st.pendingEnterContent = true
					a.tv.nav.Focus(tvGroupRail, key)
					a.invalidate()
				}
				focused := a.tv.nav.Item(tvGroupRail, key, i, 0, activate)
				active := a.tv.section == sec

				bg := mygoui.RGBA(0, 0, 0, 0)
				fg := p.InkSecondary
				if active {
					bg = p.AccentSoft
					fg = p.Accent
				}

				row := mygoui.Row(c.Key(key)).
					FillWidth().
					Height(36).
					Padding(0, 10).
					Gap(9).
					Radius(tvRadius).
					Background(bg).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Role(mygoui.RoleButton).
					Label(it.label).
					OnClick(activate)

				if focused {
					tvFocusStyle(row, p, true)
					if a.tv.nav.Moved() {
						row.ScrollIntoView()
					}
				} else {
					row.Border(1, mygoui.RGBA(0, 0, 0, 0))
				}

				row.Children(func() {
					mygoui.Icon(c, it.icon).Size(16, 16).TextColor(fg)
					txt := mygoui.Text(c, it.label).
						FontSize(13.5).
						TextColor(fg).
						Grow(1).
						MinWidth(0).
						SingleLine()
					if active {
						txt.FontWeight(600)
					}
					if it.badge > 0 {
						badgeTxt := fmt.Sprintf("%d", it.badge)
						if it.badge > 99 {
							badgeTxt = "99+"
						}
						mygoui.Row(c).
							Padding(1, 6).
							Radius(99).
							Background(p.AccentSolid).
							Justify(mygoui.Center).
							AlignItems(mygoui.Center).
							Shrink(0).
							Children(func() {
								mygoui.Text(c, badgeTxt).
									FontSize(12).
									FontWeight(600).
									TextColor(p.SelfBubbleInk).
									NoWrap()
							})
					}
				})
			}
		})

		mygoui.Spacer(c)

		// Footer listing devices and connection dots.
		a.renderTVRailFooter(c, snap, p)
	})
}

func (a *App) renderTVRailFooter(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	loc := snap.Locale
	selfName := strings.TrimSpace(snap.Identity.DeviceName)
	if selfName == "" {
		selfName = strings.TrimSpace(snap.Config.DeviceName)
	}
	if selfName == "" {
		selfName = "TailChat"
	}
	header := fmt.Sprintf("%s · %s", selfName, tvText(loc, "Devices", "在线设备"))

	mygoui.Column(c).Gap(5).FillWidth().Children(func() {
		mygoui.Text(c, header).
			FontSize(tvFontMeta).
			TextColor(p.InkMuted).
			FillWidth().
			SingleLine()

		shown := 0
		for _, dev := range snap.Devices {
			if dev.IsSelf || dev.DeviceID == snap.Identity.DeviceID {
				continue
			}
			if shown >= 4 {
				break
			}
			shown++
			peer, hasPeer := snap.Peers[dev.DeviceID]
			dotColor := tvPeerStatusColor(peer, hasPeer, p)
			name := strings.TrimSpace(dev.Name)
			if name == "" {
				name = shortID(dev.DeviceID)
			}
			mygoui.Row(c).Gap(6).AlignItems(mygoui.Center).FillWidth().Children(func() {
				mygoui.Box(c).Size(6, 6).Radius(3).Background(dotColor).Shrink(0)
				mygoui.Text(c, name).
					FontSize(tvFontMeta).
					TextColor(p.InkSecondary).
					Grow(1).
					MinWidth(0).
					SingleLine()
			})
		}

		if shown == 0 {
			mygoui.Text(c, tvText(loc, "No peer devices", "暂无其他设备")).
				FontSize(tvFontMeta).
				TextColor(p.InkMuted).
				FillWidth().
				SingleLine()
		}
	})
}

func tvPeerStatusColor(peer model.PeerConnStatus, hasPeer bool, p *zenPalette) mygoui.Color {
	if !hasPeer || !peer.Connected {
		return p.Offline
	}
	switch peer.PathKind {
	case model.ConnPathLAN:
		return p.LANDirect
	case model.ConnPathCustomDirect:
		return p.CustomDirect
	case model.ConnPathDirect:
		return p.Direct
	case model.ConnPathDERP:
		return p.DERP
	default:
		return p.Direct
	}
}

type tvHintItem struct {
	keyCap string
	label  string
}

func (a *App) renderTVHintBar(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, _ *tvLocalState) {
	loc := snap.Locale
	var hints []tvHintItem
	switch {
	case a.tv.composerEditing:
		hints = []tvHintItem{
			{"←→", tvText(loc, "Move cursor", "移动光标")},
			{"Enter", tvText(loc, "Send", "发送")},
			{tvText(loc, "Back", "返回"), tvText(loc, "Cancel", "取消输入")},
		}
	case a.tv.nav.Zone() == tvGroupContent && a.tv.section == tvSectionMessages:
		hints = []tvHintItem{
			{"↑↓", tvText(loc, "Browse", "浏览消息")},
			{"←", tvText(loc, "Menu", "菜单")},
			{"→", tvText(loc, "Actions", "操作按钮")},
			{"OK", tvText(loc, "Copy / Open", "复制 / 打开")},
			{tvText(loc, "Back", "返回"), tvText(loc, "To menu", "回到菜单")},
		}
	case a.tv.nav.Zone() == tvGroupContent:
		hints = []tvHintItem{
			{"↑↓←→", tvText(loc, "Move", "移动")},
			{"OK", tvText(loc, "Confirm", "确认")},
			{tvText(loc, "Back", "返回"), tvText(loc, "To menu", "回到菜单")},
		}
	default:
		hints = []tvHintItem{
			{"↑↓", tvText(loc, "Navigate", "选择栏目")},
			{"→", tvText(loc, "Enter content", "进入内容")},
			{"OK", tvText(loc, "Open section", "打开栏目")},
		}
		if a.tv.section != tvSectionMessages {
			hints = append(hints, tvHintItem{tvText(loc, "Back", "返回"), tvText(loc, "Messages", "返回消息")})
		}
	}

	renderTVHintRow(c, p, hints, false)
}

func renderTVHintRow(c *mygoui.Context, p *zenPalette, hints []tvHintItem, viewerMode bool) {
	bar := mygoui.Row(c.Key("tv-hint-bar")).
		Absolute().
		Left(0).
		Right(0).
		Bottom(0).
		Height(tvHintBarH).
		Padding(0, tvSafeX).
		Gap(20).
		AlignItems(mygoui.Center).
		PassThrough()

	if viewerMode {
		bar.LinearGradient(mygoui.LinearGradient{
			Angle: 0,
			Stops: []mygoui.GradientStop{
				{At: 0.0, Color: mygoui.RGBA(0, 0, 0, 0.72)},
				{At: 1.0, Color: mygoui.RGBA(0, 0, 0, 0.0)},
			},
		})
	} else {
		bg := p.Bg
		bar.LinearGradient(mygoui.LinearGradient{
			Angle: 0,
			Stops: []mygoui.GradientStop{
				{At: 0.0, Color: bg.Alpha(0.92)},
				{At: 1.0, Color: bg.Alpha(0.0)},
			},
		})
	}

	keyColor := p.Ink
	keyBorder := p.BorderStrong
	labelColor := p.InkSecondary
	if viewerMode {
		keyColor = mygoui.Hex("#F1F5F9")
		keyBorder = mygoui.RGBA(241, 245, 249, 0.40)
		labelColor = mygoui.Hex("#CBD5E1")
	}

	bar.Children(func() {
		for _, h := range hints {
			mygoui.Row(c).Gap(6).AlignItems(mygoui.Center).Children(func() {
				mygoui.Row(c).
					Height(18).
					MinWidth(20).
					Padding(0, 5).
					Radius(5).
					Border(1, keyBorder).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Children(func() {
						mygoui.Text(c, h.keyCap).
							FontSize(tvFontMeta).
							FontWeight(600).
							TextColor(keyColor).
							NoWrap()
					})
				mygoui.Text(c, h.label).
					FontSize(tvFontMeta).
					TextColor(labelColor).
					NoWrap()
			})
		}
	})
}

func (a *App) renderTVToast(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	bg := p.ToastBg
	border := p.ToastBorder
	if snap.ToastIsErr {
		bg = p.DangerSolid
		border = p.DangerBorder
	}
	mygoui.Row(c.Key("tv-toast-wrap")).
		Absolute().
		Left(0).
		Right(0).
		Bottom(tvHintBarH + 58).
		Justify(mygoui.Center).
		PassThrough().
		Children(func() {
			mygoui.Row(c.Key("tv-toast")).
				Padding(7, 16).
				Radius(99).
				Background(bg).
				Border(1, border).
				AlignItems(mygoui.Center).
				MaxWidthPercent(75).
				Shadow(0, 8, 20, 0, p.ShadowModal).
				Children(func() {
					mygoui.Text(c, snap.ToastText).
						FontSize(tvFontBody).
						TextColor(p.SelfBubbleInk).
						SingleLine()
				})
		})
}

func (a *App) tvCurrentSectionBack() bool {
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

func (a *App) tvCanGoBack() bool {
	return a.tv.viewerOpen ||
		a.tv.actionMsgID != "" ||
		a.tv.openedOverlay ||
		a.tv.composerEditing ||
		a.tv.pairInputEditing ||
		a.tv.section != tvSectionMessages ||
		a.tv.nav.Zone() == tvGroupContent
}

func (a *App) tvHandleBack(st *tvLocalState) {
	switch {
	case a.tv.viewerOpen:
		a.tvCloseViewer(st)
	case a.tv.actionMsgID != "":
		a.tv.actionMsgID = ""
		a.tv.openedOverlay = false
	case a.tv.openedOverlay:
		if !a.tvCurrentSectionBack() {
			a.tv.openedOverlay = false
		}
	case a.tv.composerEditing:
		a.tv.composerEditing = false
	case a.tv.section != tvSectionMessages:
		if !a.tvCurrentSectionBack() {
			a.tv.section = tvSectionMessages
			a.tv.nav.Focus(tvGroupRail, tvRailKey(tvSectionMessages))
		}
	case a.tv.nav.Zone() == tvGroupContent:
		a.tv.nav.Move(tvLeft)
	}
	a.invalidate()
}
