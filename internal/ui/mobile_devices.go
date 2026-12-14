package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"tailchat/internal/model"
)

type mobileQRJoinTrackerKey struct{ app *App }

type mobileQRJoinTracker struct {
	wasJoining bool
}

func mobilePairingTargetInfo(snap ViewSnapshot, targetChID string) (string, string) {
	t := tr(snap.Locale)
	id := model.NormalizeChannelID(targetChID)
	defaultName := t.DefaultChannelName
	var targetName string
	for _, ch := range snap.Channels {
		if ch.ChannelID == model.DefaultChannelID {
			defaultName = ChannelDisplayName(ch, snap.Locale)
		}
		if ch.ChannelID == id {
			targetName = ChannelDisplayName(ch, snap.Locale)
		}
	}
	if targetName == "" {
		targetName = id
	}
	if id != model.DefaultChannelID {
		return id, fmt.Sprintf(t.PairTargetChannelF, defaultName, targetName)
	}
	return id, fmt.Sprintf(t.PairTargetDefaultF, defaultName)
}

func (a *App) renderMobileDevicesTab(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	mt := mobileTR(snap.Locale)
	t := tr(snap.Locale)
	top, right, bottom, left := c.SafeArea()

	// Pairing from inside a channel adds the new device to that channel too.
	pairTargetID := model.NormalizeChannelID(snap.ActiveChannelID)
	_, pairBadge := mobilePairingTargetInfo(snap, pairTargetID)

	topPad := top + 62
	bottomPad := max(bottom, 16) + 24

	mygoui.Scroll(c.Key("mobile-devices-scroll")).Fill().Children(func() {
		mygoui.Column(c).
			FillWidth().
			Padding(topPad, 18+right, bottomPad, 18+left).
			Gap(18).
			Children(func() {
				// Top QR pairing card: 2-button action row + target channel badge.
				mygoui.Column(c).FillWidth().Gap(10).Children(func() {
					mygoui.Row(c).FillWidth().Gap(12).AlignItems(mygoui.Center).Children(func() {
						scanLabel := mt.ScanPair
						if a.mobile.scanning {
							scanLabel = mt.QRScanning
						}
						scanBtn := mygoui.ButtonBase(c.Key("mobile-btn-scan-qr"))
						scanBg := p.AccentSolid
						if a.mobile.scanning {
							scanBg = p.InkMuted
						} else if scanBtn.Pressed() {
							scanBg = p.AccentPressed
						} else if scanBtn.Hovered() {
							scanBg = p.AccentHover
						}
						scanBtn.Grow(1).
							Basis(0).
							Height(48).
							Padding(0, 14).
							Gap(8).
							Radius(16).
							Background(scanBg).
							Justify(mygoui.Center).
							AlignItems(mygoui.Center).
							Disabled(a.mobile.scanning).
							Label(scanLabel)
						if !a.mobile.scanning {
							scanBtn.Cursor(mygoui.CursorPointer)
						}
						scanBtn.Children(func() {
							mygoui.Icon(c, iconQRCode).Size(17, 17).TextColor(p.SelfBubbleInk)
							mygoui.Text(c, scanLabel).FontSize(14).FontWeight(600).TextColor(p.SelfBubbleInk).NoWrap()
						})
						if scanBtn.Clicked() && !a.mobile.scanning {
							a.startMobileQRScan()
						}

						myQRBtn := a.applyMobileChrome(mygoui.ButtonBase(c.Key("mobile-btn-my-qr")), p, 16, true)
						myQRBtn.Grow(1).
							Basis(0).
							Height(48).
							Padding(0, 14).
							Gap(8).
							Justify(mygoui.Center).
							AlignItems(mygoui.Center).
							Cursor(mygoui.CursorPointer).
							Label(mt.ShowMyQR).
							Children(func() {
								mygoui.Icon(c, iconQRCode).Size(17, 17).TextColor(p.Ink)
								mygoui.Text(c, mt.ShowMyQR).FontSize(14).FontWeight(600).TextColor(p.Ink).NoWrap()
							})
						if myQRBtn.Clicked() {
							a.openMobileChannelQRSheet(pairTargetID, 0)
						}
					})

					mygoui.Row(c.Key("mobile-devices-pair-target")).
						AlignSelf(mygoui.Center).
						Padding(4, 10).
						Gap(5).
						Radius(99).
						Background(p.AccentSoft).
						Border(1, p.AccentBorder).
						AlignItems(mygoui.Center).
						Children(func() {
							mygoui.Icon(c, iconHash).Size(11, 11).TextColor(p.Accent)
							mygoui.Text(c, pairBadge).
								FontSize(11.5).
								FontWeight(600).
								TextColor(p.Accent).
								SingleLine()
						})
				})

				a.renderMobileDeviceGroups(c, snap, p, t, mt)
			})
	})
}

