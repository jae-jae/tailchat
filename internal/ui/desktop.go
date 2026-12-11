package ui

import (
	"context"
	"fmt"
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

const defaultGlobalHotkey = "CmdOrCtrl+Shift+T"

// Run boots the native MyGo desktop/mobile GUI backed by api.
// onReady, if non-nil, is invoked once the application and main window are initialized.
func Run(api model.AppAPI, onReady func()) error {
	rootCtx, cancelRoot := context.WithCancel(context.Background())
	state := NewState(api)
	app := NewApp(state)

	var (
		mu         sync.Mutex
		win        *mygo.Window
		allWins    []*mygo.Window
		nativeTabs *mygo.Tabs
		tray       *mygo.Tray
		quitting   bool
		closed     bool
	)

	showAndFocus := func() {
		mu.Lock()
		w := win
		mu.Unlock()
		if w == nil {
			return
		}
		w.Show()
		w.Focus()
		mygo.App.Focus()
	}

	toggleWindow := func() {
		mu.Lock()
		w := win
		mu.Unlock()
		if w == nil {
			return
		}
		if w.IsVisible() && w.IsFocused() {
			w.Hide()
			return
		}
		w.Show()
		w.Focus()
		mygo.App.Focus()
	}

	shutdownOnce := func() {
		mu.Lock()
		if closed {
			mu.Unlock()
			return
		}
		closed = true
		quitting = true
		t := tray
		mu.Unlock()

		mygo.GlobalShortcut.UnregisterAll()
		if t != nil {
			t.Destroy()
		}
		app.Close()
		state.Stop()
		cancelRoot()

		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := api.Close(closeCtx); err != nil {
			log.Printf("tailchat: graceful close warning: %v", err)
		}
	}

	mygo.App.SetName("TailChat")
	// Keep the app alive in the system tray when windows are hidden or closed.
	mygo.App.OnWindowAllClosed(func() {})

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		shutdownOnce()
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		shutdownOnce()
	})

	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			showAndFocus()
		}
	})

	mygo.App.WhenReady(func() {
		syncRuntimeLocale := func(extraTag string) {
			tags := append([]string(nil), mygo.App.PreferredLanguages()...)
			if extraTag != "" {
				tags = append([]string{extraTag}, tags...)
			}
			if appLoc := mygo.App.Locale(); appLoc != "" {
				tags = append(tags, appLoc)
			}
			SetRuntimeSystemLocale(tags...)
		}
		syncRuntimeLocale("")

		if runtime.GOOS == "darwin" && len(dockIconPNG) > 0 {
			if err := mygo.App.Dock.SetIcon(dockIconPNG); err != nil {
				log.Printf("tailchat: dock icon warning: %v", err)
			}
		}
		state.Start(rootCtx)

		initialPref := model.NormalizeTheme(state.Config().Theme)
		initialSysDark := mygo.Theme.IsDark()
		app.SetSystemDark(initialSysDark)
		initialSource := nativeThemeSource(initialPref)
		if initialSource != mygo.ThemeSystem {
			mygo.Theme.SetSource(initialSource)
		}
		initialDark := ResolveDarkMode(initialPref, initialSysDark)

		useSplitTitleBar := runtime.GOOS == "windows" || runtime.GOOS == "linux"
		titleBarHeight := 0
		if useSplitTitleBar {
			titleBarHeight = 32
		}
		app.SetSplitTitleBar(useSplitTitleBar)

		var (
			w             *mygo.Window
			badgeMu       sync.Mutex
			lastOnlineBdg string
		)

		syncOnlineBadge := func() {
			mu.Lock()
			tabs := nativeTabs
			isClosed := closed
			mu.Unlock()
			if tabs == nil || isClosed {
				return
			}
			n := state.Snapshot().OnlineCount
			badge := ""
			if n > 0 {
				badge = fmt.Sprintf("%d", n)
			}
			badgeMu.Lock()
			changed := badge != lastOnlineBdg
			if changed {
				lastOnlineBdg = badge
			}
			badgeMu.Unlock()
			if changed {
				mygo.RunOnMain(func() {
					mu.Lock()
					t := nativeTabs
					c := closed
					mu.Unlock()
					if t != nil && !c {
						t.SetBadge(mobileTabDevices, badge)
					}
				})
			}
		}

		invalidateAll := func() {
			mu.Lock()
			ws := append([]*mygo.Window(nil), allWins...)
			mu.Unlock()
			for _, winItem := range ws {
				if winItem != nil {
					winItem.Invalidate()
				}
			}
			syncOnlineBadge()
		}

		if runtime.GOOS == "ios" {
			app.SetNativeTabs(true)
			ms := mobileTR(state.Locale())
			bgHex := platformWindowBgHex(initialDark)
			wTransfer := mygo.NewWindow(mygo.WindowOptions{
				Title:           ms.TabTransfer,
				BackgroundColor: bgHex,
				Hidden:          true,
				Content:         mygoui.View(app.ViewForMobileTab(mobileTabTransfer)),
			})
			wDevices := mygo.NewWindow(mygo.WindowOptions{
				Title:           ms.TabDevices,
				BackgroundColor: bgHex,
				Hidden:          true,
				Content:         mygoui.View(app.ViewForMobileTab(mobileTabDevices)),
			})
			wSettings := mygo.NewWindow(mygo.WindowOptions{
				Title:           ms.TabSettings,
				BackgroundColor: bgHex,
				Hidden:          true,
				Content:         mygoui.View(app.ViewForMobileTab(mobileTabSettings)),
			})

			tabs, tabsErr := mygo.NewTabs(
				mygo.TabItem{Title: ms.TabTransfer, Symbol: "arrow.up.arrow.down", Window: wTransfer},
				mygo.TabItem{Title: ms.TabDevices, Symbol: "laptopcomputer.and.iphone", Window: wDevices},
				mygo.TabItem{Title: ms.TabSettings, Symbol: "gearshape", Window: wSettings},
			)
			if tabsErr != nil {
				log.Printf("tailchat: native iOS tabs unavailable, falling back to single window: %v", tabsErr)
				app.SetNativeTabs(false)
			} else {
				w = wTransfer
				mu.Lock()
				win = wTransfer
				allWins = []*mygo.Window{wTransfer, wDevices, wSettings}
				nativeTabs = tabs
				mu.Unlock()

				tabs.OnSelect(func(i int) {
					app.SetActiveMobileTab(i)
					invalidateAll()
					// Re-invalidate once after UIKit completes the tab view controller's layoutSubviews
					// pass so CAMetalLayer picks up non-zero drawHost bounds on first tab reveal.
					time.AfterFunc(60*time.Millisecond, invalidateAll)
				})
				app.SetInvalidateAll(invalidateAll)
				app.SetWindow(wTransfer)
				syncOnlineBadge()
				// Trigger a post-layout frame after UIKit finishes initial UITabBarController layout
				// so the first tab's CAMetalLayer fits the full window bounds.
				time.AfterFunc(80*time.Millisecond, invalidateAll)
				time.AfterFunc(300*time.Millisecond, invalidateAll)
			}
		}

		if w == nil {
			w = mygo.NewWindow(mygo.WindowOptions{
				Title:                "TailChat",
				Width:                540,
				Height:               740,
				MinWidth:             420,
				MinHeight:            540,
				TitleBarStyle:        mygo.TitleBarHiddenInset,
				TitleBarHeight:       titleBarHeight,
				HideWindowButtons:    runtime.GOOS == "linux",
				TrafficLightPosition: &mygo.Point{X: 16, Y: 22},
				BackgroundColor:      platformWindowBgHex(initialDark),
				StateKey:             "tailchat-zen-v1",
				Content:              mygoui.View(app.View),
			})
			mu.Lock()
			win = w
			allWins = []*mygo.Window{w}
			mu.Unlock()

			app.SetWindow(w)
			state.SetInvalidate(w.Invalidate)
		}

		applyWindowsBgAndStyle := func(dark bool) {
			mu.Lock()
			ws := append([]*mygo.Window(nil), allWins...)
			mu.Unlock()
			bgHex := platformWindowBgHex(dark)
			for _, winItem := range ws {
				if winItem == nil {
					continue
				}
				_ = winItem.SetBackgroundColor(bgHex)
				if dark {
					winItem.SetWindowButtonsTheme(mygo.ThemeDark)
				} else {
					winItem.SetWindowButtonsTheme(mygo.ThemeLight)
				}
			}
			if !isDesktopPlatform() {
				if dark {
					mygo.SystemBars.SetStyle(mygo.BarStyleLight)
				} else {
					mygo.SystemBars.SetStyle(mygo.BarStyleDark)
				}
			}
		}

		applyWindowAppearance := func(pref string, dark bool) {
			src := nativeThemeSource(pref)
			if mygo.Theme.Source() != src {
				mygo.Theme.SetSource(src)
			}
			applyWindowsBgAndStyle(dark)
		}
		applyWindowAppearance(initialPref, initialDark)

		app.SetOnAppearanceChanged(func(pref string, dark bool) {
			mygo.RunOnMain(func() {
				mu.Lock()
				isClosed := closed
				mu.Unlock()
				if isClosed {
					return
				}
				src := nativeThemeSource(pref)
				if mygo.Theme.Source() != src {
					mygo.Theme.SetSource(src)
				}
				if src == mygo.ThemeSystem {
					// Re-read real OS dark state after restoring ThemeSystem.
					mygo.RunOnMain(func() {
						sysDark := mygo.Theme.IsDark()
						app.SetSystemDark(sysDark)
						effDark := ResolveDarkMode(pref, sysDark)
						applyWindowsBgAndStyle(effDark)
					})
					return
				}
				applyWindowsBgAndStyle(dark)
			})
		})

		mygo.App.OnLocaleChanged(func(locale string) {
			syncRuntimeLocale(locale)
			mu.Lock()
			tabs := nativeTabs
			mu.Unlock()
			if tabs != nil {
				ms := mobileTR(state.Locale())
				tabs.SetTitle(mobileTabTransfer, ms.TabTransfer)
				tabs.SetTitle(mobileTabDevices, ms.TabDevices)
				tabs.SetTitle(mobileTabSettings, ms.TabSettings)
			}
			invalidateAll()
		})

		if runtime.GOOS == "linux" {
			wb := mygo.Theme.WindowButtons()
			log.Printf("tailchat: linux window buttons layout: start=%v end=%v", wb.Start, wb.End)
			app.SetCustomWindowButtons(wb)
			w.OnMaximize(w.Invalidate)
			w.OnUnmaximize(w.Invalidate)
		}

		mygo.Theme.OnUpdated(func() {
			if runtime.GOOS == "linux" {
				app.SetCustomWindowButtons(mygo.Theme.WindowButtons())
			}
			if mygo.Theme.Source() == mygo.ThemeSystem {
				sysDark := mygo.Theme.IsDark()
				app.SetSystemDark(sysDark)
				pref := model.NormalizeTheme(state.Config().Theme)
				if pref == model.ThemeAuto {
					applyWindowAppearance(pref, sysDark)
				}
			}
		})

		w.OnClose(func(e *mygo.CloseEvent) {
			mu.Lock()
			isQuitting := quitting
			mu.Unlock()
			if !isQuitting && state.Config().MinimizeToTray && isDesktopPlatform() {
				e.PreventDefault()
				w.Hide()
			}
		})

		var onQuickPair func()
		// Desktop-only integrations: system tray & global hotkey.
		if isDesktopPlatform() {
			onQuickPair = func() {
				showAndFocus()
				app.OpenPairingModal()
			}
			if t := setupSystemTray(state.Locale(), toggleWindow, onQuickPair); t != nil {
				mu.Lock()
				tray = t
				mu.Unlock()
			}

			hotkey := state.Config().GlobalHotkey
			if hotkey == "" {
				hotkey = defaultGlobalHotkey
			}
			if err := mygo.GlobalShortcut.Register(hotkey, showAndFocus); err != nil {
				log.Printf("tailchat: global shortcut %q unavailable: %v", hotkey, err)
			}
		}

		state.SetOnConfigChanged(func(cfg model.AppConfig) {
			loc := resolvedAppLocale(cfg.Language)
			themePref := model.NormalizeTheme(cfg.Theme)
			mygo.RunOnMain(func() {
				mu.Lock()
				curTray := tray
				isClosed := closed
				mu.Unlock()
				if isClosed {
					return
				}
				src := nativeThemeSource(themePref)
				if mygo.Theme.Source() != src {
					mygo.Theme.SetSource(src)
				}
				if src == mygo.ThemeSystem {
					sysDark := mygo.Theme.IsDark()
					app.SetSystemDark(sysDark)
				}
				effDark := ResolveDarkMode(themePref, app.SystemDark())
				applyWindowAppearance(themePref, effDark)
				if curTray != nil && onQuickPair != nil {
					curTray.SetMenu(buildTrayMenu(loc, toggleWindow, onQuickPair))
					curTray.SetToolTip(tr(loc).TrayTooltip)
				}
			})
		})

		// Local desktop notification when a remote message arrives while unfocused.
		state.SetOnRemoteMessage(func(msg model.Message) {
			if !mygo.NotificationsSupported() {
				return
			}
			t := tr(state.Locale())
			mygo.RunOnMain(func() {
				if w.IsVisible() && w.IsFocused() {
					return
				}
				title := "TailChat"
				if msg.AuthorName != "" {
					title = fmt.Sprintf("TailChat · %s", msg.AuthorName)
				}
				body := msg.TextBody
				if msg.Kind == model.MessageKindFile && msg.File != nil {
					body = fmt.Sprintf(t.NotifySharedFileF, msg.File.FileName, FormatBytes(msg.File.FileSize))
				}
				if body == "" {
					body = t.NotifyNewMessage
				}
				n := mygo.NewNotification(mygo.NotificationOptions{
					Title: title,
					Body:  body,
					Group: "tailchat-messages",
				})
				n.OnClick(showAndFocus)
				if err := n.Show(); err != nil {
					log.Printf("tailchat: notification failed: %v", err)
				}
			})
		})

		if isDesktopPlatform() {
			go func() {
				select {
				case <-time.After(3 * time.Second):
				case <-rootCtx.Done():
					return
				}
				state.CheckForUpdates(rootCtx, false)

				ticker := time.NewTicker(12 * time.Hour)
				defer ticker.Stop()
				for {
					select {
					case <-ticker.C:
						state.CheckForUpdates(rootCtx, false)
					case <-rootCtx.Done():
						return
					}
				}
			}()
		}

		if onReady != nil {
			onReady()
		}
	})

	err := mygo.App.Run()
	shutdownOnce()
	return err
}

