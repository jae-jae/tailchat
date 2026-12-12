package ui

import (
	"context"
	"fmt"
	"strings"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"tailchat/internal/model"
	"tailchat/internal/updater"
)

const (
	tailchatHomepageURL = "https://tailchat.1team.top"
	tailchatIssuesURL   = "https://github.com/jae-jae/tailchat/issues"
)

var (
	mobileIconThemeAuto    = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 3v18"/><path d="M12 8l5-3"/><path d="M12 13l6-3.5"/><path d="M12 18l5-3"/></svg>`))
	mobileIconThemeSun     = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/></svg>`))
	mobileIconThemeMoon    = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/></svg>`))
	mobileIconWifi         = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h.01"/><path d="M2 8.82a15 15 0 0 1 20 0"/><path d="M5 12.859a10 10 0 0 1 14 0"/><path d="M8.5 16.429a5 5 0 0 1 7 0"/></svg>`))
	mobileIconPencil       = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/><path d="m15 5 4 4"/></svg>`))
	mobileIconGlobe        = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/></svg>`))
	mobileIconGitRepo      = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3 0 6-2 6-5.5.08-1.25-.27-2.48-1-3.5.28-1.15.28-2.35 0-3.5 0 0-1 0-3 1.5-2.64-.5-5.36-.5-8 0C6 2 5 2 5 2c-.3 1.15-.3 2.35 0 3.5A5.403 5.403 0 0 0 4 9c0 3.5 3 5.5 6 5.5-.39.49-.68 1.05-.85 1.65-.17.6-.22 1.23-.15 1.85v4"/><path d="M9 18c-4.51 2-5-2-7-2"/></svg>`))
	mobileIconBugFeedback    = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/><path d="M12 7v4"/><path d="M12 15h.01"/></svg>`))
	mobileIconExternalLink   = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/></svg>`))
	mobileIconDownloadUpdate = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" x2="12" y1="15" y2="3"/></svg>`))
)

type mobileSettingsSyncKey struct{ app *App }

type mobileSettingsSyncState struct {
	ready   bool
	lastCfg model.AppConfig
}

func (a *App) syncMobileSettingsDraft(c *mygoui.Context, snap ViewSnapshot) {
	st := mygoui.Local(c.Root(), mobileSettingsSyncKey{a}, func() mobileSettingsSyncState { return mobileSettingsSyncState{} })
	if !a.mobile.settingsDraftReady {
		a.settingsDraft = NewSettingsDraft(snap.Config)
		if strings.TrimSpace(a.settingsDraft.DeviceName) == "" {
			a.settingsDraft.DeviceName = strings.TrimSpace(snap.Identity.DeviceName)
		}
		a.mobile.settingsDraftReady = true
		a.settingsErr = ""
		st.ready = true
		st.lastCfg = snap.Config.Clone()
		return
	}
	if !st.ready {
		st.ready = true
		st.lastCfg = snap.Config.Clone()
		return
	}
	if a.settingsSaving {
		return
	}

	fresh := NewSettingsDraft(snap.Config)
	if strings.TrimSpace(snap.Config.DeviceName) != strings.TrimSpace(st.lastCfg.DeviceName) && !a.mobile.editingDeviceName {
		a.settingsDraft.DeviceName = fresh.DeviceName
	}
	if model.NormalizeTheme(snap.Config.Theme) != model.NormalizeTheme(st.lastCfg.Theme) {
		a.settingsDraft.ThemeIdx = fresh.ThemeIdx
	}
	if snap.Config.DirectListenDisabled != st.lastCfg.DirectListenDisabled {
		a.settingsDraft.DirectListenEnabled = fresh.DirectListenEnabled
	}
	if snap.Config.DERP != st.lastCfg.DERP {
		a.settingsDraft.DERPModeIdx = fresh.DERPModeIdx
		a.settingsDraft.CustomHost = fresh.CustomHost
		a.settingsDraft.DERPMapURL = fresh.DERPMapURL
		a.settingsDraft.RegionIDStr = fresh.RegionIDStr
		a.settingsDraft.CustomDERPPortStr = fresh.CustomDERPPortStr
		a.settingsDraft.CustomSTUNPortStr = fresh.CustomSTUNPortStr
		a.settingsDraft.CustomRegionName = fresh.CustomRegionName
	}
	st.lastCfg = snap.Config.Clone()
}