// renderMobileDeviceGroups lists every paired device in two groups: members of
// the active channel on top, the rest below with an Add button. The default
// channel always contains every device, so it shows one plain group.
func (a *App) renderMobileDeviceGroups(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	activeCh := snap.ActiveChannel()
	isDefault := activeCh.IsDefault || model.NormalizeChannelID(activeCh.ChannelID) == model.DefaultChannelID

	var members, others []model.Device
	for _, dev := range snap.Devices {
		if isDefault || activeCh.HasMember(dev.DeviceID) {
			members = append(members, dev)
		} else {
			others = append(others, dev)
		}
	}

	mygoui.Column(c).FillWidth().Gap(10).Children(func() {
		if isDefault {
			mygoui.Text(c, mt.PairedSection).
				FontSize(13).
				FontWeight(600).
				TextColor(p.InkSecondary).
				Padding(0, 4, 0, 4)
		} else {
			a.renderMobileChannelGroupHeader(c, snap, activeCh, p, t)
		}

		if len(snap.Devices) == 0 {
			mygoui.Column(c).
				FillWidth().
				Padding(36, 16).
				AlignItems(mygoui.Center).
				Justify(mygoui.Center).
				Children(func() {
					mygoui.Text(c, mt.NoDevices).
						FontSize(14).
						TextColor(p.InkMuted).
						TextAlign(mygoui.Center)
				})
		} else if len(members) > 0 {
			a.renderMobileDeviceCard(c, "mobile-devices-members", snap, activeCh, members, !isDefault, true, p, t, mt)
		}

		if !isDefault && len(others) > 0 {
			mygoui.Text(c, fmt.Sprintf(mt.NotInChannelF, len(others))).
				FontSize(13).
				FontWeight(600).
				TextColor(p.InkSecondary).
				Padding(8, 4, 0, 4)
			a.renderMobileDeviceCard(c, "mobile-devices-others", snap, activeCh, others, true, false, p, t, mt)
		}

		for _, msg := range []string{a.mobile.channelMemberErr, a.devicesErr} {
			if msg != "" {
				mygoui.Text(c, msg).
					FontSize(12).
					TextColor(p.Danger).
					Wrap().
					Padding(0, 4, 0, 4)
			}
		}
	})
}

func (a *App) renderMobileChannelGroupHeader(c *mygoui.Context, snap ViewSnapshot, ch model.Channel, p *zenPalette, t uiStrings) {
	totalMembers := len(ch.Members)
	onlineMembers := snap.ChannelOnlineCount
	if ch.HasMember(snap.Identity.DeviceID) {
		onlineMembers++
	}
	if totalMembers < onlineMembers {
		totalMembers = onlineMembers
	}
	mygoui.Row(c).FillWidth().Padding(0, 4).AlignItems(mygoui.Center).Justify(mygoui.SpaceBetween).Children(func() {
		mygoui.Row(c).Gap(4).AlignItems(mygoui.Center).Shrink(1).MinWidth(0).Children(func() {
			mygoui.Icon(c, iconHash).Size(13, 13).TextColor(p.Accent).Shrink(0)
			mygoui.Text(c, ChannelDisplayName(ch, snap.Locale)).
				FontSize(13).
				FontWeight(600).
				TextColor(p.InkSecondary).
				SingleLine()
		})
		mygoui.Row(c).
			Padding(2, 8).
			Radius(99).
			Background(p.Surface).
			Border(1, p.Border).
			Shrink(0).
			Children(func() {
				mygoui.Text(c, fmt.Sprintf(t.ChannelOnlineSummaryF, onlineMembers, totalMembers)).
					FontSize(11).
					FontWeight(600).
					TextColor(p.InkSecondary).
					NoWrap()
			})
	})
}

func (a *App) renderMobileDeviceCard(
	c *mygoui.Context,
	key string,
	snap ViewSnapshot,
	ch model.Channel,
	devices []model.Device,
	channelScoped, members bool,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	mygoui.Column(c.Key(key)).
		FillWidth().
		Radius(20).
		Background(p.Surface).
		Border(1, p.Border).
		Clip().
		Dividers(1, p.Border).
		Children(func() {
			for _, dev := range devices {
				a.renderMobileDeviceRow(c, snap, ch, dev, channelScoped, members, p, t, mt)
			}
		})
}

