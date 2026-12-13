package ui

import (
	"context"
	"fmt"
	"math"
	"strings"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"tailchat/internal/model"
)

const mobileKeyboardAtLeast = 120

var (
	mobileIconTransfer = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m21 16-4 4-4-4"/><path d="M17 20V4"/><path d="m3 8 4-4 4 4"/><path d="M7 4v16"/></svg>`))

	mobileIconChevronLeft = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="m15 18-6-6 6-6"/></svg>`))
)

type mobileZoomKey struct {
	msgID string
}

// renderMobileView renders the full-bleed mobile shell for the currently active tab.
func (a *App) renderMobileView(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	a.renderMobileViewForTab(c, snap, p, a.mobile.activeTab)
}

// renderMobileViewForTab renders the V4 single-stream mobile shell:
//   - No bottom 3-tab bar: maximum vertical chat space with the floating Liquid Glass / Frosted
//     composer directly above the home indicator (or keyboard).
//   - Top-right glass capsule holds Search, Devices (with live online count badge), and Settings
//     (no QR scan button in top-right; QR pairing lives at the top of Devices).
//   - Secondary screens (Devices / Settings) present a clean push bar with circular glass Back orb.
func (a *App) renderMobileViewForTab(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, tab int) {
	top, right, bottom, left := c.SafeArea()
	winW, winH := c.Size()
	keyboardOpen := bottom > mobileKeyboardAtLeast
	sideInset := max(float32(14), max(left, right))
	ms := mobileTR(snap.Locale)

	// CRITICAL iOS keyboard dismiss fix:
	// MyGo's EventTextInputEnded intentionally keeps rt.focused set when UIKit resigns the
	// software keyboard. When keyboardWillHide lowers SafeArea.bottom, the bottom composer's
	// Y coordinate shifts downward, causing syncText() to re-send SetTextInput{Active: true}
	// and SurfaceWindow to call becomeFirstResponder() in an infinite reopen loop!
	// Clearing our FocusBind field on the keyboardOpen true->false transition resets rt.focused
	// to 0 in that same frame so SetTextInput sends Active: false and the keyboard stays hidden.
	if a.mobile.wasKeyboardOpen && !keyboardOpen {
		a.mobile.focusedField = ""
	}
	a.mobile.wasKeyboardOpen = keyboardOpen

	// Hardware back / Escape on secondary screens returns cleanly to the Transfer stream.
	if tab != mobileTabTransfer &&
		!a.mobile.channelSheetOpen &&
		!a.mobile.qrSheetOpen &&
		!a.mobile.actionSheetOpen &&
		!a.mobile.clearSheetOpen &&
		!a.mobileDeviceSheetShown() &&
		!a.lightboxOpen &&
		c.Shortcut(0, mygoui.KeyEscape) {
		a.mobile.activeTab = mobileTabTransfer
		a.mobile.swipeBackOffset = mygoui.Point{}
		tab = mobileTabTransfer
	}

	if tab == mobileTabTransfer {
		a.mobile.swipeBackOffset = mygoui.Point{}
		a.mobile.swipeBackTab = mobileTabTransfer
	} else if a.mobile.swipeBackTab != tab {
		a.mobile.swipeBackOffset = mygoui.Point{}
		a.mobile.swipeBackTab = tab
	}

	// Position at physical (0, 0) spanning the full window so our full-bleed canvas
	// and scroll-edge effects extend edge-to-edge behind the status bar and home
	// indicator, while floating bars apply each SafeArea inset exactly once.
	mygoui.Box(c).
		Absolute().
		Top(0).
		Left(0).
		Size(winW, winH).
		Background(a.mobileChromeCanvasBg(p)).
		Children(func() {
			if tab == mobileTabTransfer {
				a.renderMobileTransferScreen(c, snap, p, ms, top, bottom, sideInset, keyboardOpen)
				return
			}

			// Interactive swipe-back reveal: render Transfer screen underneath while dragging right.
			dragX := a.mobile.swipeBackOffset.X
			if dragX > 0.5 {
				a.renderMobileTransferScreen(c, snap, p, ms, top, bottom, sideInset, false)
				progress := float32(0)
				if winW > 0 {
					progress = max(float32(0), min(float32(1), dragX/winW))
				}
				scrimAlpha := (1 - progress) * 0.24
				if scrimAlpha > 0.005 {
					mygoui.Box(c).
						Absolute().
						Top(0).Left(0).Size(winW, winH).
						Background(mygoui.RGBA(0, 0, 0, scrimAlpha)).
						PassThrough()
				}
			}

			subPage := mygoui.Box(c.Key("mobile-subpage-" + itoaSmall(tab))).
				Absolute().
				Top(0).
				Left(0).
				Size(winW, winH).
				Background(a.mobileChromeCanvasBg(p))

			if dragX > 0.5 {
				subPage.Shadow(-8, 0, 24, 0, mygoui.RGBA(0, 0, 0, 0.22))
			}

			canSwipeBack := !a.mobile.channelSheetOpen && !a.mobile.qrSheetOpen && !a.mobile.actionSheetOpen && !a.mobile.clearSheetOpen && !a.mobileDeviceSheetShown() && !a.lightboxOpen
			if canSwipeBack && winW > 0 {
				subPage.Draggable(&a.mobile.swipeBackOffset, mygoui.DraggableOptions{
					Axis:   mygoui.Horizontal,
					Bounds: &mygoui.Rect{X: 0, W: winW},
					Rigid:  true,
					Snap: func(projected mygoui.Point) mygoui.Point {
						if projected.X >= winW*0.28 {
							return mygoui.Point{X: winW}
						}
						return mygoui.Point{}
					},
				})
			}

			subPage.Children(func() {
				if tab == mobileTabDevices {
					a.renderMobileDevicesTab(c, snap, p)
				} else {
					a.renderMobileSettingsTab(c, snap, p)
				}
				a.renderMobileScrollEdge(c, p, true, top+62)
				a.renderMobilePushTopBar(c, p, ms, tab, top, sideInset)
			})

			if canSwipeBack && winW > 0 && !subPage.Dragging() && a.mobile.swipeBackOffset.X >= winW*0.92 {
				a.mobile.activeTab = mobileTabTransfer
				a.mobile.swipeBackOffset = mygoui.Point{}
				a.mobile.editingDeviceName = false
				a.invalidate()
			}
		})

	// Mobile modal sheets, lightbox, and toast overlay.
	a.renderMobileChannelSheet(c, snap, p)
	a.renderMobileQRSheet(c, snap, p)
	a.renderMobileActionSheet(c, snap, p, ms)
	a.renderMobileDeviceSheets(c, snap, p)
	a.renderMobileLightbox(c, snap)
	if snap.ToastText != "" {
		a.renderToastOverlay(c, snap)
	}
}

func (a *App) renderMobileTransferScreen(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	ms mobileStrings,
	top, bottom, sideInset float32,
	keyboardOpen bool,
) {
	a.renderMobileTransferTab(c, snap, p, ms, top, bottom, sideInset, keyboardOpen)

	searchVisible := a.searchOpen || a.searchInput != ""
	updateBannerVisible := a.isAndroidUpdateUI() && snap.Update.BannerVisible() && !searchVisible
	topEdgeH := top + 62
	if searchVisible || updateBannerVisible {
		topEdgeH = top + 110
	}
	a.renderMobileScrollEdge(c, p, true, topEdgeH)

	bottomEdgeH := max(bottom, 10) + 64
	if keyboardOpen {
		bottomEdgeH = bottom + 60
	}
	a.renderMobileScrollEdge(c, p, false, bottomEdgeH)

	a.renderMobileTopBar(c, snap, p, ms, top, sideInset)
	if searchVisible {
		a.renderMobileSearchBar(c, snap, p, ms, top, sideInset)
	} else if updateBannerVisible {
		a.renderMobileAndroidUpdateBanner(c, snap, p, ms, top, sideInset)
	}
	a.renderMobileComposer(c, snap, p, ms, bottom, sideInset, keyboardOpen)
}

func (a *App) renderMobileAndroidUpdateBanner(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, ms mobileStrings, top, sideInset float32) {
	up := snap.Update
	t := tr(snap.Locale)

	label := fmt.Sprintf(ms.UpdateBannerAvailF, up.LatestVersion)
	if up.Installing {
		if up.ProgressTotal > 0 {
			label = fmt.Sprintf(t.InstallingUpdatePctF, int(up.Progress()*100))
		} else {
			label = t.InstallingUpdate
		}
	} else if up.NeedsInstallPermission {
		label = ms.UpdatePermHint
	}

	banner := mygoui.Row(c.Key("mobile-android-update-banner")).
		Absolute().
		Top(top+56).
		Left(sideInset).
		Right(sideInset).
		MinHeight(42).
		Padding(6, 8, 6, 14).
		Gap(8).
		AlignItems(mygoui.Center)
	a.applyMobileChrome(banner, p, 21, false)
	banner.Children(func() {
		mygoui.Icon(c, mobileIconDownloadUpdate).Size(15, 15).TextColor(p.Accent)
		mygoui.Text(c, label).
			Grow(1).
			MinWidth(0).
			FontSize(12.5).
			FontWeight(550).
			TextColor(p.Ink).
			SingleLine()

		actionLabel := ms.UpdateInstallBtn
		if up.Installing {
			actionLabel = fmt.Sprintf("%d%%", int(up.Progress()*100))
		} else if !up.CanAutoInstall {
			actionLabel = ms.UpdateDownloadBtn
		}
		actionBtn := mygoui.ButtonBase(c.Key("mobile-banner-update-btn")).
			Height(30).
			Padding(0, 12).
			Radius(15).
			Background(p.Accent).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Label(actionLabel)
		actionBtn.Children(func() {
			mygoui.Text(c, actionLabel).
				FontSize(12).
				FontWeight(600).
				TextColor(mygoui.Hex("#FFFFFF")).
				NoWrap()
		})
		if !up.Installing {
			actionBtn.Cursor(mygoui.CursorPointer)
			if actionBtn.Clicked() {
				if up.CanAutoInstall {
					a.state.InstallUpdate(context.Background())
				} else if u := strings.TrimSpace(up.ReleaseURL); u != "" && a.openExternalURL != nil {
					_ = a.openExternalURL(u)
				}
			}
		}

		dismissBtn := mygoui.ButtonBase(c.Key("mobile-banner-update-dismiss")).
			Size(28, 28).
			Radius(14).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Cursor(mygoui.CursorPointer).
			Shrink(0).
			Label(t.DismissUpdate)
		dismissBtn.Children(func() {
			mygoui.Icon(c, iconX).Size(13, 13).TextColor(p.InkMuted)
		})
		if dismissBtn.Clicked() {
			a.state.DismissUpdate()
		}
	})
}

func (a *App) renderMobileTopBar(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, ms mobileStrings, top, sideInset float32) {
	t := tr(snap.Locale)
	activeCh := snap.ActiveChannel()
	activeName := ChannelDisplayName(activeCh, snap.Locale)
	activeID := model.NormalizeChannelID(activeCh.ChannelID)

	totalOtherUnread := 0
	for _, ch := range snap.JoinedChannels {
		if ch.ChannelID == activeID {
			continue
		}
		if cnt := snap.UnreadCounts[ch.ChannelID]; cnt > 0 {
			totalOtherUnread += cnt
		}
	}

	mygoui.Row(c.Key("mobile-top-bar")).
		Absolute().
		Top(top+6).
		Left(sideInset).
		Right(sideInset).
		Height(44).
		Gap(10).
		Justify(mygoui.SpaceBetween).
		AlignItems(mygoui.Center).
		PassThrough().
		Children(func() {
			// Left: tappable Channel Switcher Glass Capsule (# <ChannelName> + chevron + other-channel unread badge).
			chBtn := mygoui.ButtonBase(c.Key("mobile-btn-channel-switcher")).
				Height(42).
				Padding(0, 12).
				Gap(6).
				AlignItems(mygoui.Center).
				Shrink(1).
				MinWidth(0).
				Cursor(mygoui.CursorPointer).
				Label(activeName)
			a.applyMobileChrome(chBtn, p, 21, true)
			chBtn.Children(func() {
				mygoui.Icon(c, iconHash).Size(15, 15).TextColor(p.Accent).Shrink(0)
				mygoui.Text(c, activeName).
					FontSize(15.5).
					Bold().
					TextColor(p.Ink).
					SingleLine().
					Shrink(1).
					MinWidth(0)
				mygoui.Icon(c, iconChevronDown).Size(14, 14).TextColor(p.InkSecondary).Shrink(0)
				if totalOtherUnread > 0 {
					unreadTxt := itoaSmall(totalOtherUnread)
					if totalOtherUnread > 99 {
						unreadTxt = "99+"
					}
					mygoui.Row(c.Key("mobile-channel-unread-badge")).
						Padding(1, 6).
						Radius(99).
						Background(p.AccentSolid).
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Shrink(0).
						Children(func() {
							mygoui.Text(c, unreadTxt).
								FontSize(10.5).
								Bold().
								TextColor(mygoui.Hex("#FFFFFF")).
								NoWrap()
						})
				}
			})
			if chBtn.Clicked() {
				a.openMobileChannelSheet()
			}

			// Right: Liquid Glass / Frosted 3-button action capsule (Search · Devices[channel badge] · Settings).
			capsule := mygoui.Row(c.Key("mobile-top-actions")).
				Height(42).
				Padding(3).
				Gap(2).
				AlignItems(mygoui.Center).
				Shrink(0)
			a.applyMobileChrome(capsule, p, 21, false)
			capsule.Children(func() {
				// 1. Search button
				searchActive := a.searchOpen || a.searchInput != ""
				searchBtn := mygoui.ButtonBase(c.Key("mobile-btn-search")).
					Size(36, 36).
					Radius(18).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(t.SearchMessages)
				searchBg := mygoui.RGBA(0, 0, 0, 0)
				searchFg := p.Ink
				if searchActive {
					searchBg = p.AccentSoft
					searchFg = p.Accent
				} else if searchBtn.Pressed() {
					searchBg = p.TimeChipBg
				}
				searchBtn.Background(searchBg).Children(func() {
					mygoui.Icon(c, iconSearch).Size(18, 18).TextColor(searchFg)
				})
				if searchBtn.Clicked() {
					a.mobile.focusedField = ""
					a.searchOpen = !a.searchOpen
					if a.searchOpen {
						a.focusSearchPending = true
					} else if a.searchInput != "" {
						a.searchInput = ""
						a.setSearchQuery("")
					}
				}

				// 2. Devices button (with live channel-scoped online count badge when ChannelOnlineCount > 0)
				devBtn := mygoui.ButtonBase(c.Key("mobile-btn-devices")).
					Size(36, 36).
					Radius(18).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(ms.TabDevices)
				devBg := mygoui.RGBA(0, 0, 0, 0)
				if devBtn.Pressed() {
					devBg = p.TimeChipBg
				}
				devBtn.Background(devBg).Children(func() {
					mygoui.Icon(c, iconLaptop).Size(18, 18).TextColor(p.Ink)
					if snap.ChannelOnlineCount > 0 {
						badgeText := itoaSmall(snap.ChannelOnlineCount)
						if snap.ChannelOnlineCount > 9 {
							badgeText = "9+"
						}
						badgeColor, _, _, _ := channelStatusColors(p, snap)
						mygoui.Row(c).
							Absolute().
							Top(2).
							Right(1).
							MinWidth(15).
							Height(15).
							Padding(0, 4).
							Radius(99).
							Background(badgeColor).
							Border(1.5, a.mobileChromeCanvasBg(p)).
							Justify(mygoui.Center).
							AlignItems(mygoui.Center).
							PassThrough().
							Children(func() {
								mygoui.Text(c, badgeText).
									FontSize(9.5).
									Bold().
									TextColor(mygoui.Hex("#FFFFFF")).
									NoWrap()
							})
					}
				})
				if devBtn.Clicked() {
					a.mobile.focusedField = ""
					a.mobile.swipeBackOffset = mygoui.Point{}
					a.mobile.channelMemberErr = ""
					a.devicesErr = ""
					a.mobile.deviceSheetID = ""
					a.mobile.activeTab = mobileTabDevices
				}

				// 3. Settings button
				setBtn := mygoui.ButtonBase(c.Key("mobile-btn-settings")).
					Size(36, 36).
					Radius(18).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(ms.TabSettings)
				setBg := mygoui.RGBA(0, 0, 0, 0)
				if setBtn.Pressed() {
					setBg = p.TimeChipBg
				}
				setBtn.Background(setBg).Children(func() {
					mygoui.Icon(c, iconSettings).Size(18, 18).TextColor(p.Ink)
				})
				if setBtn.Clicked() {
					a.mobile.focusedField = ""
					a.mobile.swipeBackOffset = mygoui.Point{}
					a.mobile.activeTab = mobileTabSettings
				}
			})
		})
}

func (a *App) renderMobilePushTopBar(c *mygoui.Context, p *zenPalette, ms mobileStrings, tab int, top, sideInset float32) {
	title := ms.TabDevices
	if tab == mobileTabSettings {
		title = ms.TabSettings
	}

	mygoui.Row(c.Key("mobile-push-top-bar")).
		Absolute().
		Top(top+6).
		Left(sideInset).
		Right(sideInset).
		Height(44).
		Justify(mygoui.SpaceBetween).
		AlignItems(mygoui.Center).
		PassThrough().
		Children(func() {
			backBtn := mygoui.ButtonBase(c.Key("mobile-btn-back")).
				Size(42, 42).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Cursor(mygoui.CursorPointer).
				Label(ms.Back)
			a.applyMobileChrome(backBtn, p, 21, true)
			backBtn.Children(func() {
				mygoui.Icon(c, mobileIconChevronLeft).Size(20, 20).TextColor(p.Ink)
			})
			if backBtn.Clicked() {
				a.mobile.activeTab = mobileTabTransfer
				a.mobile.swipeBackOffset = mygoui.Point{}
				a.mobile.editingDeviceName = false
			}

			mygoui.Text(c, title).
				FontSize(17).
				Bold().
				TextColor(p.Ink).
				NoWrap()

			mygoui.Box(c).Size(42, 42).Shrink(0).PassThrough()
		})
}

func (a *App) renderMobileSearchBar(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, ms mobileStrings, top, sideInset float32) {
	t := tr(snap.Locale)
	bar := mygoui.Row(c.Key("mobile-search-bar")).
		Absolute().
		Top(top+56).
		Left(sideInset).
		Right(sideInset).
		Height(42).
		Padding(0, 8, 0, 14).
		Gap(8).
		AlignItems(mygoui.Center)
	a.applyMobileChrome(bar, p, 21, false)
	bar.Children(func() {
		mygoui.Icon(c, iconSearch).Size(15, 15).TextColor(p.InkMuted).Shrink(0)
		in := mygoui.TextInputBase(c.Key("mobile-search"), &a.searchInput).
			Placeholder(ms.SearchPlaceholder).
			Label(t.SearchMessages).
			AutoFocus().
			Bind(&a.searchRef).
			Grow(1).
			MinWidth(0).
			FontSize(14).
			TextColor(p.Ink)
		if a.focusSearchPending {
			a.focusSearchPending = false
			a.searchRef.Focus()
		}
		if in.Changed() || in.Submitted() {
			a.setSearchQuery(a.searchInput)
		}

		closeBtn := mygoui.ButtonBase(c.Key("mobile-search-close")).
			Size(26, 26).
			Radius(13).
			Background(p.TimeChipBg).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Cursor(mygoui.CursorPointer).
			Label(t.ClearSearch).
			Children(func() {
				mygoui.Icon(c, iconX).Size(13, 13).TextColor(p.InkSecondary)
			})
		if closeBtn.Clicked() {
			a.searchInput = ""
			a.setSearchQuery("")
			a.searchOpen = false
		}
	})
}

func (a *App) renderMobileTransferTab(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	ms mobileStrings,
	top, bottom, sideInset float32,
	keyboardOpen bool,
) {
	msgs := snap.Messages
	if snap.SearchQuery != "" {
		msgs = snap.SearchResults
	}

	topPad := top + 62
	if a.searchOpen || a.searchInput != "" {
		topPad += 50
	}
	bottomPad := max(bottom, 10) + 74
	if keyboardOpen {
		bottomPad = bottom + 68
	}

	activeChID := model.NormalizeChannelID(snap.ActiveChannelID)
	if a.mobile.lastChannelID != activeChID {
		a.mobile.lastChannelID = activeChID
		a.mobile.scrollState = mygoui.ScrollState{}
		a.mobile.scrolledInit = false
		a.mobile.lastTailID = ""
	}

	var tailID string
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Kind != model.MessageKindTombstone {
			tailID = msgs[i].MsgID
			break
		}
	}
	if snap.SearchQuery == "" && tailID != "" {
		nearBottom := a.mobile.scrollState.MaxY <= 0 || (a.mobile.scrollState.MaxY-a.mobile.scrollState.Y) < 160
		if !a.mobile.scrolledInit || (tailID != a.mobile.lastTailID && nearBottom) {
			a.mobile.scrollState.Y = math.MaxFloat32
			a.mobile.scrolledInit = true
		}
		a.mobile.lastTailID = tailID
	}

	scroll := mygoui.Scroll(c.Key("mobile-timeline-scroll")).
		Fill().
		TrackScroll(&a.mobile.scrollState)
	if scroll.PullToRefresh(&a.mobile.refreshState) {
		a.state.RefreshAll()
		a.mobile.refreshState.Refreshing = false
	}
	if keyboardOpen && (scroll.Clicked() || a.mobile.scrollState.Scrolling()) {
		a.mobile.focusedField = ""
	}

	scroll.Children(func() {
		mygoui.Column(c).
			FillWidth().
			Padding(topPad, sideInset, bottomPad, sideInset).
			Gap(12).
			Children(func() {
				visibleCount := 0
				for _, msg := range msgs {
					if msg.Kind != model.MessageKindTombstone {
						visibleCount++
					}
				}

				if visibleCount == 0 {
					a.renderMobileEmptyState(c, snap.Locale, p, ms, snap.SearchQuery)
					return
				}

				var prevTS int64
				for _, msg := range msgs {
					if msg.Kind == model.MessageKindTombstone {
						continue
					}
					if msg.CreatedAt > 0 && (prevTS == 0 || msg.CreatedAt-prevTS > timeChipGapMs) {
						if chip := FormatTimeChipLocale(snap.Locale, msg.CreatedAt); chip != "" {
							mygoui.Row(c).
								AlignSelf(mygoui.Center).
								Padding(3, 10).
								Radius(99).
								Background(p.TimeChipBg).
								Children(func() {
									mygoui.Text(c, chip).FontSize(11).TextColor(p.InkMuted)
								})
						}
					}
					if msg.CreatedAt > 0 {
						prevTS = msg.CreatedAt
					}
					a.renderMobileMessageBubble(c, snap, p, ms, msg, sideInset)
				}
			})
	})
}

func (a *App) renderMobileEmptyState(c *mygoui.Context, loc Locale, p *zenPalette, ms mobileStrings, searchQuery string) {
	t := tr(loc)
	title := ms.EmptyTitle
	subtitle := ms.EmptySubtitle
	icon := mobileIconTransfer
	if searchQuery != "" {
		title = fmt.Sprintf(t.SearchEmptyTitleF, searchQuery)
		subtitle = t.SearchEmptySub
		icon = iconSearch
	}

	mygoui.Column(c).
		AlignSelf(mygoui.Center).
		MaxWidth(320).
		Margin(40, 0, 0, 0).
		Padding(24, 22).
		Gap(10).
		Radius(20).
		Background(p.Surface).
		Border(1, p.Border).
		AlignItems(mygoui.Center).
		Children(func() {
			mygoui.Row(c).
				Size(44, 44).
				Radius(14).
				Background(p.AccentSoft).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Children(func() {
					mygoui.Icon(c, icon).Size(21, 21).TextColor(p.Accent)
				})
			mygoui.Text(c, title).
				FontSize(15).
				Bold().
				TextColor(p.Ink).
				TextAlign(mygoui.Center)
			mygoui.Text(c, subtitle).
				FontSize(12.5).
				TextColor(p.InkSecondary).
				TextAlign(mygoui.Center)
		})
}

func (a *App) renderMobileMessageBubble(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	ms mobileStrings,
	msg model.Message,
	sideInset float32,
) {
	t := tr(snap.Locale)
	isSelf := snap.Identity.DeviceID != "" && msg.AuthorDeviceID == snap.Identity.DeviceID
	ts := FormatTimestamp(msg.CreatedAt)

	winW, _ := c.Size()
	maxBubbleW := (winW - sideInset*2) * 0.82
	if maxBubbleW < 180 {
		maxBubbleW = 180
	}
	maxTextW := maxBubbleW - 28
	if maxTextW < 140 {
		maxTextW = 140
	}

	group := mygoui.Column(c.Key("m-msg-" + msg.MsgID)).
		Gap(4).
		MinWidth(0).
		MaxWidth(maxBubbleW)
	if isSelf {
		group.AlignSelf(mygoui.End).AlignItems(mygoui.End)
	} else {
		group.AlignSelf(mygoui.Start).AlignItems(mygoui.Start)
	}

	group.Children(func() {
		// Compact sender/timestamp line.
		mygoui.Row(c).Padding(0, 4).Gap(5).AlignItems(mygoui.Center).Children(func() {
			if isSelf {
				label := t.ThisDevice
				if ts != "" {
					label = ts
				}
				mygoui.Text(c, label).FontSize(11).TextColor(p.InkMuted)
			} else {
				mygoui.Icon(c, deviceIconForAuthor(msg.AuthorDeviceID, snap.Devices)).
					Size(12, 12).
					TextColor(p.InkMuted)
				author := msg.AuthorName
				if author == "" {
					author = shortID(msg.AuthorDeviceID)
				}
				if ts != "" {
					author += " · " + ts
				}
				mygoui.Text(c, author).FontSize(11).TextColor(p.InkMuted)
			}
		})

		// Bubble body (no persistent inline Copy/Delete buttons).
		switch msg.Kind {
		case model.MessageKindText:
			btn := mygoui.ButtonBase(c.Key("m-msg-tap-" + msg.MsgID)).
				MinWidth(0).
				MaxWidth(maxBubbleW).
				Padding(10, 14).
				Cursor(mygoui.CursorPointer).
				Label(msg.TextBody)
			if isSelf {
				bg := p.SelfBubbleBg
				if btn.Pressed() {
					bg = bg.Mix(p.InkMuted, 0.14)
				}
				btn.Radius(18, 6, 18, 18).
					Background(bg).
					Children(func() {
						mygoui.Text(c, msg.TextBody).
							MinWidth(0).
							MaxWidth(maxTextW).
							FontSize(14.5).
							TextColor(p.SelfBubbleInk)
					})
			} else {
				bg := p.Surface
				if btn.Pressed() {
					bg = p.SurfaceHover
				}
				btn.Radius(6, 18, 18, 18).
					Background(bg).
					Border(1, p.Border).
					Children(func() {
						mygoui.Text(c, msg.TextBody).
							MinWidth(0).
							MaxWidth(maxTextW).
							FontSize(14.5).
							TextColor(p.Ink)
					})
			}
			if btn.Clicked() || btn.LongPressed() {
				a.openMobileActionSheet(msg)
			}

		case model.MessageKindFile:
			a.renderMobileFileBubble(c, snap, p, ms, msg, maxBubbleW)
		}
	})
}

func (a *App) openMobileActionSheet(msg model.Message) {
	a.mobile.focusedField = ""
	msgCopy := msg
	if msg.File != nil {
		fbCopy := *msg.File
		msgCopy.File = &fbCopy
	}
	a.mobile.actionSheetMsg = &msgCopy
	a.mobile.actionSheetOpen = true
}

func (a *App) renderMobileFileBubble(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, ms mobileStrings, msg model.Message, maxBubbleW float32) {
	t := tr(snap.Locale)
	fb := msg.File
	if fb == nil {
		btn := mygoui.ButtonBase(c.Key("m-file-empty-" + msg.MsgID)).
			MinWidth(0).
			MaxWidth(maxBubbleW).
			Padding(10, 14).
			Radius(18).
			Background(p.Surface).
			Border(1, p.Border).
			Cursor(mygoui.CursorPointer).
			Label(t.FilePrefix + shortID(msg.BlobHash)).
			Children(func() {
				mygoui.Text(c, t.FilePrefix+shortID(msg.BlobHash)).FontSize(13).TextColor(p.InkMuted)
			})
		if btn.Clicked() || btn.LongPressed() {
			a.openMobileActionSheet(msg)
		}
		return
	}

	task, hasTask := snap.Transfers[fb.BlobHash]
	isLocal := fb.LocalPath != "" || (hasTask && task.State == model.TransferDone)
	showProgress := hasTask && (task.State == model.TransferRunning ||
		task.State == model.TransferQueued ||
		task.State == model.TransferPaused ||
		task.State == model.TransferFailed)

	switch ClassifyMedia(fb.FileName, fb.MimeType) {
	case MediaImage:
		a.renderMobileImageBubble(c, snap, p, msg, isLocal, showProgress, task, false, maxBubbleW)
	case MediaAnimated:
		a.renderMobileImageBubble(c, snap, p, msg, isLocal, showProgress, task, true, maxBubbleW)
	case MediaVideo:
		a.renderMobileVideoBubble(c, snap, p, msg, isLocal, showProgress, task, maxBubbleW)
	case MediaAudio:
		a.renderMobileAudioBubble(c, snap, p, msg, isLocal, showProgress, task, maxBubbleW)
	default:
		a.renderMobileStandardFileBubble(c, snap, p, msg, isLocal, showProgress, task, maxBubbleW)
	}
}

func (a *App) renderMobileImageBubble(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	msg model.Message,
	isLocal, showProgress bool,
	task model.TransferTask,
	isAnimated bool,
	maxBubbleW float32,
) {
	t := tr(snap.Locale)
	fb := msg.File
	if !isLocal || fb.LocalPath == "" {
		a.renderMobileRemoteMediaCard(c, snap, p, msg, showProgress, task, iconImage, t.DownloadAndPreview, maxBubbleW)
		return
	}

	maxW := min(float32(256), maxBubbleW)
	const (
		maxH float32 = 256
		minW float32 = 128
		minH float32 = 96
	)

	var (
		boxW    float32 = min(float32(220), maxW)
		boxH    float32 = 160
		loading bool
		imgSrc  mygoui.ImageSource
		player  *mygoui.VideoPlayer
	)

	if isAnimated {
		anim := a.media.GetAnimated(fb.BlobHash, fb.LocalPath)
		switch {
		case anim == nil || anim.state == mediaLoading:
			loading = true
		case anim.state == mediaReady:
			boxW, boxH = FitMediaBox(anim.width, anim.height, maxW, maxH, minW, minH)
			player = anim.player
			imgSrc = anim.fallback
		default:
			a.renderMobileStandardFileBubble(c, snap, p, msg, isLocal, showProgress, task, maxBubbleW)
			return
		}
	} else {
		entry := a.media.GetImage(fb.BlobHash, fb.LocalPath, chatThumbMaxSide)
		switch {
		case entry == nil || entry.state == mediaLoading:
			loading = true
		case entry.state == mediaReady && entry.src != nil:
			boxW, boxH = FitMediaBox(entry.width, entry.height, maxW, maxH, minW, minH)
			imgSrc = entry.src
		default:
			a.renderMobileStandardFileBubble(c, snap, p, msg, isLocal, showProgress, task, maxBubbleW)
			return
		}
	}

	// Photo previews have ZERO overlaid text on the image; tap opens Zoomable lightbox, long press opens ActionSheet.
	previewBtn := mygoui.ButtonBase(c.Key("m-img-" + msg.MsgID)).
		Size(boxW, boxH).
		Radius(18).
		Background(p.SurfaceSubtle).
		Border(1, p.Border).
		Justify(mygoui.Center).
		AlignItems(mygoui.Center).
		Clip().
		Cursor(mygoui.CursorPointer).
		Label(t.PreviewImage).
		Children(func() {
			switch {
			case loading:
				mygoui.Icon(c, iconImage).Size(26, 26).TextColor(p.InkMuted)
			case player != nil:
				mygoui.Video(c, player).Size(boxW, boxH).Fit(mygoui.Cover)
			case imgSrc != nil:
				mygoui.Image(c, imgSrc).Size(boxW, boxH).Fit(mygoui.Cover)
			}
		})
	if previewBtn.LongPressed() {
		a.openMobileActionSheet(msg)
	} else if previewBtn.Clicked() {
		a.openLightbox(msg)
	}
}

func (a *App) renderMobileVideoBubble(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	msg model.Message,
	isLocal, showProgress bool,
	task model.TransferTask,
	maxBubbleW float32,
) {
	t := tr(snap.Locale)
	fb := msg.File
	if !isLocal || fb.LocalPath == "" {
		a.renderMobileRemoteMediaCard(c, snap, p, msg, showProgress, task, iconVideo, t.DownloadAndPreview, maxBubbleW)
		return
	}

	cardW := min(float32(264), maxBubbleW)
	posterH := float32(156)
	poster := a.media.GetVideoPoster(fb.BlobHash, fb.LocalPath)
	var posterSrc mygoui.ImageSource
	if poster != nil && poster.state == mediaReady && poster.src != nil {
		posterSrc = poster.src
		_, posterH = FitMediaBox(poster.width, poster.height, cardW, 196, 160, 116)
	}

	card := mygoui.Column(c).
		Width(cardW).
		Radius(18).
		Background(p.Surface).
		Border(1, p.Border).
		Clip()
	card.Children(func() {
		playArea := mygoui.ButtonBase(c.Key("m-vid-play-" + msg.MsgID)).
			FillWidth().
			Height(posterH).
			Background(mygoui.Hex("#0F172A")).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Cursor(mygoui.CursorPointer).
			Label(t.PlayVideo).
			Clip().
			Children(func() {
				if posterSrc != nil {
					mygoui.Image(c, posterSrc).
						Absolute().
						Top(0).Left(0).
						Size(cardW, posterH).
						Fit(mygoui.Cover)
				}
				mygoui.Box(c).
					Absolute().
					Top(0).Left(0).Right(0).Bottom(0).
					Background(mygoui.RGBA(15, 23, 42, 0.24))
				mygoui.Row(c).
					Size(44, 44).
					Radius(99).
					Background(mygoui.RGBA(15, 23, 42, 0.68)).
					Border(1.5, mygoui.RGBA(255, 255, 255, 0.72)).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Children(func() {
						mygoui.Icon(c, iconPlay).Size(18, 18).TextColor(p.SelfBubbleInk)
					})
			})
		if playArea.LongPressed() {
			a.openMobileActionSheet(msg)
		} else if playArea.Clicked() {
			a.openFileDirectly(fb)
		}

		metaBtn := mygoui.ButtonBase(c.Key("m-vid-meta-" + msg.MsgID)).
			FillWidth().
			Padding(8, 12).
			Justify(mygoui.Start).
			Cursor(mygoui.CursorPointer).
			Label(fb.FileName).
			Children(func() {
				mygoui.Column(c).Grow(1).MinWidth(0).Clip().Gap(1).Children(func() {
					mygoui.Text(c, fb.FileName).
						FontSize(12.5).
						FontWeight(600).
						TextColor(p.Ink).
						FillWidth().
						SingleLine()
					mygoui.Text(c, FormatBytes(fb.FileSize)).
						FontSize(11).
						TextColor(p.InkMuted).
						FillWidth().
						SingleLine()
				})
			})
		if metaBtn.Clicked() || metaBtn.LongPressed() {
			a.openMobileActionSheet(msg)
		}
	})
}

func (a *App) renderMobileAudioBubble(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	msg model.Message,
	isLocal, showProgress bool,
	task model.TransferTask,
	maxBubbleW float32,
) {
	t := tr(snap.Locale)
	fb := msg.File
	if !isLocal || fb.LocalPath == "" {
		a.renderMobileRemoteMediaCard(c, snap, p, msg, showProgress, task, iconMusic, t.DownloadAndPreview, maxBubbleW)
		return
	}

	aud := a.audio.Snapshot(msg.MsgID)
	var pct float32
	if aud.Duration > 0 {
		pct = float32(aud.Position) / float32(aud.Duration)
		if pct < 0 {
			pct = 0
		}
		if pct > 1 {
			pct = 1
		}
	}

	timeLabel := FormatBytes(fb.FileSize)
	if aud.Duration > 0 {
		timeLabel = fmt.Sprintf("%s / %s · %s", FormatAudioDuration(aud.Position), FormatAudioDuration(aud.Duration), FormatBytes(fb.FileSize))
	} else if aud.Playing {
		timeLabel = fmt.Sprintf("%s · %s", FormatAudioDuration(aud.Position), FormatBytes(fb.FileSize))
	}

	cardW := min(float32(304), maxBubbleW)
	card := mygoui.ButtonBase(c.Key("m-aud-card-" + msg.MsgID)).
		Width(cardW).
		Padding(11, 13).
		Radius(18).
		Background(p.Surface).
		Border(1, p.Border).
		Clip().
		Cursor(mygoui.CursorPointer).
		Label(fb.FileName)
	card.Children(func() {
		mygoui.Row(c).Gap(10).AlignItems(mygoui.Center).FillWidth().Children(func() {
			playLabel := t.PlayAudio
			playIcon := iconPlay
			if aud.Playing {
				playLabel = t.PauseAudio
				playIcon = iconPause
			}
			playBtn := mygoui.ButtonBase(c.Key("m-aud-toggle-" + msg.MsgID)).
				Size(38, 38).
				Radius(99).
				Background(p.AccentSolid).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Cursor(mygoui.CursorPointer).
				Label(playLabel).
				Children(func() {
					mygoui.Icon(c, playIcon).Size(16, 16).TextColor(p.SelfBubbleInk)
				})
			if playBtn.Clicked() {
				msgID := msg.MsgID
				localPath := fb.LocalPath
				a.dispatchAsync(func() {
					if err := a.audio.Toggle(msgID, localPath); err != nil {
						a.state.SetToast(tr(a.state.Locale()).AudioPlayFailPref+err.Error(), true)
					}
				})
			}

			mygoui.Column(c).Grow(1).MinWidth(0).Clip().Gap(4).Children(func() {
				mygoui.Text(c, fb.FileName).
					FontSize(13).
					FontWeight(600).
					TextColor(p.Ink).
					FillWidth().
					SingleLine()
				mygoui.Row(c).
					Height(5).
					FillWidth().
					Radius(99).
					Background(p.ProgressTrack).
					Clip().
					Children(func() {
						mygoui.Box(c).
							Height(5).
							WidthPercent(pct * 100).
							Radius(99).
							Background(p.Accent)
					})
				mygoui.Text(c, timeLabel).
					FontSize(10.5).
					TextColor(p.InkMuted).
					FillWidth().
					SingleLine()
			})
		})
	})
	if card.Clicked() || card.LongPressed() {
		a.openMobileActionSheet(msg)
	}
}

func (a *App) renderMobileStandardFileBubble(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	msg model.Message,
	isLocal, showProgress bool,
	task model.TransferTask,
	maxBubbleW float32,
) {
	t := tr(snap.Locale)
	fb := msg.File
	_, hasTask := snap.Transfers[fb.BlobHash]
	ext, tileBg, tileFg := zenFileTileColors(fb.FileName, p.Dark)

	var meta string
	switch {
	case hasTask && (task.State == model.TransferRunning || task.State == model.TransferQueued):
		meta = fmt.Sprintf("%s / %s · %d%%", FormatBytes(task.BytesDone), FormatBytes(task.BytesTotal), int(task.Progress()*100))
	case hasTask && task.State == model.TransferPaused:
		meta = fmt.Sprintf(t.TransferPausedF, FormatBytes(task.BytesDone), FormatBytes(task.BytesTotal))
	case hasTask && task.State == model.TransferFailed:
		meta = fmt.Sprintf(t.TransferFailedF, FormatBytes(fb.FileSize))
	default:
		meta = formatSeedersMeta(snap.Locale, FormatBytes(fb.FileSize), len(fb.Seeders))
	}

	cardW := min(float32(304), maxBubbleW)
	card := mygoui.ButtonBase(c.Key("m-file-card-" + msg.MsgID)).
		Width(cardW).
		Padding(12, 14).
		Gap(10).
		Radius(18).
		Background(p.Surface).
		Border(1, p.Border).
		Clip().
		Cursor(mygoui.CursorPointer).
		Label(fb.FileName)

	card.Children(func() {
		mygoui.Column(c).FillWidth().Gap(10).Children(func() {
			mygoui.Row(c).Gap(11).AlignItems(mygoui.Center).FillWidth().Children(func() {
				mygoui.Row(c).
					Size(42, 42).
					Radius(12).
					Background(tileBg).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Shrink(0).
					Children(func() {
						mygoui.Text(c, ext).
							FontSize(11).
							Bold().
							Font("SF Mono, Menlo, monospace").
							TextColor(tileFg)
					})
				mygoui.Column(c).Grow(1).MinWidth(0).Clip().Gap(2).Children(func() {
					mygoui.Text(c, fb.FileName).
						FontSize(13.5).
						FontWeight(600).
						TextColor(p.Ink).
						FillWidth().
						SingleLine()
					mygoui.Text(c, meta).
						FontSize(11.5).
						TextColor(p.InkSecondary).
						FillWidth().
						SingleLine()
				})
			})

			if showProgress {
				pct := max(float32(0), min(float32(1), float32(task.Progress())))
				barColor := p.Accent
				if task.State == model.TransferPaused {
					barColor = p.InkMuted
				} else if task.State == model.TransferFailed {
					barColor = p.Danger
				}
				mygoui.Row(c).Height(5).FillWidth().Radius(99).Background(p.ProgressTrack).Clip().Children(func() {
					mygoui.Box(c).Height(5).WidthPercent(pct * 100).Radius(99).Background(barColor)
				})
			}

			if !isLocal {
				a.renderMobileTransferButtons(c, snap, msg, hasTask, task, t.DownloadNow)
			}
		})
	})

	if card.Clicked() || card.LongPressed() {
		a.openMobileActionSheet(msg)
	}
}

func (a *App) renderMobileRemoteMediaCard(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	msg model.Message,
	showProgress bool,
	task model.TransferTask,
	mediaIcon *mygoui.SVG,
	downloadCTA string,
	maxBubbleW float32,
) {
	t := tr(snap.Locale)
	fb := msg.File
	_, hasTask := snap.Transfers[fb.BlobHash]

	var meta string
	switch {
	case hasTask && (task.State == model.TransferRunning || task.State == model.TransferQueued):
		meta = fmt.Sprintf("%s / %s · %d%%", FormatBytes(task.BytesDone), FormatBytes(task.BytesTotal), int(task.Progress()*100))
	case hasTask && task.State == model.TransferPaused:
		meta = fmt.Sprintf(t.TransferPausedF, FormatBytes(task.BytesDone), FormatBytes(task.BytesTotal))
	case hasTask && task.State == model.TransferFailed:
		meta = fmt.Sprintf(t.TransferFailedF, FormatBytes(fb.FileSize))
	default:
		meta = formatSeedersMeta(snap.Locale, FormatBytes(fb.FileSize), len(fb.Seeders))
	}

	cardW := min(float32(304), maxBubbleW)
	card := mygoui.ButtonBase(c.Key("m-rmedia-" + msg.MsgID)).
		Width(cardW).
		Padding(12, 14).
		Radius(18).
		Background(p.Surface).
		Border(1, p.Border).
		Clip().
		Cursor(mygoui.CursorPointer).
		Label(fb.FileName)

	card.Children(func() {
		mygoui.Column(c).FillWidth().Gap(10).Children(func() {
			mygoui.Row(c).Gap(11).AlignItems(mygoui.Center).FillWidth().Children(func() {
				mygoui.Row(c).
					Size(42, 42).
					Radius(12).
					Background(p.AccentSoft).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Shrink(0).
					Children(func() {
						mygoui.Icon(c, mediaIcon).Size(20, 20).TextColor(p.Accent)
					})
				mygoui.Column(c).Grow(1).MinWidth(0).Clip().Gap(2).Children(func() {
					mygoui.Text(c, fb.FileName).FontSize(13).FontWeight(600).TextColor(p.Ink).FillWidth().SingleLine()
					mygoui.Text(c, meta).FontSize(11.5).TextColor(p.InkSecondary).FillWidth().SingleLine()
				})
			})

			if showProgress {
				pct := max(float32(0), min(float32(1), float32(task.Progress())))
				barColor := p.Accent
				if task.State == model.TransferPaused {
					barColor = p.InkMuted
				} else if task.State == model.TransferFailed {
					barColor = p.Danger
				}
				mygoui.Row(c).Height(5).FillWidth().Radius(99).Background(p.ProgressTrack).Clip().Children(func() {
					mygoui.Box(c).Height(5).WidthPercent(pct * 100).Radius(99).Background(barColor)
				})
			}

			a.renderMobileTransferButtons(c, snap, msg, hasTask, task, downloadCTA)
		})
	})

	if card.Clicked() || card.LongPressed() {
		a.openMobileActionSheet(msg)
	}
}

func (a *App) renderMobileTransferButtons(c *mygoui.Context, snap ViewSnapshot, msg model.Message, hasTask bool, task model.TransferTask, defaultCTA string) {
	t := tr(snap.Locale)
	fb := msg.File
	if fb == nil {
		return
	}
	blobHash := fb.BlobHash
	fileSize := fb.FileSize

	mygoui.Row(c).Gap(6).Justify(mygoui.End).FillWidth().Children(func() {
		switch {
		case hasTask && (task.State == model.TransferRunning || task.State == model.TransferQueued):
			if zenPillBtn(c, "m-pause-"+msg.MsgID, t.Pause, false, false).Clicked() {
				a.pauseTransfer(blobHash)
			}
			if zenPillBtn(c, "m-cancel-"+msg.MsgID, t.Cancel, false, false).Clicked() {
				a.cancelTransfer(blobHash)
			}
		case hasTask && task.State == model.TransferPaused:
			if zenPillBtn(c, "m-resume-"+msg.MsgID, t.Resume, true, false).Clicked() {
				a.startDownload(blobHash, fileSize)
			}
			if zenPillBtn(c, "m-cancel-"+msg.MsgID, t.Cancel, false, false).Clicked() {
				a.cancelTransfer(blobHash)
			}
		case hasTask && task.State == model.TransferFailed:
			if zenPillBtn(c, "m-retry-"+msg.MsgID, t.RetryDownload, true, false).Clicked() {
				a.startDownload(blobHash, fileSize)
			}
		default:
			if zenPillBtn(c, "m-dl-"+msg.MsgID, defaultCTA, true, false).Clicked() {
				a.startDownload(blobHash, fileSize)
			}
		}
	})
}

func (a *App) renderMobileComposer(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	ms mobileStrings,
	bottom, sideInset float32,
	keyboardOpen bool,
) {
	t := tr(snap.Locale)
	composerBottom := max(bottom, 10) + 6
	if keyboardOpen {
		composerBottom = bottom + 8
	}

	pill := mygoui.Row(c.Key("mobile-composer-pill")).
		Absolute().
		Bottom(composerBottom).
		Left(sideInset).
		Right(sideInset).
		Height(48).
		Padding(0, 7, 0, 7).
		Gap(6).
		AlignItems(mygoui.Center)
	a.applyMobileChrome(pill, p, 24, false)

	pill.Children(func() {
		attachBtn := mygoui.ButtonBase(c.Key("mobile-btn-attach")).
			Size(34, 34).
			Radius(17).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Cursor(mygoui.CursorPointer).
			Label(t.AttachFiles)
		attachBg := mygoui.RGBA(0, 0, 0, 0)
		if attachBtn.Pressed() {
			attachBg = p.TimeChipBg
		}
		attachBtn.Background(attachBg).
			Children(func() {
				mygoui.Icon(c, iconPlus).Size(18, 18).TextColor(p.InkSecondary)
			})
		if attachBtn.Clicked() {
			a.mobile.focusedField = ""
			a.triggerAttachFile()
		}

		var in mygoui.Element
		mygoui.Row(c).
			Grow(1).
			MinWidth(0).
			Padding(0, 4).
			AlignItems(mygoui.Center).
			Children(func() {
				in = mygoui.TextInputBase(c.Key("mobile-composer"), &a.composer).
					Placeholder(ms.InputPlaceholder).
					Label(t.ComposerLabel).
					Bind(&a.composerRef).
					FocusBind(&a.mobile.focusedField, "composer").
					FillWidth().
					FontSize(14.5).
					TextColor(p.Ink)
			})

		canSend := strings.TrimSpace(a.composer) != ""
		sendBtn := mygoui.ButtonBase(c.Key("mobile-btn-send")).
			Size(34, 34).
			Radius(17).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Disabled(!canSend).
			Label(t.Send)
		sendBg := p.ProgressTrack
		sendFg := p.InkMuted
		if canSend {
			sendBg = p.AccentSolid
			sendFg = p.SelfBubbleInk
			if sendBtn.Pressed() {
				sendBg = p.AccentPressed
			}
			sendBtn.Cursor(mygoui.CursorPointer)
		}
		sendBtn.Background(sendBg).
			Children(func() {
				mygoui.Icon(c, iconArrowUp).Size(16, 16).TextColor(sendFg)
			})

		if (sendBtn.Clicked() || in.Submitted()) && canSend {
			a.submitComposer()
		}
	})
}

func (a *App) renderMobileActionSheet(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, ms mobileStrings) {
	msg := a.mobile.actionSheetMsg
	if msg == nil {
		return
	}
	t := tr(snap.Locale)

	var opts mobile.ActionSheetOptions
	opts.Cancel = ms.Cancel
	var actions []mobile.Action

	switch msg.Kind {
	case model.MessageKindText:
		preview := strings.TrimSpace(msg.TextBody)
		if runes := []rune(preview); len(runes) > 64 {
			preview = string(runes[:64]) + "…"
		}
		opts.Message = preview
		textCopy := msg.TextBody
		actions = append(actions, mobile.Action{
			Label: ms.Copy,
			OnTap: func() {
				a.copyText(textCopy, a.concealedCopy)
			},
		})
	case model.MessageKindFile:
		if msg.File != nil {
			fbCopy := *msg.File
			opts.Title = fbCopy.FileName
			opts.Message = FormatBytes(fbCopy.FileSize)
			task, hasTask := snap.Transfers[fbCopy.BlobHash]
			isLocal := fbCopy.LocalPath != "" || (hasTask && task.State == model.TransferDone)
			if isLocal {
				actions = append(actions, mobile.Action{
					Label: ms.SaveFile,
					OnTap: func() {
						a.openFileDirectly(&fbCopy)
					},
				})
			} else {
				actions = append(actions, mobile.Action{
					Label: t.DownloadNow,
					OnTap: func() {
						a.startDownload(fbCopy.BlobHash, fbCopy.FileSize)
					},
				})
			}
		}
	}

	msgID := msg.MsgID
	actions = append(actions, mobile.Action{
		Label:       ms.Delete,
		Destructive: true,
		OnTap: func() {
			a.dispatchAsync(func() {
				_ = a.state.DeleteMessage(context.Background(), msgID)
			})
		},
	})

	mobile.ActionSheet(c, &a.mobile.actionSheetOpen, opts, actions...)
}

func (a *App) renderMobileLightbox(c *mygoui.Context, snap ViewSnapshot) {
	if !a.lightboxOpen {
		return
	}
	t := tr(snap.Locale)
	fb := a.lightboxFile
	isAnim := ClassifyMedia(fb.FileName, fb.MimeType) == MediaAnimated
	top, right, _, _ := c.SafeArea()
	winW, winH := c.Size()
	sideInset := max(float32(16), right)

	var (
		imgSrc  mygoui.ImageSource
		player  *mygoui.VideoPlayer
		boxW    float32 = min(winW, 360)
		boxH    float32 = min(winH, 280)
		loading bool
	)

	if isAnim {
		anim := a.media.GetAnimated("lb-"+fb.BlobHash, fb.LocalPath)
		if anim == nil || anim.state == mediaLoading {
			loading = true
		} else if anim.state == mediaReady {
			boxW, boxH = FitMediaBox(anim.width, anim.height, winW, winH, 120, 120)
			player = anim.player
			imgSrc = anim.fallback
		}
	} else {
		entry := a.media.GetImage(fb.BlobHash, fb.LocalPath, lightboxMaxSide)
		if entry == nil || entry.state == mediaLoading {
			loading = true
		} else if entry.state == mediaReady && entry.src != nil {
			boxW, boxH = FitMediaBox(entry.width, entry.height, winW, winH, 120, 120)
			imgSrc = entry.src
		}
	}

	mygoui.Overlay(c, func() {
		mygoui.Themed(c, zenTheme(true)).Children(func() {
			darkPal := zenDarkPalette
			root := mygoui.Box(c.Key("mobile-lightbox")).
				Absolute().
				Top(0).
				Left(0).
				Right(0).
				Bottom(0).
				Background(mygoui.Hex("#06070A")).
				Modal().
				Role(mygoui.RoleDialog).
				Label(fb.FileName)
			if root.OverlayShortcut(0, mygoui.KeyEscape) {
				a.lightboxOpen = false
			}

			root.Children(func() {
				zoomState := mygoui.Local(c.Root(), mobileZoomKey{msgID: a.lightboxMsgID}, func() mobile.ZoomState {
					return mobile.ZoomState{Scale: 1}
				})
				mobile.Zoomable(c, zoomState, mobile.ZoomOptions{
					Min:       1,
					Max:       5,
					DoubleTap: 2.5,
				}, func() {
					mygoui.Box(c).
						Fill().
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Children(func() {
							switch {
							case loading:
								mygoui.Text(c, t.LoadingPreview).FontSize(13).TextColor(darkPal.InkSecondary)
							case player != nil:
								mygoui.Video(c, player).Size(boxW, boxH).Fit(mygoui.Contain)
							case imgSrc != nil:
								mygoui.Image(c, imgSrc).Size(boxW, boxH).Fit(mygoui.Contain)
							}
						})
				}).Fill()

				closeBtn := mygoui.ButtonBase(c.Key("mobile-lb-close")).
					Absolute().
					Top(top+12).
					Right(sideInset).
					Size(44, 44).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(t.ClosePreview)
				a.applyMobileChrome(closeBtn, darkPal, 22, true)
				closeBtn.Children(func() {
					mygoui.Icon(c, iconX).Size(18, 18).TextColor(darkPal.Ink)
				})
				if closeBtn.Clicked() {
					a.lightboxOpen = false
				}
			})
		})
	})
}

func (a *App) renderMobileChannelSheet(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	mt := mobileTR(snap.Locale)
	t := tr(snap.Locale)

	sheetLabel := mt.ChannelsSheetTitle
	switch a.mobile.channelSheetView {
	case 1:
		sheetLabel = t.NewChannelTitle
	case 2:
		sheetLabel = mt.RenameChannelTitle
	}

	mobile.Sheet(c, &a.mobile.channelSheetOpen, mobile.SheetOptions{
		Detents: []float32{0.68, 0.92},
		Label:   sheetLabel,
	}, func() {
		mygoui.Scroll(c.Key("mobile-channel-sheet-scroll")).Fill().Children(func() {
			mygoui.Column(c).
				FillWidth().
				Padding(8, 18, 24, 18).
				Gap(16).
				Children(func() {
					switch a.mobile.channelSheetView {
					case 1:
						a.renderMobileChannelCreateView(c, snap, p, t, mt)
					case 2:
						a.renderMobileChannelRenameView(c, snap, p, t, mt)
					default:
						a.renderMobileChannelListView(c, snap, p, t, mt)
					}
				})
		})
	})
}

func (a *App) renderMobileChannelListView(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	mygoui.Row(c.Key("mobile-channel-sheet-header")).
		FillWidth().
		AlignItems(mygoui.Center).
		Justify(mygoui.SpaceBetween).
		Children(func() {
			mygoui.Text(c, mt.ChannelsSheetTitle).
				FontSize(18).
				Bold().
				TextColor(p.Ink)

			newBtn := mygoui.ButtonBase(c.Key("mobile-btn-new-channel"))
			newBg := p.AccentSoft
			if newBtn.Pressed() {
				newBg = p.AccentSoftPress
			}
			newBtn.Height(34).
				Padding(0, 12).
				Gap(5).
				Radius(99).
				Background(newBg).
				Border(1, p.AccentBorder).
				AlignItems(mygoui.Center).
				Cursor(mygoui.CursorPointer).
				Label(mt.NewChannel).
				Children(func() {
					mygoui.Icon(c, iconPlus).Size(14, 14).TextColor(p.Accent)
					mygoui.Text(c, mt.NewChannel).
						FontSize(12.5).
						FontWeight(600).
						TextColor(p.Accent).
						NoWrap()
				})
			if newBtn.Clicked() {
				a.mobile.channelCreateName = ""
				a.mobile.channelCreateErr = ""
				a.mobile.channelCreateSaving = false
				a.mobile.channelCreateMembers = make(map[string]bool, len(snap.Devices))
				if snap.Identity.DeviceID != "" {
					a.mobile.channelCreateMembers[snap.Identity.DeviceID] = true
				}
				a.mobile.channelDeleteConfirmID = ""
				a.mobile.channelSheetView = 1
			}
		})

	if len(snap.JoinedChannels) > 0 {
		mygoui.Column(c.Key("mobile-joined-channels-card")).
			FillWidth().
			Radius(18).
			Background(p.Surface).
			Border(1, p.Border).
			Clip().
			Dividers(1, p.Border).
			Children(func() {
				for _, ch := range snap.JoinedChannels {
					a.renderMobileJoinedChannelRow(c, snap, ch, p, t, mt)
				}
			})
	}

	if a.mobile.channelSheetErr != "" {
		mygoui.Text(c, a.mobile.channelSheetErr).
			FontSize(12).
			TextColor(p.Danger).
			Wrap().
			Padding(0, 4, 0, 4)
	}

	if len(snap.OtherChannels) > 0 {
		mygoui.Column(c.Key("mobile-other-channels-section")).FillWidth().Gap(8).Children(func() {
			mygoui.Text(c, t.OtherChannelsTitle).
				FontSize(12.5).
				FontWeight(600).
				TextColor(p.InkSecondary).
				Padding(2, 4, 0, 4)

			mygoui.Column(c.Key("mobile-other-channels-card")).
				FillWidth().
				Radius(18).
				Background(p.Surface).
				Border(1, p.Border).
				Clip().
				Dividers(1, p.Border).
				Children(func() {
					for _, ch := range snap.OtherChannels {
						a.renderMobileOtherChannelRow(c, snap, ch, p, t, mt)
					}
				})
		})
	}
}

func (a *App) renderMobileJoinedChannelRow(
	c *mygoui.Context,
	snap ViewSnapshot,
	ch model.Channel,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	activeID := model.NormalizeChannelID(snap.ActiveChannelID)
	active := ch.ChannelID == activeID
	isDefault := ch.IsDefault || ch.ChannelID == model.DefaultChannelID
	dispName := ChannelDisplayName(ch, snap.Locale)
	unread := snap.UnreadCounts[ch.ChannelID]

	mygoui.Column(c.Key("mobile-ch-item-" + ch.ChannelID)).FillWidth().Children(func() {
		rowBg := mygoui.RGBA(0, 0, 0, 0)
		if active {
			rowBg = p.AccentSoft.Alpha(0.55)
		}
		mygoui.Row(c).
			FillWidth().
			Padding(6, 10, 6, 8).
			Gap(4).
			Background(rowBg).
			AlignItems(mygoui.Center).
			Children(func() {
				selectBtn := mygoui.ButtonBase(c.Key("mobile-ch-select-" + ch.ChannelID))
				btnBg := mygoui.RGBA(0, 0, 0, 0)
				if selectBtn.Pressed() {
					btnBg = p.InputFill
				}
				selectBtn.Grow(1).
					MinWidth(0).
					Padding(8, 8).
					Gap(10).
					Radius(12).
					Background(btnBg).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(dispName).
					Children(func() {
						hashColor := p.InkSecondary
						if active {
							hashColor = p.Accent
						}
						mygoui.Row(c).
							Size(32, 32).
							Radius(10).
							Background(p.SurfaceSubtle).
							Border(1, p.Border).
							Justify(mygoui.Center).
							AlignItems(mygoui.Center).
							Shrink(0).
							Children(func() {
								mygoui.Icon(c, iconHash).Size(15, 15).TextColor(hashColor)
							})

						mygoui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							mygoui.Text(c, dispName).
								FontSize(14.5).
								FontWeight(600).
								TextColor(p.Ink).
								SingleLine()
							mygoui.Text(c, mt.MemberCount(len(ch.Members))).
								FontSize(11.5).
								TextColor(p.InkSecondary).
								SingleLine()
						})

						if unread > 0 && !active {
							badge := itoaSmall(unread)
							if unread > 99 {
								badge = "99+"
							}
							mygoui.Row(c).
								Padding(2, 7).
								Radius(99).
								Background(p.AccentSolid).
								Shrink(0).
								Children(func() {
									mygoui.Text(c, badge).
										FontSize(10.5).
										Bold().
										TextColor(mygoui.Hex("#FFFFFF")).
										NoWrap()
								})
						}
						if active {
							mygoui.Icon(c, iconCheck).Size(16, 16).TextColor(p.Accent).Shrink(0)
						}
					})
				if selectBtn.Clicked() {
					a.mobile.channelSheetOpen = false
					a.mobile.channelDeleteConfirmID = ""
					a.mobile.channelSheetErr = ""
					a.selectChannelAsync(ch.ChannelID)
				}

				// Quick action: Rename (works on both default and custom channels).
				renameBtn := mygoui.ButtonBase(c.Key("mobile-ch-rename-" + ch.ChannelID))
				renBg := p.SurfaceSubtle
				if renameBtn.Pressed() {
					renBg = p.InputFill
				}
				renameBtn.Size(32, 32).
					Radius(10).
					Background(renBg).
					Border(1, p.Border).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Shrink(0).
					Cursor(mygoui.CursorPointer).
					Label(fmt.Sprintf("%s #%s", mt.RenameChannel, dispName)).
					Children(func() {
						mygoui.Icon(c, mobileIconPencil).Size(14, 14).TextColor(p.InkSecondary)
					})
				if renameBtn.Clicked() {
					a.mobile.channelRenameID = ch.ChannelID
					a.mobile.channelRenameName = ch.Name
					a.mobile.channelRenameErr = ""
					a.mobile.channelDeleteConfirmID = ""
					a.mobile.channelSheetView = 2
				}

				// Quick action: Delete (custom channels only).
				if !isDefault {
					delBtn := mygoui.ButtonBase(c.Key("mobile-ch-delete-" + ch.ChannelID))
					delBg := p.DangerSoft
					if delBtn.Pressed() {
						delBg = p.DangerSoftPress
					}
					delBtn.Size(32, 32).
						Radius(10).
						Background(delBg).
						Border(1, p.DangerBorder).
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Shrink(0).
						Cursor(mygoui.CursorPointer).
						Label(fmt.Sprintf("%s #%s", mt.DeleteChannel, dispName)).
						Children(func() {
							mygoui.Icon(c, iconTrash).Size(14, 14).TextColor(p.Danger)
						})
					if delBtn.Clicked() {
						a.mobile.channelSheetErr = ""
						if a.mobile.channelDeleteConfirmID == ch.ChannelID {
							a.mobile.channelDeleteConfirmID = ""
						} else {
							a.mobile.channelDeleteConfirmID = ch.ChannelID
						}
					}
				}
			})

		if !isDefault && a.mobile.channelDeleteConfirmID == ch.ChannelID {
			mygoui.Column(c.Key("mobile-ch-del-confirm-" + ch.ChannelID)).
				FillWidth().
				Padding(10, 14, 12, 14).
				Gap(8).
				Background(p.DangerSoft).
				Children(func() {
					mygoui.Text(c, fmt.Sprintf(t.DeleteChannelConfirmTitleF, dispName)).
						FontSize(13).
						Bold().
						TextColor(p.DangerDark)
					mygoui.Text(c, t.DeleteChannelConfirmBody).
						FontSize(11.5).
						TextColor(p.InkSecondary).
						Wrap()
					mygoui.Row(c).FillWidth().Gap(8).Justify(mygoui.End).Children(func() {
						cancelBtn := mygoui.ButtonBase(c.Key("mobile-ch-del-cancel-" + ch.ChannelID)).
							Height(32).
							Padding(0, 12).
							Radius(10).
							Background(p.Surface).
							Border(1, p.BorderStrong).
							Justify(mygoui.Center).
							AlignItems(mygoui.Center).
							Cursor(mygoui.CursorPointer).
							Label(mt.Cancel).
							Children(func() {
								mygoui.Text(c, mt.Cancel).FontSize(12.5).FontWeight(600).TextColor(p.Ink).NoWrap()
							})
						if cancelBtn.Clicked() {
							a.mobile.channelDeleteConfirmID = ""
						}

						confirmBtn := mygoui.ButtonBase(c.Key("mobile-ch-del-ok-" + ch.ChannelID)).
							Height(32).
							Padding(0, 12).
							Radius(10).
							Background(p.DangerSolid).
							Justify(mygoui.Center).
							AlignItems(mygoui.Center).
							Disabled(a.mobile.channelSheetBusy).
							Label(t.ConfirmDeleteBtn)
						if !a.mobile.channelSheetBusy {
							confirmBtn.Cursor(mygoui.CursorPointer)
						}
						confirmBtn.Children(func() {
							mygoui.Text(c, t.ConfirmDeleteBtn).FontSize(12.5).FontWeight(600).TextColor(mygoui.Hex("#FFFFFF")).NoWrap()
						})
						if confirmBtn.Clicked() && !a.mobile.channelSheetBusy {
							a.deleteMobileChannelAsync(ch.ChannelID)
						}
					})
				})
		}
	})
}

func (a *App) renderMobileOtherChannelRow(
	c *mygoui.Context,
	snap ViewSnapshot,
	ch model.Channel,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	dispName := ChannelDisplayName(ch, snap.Locale)
	mygoui.Row(c.Key("mobile-other-ch-"+ch.ChannelID)).
		FillWidth().
		Padding(10, 14).
		Gap(10).
		AlignItems(mygoui.Center).
		Children(func() {
			mygoui.Row(c).
				Size(32, 32).
				Radius(10).
				Background(p.SurfaceSubtle).
				Border(1, p.Border).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Children(func() {
					mygoui.Icon(c, iconHash).Size(15, 15).TextColor(p.InkMuted)
				})

			mygoui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				mygoui.Text(c, dispName).
					FontSize(14).
					FontWeight(600).
					TextColor(p.Ink).
					SingleLine()
				mygoui.Text(c, mt.MemberCount(len(ch.Members))).
					FontSize(11.5).
					TextColor(p.InkSecondary).
					SingleLine()
			})

			joinBtn := mygoui.ButtonBase(c.Key("mobile-ch-join-" + ch.ChannelID))
			joinBg := p.AccentSolid
			if a.mobile.channelSheetBusy {
				joinBg = p.InkMuted
			} else if joinBtn.Pressed() {
				joinBg = p.AccentPressed
			}
			joinBtn.Height(32).
				Padding(0, 14).
				Radius(99).
				Background(joinBg).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Disabled(a.mobile.channelSheetBusy).
				Label(t.JoinChannelBtn)
			if !a.mobile.channelSheetBusy {
				joinBtn.Cursor(mygoui.CursorPointer)
			}
			joinBtn.Children(func() {
				mygoui.Text(c, t.JoinChannelBtn).
					FontSize(12.5).
					FontWeight(600).
					TextColor(mygoui.Hex("#FFFFFF")).
					NoWrap()
			})
			if joinBtn.Clicked() && !a.mobile.channelSheetBusy {
				a.joinMobileChannelAsync(ch.ChannelID, snap.Identity.DeviceID)
			}
		})
}

func (a *App) renderMobileChannelCreateView(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	mygoui.Row(c).FillWidth().AlignItems(mygoui.Center).Gap(8).Children(func() {
		backBtn := mygoui.ButtonBase(c.Key("mobile-ch-create-back")).
			Size(34, 34).
			Radius(17).
			Background(p.Surface).
			Border(1, p.Border).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Cursor(mygoui.CursorPointer).
			Label(mt.Back).
			Children(func() {
				mygoui.Icon(c, mobileIconChevronLeft).Size(17, 17).TextColor(p.Ink)
			})
		if backBtn.Clicked() {
			a.mobile.focusedField = ""
			a.mobile.channelCreateErr = ""
			a.mobile.channelSheetView = 0
		}

		mygoui.Text(c, t.NewChannelTitle).
			FontSize(17).
			Bold().
			TextColor(p.Ink)
	})

	mygoui.Column(c).FillWidth().Gap(6).Children(func() {
		mygoui.Text(c, t.ChannelNameLabel).FontSize(12.5).FontWeight(600).TextColor(p.InkSecondary)
		mygoui.Row(c).
			FillWidth().
			Radius(13).
			Background(p.InputFill).
			Border(1, p.BorderStrong).
			Padding(10, 12).
			AlignItems(mygoui.Center).
			Children(func() {
				mygoui.TextInputBase(c.Key("mobile-ch-create-name"), &a.mobile.channelCreateName).
					Placeholder(t.ChannelNamePlace).
					Label(t.ChannelNameLabel).
					FocusBind(&a.mobile.focusedField, "mobile-ch-create-name").
					FillWidth().
					FontSize(14).
					TextColor(p.Ink)
			})
	})

	mygoui.Column(c).FillWidth().Gap(6).Children(func() {
		mygoui.Text(c, t.ChannelInitialMembers).FontSize(12.5).FontWeight(600).TextColor(p.InkSecondary)
		mygoui.Column(c.Key("mobile-ch-create-members-card")).
			FillWidth().
			Radius(16).
			Background(p.Surface).
			Border(1, p.Border).
			Clip().
			Dividers(1, p.Border).
			Children(func() {
				if a.mobile.channelCreateMembers == nil {
					a.mobile.channelCreateMembers = make(map[string]bool, len(snap.Devices))
					if snap.Identity.DeviceID != "" {
						a.mobile.channelCreateMembers[snap.Identity.DeviceID] = true
					}
				}
				for _, dev := range snap.Devices {
					isSelf := dev.IsSelf || (snap.Identity.DeviceID != "" && dev.DeviceID == snap.Identity.DeviceID)
					label := strings.TrimSpace(dev.Name)
					if label == "" {
						label = shortID(dev.DeviceID)
					}
					if isSelf {
						label += " (" + t.ThisDevice + ")"
					}
					checked := a.mobile.channelCreateMembers[dev.DeviceID]
					mygoui.Row(c.Key("mobile-ch-create-dev-" + dev.DeviceID)).
						FillWidth().
						Padding(10, 14).
						AlignItems(mygoui.Center).
						Children(func() {
							mygoui.Checkbox(c.Key("mobile-chk-create-ch-"+dev.DeviceID), &checked, label)
						})
					a.mobile.channelCreateMembers[dev.DeviceID] = checked
				}
			})
	})

	if a.mobile.channelCreateErr != "" {
		mygoui.Text(c, a.mobile.channelCreateErr).FontSize(12).TextColor(p.Danger).Wrap()
	}

	mygoui.Row(c).FillWidth().Gap(10).Children(func() {
		cancelBtn := mygoui.ButtonBase(c.Key("mobile-ch-create-cancel")).
			Grow(1).
			Basis(0).
			Height(44).
			Radius(14).
			Background(p.Surface).
			Border(1, p.BorderStrong).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Cursor(mygoui.CursorPointer).
			Label(mt.Cancel).
			Children(func() {
				mygoui.Text(c, mt.Cancel).FontSize(14).FontWeight(600).TextColor(p.Ink).NoWrap()
			})
		if cancelBtn.Clicked() && !a.mobile.channelCreateSaving {
			a.mobile.focusedField = ""
			a.mobile.channelCreateErr = ""
			a.mobile.channelSheetView = 0
		}

		submitBtn := mygoui.ButtonBase(c.Key("mobile-ch-create-submit"))
		subBg := p.AccentSolid
		if a.mobile.channelCreateSaving {
			subBg = p.InkMuted
		} else if submitBtn.Pressed() {
			subBg = p.AccentPressed
		}
		submitBtn.Grow(1).
			Basis(0).
			Height(44).
			Radius(14).
			Background(subBg).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Disabled(a.mobile.channelCreateSaving).
			Label(t.CreateChannelBtn)
		if !a.mobile.channelCreateSaving {
			submitBtn.Cursor(mygoui.CursorPointer)
		}
		submitBtn.Children(func() {
			mygoui.Text(c, t.CreateChannelBtn).FontSize(14).FontWeight(600).TextColor(mygoui.Hex("#FFFFFF")).NoWrap()
		})
		if submitBtn.Clicked() && !a.mobile.channelCreateSaving {
			a.submitMobileCreateChannel(snap, t)
		}
	})
}

func (a *App) renderMobileChannelRenameView(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	targetID := model.NormalizeChannelID(a.mobile.channelRenameID)
	isDefault := targetID == model.DefaultChannelID
	for _, ch := range snap.Channels {
		if ch.ChannelID == targetID {
			isDefault = ch.IsDefault || ch.ChannelID == model.DefaultChannelID
			break
		}
	}

	mygoui.Row(c).FillWidth().AlignItems(mygoui.Center).Gap(8).Children(func() {
		backBtn := mygoui.ButtonBase(c.Key("mobile-ch-rename-back")).
			Size(34, 34).
			Radius(17).
			Background(p.Surface).
			Border(1, p.Border).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Cursor(mygoui.CursorPointer).
			Label(mt.Back).
			Children(func() {
				mygoui.Icon(c, mobileIconChevronLeft).Size(17, 17).TextColor(p.Ink)
			})
		if backBtn.Clicked() {
			a.mobile.focusedField = ""
			a.mobile.channelRenameErr = ""
			a.mobile.channelSheetView = 0
		}

		mygoui.Text(c, mt.RenameChannelTitle).
			FontSize(17).
			Bold().
			TextColor(p.Ink)
	})

	mygoui.Column(c).FillWidth().Gap(6).Children(func() {
		mygoui.Text(c, t.ChannelRenameLabel).FontSize(12.5).FontWeight(600).TextColor(p.InkSecondary)
		placeholder := t.ChannelNamePlace
		if isDefault {
			placeholder = t.DefaultChannelName
		}
		var in mygoui.Element
		mygoui.Row(c).
			FillWidth().
			Radius(13).
			Background(p.InputFill).
			Border(1, p.BorderStrong).
			Padding(10, 12).
			AlignItems(mygoui.Center).
			Children(func() {
				in = mygoui.TextInputBase(c.Key("mobile-ch-rename-input"), &a.mobile.channelRenameName).
					Placeholder(placeholder).
					Label(t.ChannelRenameLabel).
					FocusBind(&a.mobile.focusedField, "mobile-ch-rename-input").
					FillWidth().
					FontSize(14).
					TextColor(p.Ink)
			})
		if isDefault {
			mygoui.Text(c, t.ChannelRenameHintDefault).FontSize(11.5).TextColor(p.InkMuted).Wrap()
		}
		if in.Submitted() && !a.mobile.channelRenameSaving {
			a.submitMobileRenameChannel(targetID, isDefault, t)
		}
	})

	if a.mobile.channelRenameErr != "" {
		mygoui.Text(c, a.mobile.channelRenameErr).FontSize(12).TextColor(p.Danger).Wrap()
	}

	mygoui.Row(c).FillWidth().Gap(10).Children(func() {
		cancelBtn := mygoui.ButtonBase(c.Key("mobile-ch-rename-cancel")).
			Grow(1).
			Basis(0).
			Height(44).
			Radius(14).
			Background(p.Surface).
			Border(1, p.BorderStrong).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Cursor(mygoui.CursorPointer).
			Label(mt.Cancel).
			Children(func() {
				mygoui.Text(c, mt.Cancel).FontSize(14).FontWeight(600).TextColor(p.Ink).NoWrap()
			})
		if cancelBtn.Clicked() && !a.mobile.channelRenameSaving {
			a.mobile.focusedField = ""
			a.mobile.channelRenameErr = ""
			a.mobile.channelSheetView = 0
		}

		saveBtn := mygoui.ButtonBase(c.Key("mobile-ch-rename-save"))
		saveBg := p.AccentSolid
		if a.mobile.channelRenameSaving {
			saveBg = p.InkMuted
		} else if saveBtn.Pressed() {
			saveBg = p.AccentPressed
		}
		saveBtn.Grow(1).
			Basis(0).
			Height(44).
			Radius(14).
			Background(saveBg).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Disabled(a.mobile.channelRenameSaving).
			Label(mt.Save)
		if !a.mobile.channelRenameSaving {
			saveBtn.Cursor(mygoui.CursorPointer)
		}
		saveBtn.Children(func() {
			mygoui.Text(c, mt.Save).FontSize(14).FontWeight(600).TextColor(mygoui.Hex("#FFFFFF")).NoWrap()
		})
		if saveBtn.Clicked() && !a.mobile.channelRenameSaving {
			a.submitMobileRenameChannel(targetID, isDefault, t)
		}
	})
}

func (a *App) submitMobileCreateChannel(snap ViewSnapshot, t uiStrings) {
	name := strings.TrimSpace(a.mobile.channelCreateName)
	if name == "" {
		a.mobile.channelCreateErr = t.ErrChannelNameEmpty
		return
	}
	var memberIDs []string
	for _, dev := range snap.Devices {
		if a.mobile.channelCreateMembers[dev.DeviceID] {
			memberIDs = append(memberIDs, dev.DeviceID)
		}
	}
	if len(memberIDs) == 0 && snap.Identity.DeviceID != "" {
		memberIDs = append(memberIDs, snap.Identity.DeviceID)
	}
	if len(memberIDs) == 0 {
		a.mobile.channelCreateErr = t.ErrChannelMinOneMember
		return
	}
	a.mobile.focusedField = ""
	a.mobile.channelCreateErr = ""
	a.mobile.channelCreateSaving = true
	a.dispatchAsync(func() {
		ch, err := a.state.CreateChannel(context.Background(), name, memberIDs)
		if err == nil && ch != nil {
			a.state.SelectChannel(ch.ChannelID)
		}
		a.asyncMu.Lock()
		a.mobile.pendingChActionDone = true
		a.mobile.pendingChActionKind = "create"
		if err != nil {
			a.mobile.pendingChActionErr = err.Error()
		} else {
			a.mobile.pendingChActionErr = ""
		}
		a.asyncMu.Unlock()
		a.invalidate()
	})
	a.drainMobileAsync()
}

func (a *App) submitMobileRenameChannel(targetID string, isDefault bool, t uiStrings) {
	trimmed := strings.TrimSpace(a.mobile.channelRenameName)
	if !isDefault && trimmed == "" {
		a.mobile.channelRenameErr = t.ErrChannelNameEmpty
		return
	}
	a.mobile.focusedField = ""
	a.mobile.channelRenameErr = ""
	a.mobile.channelRenameSaving = true
	a.dispatchAsync(func() {
		err := a.state.RenameChannel(context.Background(), targetID, trimmed)
		a.asyncMu.Lock()
		a.mobile.pendingChActionDone = true
		a.mobile.pendingChActionKind = "rename"
		if err != nil {
			a.mobile.pendingChActionErr = err.Error()
		} else {
			a.mobile.pendingChActionErr = ""
		}
		a.asyncMu.Unlock()
		a.invalidate()
	})
	a.drainMobileAsync()
}

func (a *App) deleteMobileChannelAsync(channelID string) {
	a.mobile.channelSheetErr = ""
	a.mobile.channelSheetBusy = true
	a.dispatchAsync(func() {
		err := a.state.DeleteChannel(context.Background(), channelID)
		a.asyncMu.Lock()
		a.mobile.pendingChActionDone = true
		a.mobile.pendingChActionKind = "delete"
		if err != nil {
			a.mobile.pendingChActionErr = err.Error()
		} else {
			a.mobile.pendingChActionErr = ""
		}
		a.asyncMu.Unlock()
		a.invalidate()
	})
	a.drainMobileAsync()
}

func (a *App) joinMobileChannelAsync(channelID, selfDeviceID string) {
	a.mobile.channelSheetErr = ""
	a.mobile.channelSheetBusy = true
	a.dispatchAsync(func() {
		err := a.state.AddChannelMember(context.Background(), channelID, selfDeviceID)
		if err == nil {
			a.state.SelectChannel(channelID)
			a.state.SetToast(tr(a.state.Locale()).ToastChannelJoined, false)
		}
		a.asyncMu.Lock()
		a.mobile.pendingChActionDone = true
		a.mobile.pendingChActionKind = "join"
		if err != nil {
			a.mobile.pendingChActionErr = err.Error()
		} else {
			a.mobile.pendingChActionErr = ""
		}
		a.asyncMu.Unlock()
		a.invalidate()
	})
	a.drainMobileAsync()
}