func (a *App) renderMobileSettingsTab(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	a.syncMobileSettingsDraft(c, snap)

	mt := mobileTR(snap.Locale)
	t := tr(snap.Locale)
	top, right, bottom, left := c.SafeArea()

	topPad := top + 62
	bottomPad := max(bottom, 16) + 28

	mygoui.Scroll(c.Key("mobile-settings-scroll")).Fill().Children(func() {
		mygoui.Column(c).
			FillWidth().
			Padding(topPad, 18+right, bottomPad, 18+left).
			Gap(20).
			Children(func() {
				// 1. TailChat Device & Identity Hero Card (with inline Device Name rename)
				a.renderMobileSettingsHero(c, snap, p, t, mt)

				// 2. Appearance (Tactile 3-Tile Selector — no manual language switcher; auto OS locale with EN fallback)
				mygoui.Column(c).FillWidth().Gap(8).Children(func() {
					a.renderMobileSettingsSectionLabel(c, p, mt.Appearance)
					a.renderMobileAppearancePicker(c, snap, p, t)
				})

				// 3. Network & Transfer
				mygoui.Column(c).FillWidth().Gap(8).Children(func() {
					a.renderMobileSettingsSectionLabel(c, p, mt.Network)
					a.renderMobileNetworkSettingsCard(c, snap, p, t, mt)
				})

				// 4. Data & Storage
				mygoui.Column(c).FillWidth().Gap(8).Children(func() {
					a.renderMobileSettingsSectionLabel(c, p, mt.DataSection)
					a.renderMobileDataSettingsCard(c, snap, p, mt)
				})

				// 4b. Android-only In-App Software Update (strictly hidden on iOS)
				if a.isAndroidUpdateUI() {
					mygoui.Column(c).FillWidth().Gap(8).Children(func() {
						a.renderMobileSettingsSectionLabel(c, p, mt.UpdateSection)
						a.renderMobileUpdateCard(c, snap, p, t, mt)
					})
				}

				// 5. About & Feedback (Project Homepage, GitHub Repo, GitHub Issues)
				mygoui.Column(c).FillWidth().Gap(8).Children(func() {
					a.renderMobileSettingsSectionLabel(c, p, mt.About)
					a.renderMobileAboutLinksCard(c, p, mt)
				})

				// 6. Minimalist Brand Footer
				mygoui.Row(c).
					FillWidth().
					Padding(4, 0, 8, 0).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Children(func() {
						mygoui.Text(c, mt.SettingsFooter).
							FontSize(11.5).
							TextColor(p.InkMuted).
							TextAlign(mygoui.Center)
					})
			})
	})

	chName := ChannelDisplayName(snap.ActiveChannel(), snap.Locale)
	mobile.ActionSheet(c, &a.mobile.clearSheetOpen, mobile.ActionSheetOptions{
		Title:   fmt.Sprintf(t.ClearChannelConfirmTitleF, chName),
		Message: fmt.Sprintf(t.ClearChannelConfirmBodyF, chName),
		Cancel:  mt.Cancel,
	}, mobile.Action{
		Label:       fmt.Sprintf(mt.ConfirmClearChannelF, chName),
		Destructive: true,
		OnTap: func() {
			a.dispatchAsync(func() {
				_ = a.state.ClearActiveChannel(context.Background())
			})
		},
	})
}

func (a *App) renderMobileSettingsSectionLabel(c *mygoui.Context, p *zenPalette, title string) {
	mygoui.Text(c, title).
		FontSize(12.5).
		FontWeight(600).
		TextColor(p.InkSecondary).
		Padding(0, 6, 0, 6)
}