// renderMobileDeviceRow draws one device. Tapping the row opens its action
// sheet (remove from this channel, direct address, unpair); devices outside
// the channel also get an Add button on the right.
func (a *App) renderMobileDeviceRow(
	c *mygoui.Context,
	snap ViewSnapshot,
	ch model.Channel,
	dev model.Device,
	channelScoped, isMember bool,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	isSelf := dev.IsSelf || (snap.Identity.DeviceID != "" && dev.DeviceID == snap.Identity.DeviceID)
	title := strings.TrimSpace(dev.Name)
	if title == "" {
		title = shortID(dev.DeviceID)
	}

	var subtitle string
	var dotColor mygoui.Color
	if isSelf {
		subtitle = t.ThisDevice
		dotColor = p.Accent
	} else {
		subtitle, dotColor = mobileDeviceStatus(snap.Peers[dev.DeviceID], t, mt, p)
	}

	canLeave := channelScoped && isMember
	expandable := !isSelf || canLeave
	devIcon := mobileDeviceIcon(dev.Platform)
	busy := a.mobile.channelMemberBusy[dev.DeviceID]

	mygoui.Column(c.Key("mobile-dev-" + dev.DeviceID)).FillWidth().Children(func() {
		mygoui.Row(c).FillWidth().AlignItems(mygoui.Center).Children(func() {
			rowBtn := mygoui.ButtonBase(c.Key("mobile-dev-row-" + dev.DeviceID))
			rowBg := mygoui.RGBA(0, 0, 0, 0)
			if expandable {
				if rowBtn.Pressed() {
					rowBg = p.InputFill
				} else if rowBtn.Hovered() {
					rowBg = p.SurfaceHover
				}
			}
			rowBtn.Grow(1).
				MinWidth(0).
				MinHeight(60).
				Padding(12, 16).
				Gap(12).
				Background(rowBg).
				AlignItems(mygoui.Center).
				Label(title + ", " + subtitle)
			if expandable {
				rowBtn.Cursor(mygoui.CursorPointer)
			}
			rowBtn.Children(func() {
				mygoui.Icon(c, devIcon).Size(20, 20).TextColor(p.InkSecondary).Shrink(0)
				mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					mygoui.Text(c, title).
						FontSize(15).
						FontWeight(600).
						TextColor(p.Ink).
						SingleLine()
					mygoui.Row(c).Gap(6).AlignItems(mygoui.Center).Children(func() {
						mygoui.Box(c).Size(7, 7).Radius(99).Shrink(0).Background(dotColor)
						mygoui.Text(c, subtitle).
							FontSize(12.5).
							TextColor(p.InkSecondary).
							SingleLine()
					})
				})
			})
			if expandable && rowBtn.Clicked() {
				a.mobile.focusedField = ""
				a.mobile.deviceSheetID = dev.DeviceID
				a.mobile.deviceSheetOpen = true
			}

			if channelScoped && !isMember {
				a.renderMobileChannelAddPill(c, ch, dev, title, busy, p, mt)
			}
		})
	})
}

func (a *App) renderMobileChannelAddPill(c *mygoui.Context, ch model.Channel, dev model.Device, title string, busy bool, p *zenPalette, mt mobileStrings) {
	label := mt.ChannelMemberAdd
	if busy {
		label = mt.ChannelMemberAdding
	}
	btn := mygoui.ButtonBase(c.Key("mobile-ch-dev-add-" + dev.DeviceID))
	bg := p.SurfaceSubtle
	if !busy && btn.Pressed() {
		bg = p.InputFill
	}
	btn.Height(32).
		Padding(0, 11).
		Margin(0, 14, 0, 0).
		Gap(5).
		Radius(99).
		Background(bg).
		Border(1, p.BorderStrong).
		Justify(mygoui.Center).
		AlignItems(mygoui.Center).
		Shrink(0).
		Disabled(busy).
		Label(fmt.Sprintf("%s %s", mt.ChannelMemberAdd, title))
	if !busy {
		btn.Cursor(mygoui.CursorPointer)
	}
	btn.Children(func() {
		if !busy {
			mygoui.Icon(c, iconPlus).Size(13, 13).TextColor(p.Ink)
		}
		mygoui.Text(c, label).FontSize(12).FontWeight(600).TextColor(p.Ink).NoWrap()
	})
	if btn.Clicked() && !busy {
		a.toggleMobileChannelMemberAsync(ch.ChannelID, dev.DeviceID, true)
	}
}

// renderMobileDeviceSheets draws the action sheet a device row opens, and the
// sheets it leads to: the direct address editor, unpair confirmation, and
// dual-group pairing conflict confirmation.
func (a *App) renderMobileDeviceSheets(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	a.renderMobilePairConflictSheet(c, snap, p)

	if !a.mobile.deviceSheetOpen && !a.mobile.deviceAddrSheetOpen && !a.mobile.deviceUnpairSheetOpen &&
		a.mobile.deviceSheetID == "" {
		return
	}
	t := tr(snap.Locale)
	mt := mobileTR(snap.Locale)

	var dev model.Device
	found := false
	for _, d := range snap.Devices {
		if d.DeviceID == a.mobile.deviceSheetID {
			dev, found = d, true
			break
		}
	}
	if !found {
		// Unpaired or gone: let any open sheet slide away.
		a.mobile.deviceSheetOpen = false
		a.mobile.deviceAddrSheetOpen = false
		a.mobile.deviceUnpairSheetOpen = false
	}
	devID := dev.DeviceID
	title := strings.TrimSpace(dev.Name)
	if title == "" {
		title = shortID(devID)
	}
	isSelf := dev.IsSelf || (snap.Identity.DeviceID != "" && devID == snap.Identity.DeviceID)
	ch := snap.ActiveChannel()
	channelScoped := ch.ChannelID != "" && ch.ChannelID != model.DefaultChannelID
	canLeave := channelScoped && ch.HasMember(devID)
	customAddr := strings.TrimSpace(snap.Config.PeerDirectAddrs[devID])

	var subtitle string
	if isSelf {
		subtitle = t.ThisDevice
	} else {
		subtitle, _ = mobileDeviceStatus(snap.Peers[devID], t, mt, p)
	}

	var actions []mobile.Action
	if canLeave {
		chID := ch.ChannelID
		members := len(ch.Members)
		actions = append(actions, mobile.Action{
			Label:    mt.RemoveFromChannel,
			Disabled: a.mobile.channelMemberBusy[devID],
			OnTap: func() {
				if members <= 1 {
					a.mobile.channelMemberErr = t.ErrChannelMinOneMember
					a.state.SetToast(t.ErrChannelMinOneMember, true)
					return
				}
				a.toggleMobileChannelMemberAsync(chID, devID, false)
			},
		})
	}
	if !isSelf {
		addrLabel := mt.DirectAddr
		if customAddr != "" {
			addrLabel = fmt.Sprintf(mt.DirectAddrF, displayDirectAddr(customAddr))
		}
		actions = append(actions,
			mobile.Action{
				Label: addrLabel,
				OnTap: func() {
					a.deviceDirectInput = displayDirectAddr(customAddr)
					a.deviceDirectErr = ""
					a.mobile.deviceAddrSheetOpen = true
				},
			},
			mobile.Action{
				Label:       mt.UnpairDevice,
				Destructive: true,
				OnTap: func() {
					a.mobile.deviceUnpairSheetOpen = true
				},
			},
		)
	}

	mobile.ActionSheet(c, &a.mobile.deviceSheetOpen, mobile.ActionSheetOptions{
		Title:   title,
		Message: subtitle,
		Cancel:  mt.Cancel,
	}, actions...)

	mobile.ActionSheet(c, &a.mobile.deviceUnpairSheetOpen, mobile.ActionSheetOptions{
		Title:   fmt.Sprintf(mt.UnpairTitleF, title),
		Message: mt.UnpairBody,
		Cancel:  mt.Cancel,
	}, mobile.Action{
		Label:       mt.UnpairConfirm,
		Destructive: true,
		OnTap: func() {
			a.revokeMobileDevice(devID)
		},
	})

	a.renderMobileDirectAddrSheet(c, devID, title, customAddr, p, t)
}