func isDesktopPlatform() bool {
	return runtime.GOOS != "ios" && runtime.GOOS != "android"
}

func platformWindowBgHex(dark bool) string {
	if !isDesktopPlatform() {
		if dark {
			return "#06070A"
		}
		return "#F4F5F7"
	}
	return WindowBgHex(dark)
}

func buildTrayMenu(loc Locale, onToggle func(), onQuickPair func()) *mygo.Menu {
	t := tr(loc)
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			ID:    "toggle",
			Label: t.TrayShowHide,
			Click: func(*mygo.MenuItem, *mygo.Window) { onToggle() },
		},
		{
			ID:    "pair",
			Label: t.TrayQuickPair,
			Click: func(*mygo.MenuItem, *mygo.Window) { onQuickPair() },
		},
		mygo.Separator(),
		{
			ID:    "quit",
			Label: t.TrayQuit,
			Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() },
		},
	})
}

func setupSystemTray(loc Locale, onToggle func(), onQuickPair func()) *mygo.Tray {
	opts := mygo.TrayOptions{
		ID:             "tailchat-tray",
		Icon:           trayIconPNG(),
		IconIsTemplate: runtime.GOOS == "darwin",
		ToolTip:        tr(loc).TrayTooltip,
		Menu:           buildTrayMenu(loc, onToggle, onQuickPair),
	}
	t, err := mygo.NewTray(opts)
	if err != nil {
		log.Printf("tailchat: system tray unavailable: %v", err)
		return nil
	}
	return t
}

// trayIconPNG returns the embedded 32x32 Retina (@2x for 16pt) TailChat
// Option A chat-bubble tray icon. macOS uses the monochrome template asset
// so AppKit adapts automatically to light/dark menu bars; Windows and Linux
// use the full-color cobalt-blue variant.
func trayIconPNG() []byte {
	if runtime.GOOS == "darwin" {
		return trayIconTemplatePNG
	}
	return trayIconColorPNG
}

func nativeThemeSource(pref string) mygo.ThemeSource {
	switch model.NormalizeTheme(pref) {
	case model.ThemeLight:
		return mygo.ThemeLight
	case model.ThemeDark:
		return mygo.ThemeDark
	default:
		return mygo.ThemeSystem
	}
}