func (a *App) renderMobileSettingsHero(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, t uiStrings, mt mobileStrings) {
	ver := strings.TrimSpace(snap.Update.CurrentVersion)
	if ver == "" {
		ver = updater.FallbackVersion
	}

	deviceName := strings.TrimSpace(snap.Config.DeviceName)
	if deviceName == "" {
		deviceName = strings.TrimSpace(snap.Identity.DeviceName)
	}
	if deviceName == "" {
		deviceName = shortID(snap.Identity.DeviceID)
	}

	dotColor := p.Offline
	statusColor := p.InkMuted
	statusText := mt.OnlineCount(snap.OnlineCount)
	if snap.OnlineCount > 0 {
		dotColor = p.Direct
		statusColor = p.DirectText
		if !snap.HasDirect && snap.HasDERP {
			dotColor = p.DERP
			statusColor = p.DERPText
		}
	}

	mygoui.Column(c.Key("mobile-settings-hero")).
		FillWidth().
		Radius(22).
		Background(p.Surface).
		Border(1, p.Border).
		Clip().
		Children(func() {
			mygoui.Row(c).
				FillWidth().
				Padding(16, 16).
				Gap(14).
				AlignItems(mygoui.Center).
				Children(func() {
					if iconSrc := a.appIcon(); iconSrc != nil {
						mygoui.Row(c).
							Size(52, 52).
							Radius(14).
							Border(1, p.Border).
							Clip().
							Shrink(0).
							Children(func() {
								mygoui.Image(c, iconSrc).Size(52, 52).Fit(mygoui.Cover)
							})
					}

					mygoui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
						mygoui.Row(c).Gap(8).AlignItems(mygoui.Center).Children(func() {
							mygoui.Text(c, "TailChat").
								FontSize(17).
								Bold().
								TextColor(p.Ink).
								NoWrap()
							mygoui.Row(c).
								Padding(2, 8).
								Radius(99).
								Background(p.SurfaceSubtle).
								Border(1, p.Border).
								AlignItems(mygoui.Center).
								Shrink(0).
								Children(func() {
									mygoui.Text(c, "v"+ver).
										FontSize(11).
										FontWeight(600).
										TextColor(p.InkSecondary).
										NoWrap()
								})
						})

						mygoui.Row(c).Gap(6).AlignItems(mygoui.Center).MinWidth(0).Children(func() {
							if deviceName != "" {
								mygoui.Text(c, deviceName).
									FontSize(13).
									TextColor(p.InkSecondary).
									SingleLine().
									Shrink(1)
								mygoui.Text(c, "·").
									FontSize(13).
									TextColor(p.InkMuted).
									NoWrap()
							}
							mygoui.Box(c).Size(7, 7).Radius(99).Background(dotColor).Shrink(0)
							mygoui.Text(c, statusText).
								FontSize(12.5).
								FontWeight(600).
								TextColor(statusColor).
								NoWrap()
						})
					})

					// Inline rename trigger button.
					editBtn := mygoui.ButtonBase(c.Key("mobile-btn-edit-device-name"))
					editBg := p.SurfaceSubtle
					editFg := p.InkSecondary
					if a.mobile.editingDeviceName {
						editBg = p.AccentSoft
						editFg = p.Accent
					} else if editBtn.Pressed() {
						editBg = p.InputFill
						editFg = p.Ink
					}
					editBtn.Size(34, 34).
						Radius(11).
						Background(editBg).
						Border(1, p.Border).
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Shrink(0).
						Cursor(mygoui.CursorPointer).
						Label(mt.EditDeviceName).
						Children(func() {
							mygoui.Icon(c, mobileIconPencil).Size(15, 15).TextColor(editFg)
						})
					if editBtn.Clicked() {
						a.mobile.editingDeviceName = !a.mobile.editingDeviceName
						if a.mobile.editingDeviceName {
							a.settingsDraft.DeviceName = deviceName
						}
					}
				})

			if a.mobile.editingDeviceName {
				mygoui.Box(c).Height(1).FillWidth().Background(p.Border)
				mygoui.Column(c).
					FillWidth().
					Padding(12, 16, 14, 16).
					Gap(8).
					Background(p.SurfaceSubtle).
					Children(func() {
						mygoui.Text(c, t.DeviceName).
							FontSize(12).
							FontWeight(600).
							TextColor(p.InkSecondary)

						var nameIn mygoui.Element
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
									nameIn = mygoui.TextInputBase(c.Key("mobile-set-device-name"), &a.settingsDraft.DeviceName).
										Placeholder(mt.DeviceNameHint).
										Label(t.DeviceName).
										FocusBind(&a.mobile.focusedField, "device-name").
										FillWidth().
										FontSize(14).
										TextColor(p.Ink)
								})

							canSave := strings.TrimSpace(a.settingsDraft.DeviceName) != "" && !a.settingsSaving
							saveBtn := mobileSaveBtn(c, "mobile-btn-save-device-name", mt.Save, !canSave)
							saveClicked = saveBtn.Clicked() && canSave
						})

						if (saveClicked || nameIn.Submitted()) && !a.settingsSaving {
							trimmed := strings.TrimSpace(a.settingsDraft.DeviceName)
							if trimmed != "" {
								a.settingsDraft.DeviceName = trimmed
								cfg := snap.Config.Clone()
								cfg.DeviceName = trimmed
								if !isDesktopPlatform() {
									cfg.Language = model.LanguageAuto
								}
								a.applySettingsAsync(cfg, false)
								a.mobile.editingDeviceName = false
							}
						}
					})
			}
		})
}