func (a *App) renderMobilePairConflictSheet(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	if !a.mobile.pairConflictSheetOpen && a.pairConflict == nil {
		return
	}
	t := tr(snap.Locale)
	mt := mobileTR(snap.Locale)

	var body string
	if cf := a.pairConflict; cf != nil {
		remoteName := strings.TrimSpace(cf.RemoteHostName)
		if remoteName == "" {
			remoteName = "TailChat"
		}
		body = fmt.Sprintf(t.PairConflictBodyF, cf.LocalDeviceCount, remoteName, cf.RemoteDeviceCount)
	}

	// Use mobile.Sheet rather than mobile.ActionSheet because Material's ActionSheet
	// omits Message, which would hide the device counts and warning on Android.
	mobile.Sheet(c, &a.mobile.pairConflictSheetOpen, mobile.SheetOptions{
		Detents: []float32{0.42},
		Label:   t.PairConflictTitle,
	}, func() {
		mygoui.Column(c).FillWidth().Padding(8, 20, 24, 20).Gap(14).Children(func() {
			mygoui.Column(c).FillWidth().Gap(6).Children(func() {
				mygoui.Text(c, t.PairConflictTitle).FontSize(18).FontWeight(700).TextColor(p.Danger)
				if body != "" {
					mygoui.Text(c, body).FontSize(14).TextColor(p.InkSecondary).Wrap().FillWidth()
				}
			})

			confirmBtn := mygoui.ButtonBase(c.Key("mobile-btn-pair-conflict-confirm"))
			confirmBg := p.DangerSolid
			if confirmBtn.Pressed() {
				confirmBg = p.Danger
			}
			confirmBtn.FillWidth().
				Height(48).
				Radius(16).
				Background(confirmBg).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Cursor(mygoui.CursorPointer).
				Label(t.PairConflictConfirm).
				Children(func() {
					mygoui.Text(c, t.PairConflictConfirm).FontSize(15).FontWeight(600).TextColor(p.SelfBubbleInk).NoWrap()
				})
			if confirmBtn.Clicked() {
				a.confirmPairingConflictSwitch()
			}

			cancelBtn := mygoui.ButtonBase(c.Key("mobile-btn-pair-conflict-cancel"))
			cancelBg := p.SurfaceSubtle
			if cancelBtn.Pressed() {
				cancelBg = p.InputFill
			}
			cancelBtn.FillWidth().
				Height(46).
				Radius(16).
				Background(cancelBg).
				Border(1, p.BorderStrong).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Cursor(mygoui.CursorPointer).
				Label(mt.Cancel).
				Children(func() {
					mygoui.Text(c, mt.Cancel).FontSize(15).FontWeight(600).TextColor(p.Ink).NoWrap()
				})
			if cancelBtn.Clicked() {
				a.cancelPairingConflict()
			}
		})
	})

	if !a.mobile.pairConflictSheetOpen && a.pairConflict != nil && !a.joining {
		a.pairConflict = nil
	}
}

