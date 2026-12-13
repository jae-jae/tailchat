package ui

import (
	"context"
	"fmt"
	"strings"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
	"tailchat/internal/updater"
)

// OWNER: track tv-pages.

var tvAutoDownloadPresetsMB = []int64{0, 10, 20, 50, 100}

// renderTVSettings renders the Settings section into the content area right of the
// rail (tvGroupContent items; confirm dialogs use tvGroupOverlay).
func (a *App) renderTVSettings(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	a.syncMobileSettingsDraft(c, snap)

	t := tr(snap.Locale)
	mt := mobileTR(snap.Locale)

	curVer := strings.TrimSpace(snap.Update.CurrentVersion)
	if curVer == "" {
		curVer = updater.FallbackVersion
	}

	title := tvText(snap.Locale, "Settings", "设置")
	subtitle := "TailChat v" + curVer

	tvPageRoot(c, "tv-settings-root", title, subtitle, p, func() {
		tvScrollList(c, "tv-settings-scroll", func() {
			rowIdx := 0

			// 1. Theme (System / Light / Dark)
			themeIcon := mobileIconThemeAuto
			themeLabel := t.ThemeAuto
			curTheme := model.NormalizeTheme(snap.Config.Theme)
			switch curTheme {
			case model.ThemeLight:
				themeIcon = mobileIconThemeSun
				themeLabel = t.ThemeLight
			case model.ThemeDark:
				themeIcon = mobileIconThemeMoon
				themeLabel = t.ThemeDark
			}
			a.renderTVSettingRow(c, p, "tv-set-theme", rowIdx, themeIcon, p.AccentSoft, p.Accent,
				tvText(snap.Locale, "Theme", "主题"),
				tvText(snap.Locale, "Press OK to switch appearance", "按确认键切换浅色 / 深色 / 跟随系统"),
				themeLabel, p.Ink, false, func() {
					cfg := snap.Config.Clone()
					cfg.Theme = tvNextTheme(curTheme)
					a.settingsDraft = NewSettingsDraft(cfg)
					a.applySettingsAsync(cfg, false)
				})
			rowIdx++

			// 2. Language (Auto / English / Chinese)
			curLang := model.NormalizeLanguage(snap.Config.Language)
			langLabel := t.LanguageAuto
			switch curLang {
			case model.LanguageEnglish:
				langLabel = t.LanguageEnglish
			case model.LanguageChinese:
				langLabel = t.LanguageChinese
			}
			a.renderTVSettingRow(c, p, "tv-set-language", rowIdx, iconGlobe, p.AccentSoft, p.Accent,
				tvText(snap.Locale, "Language", "语言"),
				tvText(snap.Locale, "Press OK to cycle display language", "按确认键切换界面语言"),
				langLabel, p.Ink, false, func() {
					cfg := snap.Config.Clone()
					cfg.Language = tvNextLanguage(curLang)
					a.settingsDraft = NewSettingsDraft(cfg)
					a.applySettingsAsync(cfg, false)
				})
			rowIdx++

			// 3. LAN Direct (on / off)
			lanEnabled := !snap.Config.DirectListenDisabled
			lanVal := tvText(snap.Locale, "Off", "已关闭")
			lanValColor := p.InkMuted
			if lanEnabled {
				lanVal = tvText(snap.Locale, "On", "已开启")
				lanValColor = p.DirectText
			}
			a.renderTVSettingRow(c, p, "tv-set-lan", rowIdx, mobileIconWifi, p.LANDirectSoft, p.LANDirect,
				mt.AutoLANDirect,
				mt.AutoLANDirectSub,
				lanVal, lanValColor, false, func() {
					cfg := snap.Config.Clone()
					cfg.DirectListenDisabled = !cfg.DirectListenDisabled
					a.settingsDraft = NewSettingsDraft(cfg)
					a.applySettingsAsync(cfg, false)
				})
			rowIdx++

			// 4. Auto-download threshold (cycle presets)
			curMB := snap.Config.AutoDownloadMaxBytes / (1024 * 1024)
			autoDLVal := fmt.Sprintf("%d MB", curMB)
			if curMB <= 0 {
				autoDLVal = tvText(snap.Locale, "Thumbnails only", "仅缩略图 (0 MB)")
			}
			a.renderTVSettingRow(c, p, "tv-set-autodl", rowIdx, iconDownload, p.SurfaceSubtle, p.InkSecondary,
				t.AutoDownloadMB,
				tvText(snap.Locale, "Press OK to cycle size limit", "按确认键切换自动下载文件大小上限"),
				autoDLVal, p.Ink, false, func() {
					cfg := snap.Config.Clone()
					nextMB := tvNextAutoDownloadMB(curMB)
					cfg.AutoDownloadMaxBytes = nextMB * 1024 * 1024
					a.settingsDraft = NewSettingsDraft(cfg)
					a.applySettingsAsync(cfg, false)
				})
			rowIdx++

			// 5. Download directory (read-only display; no file picker on TV)
			dlDir := strings.TrimSpace(snap.Config.DownloadDir)
			if dlDir == "" {
				dlDir = tvText(snap.Locale, "App default storage", "应用默认存储目录")
			}
			a.renderTVSettingRow(c, p, "tv-set-dldir", rowIdx, iconFolderOpen, p.SurfaceSubtle, p.InkSecondary,
				t.DownloadDirLabel,
				dlDir,
				tvText(snap.Locale, "Read-only", "只读"), p.InkMuted, false, nil)
			rowIdx++

			// 6. Check for Updates / Install Update (Android APK updater)
			if a.isAndroidUpdateUI() {
				up := snap.Update
				upSub, upSubColor := tvUpdateSubtitle(up, curVer, t, mt, p)
				upAction := mt.UpdateCheckBtn
				upDisabled := up.Checking || up.Installing
				if up.Installing {
					upAction = fmt.Sprintf("%d%%", int(up.Progress()*100))
				} else if up.Available {
					if up.CanAutoInstall {
						upAction = mt.UpdateInstallBtn
					} else {
						upAction = mt.UpdateDownloadBtn
					}
				}
				var onUpdate func()
				if !upDisabled {
					onUpdate = func() {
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
				a.renderTVSettingRow(c, p, "tv-set-update", rowIdx, mobileIconDownloadUpdate, p.AccentSoft, p.Accent,
					mt.UpdateTitle,
					upSub,
					upAction, upSubColor, upDisabled, onUpdate)
				rowIdx++
			}

			// 7. About
			a.renderTVSettingRow(c, p, "tv-set-about", rowIdx, iconInfo, p.SurfaceSubtle, p.InkSecondary,
				tvText(snap.Locale, "About TailChat", "关于 TailChat"),
				mt.SettingsFooter,
				"v"+curVer, p.InkSecondary, false, nil)

			if a.settingsErr != "" {
				mygoui.Text(c, a.settingsErr).
					FontSize(tvFontBody).
					TextColor(p.Danger).
					Wrap().
					Padding(4, 4, 0, 4)
			}
		})
	})
}

func (a *App) renderTVSettingRow(
	c *mygoui.Context,
	p *zenPalette,
	key string,
	rowIdx int,
	icon *mygoui.SVG,
	badgeBg, badgeFg mygoui.Color,
	title, subtitle, value string,
	valueColor mygoui.Color,
	disabled bool,
	onSelect func(),
) {
	focused := a.tv.nav.Item(tvGroupContent, key, rowIdx, 0, onSelect)
	bg := p.Surface
	if focused {
		bg = p.SurfaceHover
	}

	row := mygoui.ButtonBase(c.Key(key + "-btn")).
		FillWidth().
		MinHeight(62).
		Padding(12, 18).
		Gap(14).
		Radius(tvRadius).
		Background(bg).
		AlignItems(mygoui.Center).
		Disabled(disabled).
		Label(title + " " + value)
	if !disabled && onSelect != nil {
		row.Cursor(mygoui.CursorPointer)
	}
	row.Children(func() {
		mygoui.Row(c).
			Size(38, 38).
			Radius(10).
			Background(badgeBg).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Children(func() {
				mygoui.Icon(c, icon).Size(19, 19).TextColor(badgeFg)
			})

		mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			mygoui.Text(c, title).
				FontSize(16).
				FontWeight(600).
				TextColor(p.Ink).
				SingleLine()
			if subtitle != "" {
				mygoui.Text(c, subtitle).
					FontSize(13).
					TextColor(p.InkSecondary).
					SingleLine()
			}
		})

		mygoui.Row(c).
			Padding(6, 12).
			Radius(99).
			Background(p.SurfaceSubtle).
			Border(1, p.Border).
			Shrink(0).
			Children(func() {
				mygoui.Text(c, value).
					FontSize(14).
					FontWeight(600).
					TextColor(valueColor).
					NoWrap()
			})
	})

	tvFocusStyle(row, p, focused)
	tvBindFocusRow(row, focused, a.tv.nav.Moved(), onSelect)
}

