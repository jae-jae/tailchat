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

func (a *App) initMobileDevicesModeForChannel(activeChannelID string) {
	normID := model.NormalizeChannelID(activeChannelID)
	a.mobile.devicesViewInit = true
	a.mobile.devicesViewLastChannel = normID
	if normID != model.DefaultChannelID {
		a.mobile.devicesViewMode = 0
	} else {
		a.mobile.devicesViewMode = 1
	}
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

	normActive := model.NormalizeChannelID(snap.ActiveChannelID)
	if !a.mobile.devicesViewInit || a.mobile.devicesViewLastChannel != normActive {
		a.initMobileDevicesModeForChannel(normActive)
	}

	pairTargetID := model.DefaultChannelID
	if a.mobile.devicesViewMode == 0 && normActive != model.DefaultChannelID {
		pairTargetID = normActive
	}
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

				// Segmented toggle: This Channel vs All Devices.
				seg := mygoui.Segmented(c.Key("mobile-devices-mode"), &a.mobile.devicesViewMode,
					mt.DevicesTabThisChannel,
					mt.DevicesTabAll,
				).Label(mt.PairedSection).FillEqually()
				if seg.Changed() {
					a.mobile.channelMemberErr = ""
					a.devicesErr = ""
				}

				if a.mobile.devicesViewMode == 0 {
					a.renderMobileChannelDevicesSection(c, snap, p, t, mt)
				} else {
					a.renderMobileAllDevicesSection(c, snap, p, t, mt)
				}
			})
	})
}