func (a *App) renderMobileDirectAddrSheet(c *mygoui.Context, devID, title, customAddr string, p *zenPalette, t uiStrings) {
	mobile.Sheet(c, &a.mobile.deviceAddrSheetOpen, mobile.SheetOptions{
		Detents: []float32{0.5},
		Label:   t.DeviceDirectTitle,
	}, func() {
		mygoui.Column(c).FillWidth().Padding(8, 20, 24, 20).Gap(14).Children(func() {
			mygoui.Column(c).FillWidth().Gap(4).Children(func() {
				mygoui.Text(c, t.DeviceDirectTitle).FontSize(17).FontWeight(700).TextColor(p.Ink)
				mygoui.Text(c, title+" · "+t.DeviceDirectHint).FontSize(13).TextColor(p.InkSecondary).Wrap().FillWidth()
			})

			var ipIn mygoui.Element
			mygoui.Row(c).
				FillWidth().
				Height(46).
				Radius(12).
				Background(p.InputFill).
				Border(1, p.BorderStrong).
				Padding(0, 14).
				AlignItems(mygoui.Center).
				Children(func() {
					ipIn = mygoui.TextInputBase(c.Key("mobile-dev-direct-input-"+devID), &a.deviceDirectInput).
						Placeholder(t.DeviceDirectPlace).
						Label(t.DeviceDirectTitle).
						FillWidth().
						FontSize(15).
						TextColor(p.Ink)
				})
			if a.deviceDirectErr != "" {
				mygoui.Text(c, a.deviceDirectErr).FontSize(12.5).TextColor(p.Danger).Wrap().FillWidth()
			}

			saveBtn := mobileSaveBtn(c, "mobile-btn-dev-direct-save-"+devID, t.DeviceDirectSave, a.deviceDirectSaving)
			saveBtn.FillWidth().Height(46)
			if (saveBtn.Clicked() || ipIn.Submitted()) && !a.deviceDirectSaving {
				a.savePeerDirectAddrAsync(devID, a.deviceDirectInput)
			}
			if customAddr != "" {
				mygoui.Row(c).FillWidth().Justify(mygoui.Center).Children(func() {
					reset := mygoui.ButtonBase(c.Key("mobile-btn-dev-direct-reset-"+devID)).
						Padding(8, 12).
						Disabled(a.deviceDirectSaving).
						Label(t.DeviceDirectReset)
					if !a.deviceDirectSaving {
						reset.Cursor(mygoui.CursorPointer)
					}
					reset.Children(func() {
						mygoui.Text(c, t.DeviceDirectReset).FontSize(14).FontWeight(600).TextColor(p.Accent)
					})
					if reset.Clicked() && !a.deviceDirectSaving {
						a.deviceDirectInput = ""
						a.savePeerDirectAddrAsync(devID, "")
					}
				})
			}
		})
	})
}

// displayDirectAddr drops the default port, which users never typed.
func displayDirectAddr(addr string) string {
	return strings.TrimSuffix(addr, fmt.Sprintf(":%d", model.DefaultDirectPort))
}

func (a *App) toggleMobileChannelMemberAsync(channelID, deviceID string, add bool) {
	a.mobile.channelMemberErr = ""
	if a.mobile.channelMemberBusy == nil {
		a.mobile.channelMemberBusy = make(map[string]bool)
	}
	a.mobile.channelMemberBusy[deviceID] = true
	a.dispatchAsync(func() {
		var err error
		if add {
			err = a.state.AddChannelMember(context.Background(), channelID, deviceID)
		} else {
			err = a.state.RemoveChannelMember(context.Background(), channelID, deviceID)
		}
		a.asyncMu.Lock()
		a.mobile.pendingChMemberDone = append(a.mobile.pendingChMemberDone, deviceID)
		if err != nil {
			a.mobile.pendingChMemberErr = err.Error()
		}
		a.asyncMu.Unlock()
		a.invalidate()
	})
	a.drainMobileAsync()
}

func (a *App) revokeMobileDevice(deviceID string) {
	a.dispatchAsync(func() {
		err := a.state.RevokeDevice(context.Background(), deviceID)
		errStr := ""
		if err != nil {
			errStr = err.Error()
		}
		a.asyncMu.Lock()
		a.pendingDevicesErr = &errStr
		a.asyncMu.Unlock()
		a.invalidate()
	})
}

func mobileSaveBtn(c *mygoui.Context, key, label string, disabled bool) mygoui.Element {
	p := zenPal(c)
	btn := mygoui.ButtonBase(c.Key(key))
	bg := p.AccentSolid
	if disabled {
		bg = p.InkMuted
	} else if btn.Pressed() {
		bg = p.AccentPressed
	} else if btn.Hovered() {
		bg = p.AccentHover
	}
	btn.Height(38).
		Padding(0, 14).
		Radius(12).
		Background(bg).
		Justify(mygoui.Center).
		AlignItems(mygoui.Center).
		Shrink(0).
		Disabled(disabled).
		Label(label)
	if !disabled {
		btn.Cursor(mygoui.CursorPointer)
	}
	btn.Children(func() {
		mygoui.Text(c, label).FontSize(13).FontWeight(600).TextColor(p.SelfBubbleInk).NoWrap()
	})
	return btn
}

func mobileDeviceIcon(platform string) *mygoui.SVG {
	pl := strings.ToLower(platform)
	switch {
	case strings.Contains(pl, "ios") || strings.Contains(pl, "android") || strings.Contains(pl, "iphone") || strings.Contains(pl, "mobile"):
		return iconSmartphone
	case strings.Contains(pl, "linux") || strings.Contains(pl, "server") || strings.Contains(pl, "nas"):
		return iconServer
	default:
		return iconLaptop
	}
}