func tvUpdateSubtitle(up updater.Status, curVer string, t uiStrings, mt mobileStrings, p *zenPalette) (string, mygoui.Color) {
	switch {
	case up.Installing:
		if up.ProgressTotal > 0 {
			return fmt.Sprintf(t.InstallingUpdatePctF, int(up.Progress()*100)), p.Accent
		}
		return t.InstallingUpdate, p.Accent
	case up.NeedsInstallPermission:
		return mt.UpdatePermHint, p.Accent
	case up.Checking:
		return t.CheckingUpdates, p.Accent
	case up.Available && up.LatestVersion != "":
		return fmt.Sprintf(mt.UpdateBannerAvailF, up.LatestVersion), p.Accent
	case up.LastError != "":
		return up.LastError, p.Danger
	case up.UpToDate:
		return "v" + curVer + " · " + t.UpToDate, p.DirectText
	default:
		return "v" + curVer, p.InkSecondary
	}
}

func tvNextTheme(cur string) string {
	switch model.NormalizeTheme(cur) {
	case model.ThemeAuto:
		return model.ThemeLight
	case model.ThemeLight:
		return model.ThemeDark
	default:
		return model.ThemeAuto
	}
}

func tvNextLanguage(cur string) string {
	switch model.NormalizeLanguage(cur) {
	case model.LanguageAuto:
		return model.LanguageEnglish
	case model.LanguageEnglish:
		return model.LanguageChinese
	default:
		return model.LanguageAuto
	}
}

func tvNextAutoDownloadMB(curMB int64) int64 {
	for i, preset := range tvAutoDownloadPresetsMB {
		if curMB < preset {
			return preset
		}
		if curMB == preset {
			return tvAutoDownloadPresetsMB[(i+1)%len(tvAutoDownloadPresetsMB)]
		}
	}
	return tvAutoDownloadPresetsMB[0]
}

// tvSettingsBack handles the remote's Back while the Settings section is shown. It
// returns true when it consumed Back by closing section-local state (an
// input being edited, a confirmation, a sub-view); false lets the shell go
// back to the Messages section.
func (a *App) tvSettingsBack() bool { return false }
