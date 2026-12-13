package ui

import (
	"fmt"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// OWNER: track tv-pages.

// renderTVChannels renders the Channels section into the content area right of the
// rail (tvGroupContent items; confirm dialogs use tvGroupOverlay).
func (a *App) renderTVChannels(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	t := tr(snap.Locale)
	mt := mobileTR(snap.Locale)

	title := tvText(snap.Locale, "Channels", "频道")
	subtitle := tvText(snap.Locale,
		fmt.Sprintf("%d joined", len(snap.JoinedChannels)),
		fmt.Sprintf("已加入 %d 个", len(snap.JoinedChannels)),
	)

	tvPageRoot(c, "tv-channels-root", title, subtitle, p, func() {
		tvScrollList(c, "tv-channels-scroll", func() {
			rowIdx := 0

			if len(snap.JoinedChannels) == 0 {
				tvEmptyCard(c, p, tvText(snap.Locale, "No joined channels yet.", "暂无已加入的频道"))
			} else {
				activeID := model.NormalizeChannelID(snap.ActiveChannelID)
				for _, ch := range snap.JoinedChannels {
					a.renderTVJoinedChannelRow(c, snap, p, mt, ch, activeID, rowIdx)
					rowIdx++
				}
			}

			if a.mobile.channelSheetErr != "" {
				mygoui.Text(c, a.mobile.channelSheetErr).
					FontSize(tvFontBody).
					TextColor(p.Danger).
					Wrap().
					Padding(4, 4, 0, 4)
			}

			if len(snap.OtherChannels) > 0 {
				mygoui.Text(c, t.OtherChannelsTitle).
					FontSize(tvFontBody).
					FontWeight(600).
					TextColor(p.InkSecondary).
					Padding(10, 4, 2, 4)

				for _, ch := range snap.OtherChannels {
					a.renderTVOtherChannelRow(c, snap, p, t, mt, ch, rowIdx)
					rowIdx++
				}
			}
		})
	})
}

func (a *App) renderTVJoinedChannelRow(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	mt mobileStrings,
	ch model.Channel,
	activeID string,
	rowIdx int,
) {
	chID := ch.ChannelID
	active := chID == activeID
	dispName := ChannelDisplayName(ch, snap.Locale)
	unread := snap.UnreadCounts[chID]
	onlineCount := tvChannelOnlineCount(snap, ch)

	onSelect := func() {
		a.selectChannelAsync(chID)
		a.tv.section = tvSectionMessages
	}
	focused := a.tv.nav.Item(tvGroupContent, "tv-ch-joined-"+chID, rowIdx, 0, onSelect)

	bg := p.Surface
	hashBg := p.SurfaceSubtle
	hashFg := p.InkSecondary
	if active {
		bg = p.AccentSoft
		hashBg = p.AccentSolid
		hashFg = mygoui.Hex("#FFFFFF")
	} else if focused {
		bg = p.SurfaceHover
	}

	row := mygoui.ButtonBase(c.Key("tv-ch-row-" + chID)).
		FillWidth().
		MinHeight(64).
		Padding(12, 18).
		Gap(14).
		Radius(tvRadius).
		Background(bg).
		AlignItems(mygoui.Center).
		Cursor(mygoui.CursorPointer).
		Label(dispName).
		Children(func() {
			mygoui.Row(c).
				Size(38, 38).
				Radius(10).
				Background(hashBg).
				Border(1, p.Border).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Children(func() {
					mygoui.Icon(c, iconHash).Size(17, 17).TextColor(hashFg)
				})

			mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				mygoui.Text(c, dispName).
					FontSize(16).
					FontWeight(600).
					TextColor(p.Ink).
					SingleLine()
				mygoui.Text(c, tvChannelMetaText(snap.Locale, mt, len(ch.Members), onlineCount)).
					FontSize(13).
					TextColor(p.InkSecondary).
					SingleLine()
			})

			if unread > 0 && !active {
				badge := itoaSmall(unread)
				if unread > 99 {
					badge = "99+"
				}
				mygoui.Row(c).
					Padding(4, 10).
					Radius(99).
					Background(p.AccentSolid).
					Shrink(0).
					Children(func() {
						mygoui.Text(c, badge).
							FontSize(13).
							Bold().
							TextColor(mygoui.Hex("#FFFFFF")).
							NoWrap()
					})
			}

			if active {
				mygoui.Row(c).
					Padding(5, 11).
					Gap(6).
					Radius(99).
					Background(p.Surface).
					Border(1, p.AccentBorder).
					AlignItems(mygoui.Center).
					Shrink(0).
					Children(func() {
						mygoui.Icon(c, iconCheck).Size(15, 15).TextColor(p.Accent)
						mygoui.Text(c, tvText(snap.Locale, "Active", "当前")).
							FontSize(13).
							FontWeight(600).
							TextColor(p.Accent).
							NoWrap()
					})
			}
		})

	tvFocusStyle(row, p, focused)
	tvBindFocusRow(row, focused, a.tv.nav.Moved(), onSelect)
}