func mobileDeviceStatus(peer model.PeerConnStatus, t uiStrings, mt mobileStrings, p *zenPalette) (string, mygoui.Color) {
	if peer.Connected {
		var label string
		var dot mygoui.Color
		switch peer.PathKind {
		case model.ConnPathLAN:
			label = "LAN"
			dot = p.LANDirect
		case model.ConnPathCustomDirect:
			label = t.CustomDirect
			dot = p.CustomDirect
		case model.ConnPathDirect:
			label = "P2P"
			dot = p.Direct
		case model.ConnPathDERP:
			label = "DERP"
			dot = p.DERP
		default:
			label = "P2P"
			dot = p.Direct
		}
		if peer.LatencyMs > 0 {
			label += fmt.Sprintf(" · %.1f ms", peer.LatencyMs)
		}
		return label, dot
	}
	if peer.PathKind == model.ConnPathConnecting {
		return t.Connecting, p.Offline
	}
	return mt.OfflineLabel, p.Offline
}

func (a *App) renderMobileQRSheet(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	mt := mobileTR(snap.Locale)
	t := tr(snap.Locale)

	// Close the mobile QR sheet cleanly when an async pairing join completes without error.
	tracker := mygoui.Local(c.Root(), mobileQRJoinTrackerKey{a}, func() mobileQRJoinTracker { return mobileQRJoinTracker{} })
	if tracker != nil {
		if a.mobile.qrSheetOpen && tracker.wasJoining && !a.joining && (a.pairErr == "" || a.pairConflict != nil) {
			a.mobile.qrSheetOpen = false
		}
		tracker.wasJoining = a.joining
	}

	sheetLabel := mt.MyQRTitle
	if a.mobile.qrSheetTab == 1 {
		sheetLabel = mt.JoinByCodeTitle
	}

	mobile.Sheet(c, &a.mobile.qrSheetOpen, mobile.SheetOptions{
		Detents: []float32{0.78, 0.92},
		Label:   sheetLabel,
	}, func() {
		mygoui.Scroll(c.Key("mobile-qr-sheet-scroll")).Fill().Children(func() {
			mygoui.Column(c).
				FillWidth().
				Padding(8, 20, 24, 20).
				Gap(18).
				Children(func() {
					seg := mygoui.Segmented(c.Key("mobile-qr-sheet-tab"), &a.mobile.qrSheetTab,
						mt.MyQRTitle,
						mt.JoinByCodeTitle,
					).Label(t.PairDeviceTitle).FillEqually()
					if seg.Changed() {
						a.pairErr = ""
						if a.mobile.qrSheetTab == 1 {
							a.pairSuccessPeer = nil
						} else if a.pairSuccessPeer == nil && !a.pairLoading && (a.pairCode == "" || a.isPairingCodeExpired()) {
							a.startPairingCodeGeneration(false, false)
						}
					}

					if a.mobile.qrSheetTab == 0 {
						a.renderMobileQRTab(c, snap, p, t, mt)
					} else {
						a.renderMobileJoinCodeTab(c, p, t)
					}
				})
		})
		if tracker != nil {
			tracker.wasJoining = a.joining
		}
	})
}

