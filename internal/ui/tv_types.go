package ui

// Android TV ("10-foot") UI — shared contract.
//
// The TV UI is Scheme A: a left navigation rail + a chronological timeline,
// driven entirely by the D-pad through tvNav (tv_focus.go). It renders from
// the same ViewSnapshot / State as the phone UI; only presentation differs.
//
// Layout units are dp. A 1080p (and 4K) Android TV reports 960x540 dp, so
// every size here targets a 960x540 canvas. Keep the overscan safe area
// (tvSafeX / tvSafeY) clear of anything essential.
//
// File ownership (do not edit another track's file):
//   tv_types.go, tv_focus.go           coordinator (frozen contract)
//   tv_shell.go, tv_timeline.go,
//   tv_viewer.go                       track tv-main
//   tv_pair.go, tv_devices.go,
//   tv_channels.go, tv_settings.go     track tv-pages

import (
	"context"
	"log"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/plugins/mobilebridge"
)

// MobileStyleAndroidTV renders the D-pad driven 10-foot TV UI.
const MobileStyleAndroidTV MobileStyle = MobileStyleAndroidFrosted + 1

// tvSection is a destination of the TV navigation rail.
type tvSection int

const (
	tvSectionMessages tvSection = iota
	tvSectionChannels
	tvSectionDevices
	tvSectionPair
	tvSectionSettings
	tvSectionCount
)

// TV layout metrics (dp, 960x540 canvas).
const (
	tvSafeX     float32 = 48 // overscan safe area, left/right
	tvSafeY     float32 = 27 // overscan safe area, top/bottom
	tvRailW     float32 = 176
	tvHintBarH  float32 = 30
	tvRadius    float32 = 12
	tvFontTitle float32 = 22
	tvFontBody  float32 = 15 // never go below 12 for anything a viewer must read
	tvFontMeta  float32 = 12
	tvRowGap    float32 = 10
	tvFocusRing float32 = 3
	tvFocusLift float32 = 1.04
)

// tvState is all TV-only UI state. It lives on App as a.tv.
type tvState struct {
	nav     tvNav
	section tvSection

	// Timeline (tv-main).
	composerText    string
	composerEditing bool   // the text input has MyGo focus and the IME is up
	actionMsgID     string // message whose action row is open ("" = none)

	// Fullscreen viewer overlay (tv-main).
	viewerOpen bool
	viewerMsgs []string // message IDs of the image/video items in the viewer
	viewerIdx  int

	// Pages (tv-pages).
	pairCodeInput    string
	pairInputEditing bool
	confirmKey       string // a pending destructive confirmation (e.g. "revoke:<deviceID>")
	settingsDraft    map[string]string

	// openedOverlay is true while any TV overlay (viewer, confirm dialog,
	// action sheet) is open; the shell uses it for Back handling.
	openedOverlay bool
}

// tvDetect* hold the result of asking Android whether this is a TV.
type tvDetection struct {
	started atomic.Bool
	done    atomic.Bool
	isTV    atomic.Bool
}

// tvDetectGOOS and tvBlankWait are seams for tests.
var (
	tvDetectGOOS = runtime.GOOS
	tvBlankWait  = 2 * time.Second
	// tvDetectTimeout bounds the whole native question.
	tvDetectTimeout = 30 * time.Second
)

// tvForcedByEnv lets desktop builds preview the TV UI: TAILCHAT_TV=1.
var tvForcedByEnv = os.Getenv("TAILCHAT_TV") == "1"

// isTVMode reports whether App.View renders the TV UI.
func (a *App) isTVMode() bool { return a.resolvedMobileStyle() == MobileStyleAndroidTV }

// tvDetectedStyle reports the auto-detected style on Android before the
// phone fallback: AndroidTV when the device is a TV.
func (a *App) tvDetected() bool {
	return tvForcedByEnv || a.tvDetect.isTV.Load()
}

// ensureTVDetection asks the native side once, on Android, whether the device
// is a TV. For at most tvBlankWait, tvDetectionPending is true and the view
// renders only a blank background so the phone UI does not flash on a TV.
// The native bridge can be slow on low-end TV boxes and emulators (>2s seen),
// so the question keeps running (up to tvDetectTimeout) after the blank wait
// ends: a late "TV" answer still switches the UI to the TV layout.
func (a *App) ensureTVDetection() {
	if tvDetectGOOS != "android" || a.mobile.styleOverride != MobileStyleAuto {
		a.tvDetect.done.Store(true)
		return
	}
	if !a.tvDetect.started.CompareAndSwap(false, true) {
		return
	}
	detect := a.detectTV
	if detect == nil {
		detect = mobilebridge.IsTV
	}
	blank := time.AfterFunc(tvBlankWait, func() {
		if a.tvDetect.done.CompareAndSwap(false, true) {
			a.invalidate()
		}
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), tvDetectTimeout)
		defer cancel()
		start := time.Now()
		tv, err := detect(ctx)
		log.Printf("tailchat: tv detection tv=%v err=%v after %s", tv, err, time.Since(start).Round(time.Millisecond))
		blank.Stop()
		a.tvDetect.isTV.Store(err == nil && tv)
		a.tvDetect.done.Store(true)
		a.invalidate()
	}()
}

func (a *App) tvDetectionPending() bool { return !a.tvDetect.done.Load() }

// tvText picks the zh-CN or English copy for the current locale. Each TV file
// keeps its own strings with this instead of editing i18n.go.
func tvText(loc Locale, en, zh string) string {
	if loc == LocaleZH {
		return zh
	}
	return en
}

// tvFocusStyle applies the shared TV focus treatment to a focusable element:
// a bright ring, a slight lift and a soft accent glow. Unfocused elements get
// a hairline border so their size does not jump when focus arrives.
func tvFocusStyle(e mygoui.Element, p *zenPalette, focused bool) mygoui.Element {
	if !focused {
		return e.Border(1, p.Border)
	}
	ring := p.Ink
	if !p.Dark {
		ring = p.AccentSolid
	}
	return e.Border(tvFocusRing, ring).
		Scale(tvFocusLift, tvFocusLift).
		Shadow(0, 8, 24, 6, p.AccentSoft)
}