func (a *App) renderMobileAppearancePicker(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, t uiStrings) {
	options := [3]struct {
		idx   int
		key   string
		label string
		icon  *mygoui.SVG
	}{
		{0, "mobile-theme-auto", t.ThemeAuto, mobileIconThemeAuto},
		{1, "mobile-theme-light", t.ThemeLight, mobileIconThemeSun},
		{2, "mobile-theme-dark", t.ThemeDark, mobileIconThemeMoon},
	}

	mygoui.Row(c.Key("mobile-settings-appearance")).
		FillWidth().
		Padding(10).
		Gap(8).
		Radius(22).
		Background(p.Surface).
		Border(1, p.Border).
		Role(mygoui.RoleRadioGroup).
		Label(t.Appearance).
		Children(func() {
			for _, opt := range options {
				active := a.settingsDraft.ThemeIdx == opt.idx
				tile := mygoui.ButtonBase(c.Key(opt.key))
				bg := p.SurfaceSubtle
				borderColor := p.Border
				borderW := float32(1)
				fg := p.InkSecondary
				weight := 500
				if active {
					bg = p.AccentSoft
					borderColor = p.AccentBorder
					borderW = 1.5
					fg = p.Accent
					weight = 600
				} else if tile.Pressed() {
					bg = p.InputFill
					fg = p.Ink
				} else if tile.Hovered() {
					bg = p.SurfaceHover
				}

				tile.Grow(1).
					Basis(0).
					Height(68).
					Padding(10, 6).
					Gap(6).
					Radius(14).
					Background(bg).
					Border(borderW, borderColor).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Role(mygoui.RoleRadio).
					Label(opt.label).
					Checked(active).
					Children(func() {
						mygoui.Column(c).
							AlignItems(mygoui.Center).
							Justify(mygoui.Center).
							Gap(6).
							Children(func() {
								mygoui.Icon(c, opt.icon).Size(19, 19).TextColor(fg)
								mygoui.Text(c, opt.label).
									FontSize(12.5).
									FontWeight(weight).
									TextColor(fg).
									NoWrap()
							})
					})

				if tile.Clicked() && !active {
					a.settingsDraft.ThemeIdx = opt.idx
					cfg := snap.Config.Clone()
					cfg.Theme = a.settingsDraft.SelectedTheme()
					if !isDesktopPlatform() {
						cfg.Language = model.LanguageAuto
					}
					a.applySettingsAsync(cfg, false)
				}
			}
		})
}