func (a *App) renderMobileChannelDevicesSection(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	activeCh := snap.ActiveChannel()
	chName := ChannelDisplayName(activeCh, snap.Locale)

	totalMembers := len(activeCh.Members)
	onlineMembers := snap.ChannelOnlineCount
	if activeCh.HasMember(snap.Identity.DeviceID) {
		onlineMembers++
	}
	if totalMembers < onlineMembers {
		totalMembers = onlineMembers
	}

	mygoui.Column(c).FillWidth().Gap(10).Children(func() {
		mygoui.Row(c).FillWidth().Padding(0, 4).AlignItems(mygoui.Center).Justify(mygoui.SpaceBetween).Children(func() {
			mygoui.Row(c).Gap(4).AlignItems(mygoui.Center).Shrink(1).MinWidth(0).Children(func() {
				mygoui.Icon(c, iconHash).Size(13, 13).TextColor(p.Accent).Shrink(0)
				mygoui.Text(c, chName).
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
		} else {
			mygoui.Column(c.Key("mobile-channel-members-card")).
				FillWidth().
				Radius(20).
				Background(p.Surface).
				Border(1, p.Border).
				Clip().
				Dividers(1, p.Border).
				Children(func() {
					for _, dev := range snap.Devices {
						a.renderMobileChannelMemberRow(c, snap, activeCh, dev, p, t, mt)
					}
				})
		}

		if a.mobile.channelMemberErr != "" {
			mygoui.Text(c, a.mobile.channelMemberErr).
				FontSize(12).
				TextColor(p.Danger).
				Wrap().
				Padding(0, 4, 0, 4)
		}
	})
}

func (a *App) renderMobileChannelMemberRow(
	c *mygoui.Context,
	snap ViewSnapshot,
	ch model.Channel,
	dev model.Device,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	isSelf := dev.IsSelf || (snap.Identity.DeviceID != "" && dev.DeviceID == snap.Identity.DeviceID)
	isMember := ch.HasMember(dev.DeviceID)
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
	devIcon := mobileDeviceIcon(dev.Platform)

	mygoui.Row(c.Key("mobile-ch-mem-"+dev.DeviceID)).
		FillWidth().
		MinHeight(60).
		Padding(10, 14).
		Gap(12).
		AlignItems(mygoui.Center).
		Children(func() {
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

			pillLabel := mt.ChannelMemberAdd
			pillIcon := iconPlus
			pillBg := p.SurfaceSubtle
			pillBorder := p.BorderStrong
			pillFg := p.Ink
			if isMember {
				pillLabel = mt.ChannelMemberIn
				pillIcon = iconCheck
				pillBg = p.AccentSoft
				pillBorder = p.AccentBorder
				pillFg = p.Accent
			}
			toggleBtn := mygoui.ButtonBase(c.Key("mobile-ch-dev-toggle-" + dev.DeviceID))
			if !a.mobile.channelMemberBusy && toggleBtn.Pressed() {
				if isMember {
					pillBg = p.AccentSoftPress
				} else {
					pillBg = p.InputFill
				}
			}
			toggleBtn.Height(32).
				Padding(0, 11).
				Gap(5).
				Radius(99).
				Background(pillBg).
				Border(1, pillBorder).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Disabled(a.mobile.channelMemberBusy).
				Label(fmt.Sprintf("%s %s", pillLabel, title))
			if !a.mobile.channelMemberBusy {
				toggleBtn.Cursor(mygoui.CursorPointer)
			}
			toggleBtn.Children(func() {
				mygoui.Icon(c, pillIcon).Size(13, 13).TextColor(pillFg)
				mygoui.Text(c, pillLabel).
					FontSize(12).
					FontWeight(600).
					TextColor(pillFg).
					NoWrap()
			})
			if toggleBtn.Clicked() && !a.mobile.channelMemberBusy {
				if isMember {
					if len(ch.Members) <= 1 {
						a.mobile.channelMemberErr = t.ErrChannelMinOneMember
						a.state.SetToast(t.ErrChannelMinOneMember, true)
					} else {
						a.toggleMobileChannelMemberAsync(ch.ChannelID, dev.DeviceID, false)
					}
				} else {
					a.toggleMobileChannelMemberAsync(ch.ChannelID, dev.DeviceID, true)
				}
			}
		})
}

func (a *App) toggleMobileChannelMemberAsync(channelID, deviceID string, add bool) {
	a.mobile.channelMemberErr = ""
	a.mobile.channelMemberBusy = true
	a.dispatchAsync(func() {
		var err error
		if add {
			err = a.state.AddChannelMember(context.Background(), channelID, deviceID)
		} else {
			err = a.state.RemoveChannelMember(context.Background(), channelID, deviceID)
		}
		a.asyncMu.Lock()
		a.mobile.pendingChMemberDone = true
		if err != nil {
			a.mobile.pendingChMemberErr = err.Error()
		} else {
			a.mobile.pendingChMemberErr = ""
		}
		a.asyncMu.Unlock()
		a.invalidate()
	})
	a.drainMobileAsync()
}

func (a *App) renderMobileAllDevicesSection(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	mygoui.Column(c).FillWidth().Gap(10).Children(func() {
		mygoui.Text(c, mt.PairedSection).
			FontSize(13).
			FontWeight(600).
			TextColor(p.InkSecondary).
			Padding(0, 4, 0, 4)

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
		} else {
			mygoui.Column(c.Key("mobile-devices-card")).
				FillWidth().
				Radius(20).
				Background(p.Surface).
				Border(1, p.Border).
				Clip().
				Dividers(1, p.Border).
				Children(func() {
					for _, dev := range snap.Devices {
						a.renderMobileDeviceRow(c, snap, dev, p, t, mt)
					}
				})
		}

		if a.devicesErr != "" {
			mygoui.Text(c, a.devicesErr).
				FontSize(12).
				TextColor(p.Danger).
				Wrap().
				Padding(0, 4, 0, 4)
		}
	})
}

func (a *App) renderMobileDeviceRow(
	c *mygoui.Context,
	snap ViewSnapshot,
	dev model.Device,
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

	customAddr := strings.TrimSpace(snap.Config.PeerDirectAddrs[dev.DeviceID])
	isExpanded := !isSelf && a.expandedDeviceID == dev.DeviceID
	devIcon := mobileDeviceIcon(dev.Platform)

	mygoui.Column(c.Key("mobile-dev-" + dev.DeviceID)).FillWidth().Children(func() {
		rowBtn := mygoui.ButtonBase(c.Key("mobile-dev-row-" + dev.DeviceID))
		rowBg := mygoui.RGBA(0, 0, 0, 0)
		if !isSelf {
			if rowBtn.Pressed() {
				rowBg = p.InputFill
			} else if rowBtn.Hovered() {
				rowBg = p.SurfaceHover
			}
		}
		rowBtn.FillWidth().
			MinHeight(60).
			Padding(12, 16).
			Gap(12).
			Background(rowBg).
			AlignItems(mygoui.Center).
			Label(title + ", " + subtitle)
		if !isSelf {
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
				mygoui.Text(c, subtitle).
					FontSize(12.5).
					TextColor(p.InkSecondary).
					SingleLine()
			})

			mygoui.Box(c).Size(8, 8).Radius(99).Shrink(0).Background(dotColor)
		})

		if !isSelf && rowBtn.Clicked() {
			if isExpanded {
				a.expandedDeviceID = ""
				a.deviceDirectErr = ""
			} else {
				a.expandedDeviceID = dev.DeviceID
				a.deviceDirectInput = customAddr
				a.deviceDirectErr = ""
			}
		}

		if isExpanded {
			mygoui.Box(c).Height(1).FillWidth().Background(p.Border)
			mygoui.Column(c).
				FillWidth().
				Padding(12, 16, 14, 16).
				Gap(10).
				Background(p.SurfaceSubtle).
				Children(func() {
					var ipIn mygoui.Element
					var saveClicked bool
					mygoui.Row(c).FillWidth().Gap(8).AlignItems(mygoui.Center).Children(func() {
						mygoui.Row(c).
							Grow(1).
							MinWidth(0).
							Radius(12).
							Background(p.InputFill).
							Border(1, p.BorderStrong).
							Padding(9, 12).
							AlignItems(mygoui.Center).
							Children(func() {
								ipIn = mygoui.TextInputBase(c.Key("mobile-dev-direct-input-"+dev.DeviceID), &a.deviceDirectInput).
									Placeholder(t.DeviceDirectPlace).
									Label(mt.DirectAddrHint).
									FillWidth().
									FontSize(13.5).
									TextColor(p.Ink)
							})

						saveBtn := mobileSaveBtn(c, "mobile-btn-dev-direct-save-"+dev.DeviceID, mt.Save, a.deviceDirectSaving)
						saveClicked = saveBtn.Clicked()
					})

					if (saveClicked || ipIn.Submitted()) && !a.deviceDirectSaving {
						a.savePeerDirectAddrAsync(dev.DeviceID, a.deviceDirectInput)
					}

					if a.deviceDirectErr != "" {
						mygoui.Text(c, a.deviceDirectErr).FontSize(12).TextColor(p.Danger).Wrap().FillWidth()
					}

					mygoui.Row(c).FillWidth().Justify(mygoui.End).AlignItems(mygoui.Center).Children(func() {
						rmBtn := mygoui.ButtonBase(c.Key("mobile-btn-dev-revoke-" + dev.DeviceID))
						rmFg := p.Danger
						rmBg := mygoui.RGBA(0, 0, 0, 0)
						if rmBtn.Pressed() {
							rmBg = p.DangerSoftPress
						} else if rmBtn.Hovered() {
							rmBg = p.DangerSoft
						}
						rmBtn.Padding(6, 10).
							Radius(10).
							Gap(5).
							Background(rmBg).
							AlignItems(mygoui.Center).
							Cursor(mygoui.CursorPointer).
							Label(t.Remove).
							Children(func() {
								mygoui.Icon(c, iconTrash).Size(13, 13).TextColor(rmFg)
								mygoui.Text(c, t.Remove).FontSize(12.5).FontWeight(600).TextColor(rmFg).NoWrap()
							})
						if rmBtn.Clicked() {
							a.revokeMobileDevice(dev.DeviceID)
						}
					})
				})
		}
	})
}

func (a *App) revokeMobileDevice(deviceID string) {
	if a.expandedDeviceID == deviceID {
		a.expandedDeviceID = ""
		a.deviceDirectInput = ""
		a.deviceDirectErr = ""
	}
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
		if a.mobile.qrSheetOpen && tracker.wasJoining && !a.joining && a.pairErr == "" {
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
						if a.mobile.qrSheetTab == 0 && !a.pairLoading && (a.pairCode == "" || a.isPairingCodeExpired()) {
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
