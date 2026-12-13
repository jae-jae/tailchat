package ui

import (
	"fmt"
	"strings"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// OWNER: track tv-pages.

const (
	tvDevNameEditingKey = "dev_name_editing"
	tvDevNameErrKey     = "dev_name_err"
	tvConfirmRevokePref = "revoke:"
)

var tvIconTV = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="20" height="15" x="2" y="4" rx="2"/><path d="M8 21h8"/><path d="M12 19v2"/></svg>`))

// renderTVDevices renders the Devices section into the content area right of the
// rail (tvGroupContent items; confirm dialogs use tvGroupOverlay).
func (a *App) renderTVDevices(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	t := tr(snap.Locale)
	mt := mobileTR(snap.Locale)

	selfName := tvSelfDeviceName(snap)
	var otherDevs []model.Device
	for _, dev := range snap.Devices {
		if dev.IsSelf || (snap.Identity.DeviceID != "" && dev.DeviceID == snap.Identity.DeviceID) {
			continue
		}
		otherDevs = append(otherDevs, dev)
	}

	title := tvText(snap.Locale, "Devices", "设备")
	subtitle := tvText(snap.Locale,
		fmt.Sprintf("%d paired", len(otherDevs)),
		fmt.Sprintf("已配对 %d 台", len(otherDevs)),
	)

	tvPageRoot(c, "tv-devices-root", title, subtitle, p, func() {
		tvScrollList(c, "tv-devices-scroll", func() {
			a.renderTVSelfDeviceCard(c, snap, p, t, mt, selfName)

			mygoui.Text(c, tvText(snap.Locale, "Paired Devices", "已配对设备")).
				FontSize(tvFontBody).
				FontWeight(600).
				TextColor(p.InkSecondary).
				Padding(10, 4, 2, 4)

			if len(otherDevs) == 0 {
				tvEmptyCard(c, p, mt.NoDevices)
			} else {
				for i, dev := range otherDevs {
					a.renderTVPairedDeviceRow(c, snap, p, t, mt, dev, i+1)
				}
			}

			if a.devicesErr != "" {
				mygoui.Text(c, a.devicesErr).
					FontSize(tvFontBody).
					TextColor(p.Danger).
					Wrap().
					Padding(4, 4, 0, 4)
			}
		})
	})

	a.renderTVRevokeConfirmOverlay(c, snap, p)
}

func (a *App) renderTVSelfDeviceCard(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
	selfName string,
) {
	editing := tvDraftVal(a, tvDevNameEditingKey) == "1"
	nameErr := tvDraftVal(a, tvDevNameErrKey)

	if !editing {
		onEdit := func() {
			a.settingsDraft.DeviceName = selfName
			tvSetDraftVal(a, tvDevNameEditingKey, "1")
			tvSetDraftVal(a, tvDevNameErrKey, "")
		}
		focused := a.tv.nav.Item(tvGroupContent, "tv-dev-self", 0, 0, onEdit)

		bg := p.Surface
		if focused {
			bg = p.SurfaceHover
		}
		platform := tvFormatPlatform(snap.Identity.Platform)
		if platform == "" {
			platform = "Android TV"
		}

		row := mygoui.ButtonBase(c.Key("tv-dev-self-btn")).
			FillWidth().
			MinHeight(68).
			Padding(14, 18).
			Gap(14).
			Radius(tvRadius).
			Background(bg).
			AlignItems(mygoui.Center).
			Cursor(mygoui.CursorPointer).
			Label(selfName).
			Children(func() {
				mygoui.Row(c).
					Size(42, 42).
					Radius(11).
					Background(p.AccentSoft).
					Border(1, p.AccentBorder).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Shrink(0).
					Children(func() {
						mygoui.Icon(c, tvIconTV).Size(22, 22).TextColor(p.Accent)
					})

				mygoui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					mygoui.Row(c).Gap(8).AlignItems(mygoui.Center).Children(func() {
						mygoui.Text(c, tvText(snap.Locale, "This TV", "本机设备")).
							FontSize(13).
							FontWeight(600).
							TextColor(p.Accent).
							NoWrap()
						mygoui.Text(c, "·").
							FontSize(13).
							TextColor(p.InkMuted).
							NoWrap()
						mygoui.Text(c, platform).
							FontSize(13).
							TextColor(p.InkSecondary).
							NoWrap()
					})
					mygoui.Text(c, selfName).
						FontSize(17).
						FontWeight(600).
						TextColor(p.Ink).
						SingleLine()
				})

				mygoui.Row(c).
					Height(36).
					Padding(0, 14).
					Gap(6).
					Radius(10).
					Background(p.SurfaceSubtle).
					Border(1, p.BorderStrong).
					AlignItems(mygoui.Center).
					Shrink(0).
					Children(func() {
						mygoui.Icon(c, mobileIconPencil).Size(14, 14).TextColor(p.InkSecondary)
						mygoui.Text(c, tvText(snap.Locale, "Rename", "修改名称")).
							FontSize(14).
							FontWeight(600).
							TextColor(p.Ink).
							NoWrap()
					})
			})

		tvFocusStyle(row, p, focused)
		tvBindFocusRow(row, focused, a.tv.nav.Moved(), onEdit)
		return
	}

	// Editing mode: anchor row 0 in tvNav and focus the TextInput for TV IME.
	a.tv.nav.Item(tvGroupContent, "tv-dev-self", 0, 0, nil)

	card := mygoui.Column(c.Key("tv-dev-self-edit")).
		FillWidth().
		Padding(16, 18).
		Gap(10).
		Radius(tvRadius).
		Background(p.Surface).
		Border(tvFocusRing, p.AccentSolid).
		Shadow(0, 8, 24, 6, p.AccentSoft)

	var nameIn, saveBtn, cancelBtn mygoui.Element
	card.Children(func() {
		mygoui.Text(c, tvText(snap.Locale, "Rename this TV", "修改电视名称")).
			FontSize(tvFontBody).
			FontWeight(600).
			TextColor(p.Ink)

		mygoui.Row(c).FillWidth().Gap(10).AlignItems(mygoui.Center).Children(func() {
			mygoui.Row(c).
				Grow(1).
				MinWidth(0).
				Radius(10).
				Background(p.InputFill).
				Border(1.5, p.AccentBorder).
				Padding(10, 14).
				AlignItems(mygoui.Center).
				Children(func() {
					nameIn = mygoui.TextInputBase(c.Key("tv-dev-name-input"), &a.settingsDraft.DeviceName).
						Placeholder(mt.DeviceNameHint).
						Label(t.DeviceName).
						FillWidth().
						FontSize(16).
						TextColor(p.Ink).
						Focus()
				})

			saveLabel := mt.Save
			saveBtn = mygoui.ButtonBase(c.Key("tv-dev-name-save")).
				Height(42).
				Padding(0, 18).
				Radius(10).
				Background(p.AccentSolid).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Cursor(mygoui.CursorPointer).
				Label(saveLabel).
				Children(func() {
					mygoui.Text(c, saveLabel).FontSize(15).FontWeight(600).TextColor(mygoui.Hex("#FFFFFF")).NoWrap()
				})

			cancelLabel := tvText(snap.Locale, "Cancel", "取消")
			cancelBtn = mygoui.ButtonBase(c.Key("tv-dev-name-cancel")).
				Height(42).
				Padding(0, 16).
				Radius(10).
				Background(p.SurfaceSubtle).
				Border(1, p.BorderStrong).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Cursor(mygoui.CursorPointer).
				Label(cancelLabel).
				Children(func() {
					mygoui.Text(c, cancelLabel).FontSize(15).FontWeight(600).TextColor(p.Ink).NoWrap()
				})
		})

		if nameErr != "" {
			mygoui.Text(c, nameErr).FontSize(13).TextColor(p.Danger).Wrap()
		}

		mygoui.Text(c, tvText(snap.Locale, "Press Enter to save · Back to cancel", "按确认键保存 · 按返回键取消")).
			FontSize(13).
			TextColor(p.InkMuted)
	})

	if cancelBtn.Clicked() {
		tvSetDraftVal(a, tvDevNameEditingKey, "")
		tvSetDraftVal(a, tvDevNameErrKey, "")
		return
	}
	if (nameIn.Submitted() || saveBtn.Clicked()) && !a.settingsSaving {
		trimmed := strings.TrimSpace(a.settingsDraft.DeviceName)
		if trimmed == "" {
			tvSetDraftVal(a, tvDevNameErrKey, tvText(snap.Locale, "Device name cannot be empty", "设备名称不能为空"))
			return
		}
		a.settingsDraft.DeviceName = trimmed
		cfg := snap.Config.Clone()
		cfg.DeviceName = trimmed
		a.applySettingsAsync(cfg, false)
		tvSetDraftVal(a, tvDevNameEditingKey, "")
		tvSetDraftVal(a, tvDevNameErrKey, "")
	}
}

func (a *App) renderTVPairedDeviceRow(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
	dev model.Device,
	rowIdx int,
) {
	devID := dev.DeviceID
	name := strings.TrimSpace(dev.Name)
	if name == "" {
		name = shortID(devID)
	}
	platform := tvFormatPlatform(dev.Platform)
	statusTxt, dotColor := mobileDeviceStatus(snap.Peers[devID], t, mt, p)
	lastSeenTxt := tvFormatLastSeen(snap.Locale, dev.LastSeenAt)

	onRevoke := func() {
		a.tv.confirmKey = tvConfirmRevokePref + devID
		a.tv.openedOverlay = true
	}
	focused := a.tv.nav.Item(tvGroupContent, "tv-dev-"+devID, rowIdx, 0, onRevoke)

	bg := p.Surface
	if focused {
		bg = p.SurfaceHover
	}

	row := mygoui.ButtonBase(c.Key("tv-dev-row-" + devID)).
		FillWidth().
		MinHeight(68).
		Padding(14, 18).
		Gap(14).
		Radius(tvRadius).
		Background(bg).
		AlignItems(mygoui.Center).
		Cursor(mygoui.CursorPointer).
		Label(name).
		Children(func() {
			mygoui.Row(c).
				Size(42, 42).
				Radius(11).
				Background(p.SurfaceSubtle).
				Border(1, p.Border).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Children(func() {
					mygoui.Icon(c, mobileDeviceIcon(dev.Platform)).Size(21, 21).TextColor(p.InkSecondary)
				})

			mygoui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				mygoui.Row(c).Gap(8).AlignItems(mygoui.Center).Children(func() {
					mygoui.Text(c, name).
						FontSize(16).
						FontWeight(600).
						TextColor(p.Ink).
						SingleLine().
						Shrink(1)

					if platform != "" {
						mygoui.Row(c).
							Padding(2, 8).
							Radius(6).
							Background(p.SurfaceSubtle).
							Border(1, p.Border).
							Shrink(0).
							Children(func() {
								mygoui.Text(c, platform).
									FontSize(12).
									TextColor(p.InkSecondary).
									NoWrap()
							})
					}
				})

				mygoui.Row(c).Gap(8).AlignItems(mygoui.Center).Children(func() {
					mygoui.Box(c).Size(8, 8).Radius(99).Background(dotColor).Shrink(0)
					mygoui.Text(c, statusTxt).
						FontSize(14).
						TextColor(p.InkSecondary).
						NoWrap()
					mygoui.Text(c, "·").
						FontSize(14).
						TextColor(p.InkMuted).
						NoWrap()
					mygoui.Text(c, lastSeenTxt).
						FontSize(14).
						TextColor(p.InkMuted).
						SingleLine()
				})
			})

			revokeLabel := tvText(snap.Locale, "Revoke", "移除")
			mygoui.Row(c).
				Height(36).
				Padding(0, 14).
				Gap(6).
				Radius(10).
				Background(p.DangerSoft).
				Border(1, p.DangerBorder).
				AlignItems(mygoui.Center).
				Shrink(0).
				Children(func() {
					mygoui.Icon(c, iconTrash).Size(14, 14).TextColor(p.Danger)
					mygoui.Text(c, revokeLabel).
						FontSize(14).
						FontWeight(600).
						TextColor(p.Danger).
						NoWrap()
				})
		})

	tvFocusStyle(row, p, focused)
	tvBindFocusRow(row, focused, a.tv.nav.Moved(), onRevoke)
}

func (a *App) renderTVRevokeConfirmOverlay(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	if !strings.HasPrefix(a.tv.confirmKey, tvConfirmRevokePref) {
		a.tv.openedOverlay = false
		return
	}

	targetID := strings.TrimPrefix(a.tv.confirmKey, tvConfirmRevokePref)
	targetName := shortID(targetID)
	for _, dev := range snap.Devices {
		if dev.DeviceID == targetID {
			if n := strings.TrimSpace(dev.Name); n != "" {
				targetName = n
			}
			break
		}
	}

	a.tv.openedOverlay = true

	cancelLabel := tvText(snap.Locale, "Cancel", "取消")
	revokeLabel := tvText(snap.Locale, "Revoke", "移除")

	onCancel := func() {
		a.tv.confirmKey = ""
		a.tv.openedOverlay = false
	}
	onConfirm := func() {
		a.tv.confirmKey = ""
		a.tv.openedOverlay = false
		a.revokeMobileDevice(targetID)
	}

	mygoui.Overlay(c, func() {
		mygoui.Box(c.Key("tv-revoke-overlay-backdrop")).
			Absolute().
			Top(0).Left(0).Right(0).Bottom(0).
			Background(p.BackdropStrong).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Children(func() {
				mygoui.Column(c.Key("tv-revoke-confirm-dialog")).
					Width(440).
					Padding(24, 26).
					Gap(16).
					Radius(18).
					Background(p.Surface).
					Border(1, p.BorderStrong).
					Shadow(0, 20, 48, 0, p.ShadowModal).
					Children(func() {
						mygoui.Text(c, tvText(snap.Locale,
							fmt.Sprintf("Revoke %s?", targetName),
							fmt.Sprintf("移除设备「%s」？", targetName),
						)).
							FontSize(20).
							Bold().
							TextColor(p.Ink).
							Wrap()

						mygoui.Text(c, tvText(snap.Locale,
							"This device will be disconnected and removed from your device group.",
							"移除后该设备将断开连接，并退出你的设备组。",
						)).
							FontSize(tvFontBody).
							TextColor(p.InkSecondary).
							Wrap()

						mygoui.Row(c).FillWidth().Gap(12).Justify(mygoui.End).Children(func() {
							cancelFocused := a.tv.nav.Item(tvGroupOverlay, "tv-confirm-cancel", 0, 0, onCancel)
							cancelBg := p.SurfaceSubtle
							if cancelFocused {
								cancelBg = p.SurfaceHover
							}
							cancelBtn := mygoui.ButtonBase(c.Key("tv-confirm-cancel-btn")).
								Height(44).
								Padding(0, 22).
								Radius(10).
								Background(cancelBg).
								Justify(mygoui.Center).
								AlignItems(mygoui.Center).
								Cursor(mygoui.CursorPointer).
								Label(cancelLabel).
								Children(func() {
									mygoui.Text(c, cancelLabel).
										FontSize(15).
										FontWeight(600).
										TextColor(p.Ink).
										NoWrap()
								})
							tvFocusStyle(cancelBtn, p, cancelFocused)
							if cancelBtn.Clicked() {
								onCancel()
							}

							revokeFocused := a.tv.nav.Item(tvGroupOverlay, "tv-confirm-revoke", 0, 1, onConfirm)
							revokeBg := p.DangerSolid
							if revokeFocused {
								revokeBg = p.DangerSolidHover
							}
							revokeBtn := mygoui.ButtonBase(c.Key("tv-confirm-revoke-btn")).
								Height(44).
								Padding(0, 22).
								Radius(10).
								Background(revokeBg).
								Justify(mygoui.Center).
								AlignItems(mygoui.Center).
								Cursor(mygoui.CursorPointer).
								Label(revokeLabel).
								Children(func() {
									mygoui.Text(c, revokeLabel).
										FontSize(15).
										FontWeight(600).
										TextColor(mygoui.Hex("#FFFFFF")).
										NoWrap()
								})
							tvFocusStyle(revokeBtn, p, revokeFocused)
							if revokeBtn.Clicked() {
								onConfirm()
							}
						})
					})
			})
	})
}

func tvSelfDeviceName(snap ViewSnapshot) string {
	name := strings.TrimSpace(snap.Config.DeviceName)
	if name == "" {
		name = strings.TrimSpace(snap.Identity.DeviceName)
	}
	if name == "" {
		name = shortID(snap.Identity.DeviceID)
	}
	return name
}

func tvFormatPlatform(platform string) string {
	pl := strings.ToLower(strings.TrimSpace(platform))
	switch pl {
	case "":
		return ""
	case "macos", "darwin":
		return "macOS"
	case "ios":
		return "iOS"
	case "android":
		return "Android"
	case "androidtv", "android_tv":
		return "Android TV"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	default:
		return platform
	}
}

func tvFormatLastSeen(loc Locale, unixMs int64) string {
	if unixMs <= 0 {
		return tvText(loc, "Last seen: —", "上次在线：—")
	}
	diff := time.Since(time.UnixMilli(unixMs))
	if diff < time.Minute {
		return tvText(loc, "Last seen: just now", "上次在线：刚刚")
	}
	if diff < time.Hour {
		mins := int(diff.Minutes())
		return tvText(loc,
			fmt.Sprintf("Last seen: %dm ago", mins),
			fmt.Sprintf("上次在线：%d 分钟前", mins),
		)
	}
	chip := FormatTimeChipLocale(loc, unixMs)
	if chip == "" {
		return tvText(loc, "Last seen: —", "上次在线：—")
	}
	return tvText(loc, "Last seen: "+chip, "上次在线："+chip)
}

// tvDevicesBack handles the remote's Back while the Devices section is shown. It
// returns true when it consumed Back by closing section-local state (an
// input being edited, a confirmation, a sub-view); false lets the shell go
// back to the Messages section.
func (a *App) tvDevicesBack() bool {
	if a.tv.confirmKey != "" {
		a.tv.confirmKey = ""
		a.tv.openedOverlay = false
		return true
	}
	if tvDraftVal(a, tvDevNameEditingKey) == "1" {
		tvSetDraftVal(a, tvDevNameEditingKey, "")
		tvSetDraftVal(a, tvDevNameErrKey, "")
		return true
	}
	return false
}