func (a *App) renderMobileNetworkSettingsCard(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	mt mobileStrings,
) {
	derpSub := mt.CustomDERPSubOff
	if a.settingsDraft.DERPModeIdx == 1 && strings.TrimSpace(a.settingsDraft.CustomHost) != "" {
		derpSub = strings.TrimSpace(a.settingsDraft.CustomHost)
	} else if a.settingsDraft.DERPModeIdx == 2 && strings.TrimSpace(a.settingsDraft.DERPMapURL) != "" {
		derpSub = strings.TrimSpace(a.settingsDraft.DERPMapURL)
	}

	mygoui.Column(c.Key("mobile-settings-network")).
		FillWidth().
		Radius(22).
		Background(p.Surface).
		Border(1, p.Border).
		Clip().
		Dividers(1, p.Border).
		Children(func() {
			// Row 1: Prefer LAN Direct
			lanRow := mygoui.Row(c.Key("mobile-row-lan-direct"))
			var lanSw mygoui.Element
			lanRow.FillWidth().
				MinHeight(62).
				Padding(12, 16).
				Gap(12).
				AlignItems(mygoui.Center).
				Cursor(mygoui.CursorPointer).
				Children(func() {
					a.renderMobileSettingsIconBadge(c, mobileIconWifi, p.LANDirectSoft, p.LANDirect)
					mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						mygoui.Text(c, mt.AutoLANDirect).
							FontSize(14.5).
							FontWeight(550).
							TextColor(p.Ink).
							SingleLine()
						mygoui.Text(c, mt.AutoLANDirectSub).
							FontSize(12).
							TextColor(p.InkSecondary).
							SingleLine()
					})
					lanSw = mobile.Switch(c.Key("mobile-set-lan-direct"), &a.settingsDraft.DirectListenEnabled).
						Label(mt.AutoLANDirect)
				})
			if lanRow.Clicked() {
				a.settingsDraft.DirectListenEnabled = !a.settingsDraft.DirectListenEnabled
				cfg := snap.Config.Clone()
				cfg.DirectListenDisabled = !a.settingsDraft.DirectListenEnabled
				if !isDesktopPlatform() {
					cfg.Language = model.LanguageAuto
				}
				a.applySettingsAsync(cfg, false)
			} else if lanSw.Changed() {
				cfg := snap.Config.Clone()
				cfg.DirectListenDisabled = !a.settingsDraft.DirectListenEnabled
				if !isDesktopPlatform() {
					cfg.Language = model.LanguageAuto
				}
				a.applySettingsAsync(cfg, false)
			}

			// Row 2: Custom DERP Relay
			customDERP := a.settingsDraft.DERPModeIdx != 0
			mygoui.Column(c).FillWidth().Padding(12, 16).Gap(12).Children(func() {
				derpRow := mygoui.Row(c.Key("mobile-row-custom-derp"))
				var derpSw mygoui.Element
				derpRow.FillWidth().
					MinHeight(38).
					Gap(12).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Children(func() {
						a.renderMobileSettingsIconBadge(c, iconServer, p.DERPSoft, p.DERPText)
						mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							mygoui.Text(c, t.DERPServer).
								FontSize(14.5).
								FontWeight(550).
								TextColor(p.Ink).
								SingleLine()
							mygoui.Text(c, derpSub).
								FontSize(12).
								TextColor(p.InkSecondary).
								SingleLine()
						})
						derpSw = mobile.Switch(c.Key("mobile-set-custom-derp"), &customDERP).
							Label(t.DERPServer)
					})
				if derpRow.Clicked() {
					customDERP = !customDERP
					a.settingsErr = ""
					if customDERP {
						a.settingsDraft.DERPModeIdx = 2
					} else {
						a.settingsDraft.DERPModeIdx = 0
						cfg := snap.Config.Clone()
						cfg.DERP.Mode = model.DERPModeDefault
						if !isDesktopPlatform() {
							cfg.Language = model.LanguageAuto
						}
						a.applySettingsAsync(cfg, true)
					}
				} else if derpSw.Changed() {
					a.settingsErr = ""
					if customDERP {
						a.settingsDraft.DERPModeIdx = 2
					} else {
						a.settingsDraft.DERPModeIdx = 0
						cfg := snap.Config.Clone()
						cfg.DERP.Mode = model.DERPModeDefault
						if !isDesktopPlatform() {
							cfg.Language = model.LanguageAuto
						}
						a.applySettingsAsync(cfg, true)
					}
				}

				if a.settingsDraft.DERPModeIdx != 0 {
					var derpIn mygoui.Element
					var saveClicked bool
					mygoui.Row(c).FillWidth().Gap(8).AlignItems(mygoui.Center).Children(func() {
						inputPtr := &a.settingsDraft.DERPMapURL
						placeholder := "https://example.com/derpmap.json"
						inputLabel := "DERPMap URL"
						if a.settingsDraft.DERPModeIdx == 1 {
							inputPtr = &a.settingsDraft.CustomHost
							placeholder = "derp.example.com"
							inputLabel = t.CustomDERPHost
						}
						mygoui.Row(c).
							Grow(1).
							MinWidth(0).
							Radius(13).
							Background(p.InputFill).
							Border(1, p.BorderStrong).
							Padding(9, 12).
							AlignItems(mygoui.Center).
							Children(func() {
								derpIn = mygoui.TextInputBase(c.Key("mobile-set-derp-input"), inputPtr).
									Placeholder(placeholder).
									Label(inputLabel).
									FocusBind(&a.mobile.focusedField, "derp").
									FillWidth().
									FontSize(13.5).
									TextColor(p.Ink)
							})

						saveBtn := mobileSaveBtn(c, "mobile-btn-save-derp", mt.Save, a.settingsSaving)
						saveClicked = saveBtn.Clicked()
					})

					if (saveClicked || derpIn.Submitted()) && !a.settingsSaving {
						draftCfg, err := a.settingsDraft.ToConfig()
						if err != nil {
							a.settingsErr = err.Error()
						} else {
							cfg := snap.Config.Clone()
							cfg.DERP = draftCfg.DERP
							if !isDesktopPlatform() {
								cfg.Language = model.LanguageAuto
							}
							a.applySettingsAsync(cfg, true)
						}
					}

					if a.settingsErr != "" {
						mygoui.Text(c, a.settingsErr).FontSize(12).TextColor(p.Danger).Wrap().FillWidth()
					}
				}
			})
		})
}