func (a *App) renderMobileQRTab(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	if a.pairSuccessPeer != nil {
		a.renderMobilePairingSuccessView(c, snap, p, t)
		return
	}
	if !a.pairLoading && a.pairCode == "" && a.pairErr == "" {
		a.ensurePairingCode()
	}

	var rem time.Duration
	expired := !a.pairLoading && a.pairCode == ""
	if !a.pairLoading && !expired && a.pairToken != nil && a.pairToken.ExpiresAt > 0 {
		rem = time.Until(time.UnixMilli(a.pairToken.ExpiresAt))
		if rem <= 0 {
			expired = true
		}
	}

	var qrBmp *mygoui.Bitmap
	if !a.pairLoading && !expired {
		qrBmp = a.pairingQRBitmap()
	}

	_, pairTargetBadge := mobilePairingTargetInfo(snap, a.pairTargetChannelID)

	mygoui.Column(c).FillWidth().AlignItems(mygoui.Center).Gap(14).Children(func() {
		mygoui.Row(c.Key("mobile-qr-target-badge")).
			Padding(4, 11).
			Gap(5).
			Radius(99).
			Background(p.AccentSoft).
			Border(1, p.AccentBorder).
			AlignItems(mygoui.Center).
			Children(func() {
				mygoui.Icon(c, iconHash).Size(12, 12).TextColor(p.Accent)
				mygoui.Text(c, pairTargetBadge).
					FontSize(11.5).
					FontWeight(600).
					TextColor(p.Accent).
					SingleLine()
			})

		// Crisp pure-white rounded QR container for reliable camera scanning.
		mygoui.Column(c).
			Size(224, 224).
			Padding(16).
			Radius(18).
			Background(p.QRCardBg).
			Border(1, p.Border).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Children(func() {
				if a.pairLoading {
					mygoui.Text(c, t.GeneratingQR).FontSize(13).TextColor(mygoui.Hex("#64748B"))
				} else if expired {
					mygoui.Text(c, t.QRExpired).FontSize(13).FontWeight(600).TextColor(mygoui.Hex("#0F172A"))
				} else if qrBmp != nil {
					mygoui.Image(c, qrBmp).Size(192, 192)
				} else {
					mygoui.Text(c, t.GeneratingQR).FontSize(13).TextColor(mygoui.Hex("#64748B"))
				}
			})

		// Live expiry countdown.
		if !a.pairLoading && !expired && a.pairToken != nil && a.pairToken.ExpiresAt > 0 {
			c.After(time.Second)
			mins := int(rem.Minutes())
			secs := int(rem.Seconds()) % 60
			if secs < 0 {
				secs = 0
			}
			mygoui.Text(c, fmt.Sprintf(t.ExpiresInF, mins, secs)).
				FontSize(12.5).
				FontWeight(600).
				TextColor(p.DirectText).
				NoWrap()
		} else if expired {
			mygoui.Text(c, t.ExpiredBadge).
				FontSize(12.5).
				FontWeight(600).
				TextColor(p.Danger).
				NoWrap()
		}

		if a.pairErr != "" {
			mygoui.Text(c, a.pairErr).FontSize(12).TextColor(p.Danger).TextAlign(mygoui.Center).Wrap().FillWidth()
		}

		// Primary Copy Pairing Code button.
		copied := !a.pairCopiedUntil.IsZero() && time.Now().Before(a.pairCopiedUntil)
		if copied {
			c.After(200 * time.Millisecond)
		}
		copyDisabled := a.pairLoading || expired || a.pairCode == ""
		copyLabel := t.CopyPairCode
		copyIcon := iconCopy
		copyBg := p.AccentSolid
		if copyDisabled {
			copyBg = p.InkMuted
		} else if copied {
			copyBg = mygoui.Hex("#059669")
			copyIcon = iconCheck
			copyLabel = t.CopiedPairCode
		}
		copyBtn := mygoui.ButtonBase(c.Key("mobile-btn-copy-pair"))
		if !copyDisabled && !copied {
			if copyBtn.Pressed() {
				copyBg = p.AccentPressed
			} else if copyBtn.Hovered() {
				copyBg = p.AccentHover
			}
		}
		copyBtn.FillWidth().
			Height(48).
			Radius(16).
			Gap(8).
			Background(copyBg).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Disabled(copyDisabled).
			Label(copyLabel)
		if !copyDisabled {
			copyBtn.Cursor(mygoui.CursorPointer)
		}
		copyBtn.Children(func() {
			mygoui.Icon(c, copyIcon).Size(16, 16).TextColor(p.SelfBubbleInk)
			mygoui.Text(c, copyLabel).FontSize(14).FontWeight(600).TextColor(p.SelfBubbleInk).NoWrap()
		})
		if copyBtn.Clicked() && !copyDisabled {
			if a.writeClipboardText == nil {
				return
			}
			if err := a.writeClipboardText(a.pairCode, false); err != nil {
				a.pairErr = t.CopyPairFailPref + err.Error()
			} else {
				a.pairErr = ""
				a.pairCopiedUntil = time.Now().Add(1800 * time.Millisecond)
				a.state.SetToast(t.PairCodeCopied, false)
			}
		}

		// Secondary Regenerate button.
		regenBtn := mygoui.ButtonBase(c.Key("mobile-btn-regen-pair"))
		regenBg := p.Surface
		if !a.pairLoading {
			if regenBtn.Pressed() {
				regenBg = p.InputFill
			} else if regenBtn.Hovered() {
				regenBg = p.SurfaceHover
			}
		}
		regenBtn.FillWidth().
			Height(44).
			Radius(14).
			Gap(6).
			Background(regenBg).
			Border(1, p.BorderStrong).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Disabled(a.pairLoading).
			Label(t.Regenerate)
		if !a.pairLoading {
			regenBtn.Cursor(mygoui.CursorPointer)
		}
		regenBtn.Children(func() {
			mygoui.Icon(c, iconRefreshCw).Size(15, 15).TextColor(p.Ink)
			mygoui.Text(c, t.Regenerate).FontSize(13.5).FontWeight(600).TextColor(p.Ink).NoWrap()
		})
		if regenBtn.Clicked() && !a.pairLoading {
			a.refreshPairingCode()
		}

		// Link button to switch to Scan QR.
		scanLink := mygoui.ButtonBase(c.Key("mobile-link-scan-qr"))
		linkColor := p.Accent
		if scanLink.Pressed() {
			linkColor = p.AccentPressed
		}
		scanLink.Padding(8, 14).
			Radius(10).
			Gap(6).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Cursor(mygoui.CursorPointer).
			Label(mt.ScanPair).
			Children(func() {
				mygoui.Icon(c, iconQRCode).Size(15, 15).TextColor(linkColor)
				mygoui.Text(c, mt.ScanPair).FontSize(13.5).FontWeight(600).TextColor(linkColor).NoWrap()
			})
		if scanLink.Clicked() {
			a.mobile.qrSheetOpen = false
			a.startMobileQRScan()
		}
	})
}