func (a *App) renderTVOtherChannelRow(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
	ch model.Channel,
	rowIdx int,
) {
	chID := ch.ChannelID
	dispName := ChannelDisplayName(ch, snap.Locale)
	selfID := snap.Identity.DeviceID

	onJoin := func() {
		if !a.mobile.channelSheetBusy {
			a.joinMobileChannelAsync(chID, selfID)
		}
	}
	focused := a.tv.nav.Item(tvGroupContent, "tv-ch-other-"+chID, rowIdx, 0, onJoin)

	bg := p.Surface
	if focused {
		bg = p.SurfaceHover
	}
	joinBg := p.AccentSolid
	if a.mobile.channelSheetBusy {
		joinBg = p.InkMuted
	}

	row := mygoui.ButtonBase(c.Key("tv-ch-other-row-" + chID)).
		FillWidth().
		MinHeight(62).
		Padding(12, 18).
		Gap(14).
		Radius(tvRadius).
		Background(bg).
		AlignItems(mygoui.Center).
		Disabled(a.mobile.channelSheetBusy).
		Label(dispName + " " + t.JoinChannelBtn).
		Children(func() {
			mygoui.Row(c).
				Size(38, 38).
				Radius(10).
				Background(p.SurfaceSubtle).
				Border(1, p.Border).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Children(func() {
					mygoui.Icon(c, iconHash).Size(17, 17).TextColor(p.InkMuted)
				})

			mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				mygoui.Text(c, dispName).
					FontSize(16).
					FontWeight(600).
					TextColor(p.Ink).
					SingleLine()
				mygoui.Text(c, mt.MemberCount(len(ch.Members))).
					FontSize(13).
					TextColor(p.InkSecondary).
					SingleLine()
			})

			mygoui.Row(c).
				Height(36).
				Padding(0, 16).
				Radius(99).
				Background(joinBg).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Children(func() {
					mygoui.Text(c, t.JoinChannelBtn).
						FontSize(14).
						FontWeight(600).
						TextColor(mygoui.Hex("#FFFFFF")).
						NoWrap()
				})
		})

	tvFocusStyle(row, p, focused)
	tvBindFocusRow(row, focused, a.tv.nav.Moved(), onJoin)
}

func tvChannelOnlineCount(snap ViewSnapshot, ch model.Channel) int {
	online := 0
	for _, memberID := range ch.Members {
		if memberID == "" {
			continue
		}
		if memberID == snap.Identity.DeviceID {
			online++
			continue
		}
		if peer, ok := snap.Peers[memberID]; ok && peer.Connected {
			online++
		}
	}
	return online
}

func tvChannelMetaText(loc Locale, mt mobileStrings, total, online int) string {
	if online > 0 {
		return tvText(loc,
			fmt.Sprintf("%d devices · %d online", total, online),
			fmt.Sprintf("%d 台设备 · %d 在线", total, online),
		)
	}
	return mt.MemberCount(total)
}

// tvChannelsBack handles the remote's Back while the Channels section is shown. It
// returns true when it consumed Back by closing section-local state (an
// input being edited, a confirmation, a sub-view); false lets the shell go
// back to the Messages section.
func (a *App) tvChannelsBack() bool { return false }

// Shared layout helpers for TV sections (tv-pages).

func tvPageRoot(c *mygoui.Context, key, title, subtitle string, p *zenPalette, body func()) {
	// Keep overscan safe area on top/right, gap after the rail on the left,
	// and space at the bottom for the shell's hint bar.
	mygoui.Column(c.Key(key)).
		Fill().
		Padding(tvSafeY, tvSafeX-16, tvSafeY+tvHintBarH-16, 12).
		Gap(10).
		Children(func() {
			mygoui.Row(c).
				FillWidth().
				Padding(0, 16, 0, 16).
				AlignItems(mygoui.Center).
				Justify(mygoui.SpaceBetween).
				Shrink(0).
				Children(func() {
					mygoui.Text(c, title).
						FontSize(tvFontTitle).
						Bold().
						TextColor(p.Ink)
					if subtitle != "" {
						mygoui.Text(c, subtitle).
							FontSize(tvFontBody).
							TextColor(p.InkSecondary).
							NoWrap()
					}
				})
			body()
		})
}

func tvScrollList(c *mygoui.Context, key string, body func()) {
	mygoui.Scroll(c.Key(key)).
		Grow(1).
		MinHeight(0).
		FillWidth().
		Children(func() {
			// Inner padding keeps tvFocusStyle's 1.04x scale and shadow unclipped.
			mygoui.Column(c).
				FillWidth().
				Padding(8, 16, 16, 16).
				Gap(tvRowGap).
				Children(body)
		})
}

func tvEmptyCard(c *mygoui.Context, p *zenPalette, msg string) {
	mygoui.Column(c).
		FillWidth().
		Padding(24, 20).
		Radius(tvRadius).
		Background(p.Surface).
		Border(1, p.Border).
		AlignItems(mygoui.Center).
		Justify(mygoui.Center).
		Children(func() {
			mygoui.Text(c, msg).
				FontSize(tvFontBody).
				TextColor(p.InkMuted).
				TextAlign(mygoui.Center)
		})
}

func tvBindFocusRow(elem mygoui.Element, focused, moved bool, onSelect func()) {
	if focused && moved {
		elem.ScrollIntoView()
	}
	if elem.Clicked() && onSelect != nil {
		onSelect()
	}
}

func tvDraftVal(a *App, key string) string {
	if a.tv.settingsDraft == nil {
		return ""
	}
	return a.tv.settingsDraft[key]
}

func tvSetDraftVal(a *App, key, val string) {
	if a.tv.settingsDraft == nil {
		a.tv.settingsDraft = make(map[string]string)
	}
	if val == "" {
		delete(a.tv.settingsDraft, key)
		return
	}
	a.tv.settingsDraft[key] = val
}