func (a *App) renderMobileDataSettingsCard(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, mt mobileStrings) {
	chName := ChannelDisplayName(snap.ActiveChannel(), snap.Locale)
	clearTitle := fmt.Sprintf(mt.ClearChannelTitleF, chName)
	clearSub := fmt.Sprintf(mt.ClearChannelSubF, chName)

	mygoui.Column(c.Key("mobile-settings-storage")).
		FillWidth().
		Radius(22).
		Background(p.Surface).
		Border(1, p.Border).
		Clip().
		Children(func() {
			clearRow := mygoui.ButtonBase(c.Key("mobile-btn-clear-history"))
			rowBg := mygoui.RGBA(0, 0, 0, 0)
			if clearRow.Pressed() {
				rowBg = p.DangerSoftPress
			} else if clearRow.Hovered() {
				rowBg = p.DangerSoft
			}
			clearRow.FillWidth().
				MinHeight(62).
				Padding(12, 16).
				Gap(12).
				Background(rowBg).
				AlignItems(mygoui.Center).
				Cursor(mygoui.CursorPointer).
				Label(clearTitle).
				Children(func() {
					a.renderMobileSettingsIconBadge(c, iconTrash, p.DangerSoft, p.Danger)
					mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						mygoui.Text(c, clearTitle).
							FontSize(14.5).
							FontWeight(550).
							TextColor(p.Danger).
							SingleLine()
						mygoui.Text(c, clearSub).
							FontSize(12).
							TextColor(p.InkMuted).
							SingleLine()
					})
				})
			if clearRow.Clicked() {
				a.mobile.clearSheetOpen = true
			}
		})
}

