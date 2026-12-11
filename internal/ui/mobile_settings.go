package ui

import (
	"context"
	"strings"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"tailchat/internal/model"
	"tailchat/internal/updater"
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
	if model.NormalizeLanguage(snap.Config.Language) != model.NormalizeLanguage(st.lastCfg.Language) {
		a.settingsDraft.LanguageIdx = fresh.LanguageIdx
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

	mygoui.Scroll(c.Key("mobile-settings-scroll")).Fill().Children(func() {
		mygoui.Column(c).
			FillWidth().
			Padding(top+64, 20+right, bottom+112, 20+left).
			Gap(22).
			Children(func() {
				// 1. Appearance & Language
				mygoui.Column(c).FillWidth().Gap(8).Children(func() {
					mygoui.Text(c, mt.Appearance).
						FontSize(13).
						FontWeight(600).
						TextColor(p.InkSecondary).
						Padding(0, 4, 0, 4)

					mygoui.Column(c.Key("mobile-settings-appearance")).
						FillWidth().
						Radius(20).
						Background(p.Surface).
						Border(1, p.Border).
						Clip().
						Dividers(1, p.Border).
						Children(func() {
							// Theme segmented pill (System / Light / Dark) — saves immediately.
							mygoui.Column(c).FillWidth().Padding(14, 16).Gap(10).Children(func() {
								mygoui.Text(c, t.Appearance).FontSize(15).FontWeight(500).TextColor(p.Ink)
								themeSeg := mygoui.Segmented(c.Key("mobile-set-theme"), &a.settingsDraft.ThemeIdx,
									t.ThemeAuto,
									t.ThemeLight,
									t.ThemeDark,
								).Label(t.Appearance).FillEqually()
								if themeSeg.Changed() {
									cfg := snap.Config.Clone()
									cfg.Theme = a.settingsDraft.SelectedTheme()
									a.applySettingsAsync(cfg, false)
								}
							})

							// Language segmented pill (Auto / 中文 / EN) — saves immediately.
							mygoui.Column(c).FillWidth().Padding(14, 16).Gap(10).Children(func() {
								mygoui.Text(c, t.Language).FontSize(15).FontWeight(500).TextColor(p.Ink)
								langChoice := mobileLangPillIndex(a.settingsDraft.LanguageIdx)
								langSeg := mygoui.Segmented(c.Key("mobile-set-language"), &langChoice,
									t.LanguageAuto,
									t.LanguageChinese,
									t.LanguageEnglish,
								).Label(t.Language).FillEqually()
								if langSeg.Changed() {
									a.settingsDraft.LanguageIdx = draftLangIndexFromPill(langChoice)
									cfg := snap.Config.Clone()
									cfg.Language = a.settingsDraft.SelectedLanguage()
									a.applySettingsAsync(cfg, false)
								}
							})
						})
				})

				// 2. Network & Direct Transfer
				mygoui.Column(c).FillWidth().Gap(8).Children(func() {
					mygoui.Text(c, mt.Network).
						FontSize(13).
						FontWeight(600).
						TextColor(p.InkSecondary).
						Padding(0, 4, 0, 4)

					mygoui.Column(c.Key("mobile-settings-network")).
						FillWidth().
						Radius(20).
						Background(p.Surface).
						Border(1, p.Border).
						Clip().
						Dividers(1, p.Border).
						Children(func() {
							// Auto LAN Direct toggle — saves immediately on change.
							lanRow := mygoui.Row(c.Key("mobile-row-lan-direct"))
							var lanSw mygoui.Element
							lanRow.FillWidth().
								MinHeight(54).
								Padding(10, 16).
								Gap(12).
								AlignItems(mygoui.Center).
								Cursor(mygoui.CursorPointer).
								Children(func() {
									mygoui.Text(c, mt.AutoLANDirect).
										FontSize(15).
										FontWeight(500).
										TextColor(p.Ink).
										Grow(1)
									lanSw = mobile.Switch(c.Key("mobile-set-lan-direct"), &a.settingsDraft.DirectListenEnabled).
										Label(mt.AutoLANDirect)
								})
							if lanRow.Clicked() {
								a.settingsDraft.DirectListenEnabled = !a.settingsDraft.DirectListenEnabled
								cfg := snap.Config.Clone()
								cfg.DirectListenDisabled = !a.settingsDraft.DirectListenEnabled
								a.applySettingsAsync(cfg, false)
							} else if lanSw.Changed() {
								cfg := snap.Config.Clone()
								cfg.DirectListenDisabled = !a.settingsDraft.DirectListenEnabled
								a.applySettingsAsync(cfg, false)
							}

							// Optional Custom DERP toggle + DERP URL input + Save button.
							customDERP := a.settingsDraft.DERPModeIdx != 0
							mygoui.Column(c).FillWidth().Padding(10, 16, 12, 16).Gap(10).Children(func() {
								derpRow := mygoui.Row(c.Key("mobile-row-custom-derp"))
								var derpSw mygoui.Element
								derpRow.FillWidth().
									MinHeight(36).
									Gap(12).
									AlignItems(mygoui.Center).
									Cursor(mygoui.CursorPointer).
									Children(func() {
										mygoui.Text(c, t.DERPServer).
											FontSize(15).
											FontWeight(500).
											TextColor(p.Ink).
											Grow(1)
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
											Radius(12).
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
											a.applySettingsAsync(cfg, true)
										}
									}

									if a.settingsErr != "" {
										mygoui.Text(c, a.settingsErr).FontSize(12).TextColor(p.Danger).Wrap().FillWidth()
									}
								}
							})
						})
				})

				// 3. Storage & History
				mygoui.Column(c.Key("mobile-settings-storage")).
					FillWidth().
					Radius(20).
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
							MinHeight(54).
							Padding(12, 16).
							Background(rowBg).
							AlignItems(mygoui.Center).
							Cursor(mygoui.CursorPointer).
							Label(mt.ClearHistory).
							Children(func() {
								mygoui.Text(c, mt.ClearHistory).
									FontSize(15).
									FontWeight(500).
									TextColor(p.Danger).
									Grow(1)
							})
						if clearRow.Clicked() {
							a.mobile.clearSheetOpen = true
						}
					})

				// 4. About
				ver := strings.TrimSpace(snap.Update.CurrentVersion)
				if ver == "" {
					ver = updater.FallbackVersion
				}
				mygoui.Column(c).FillWidth().Gap(8).Children(func() {
					mygoui.Text(c, mt.About).
						FontSize(13).
						FontWeight(600).
						TextColor(p.InkSecondary).
						Padding(0, 4, 0, 4)

					mygoui.Row(c.Key("mobile-settings-about")).
						FillWidth().
						Padding(14, 16).
						Gap(14).
						Radius(20).
						Background(p.Surface).
						Border(1, p.Border).
						AlignItems(mygoui.Center).
						Children(func() {
							if iconSrc := a.appIcon(); iconSrc != nil {
								mygoui.Row(c).
									Size(48, 48).
									Radius(12).
									Clip().
									Shrink(0).
									Children(func() {
										mygoui.Image(c, iconSrc).Size(48, 48).Fit(mygoui.Cover)
									})
							}

							mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								mygoui.Text(c, "TailChat").FontSize(16).Bold().TextColor(p.Ink)
								mygoui.Text(c, "v"+ver).FontSize(13).TextColor(p.InkSecondary)
							})
						})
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

func mobileLangPillIndex(draftIdx int) int {
	switch draftIdx {
	case 2: // model.LanguageChinese
		return 1
	case 1: // model.LanguageEnglish
		return 2
	default:
		return 0
	}
}

func draftLangIndexFromPill(pillIdx int) int {
	switch pillIdx {
	case 1:
		return 2 // model.LanguageChinese
	case 2:
		return 1 // model.LanguageEnglish
	default:
		return 0 // model.LanguageAuto
	}
}
