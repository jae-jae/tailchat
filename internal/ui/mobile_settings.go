package ui

import (
	"context"
	"strings"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"tailchat/internal/model"
	"tailchat/internal/updater"
)

var (
	mobileIconThemeAuto = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 3v18"/><path d="M12 8l5-3"/><path d="M12 13l6-3.5"/><path d="M12 18l5-3"/></svg>`))
	mobileIconThemeSun  = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/></svg>`))
	mobileIconThemeMoon = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/></svg>`))
	mobileIconWifi      = mygoui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h.01"/><path d="M2 8.82a15 15 0 0 1 20 0"/><path d="M5 12.859a10 10 0 0 1 14 0"/><path d="M8.5 16.429a5 5 0 0 1 7 0"/></svg>`))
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

	topPad := top + 64
	bottomPad := bottom + 112
	if a.mobile.nativeTabs {
		topPad = top + 10
		bottomPad = bottom + 28
	}

	mygoui.Scroll(c.Key("mobile-settings-scroll")).Fill().Children(func() {
		mygoui.Column(c).
			FillWidth().
			Padding(topPad, 20+right, bottomPad, 20+left).
			Gap(20).
			Children(func() {
				// 1. TailChat Device & Identity Hero Card
				a.renderMobileSettingsHero(c, snap, p, mt)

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
					a.renderMobileDataSettingsCard(c, p, mt)
				})

				// 5. Minimalist Brand Footer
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

	mobile.ActionSheet(c, &a.mobile.clearSheetOpen, mobile.ActionSheetOptions{
		Title:   t.ClearConfirmTitle,
		Message: t.ClearConfirmBody,
		Cancel:  mt.Cancel,
	}, mobile.Action{
		Label:       mt.ConfirmClear,
		Destructive: true,
		OnTap: func() {
			a.dispatchAsync(func() {
				_ = a.state.ClearAllMessages(context.Background())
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

func (a *App) renderMobileSettingsHero(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, mt mobileStrings) {
	ver := strings.TrimSpace(snap.Update.CurrentVersion)
	if ver == "" {
		ver = updater.FallbackVersion
	}

	deviceName := strings.TrimSpace(snap.Identity.DeviceName)
	if deviceName == "" {
		deviceName = strings.TrimSpace(snap.Config.DeviceName)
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

	mygoui.Row(c.Key("mobile-settings-hero")).
		FillWidth().
		Padding(16, 16).
		Gap(14).
		Radius(22).
		Background(p.Surface).
		Border(1, p.Border).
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

func (a *App) renderMobileDataSettingsCard(c *mygoui.Context, p *zenPalette, mt mobileStrings) {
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
				Label(mt.ClearHistory).
				Children(func() {
					a.renderMobileSettingsIconBadge(c, iconTrash, p.DangerSoft, p.Danger)
					mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						mygoui.Text(c, mt.ClearHistory).
							FontSize(14.5).
							FontWeight(550).
							TextColor(p.Danger).
							SingleLine()
						mygoui.Text(c, mt.ClearHistorySub).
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