func (a *App) renderMobileUpdateCard(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, t uiStrings, mt mobileStrings) {
	up := snap.Update
	curVer := strings.TrimSpace(up.CurrentVersion)
	if curVer == "" {
		curVer = updater.FallbackVersion
	}

	subtitle := "v" + curVer
	subColor := p.InkMuted
	switch {
	case up.Installing:
		pct := int(up.Progress() * 100)
		if up.ProgressTotal > 0 {
			subtitle = fmt.Sprintf(t.InstallingUpdatePctF, pct)
		} else {
			subtitle = t.InstallingUpdate
		}
		subColor = p.Accent
	case up.NeedsInstallPermission:
		subtitle = mt.UpdatePermHint
		subColor = p.Accent
	case up.Checking:
		subtitle = t.CheckingUpdates
		subColor = p.Accent
	case up.Available && up.LatestVersion != "":
		subtitle = fmt.Sprintf(mt.UpdateBannerAvailF, up.LatestVersion)
		subColor = p.Accent
	case up.LastError != "":
		subtitle = up.LastError
		subColor = p.Danger
	case up.UpToDate:
		subtitle = "v" + curVer + " · " + t.UpToDate
		subColor = p.DirectText
	}

	mygoui.Column(c.Key("mobile-settings-update")).
		FillWidth().
		Radius(22).
		Background(p.Surface).
		Border(1, p.Border).
		Padding(14, 16).
		Gap(10).
		Children(func() {
			mygoui.Row(c).
				FillWidth().
				Gap(12).
				AlignItems(mygoui.Center).
				Children(func() {
					a.renderMobileSettingsIconBadge(c, mobileIconDownloadUpdate, p.AccentSoft, p.Accent)
					mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						mygoui.Text(c, mt.UpdateTitle).
							FontSize(14.5).
							FontWeight(550).
							TextColor(p.Ink).
							SingleLine()
						mygoui.Text(c, subtitle).
							FontSize(12).
							TextColor(subColor).
							Wrap()
					})

					btnLabel := mt.UpdateCheckBtn
					primary := false
					disabled := up.Checking || up.Installing
					if up.Installing {
						btnLabel = fmt.Sprintf("%d%%", int(up.Progress()*100))
						primary = true
					} else if up.Available {
						if up.CanAutoInstall {
							btnLabel = mt.UpdateInstallBtn
						} else {
							btnLabel = mt.UpdateDownloadBtn
						}
						primary = true
					}

					btn := mygoui.ButtonBase(c.Key("mobile-btn-update-action"))
					btnBg := p.InputFill
					btnFg := p.Ink
					if primary {
						btnBg = p.Accent
						btnFg = mygoui.Hex("#FFFFFF")
					}
					if disabled {
						btnBg = p.TimeChipBg
						btnFg = p.InkMuted
					} else if btn.Pressed() {
						if primary {
							btnBg = p.AccentHover
						} else {
							btnBg = p.SurfaceHover
						}
					}
					btn.Height(34).
						Padding(0, 14).
						Radius(17).
						Background(btnBg).
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Shrink(0).
						Label(btnLabel).
						Children(func() {
							mygoui.Text(c, btnLabel).
								FontSize(12.5).
								FontWeight(600).
								TextColor(btnFg).
								NoWrap()
						})
					if !disabled {
						btn.Cursor(mygoui.CursorPointer)
						if btn.Clicked() {
							if up.Available {
								if up.CanAutoInstall {
									a.state.InstallUpdate(context.Background())
								} else if u := strings.TrimSpace(up.ReleaseURL); u != "" && a.openExternalURL != nil {
									_ = a.openExternalURL(u)
								}
							} else {
								a.state.CheckForUpdates(context.Background(), true)
							}
						}
					}
				})

			if up.Installing {
				mygoui.Box(c.Key("mobile-update-progress-track")).
					FillWidth().
					Height(4).
					Radius(2).
					Background(p.TimeChipBg).
					Clip().
					Children(func() {
						pct := float32(up.Progress() * 100)
						if pct < 4 {
							pct = 4
						}
						mygoui.Box(c).
							WidthPercent(pct).
							FillHeight().
							Radius(2).
							Background(p.Accent)
					})
			}
		})
}