func (a *App) renderMobileJoinCodeTab(c *mygoui.Context, p *zenPalette, t uiStrings) {
	mygoui.Column(c).FillWidth().Gap(14).Children(func() {
		var in mygoui.Element
		mygoui.Row(c).
			FillWidth().
			Radius(14).
			Background(p.InputFill).
			Border(1, p.BorderStrong).
			Padding(12, 14).
			AlignItems(mygoui.Center).
			Children(func() {
				in = mygoui.TextInputBase(c.Key("mobile-join-code-input"), &a.joinCodeInput).
					Placeholder("tailchat-pair://...").
					Label(t.PairingCodeLabel).
					FillWidth().
					FontSize(13.5).
					TextColor(p.Ink)
			})

		if a.pairErr != "" {
			mygoui.Text(c, a.pairErr).FontSize(12).TextColor(p.Danger).Wrap().FillWidth()
		}

		canJoin := strings.TrimSpace(a.joinCodeInput) != "" && !a.joining
		joinLabel := t.JoinNow
		if a.joining {
			joinLabel = t.Joining
		}
		joinBtn := mygoui.ButtonBase(c.Key("mobile-btn-join-group"))
		joinBg := p.AccentSolid
		if !canJoin {
			joinBg = p.InkMuted
		} else if joinBtn.Pressed() {
			joinBg = p.AccentPressed
		} else if joinBtn.Hovered() {
			joinBg = p.AccentHover
		}
		joinBtn.FillWidth().
			Height(48).
			Radius(16).
			Background(joinBg).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Disabled(!canJoin).
			Label(joinLabel)
		if canJoin {
			joinBtn.Cursor(mygoui.CursorPointer)
		}
		joinBtn.Children(func() {
			mygoui.Text(c, joinLabel).FontSize(14).FontWeight(600).TextColor(p.SelfBubbleInk).NoWrap()
		})

		if (joinBtn.Clicked() || in.Submitted()) && canJoin {
			a.submitPairingJoin(a.joinCodeInput)
		}
	})
}

func (a *App) renderMobilePairingSuccessView(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
) {
	body, customChName := a.pairSuccessSummary(snap, t)

	mygoui.Column(c.Key("mobile-pair-success-card")).
		FillWidth().
		Padding(28, 12, 8, 12).
		Gap(16).
		AlignItems(mygoui.Center).
		Children(func() {
			mygoui.Row(c).
				Size(68, 68).
				Radius(99).
				Background(p.DirectSoft).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Children(func() {
					mygoui.Icon(c, iconCheck).Size(32, 32).TextColor(p.DirectText)
				})

			mygoui.Text(c, t.PairSuccessTitle).
				FontSize(20).
				Bold().
				TextColor(p.Ink).
				TextAlign(mygoui.Center)

			mygoui.Text(c, body).
				FontSize(14).
				TextColor(p.InkSecondary).
				TextAlign(mygoui.Center).
				Wrap().
				FillWidth()

			if customChName != "" {
				mygoui.Row(c).
					Padding(4, 12).
					Gap(5).
					Radius(99).
					Background(p.AccentSoft).
					Border(1, p.AccentBorder).
					AlignItems(mygoui.Center).
					Children(func() {
						mygoui.Icon(c, iconHash).Size(12, 12).TextColor(p.Accent)
						mygoui.Text(c, customChName).
							FontSize(12).
							FontWeight(600).
							TextColor(p.Accent).
							SingleLine()
					})
			}

			mygoui.Column(c).FillWidth().Gap(10).Padding(12, 0, 0, 0).Children(func() {
				doneBtn := mygoui.ButtonBase(c.Key("mobile-btn-pair-done"))
				doneBg := p.AccentSolid
				if doneBtn.Pressed() {
					doneBg = p.AccentPressed
				} else if doneBtn.Hovered() {
					doneBg = p.AccentHover
				}
				doneBtn.FillWidth().
					Height(48).
					Radius(16).
					Background(doneBg).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(t.PairSuccessDone).
					Children(func() {
						mygoui.Text(c, t.PairSuccessDone).
							FontSize(15).
							FontWeight(600).
							TextColor(p.SelfBubbleInk).
							NoWrap()
					})
				if doneBtn.Clicked() {
					a.pairSuccessPeer = nil
					a.mobile.qrSheetOpen = false
				}

				anotherBtn := mygoui.ButtonBase(c.Key("mobile-btn-pair-another"))
				anotherBg := p.SurfaceSubtle
				if anotherBtn.Pressed() {
					anotherBg = p.SurfaceHover
				}
				anotherBtn.FillWidth().
					Height(46).
					Radius(16).
					Background(anotherBg).
					Border(1, p.Border).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(t.PairSuccessAnother).
					Children(func() {
						mygoui.Text(c, t.PairSuccessAnother).
							FontSize(14).
							FontWeight(600).
							TextColor(p.Ink).
							NoWrap()
					})
				if anotherBtn.Clicked() {
					a.pairSuccessPeer = nil
					a.clearPairingCode()
					a.startPairingCodeGeneration(false, false)
				}
			})
		})
}