func (a *App) renderMobileAboutLinksCard(c *mygoui.Context, p *zenPalette, mt mobileStrings) {
	links := [3]struct {
		key      string
		title    string
		subtitle string
		url      string
		icon     *mygoui.SVG
		badgeBg  mygoui.Color
		badgeFg  mygoui.Color
	}{
		{
			key:      "mobile-link-homepage",
			title:    mt.ProjectHomepage,
			subtitle: "tailchat.1team.top",
			url:      tailchatHomepageURL,
			icon:     mobileIconGlobe,
			badgeBg:  p.AccentSoft,
			badgeFg:  p.Accent,
		},
		{
			key:      "mobile-link-github",
			title:    mt.GitHubRepo,
			subtitle: "github.com/jae-jae/tailchat",
			url:      tailchatGitHubURL,
			icon:     mobileIconGitRepo,
			badgeBg:  p.TimeChipBg,
			badgeFg:  p.Ink,
		},
		{
			key:      "mobile-link-issues",
			title:    mt.IssueFeedback,
			subtitle: "github.com/jae-jae/tailchat/issues",
			url:      tailchatIssuesURL,
			icon:     mobileIconBugFeedback,
			badgeBg:  p.DERPSoft,
			badgeFg:  p.DERPText,
		},
	}

	mygoui.Column(c.Key("mobile-settings-links")).
		FillWidth().
		Radius(22).
		Background(p.Surface).
		Border(1, p.Border).
		Clip().
		Dividers(1, p.Border).
		Children(func() {
			for _, item := range links {
				row := mygoui.ButtonBase(c.Key(item.key))
				rowBg := mygoui.RGBA(0, 0, 0, 0)
				if row.Pressed() {
					rowBg = p.InputFill
				} else if row.Hovered() {
					rowBg = p.SurfaceHover
				}
				row.FillWidth().
					MinHeight(60).
					Padding(12, 16).
					Gap(12).
					Background(rowBg).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(item.title).
					Children(func() {
						a.renderMobileSettingsIconBadge(c, item.icon, item.badgeBg, item.badgeFg)
						mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							mygoui.Text(c, item.title).
								FontSize(14.5).
								FontWeight(550).
								TextColor(p.Ink).
								SingleLine()
							mygoui.Text(c, item.subtitle).
								FontSize(12).
								TextColor(p.InkSecondary).
								SingleLine()
						})
						mygoui.Icon(c, mobileIconExternalLink).Size(15, 15).TextColor(p.InkMuted).Shrink(0)
					})
				if row.Clicked() {
					a.openURLWithFallback(item.url)
				}
			}
		})
}

func (a *App) openURLWithFallback(rawURL string) {
	if a.openExternalURL == nil {
		return
	}
	if err := a.openExternalURL(rawURL); err != nil {
		a.state.SetToast(err.Error(), true)
	}
}

func (a *App) renderMobileSettingsIconBadge(c *mygoui.Context, svg *mygoui.SVG, bg, fg mygoui.Color) {
	mygoui.Row(c).
		Size(34, 34).
		Radius(10).
		Background(bg).
		Justify(mygoui.Center).
		AlignItems(mygoui.Center).
		Shrink(0).
		Children(func() {
			mygoui.Icon(c, svg).Size(17, 17).TextColor(fg)
		})
}
