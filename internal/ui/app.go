package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
	"tailchat/plugins/mobilebridge"
)

const timeChipGapMs = 10 * 60 * 1000 // 10 minutes between timeline time separator pills

// App renders the Scheme C · Zen Popover TailChat native GPU interface using mygo/ui.
type App struct {
	state         *State
	win           *mygo.Window
	invalidateAll func()

	// Main view interactive fields (accessed on UI thread).
	composer           string
	composerRef        mygoui.Handle
	searchOpen         bool
	focusSearchPending bool
	searchInput        string
	searchRef          mygoui.Handle
	concealedCopy      bool

	// Lightweight Devices popover state (Option A · Inline Accordion).
	devicesPopoverOpen      bool
	suppressStatusPillClick bool
	devicesErr              string
	expandedDeviceID   string
	deviceDirectInput  string
	deviceDirectErr    string
	deviceDirectSaving bool

	// Dedicated 2-tab QR-first Pairing modal state.
	pairOpen        bool
	pairTab         int // 0 = 扫码配对, 1 = 输入配对码加入
	pairCode        string
	pairToken       *model.PairingToken
	pairQRCode      string
	pairQRBitmap    *mygoui.Bitmap
	pairCopiedUntil time.Time
	joinCodeInput   string
	pairErr         string
	joining               bool
	pairLoading           bool
	pairGenSeq            uint64
	pairCodeGroupRev      uint64
	lastPairingSuccessSeq uint64
	pairSuccessPeer       *model.PairingSuccessInfo

	// Settings & About modal + Clear History confirmation state.
	settingsOpen       bool
	settingsTab        int // Desktop: 0=General, 1=Transfer, 2=Network, 3=AI, 4=About
	settingsDraft      SettingsDraft
	settingsErr        string
	settingsSaving     bool
	aiPortInput        string
	aiPortInit         bool
	aiPortErr          string
	aiBusy             bool
	clearConfirmOpen   bool
	pendingDirMu       sync.Mutex
	pendingDownloadDir *string

	// Scheme D1 · Collapsible channel sidebar & channel popover/modal state.
	sidebarInit               bool
	sidebarExpanded           bool
	sidebarManualCollapsed    bool
	lastViewportNarrow        bool
	channelMembersOpen        bool
	channelMembersErr         string
	channelMembersBusy        bool
	devicesPopoverFromSidebar bool

	createChannelOpen    bool
	createChannelName    string
	createChannelMembers map[string]bool
	createChannelErr     string
	createChannelSaving  bool

	channelSettingsOpen     bool
	channelSettingsID       string
	channelRenameInput      string
	channelSettingsErr      string
	channelSettingsSaving   bool
	channelDeleteConfirming bool

	pairTargetChannelID string

	// Pending results from background UI operations (applied safely on UI thread).
	asyncMu                     sync.Mutex
	pendingJoinDone             bool
	pendingJoinErr              string
	pendingJoinConflict         *model.PairingGroupConflictError
	pendingDevicesErr           *string
	pendingPeerDirectDone       bool
	pendingPeerDirectDev        string
	pendingPeerDirectErr        string
	pendingSettingsDone         bool
	pendingSettingsErr          string
	pendingSettingsClose        bool
	pendingAIDone               bool
	pendingAIErr                string
	pendingAIPortSync           string
	pendingPair                 *pairGenResult
	pendingCreateChannelDone    bool
	pendingCreateChannelErr     string
	pendingCreateChannelID      string
	pendingChannelSettingsDone  bool
	pendingChannelSettingsErr   string
	pendingChannelSettingsClose bool
	pendingChannelMembersDone   bool
	pendingChannelMembersErr    string

	// Lazily decoded embedded TailChat app icon for About tab.
	appIconOnce sync.Once
	appIconSrc  mygoui.ImageSource

	// Media preview cache, inline audio player, lightbox, and update modal state.
	media           *MediaCache
	audio           *AudioController
	lightboxOpen    bool
	lightboxMsgID   string
	lightboxFile    model.FileBlob
	updateModalOpen bool

	// Custom header window controls & split titlebar mode (used on Windows/Linux).
	windowButtonsMu sync.RWMutex
	windowButtons   mygo.WindowButtons
	splitTitleBar   bool

	// Light/dark appearance state (systemDark updated by desktop host; live preview while Settings is open).
	appearanceMu        sync.RWMutex
	systemDark          bool
	lastThemePref       string
	lastThemeDark       bool
	hasAppliedTheme     bool
	onAppearanceChanged func(pref string, dark bool)

	pairConflict                *model.PairingGroupConflictError
	// Mobile-exclusive layout & interactive state (iOS Liquid Glass / Android Frosted).
	mobile mobileState

	// Android TV 10-foot UI state (tv_types.go) and TV detection.
	tv       tvState
	tvDetect tvDetection
	detectTV func(ctx context.Context) (bool, error)

	// Platform integration hooks (overridable in headless tests).
	runAsync           func(fn func())
	scanQRCode         func(ctx context.Context) (string, error)
	winMinimize        func()
	winToggleMaximize  func()
	winIsMaximized     func() bool
	winClose           func()
	openFileDialog         func() ([]string, error)
	takePhotoDialog        func(context.Context) ([]string, error)
	pickPhotoLibraryDialog func(context.Context) ([]string, error)
	chooseDirDialog        func(defaultDir string) (string, error)
	readClipboardImage func() []byte
	readClipboardFiles func() ([]string, error)
	readClipboardText  func() string
	writeClipboardText func(text string, concealed bool) error
	openLocalPath      func(path string) error
	showInFolder       func(path string) error
	openExternalURL    func(url string) error
	// installAPK launches Android's package installer for a local APK; nil
	// off Android, where APKs open like any other file.
	installAPK func(ctx context.Context, apkPath string) (needsPermission bool, err error)
	// pendingAPKInstalls holds blob hashes of APKs the user chose to
	// download; each launches the installer once when its download is done.
	pendingAPKInstalls map[string]bool
}

// NewApp constructs a TailChat UI controller bound to state.
func NewApp(state *State) *App {
	a := &App{
		state:    state,
		media:    NewMediaCache(nil),
		audio:    NewAudioController(nil),
		runAsync:               func(fn func()) { go fn() },
		scanQRCode:             mobilebridge.ScanQRCode,
		takePhotoDialog:        mobilebridge.TakePhoto,
		pickPhotoLibraryDialog: mobilebridge.PickPhotoLibrary,
	}
	a.openFileDialog = func() ([]string, error) {
		return mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   a.win,
			Title:    tr(a.state.Locale()).SelectFilesTitle,
			Multiple: true,
		})
	}
	a.chooseDirDialog = func(defaultDir string) (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            a.win,
			Title:             tr(a.state.Locale()).ChooseDirTitle,
			DefaultPath:       strings.TrimSpace(defaultDir),
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil {
			return "", err
		}
		if len(paths) == 0 {
			return "", nil
		}
		return paths[0], nil
	}
	a.readClipboardImage = func() []byte {
		return mygo.Clipboard.ReadImage()
	}
	a.readClipboardFiles = func() ([]string, error) {
		return mygo.Clipboard.ReadFiles()
	}
	a.readClipboardText = func() string {
		return mygo.Clipboard.ReadText()
	}
	a.writeClipboardText = func(text string, concealed bool) error {
		if concealed {
			return mygo.Clipboard.Write(transfer.TextData(text), mygo.ClipboardOptions{Concealed: true})
		}
		mygo.Clipboard.WriteText(text)
		return nil
	}
	a.openLocalPath = func(path string) error {
		return mygo.Shell.OpenPath(path)
	}
	a.showInFolder = func(path string) error {
		if strings.TrimSpace(path) == "" {
			return fmt.Errorf("empty file path")
		}
		if _, err := os.Stat(path); err != nil {
			return err
		}
		mygo.Shell.ShowItemInFolder(path)
		return nil
	}
	a.openExternalURL = func(url string) error {
		return mygo.Shell.OpenExternal(url)
	}
	if apkInstallGOOS == "android" {
		a.installAPK = mobilebridge.InstallAPK
	}
	return a
}

// SetWindow attaches the host desktop window to this App.
func (a *App) SetWindow(w *mygo.Window) {
	a.win = w
	if w != nil {
		inv := w.Invalidate
		if a.invalidateAll != nil {
			inv = a.invalidateAll
		}
		a.media.SetInvalidate(inv)
		a.audio.SetInvalidate(inv)
		a.winMinimize = w.Minimize
		a.winToggleMaximize = w.ToggleMaximize
		a.winIsMaximized = w.IsMaximized
		a.winClose = w.Close
	}
}

// SetInvalidateAll configures a multi-window invalidation callback (used when iOS hosts each
// mobile tab in its own native UIKit window via mygo.NewTabs).
func (a *App) SetInvalidateAll(fn func()) {
	a.invalidateAll = fn
	if fn != nil {
		if a.state != nil {
			a.state.SetInvalidate(fn)
		}
		if a.media != nil {
			a.media.SetInvalidate(fn)
		}
		if a.audio != nil {
			a.audio.SetInvalidate(fn)
		}
	}
}

// SetCustomWindowButtons configures custom header window control buttons (used on Linux).
func (a *App) SetCustomWindowButtons(wb mygo.WindowButtons) {
	a.windowButtonsMu.Lock()
	a.windowButtons = mygo.WindowButtons{
		Start: append([]string(nil), wb.Start...),
		End:   append([]string(nil), wb.End...),
	}
	a.windowButtonsMu.Unlock()
	a.invalidate()
}

func (a *App) customWindowButtons() mygo.WindowButtons {
	a.windowButtonsMu.RLock()
	wb := a.windowButtons
	a.windowButtonsMu.RUnlock()
	return wb
}

// SetSplitTitleBar toggles the two-tier header layout (32px dedicated window bar + 48px app toolbar)
// used on Windows and Linux so window controls never misalign with or crowd the application toolbar.
func (a *App) SetSplitTitleBar(enabled bool) {
	a.windowButtonsMu.Lock()
	changed := a.splitTitleBar != enabled
	a.splitTitleBar = enabled
	a.windowButtonsMu.Unlock()
	if changed {
		a.invalidate()
	}
}

func (a *App) isSplitTitleBar() bool {
	a.windowButtonsMu.RLock()
	v := a.splitTitleBar
	a.windowButtonsMu.RUnlock()
	return v
}

// SetSystemDark updates the OS dark mode flag used when theme preference is "auto".
func (a *App) SetSystemDark(dark bool) {
	a.appearanceMu.Lock()
	changed := a.systemDark != dark
	a.systemDark = dark
	a.appearanceMu.Unlock()
	if changed {
		a.invalidate()
	}
}

// SystemDark reports the last observed OS dark mode state.
func (a *App) SystemDark() bool {
	a.appearanceMu.RLock()
	dark := a.systemDark
	a.appearanceMu.RUnlock()
	return dark
}

// SetOnAppearanceChanged registers a callback invoked whenever effective theme preference or dark state changes.
func (a *App) SetOnAppearanceChanged(fn func(pref string, dark bool)) {
	a.appearanceMu.Lock()
	a.onAppearanceChanged = fn
	a.appearanceMu.Unlock()
}

func (a *App) effectiveTheme(snap ViewSnapshot) (pref string, dark bool) {
	pref = model.NormalizeTheme(snap.Config.Theme)
	if a.settingsOpen {
		pref = a.settingsDraft.SelectedTheme()
	}
	return pref, ResolveDarkMode(pref, a.SystemDark())
}

// Close stops active inline media playback and releases cached GPU/decoder resources.
func (a *App) Close() {
	if a.audio != nil {
		a.audio.Stop()
	}
	if a.media != nil {
		a.media.Close()
	}
}

type pairGenResult struct {
	seq       uint64
	code      string
	tok       *model.PairingToken
	bmp       *mygoui.Bitmap
	errText   string
	showToast bool
}

func (a *App) invalidate() {
	if a.invalidateAll != nil {
		a.invalidateAll()
		return
	}
	if a.win != nil {
		a.win.Invalidate()
		return
	}
	if a.state != nil {
		a.state.notifyInvalidate()
	}
}

// drainPendingAsync applies results staged by background goroutines onto UI-thread fields.
func (a *App) drainPendingAsync() {
	a.drainMobileAsync()
	a.asyncMu.Lock()
	joinDone := a.pendingJoinDone
	joinErr := a.pendingJoinErr
	joinConflict := a.pendingJoinConflict
	if joinDone {
		a.pendingJoinDone = false
		a.pendingJoinErr = ""
		a.pendingJoinConflict = nil
	}
	devErr := a.pendingDevicesErr
	a.pendingDevicesErr = nil
	peerDirectDone := a.pendingPeerDirectDone
	peerDirectDev := a.pendingPeerDirectDev
	peerDirectErr := a.pendingPeerDirectErr
	if peerDirectDone {
		a.pendingPeerDirectDone = false
		a.pendingPeerDirectDev = ""
		a.pendingPeerDirectErr = ""
	}
	settingsDone := a.pendingSettingsDone
	settingsErr := a.pendingSettingsErr
	settingsClose := a.pendingSettingsClose
	if settingsDone {
		a.pendingSettingsDone = false
		a.pendingSettingsErr = ""
		a.pendingSettingsClose = false
	}
	aiDone := a.pendingAIDone
	aiErr := a.pendingAIErr
	aiPortSync := a.pendingAIPortSync
	if aiDone {
		a.pendingAIDone = false
		a.pendingAIErr = ""
		a.pendingAIPortSync = ""
	}
	pairRes := a.pendingPair
	a.pendingPair = nil
	createChDone := a.pendingCreateChannelDone
	createChErr := a.pendingCreateChannelErr
	if createChDone {
		a.pendingCreateChannelDone = false
		a.pendingCreateChannelErr = ""
		a.pendingCreateChannelID = ""
	}
	chSetDone := a.pendingChannelSettingsDone
	chSetErr := a.pendingChannelSettingsErr
	chSetClose := a.pendingChannelSettingsClose
	if chSetDone {
		a.pendingChannelSettingsDone = false
		a.pendingChannelSettingsErr = ""
		a.pendingChannelSettingsClose = false
	}
	chMemDone := a.pendingChannelMembersDone
	chMemErr := a.pendingChannelMembersErr
	if chMemDone {
		a.pendingChannelMembersDone = false
		a.pendingChannelMembersErr = ""
	}
	a.asyncMu.Unlock()

	if joinDone {
		a.joining = false
		if joinConflict != nil {
			a.pairConflict = joinConflict
			a.mobile.pairConflictSheetOpen = true
			a.pairErr = ""
		} else if joinErr != "" {
			a.pairErr = joinErr
		} else {
			a.pairErr = ""
			a.pairConflict = nil
			a.mobile.pairConflictSheetOpen = false
			a.joinCodeInput = ""
			a.pairOpen = false
		}
	}

	if devErr != nil {
		a.devicesErr = *devErr
	}

	if peerDirectDone {
		a.deviceDirectSaving = false
		if peerDirectErr != "" {
			a.deviceDirectErr = peerDirectErr
		} else {
			a.deviceDirectErr = ""
			if a.expandedDeviceID == peerDirectDev {
				a.expandedDeviceID = ""
				a.deviceDirectInput = ""
			}
			if a.mobile.deviceAddrSheetOpen && a.mobile.deviceSheetID == peerDirectDev {
				a.mobile.deviceAddrSheetOpen = false
				a.deviceDirectInput = ""
			}
		}
	}

	if settingsDone {
		a.settingsSaving = false
		if settingsErr != "" {
			a.settingsErr = settingsErr
		} else {
			a.settingsErr = ""
			if settingsClose {
				a.settingsOpen = false
			}
		}
	}

	if aiDone {
		a.aiBusy = false
		a.aiPortErr = aiErr
		if aiPortSync != "" {
			a.aiPortInput = aiPortSync
		}
	}

	if pairRes != nil && pairRes.seq == a.pairGenSeq {
		a.pairLoading = false
		if pairRes.errText != "" {
			a.pairErr = pairRes.errText
			a.pairQRCode = ""
			a.pairQRBitmap = nil
		} else {
			a.pairErr = ""
			a.pairCode = pairRes.code
			a.pairToken = pairRes.tok
			a.pairQRCode = pairRes.code
			a.pairQRBitmap = pairRes.bmp
			a.pairCopiedUntil = time.Time{}
			a.pairSuccessPeer = nil
			if a.state != nil {
				a.pairCodeGroupRev = a.state.Snapshot().PairingGroupRev
			}
			if pairRes.showToast {
				a.state.SetToast(tr(a.state.Locale()).RefreshedQRToast, false)
			}
		}
	}

	if createChDone {
		a.createChannelSaving = false
		if createChErr != "" {
			a.createChannelErr = createChErr
		} else {
			a.createChannelErr = ""
			a.createChannelName = ""
			a.createChannelOpen = false
		}
	}

	if chSetDone {
		a.channelSettingsSaving = false
		if chSetErr != "" {
			a.channelSettingsErr = chSetErr
		} else {
			a.channelSettingsErr = ""
			a.channelDeleteConfirming = false
			if chSetClose {
				a.channelSettingsOpen = false
			}
		}
	}

	if chMemDone {
		a.channelMembersBusy = false
		a.channelMembersErr = chMemErr
	}
}

// OpenPairingModal opens the dedicated 2-tab QR-first Pairing modal (also usable from tray menu and Devices popover).
func (a *App) OpenPairingModal() {
	a.openPairingFlow(0)
}

func (a *App) openPairingFlow(tab int) {
	a.openChannelPairingFlow(model.DefaultChannelID, tab)
}

func (a *App) openChannelPairingFlow(channelID string, tab int) {
	targetChID := model.NormalizeChannelID(channelID)
	if model.NormalizeChannelID(a.pairTargetChannelID) != targetChID {
		a.clearPairingCode()
	}
	a.pairTargetChannelID = targetChID
	a.pairSuccessPeer = nil
	a.pairErr = ""
	a.devicesErr = ""
	a.devicesPopoverOpen = false
	a.channelMembersOpen = false
	a.settingsOpen = false
	a.clearConfirmOpen = false
	a.createChannelOpen = false
	a.channelSettingsOpen = false
	a.pairTab = tab
	a.pairOpen = true
	if tab == 0 {
		a.ensurePairingCode()
	}
	a.invalidate()
}

// syncPairingEventState clears consumed/stale cached pairing codes and switches an
// open QR pairing view (Desktop, Mobile, or TV) to the "Paired Successfully" view
// as soon as the listener accepts a peer.
func (a *App) syncPairingEventState(snap ViewSnapshot) {
	showingQR := (a.pairOpen && a.pairTab == 0) ||
		(a.mobile.qrSheetOpen && a.mobile.qrSheetTab == 0) ||
		(a.isTVMode() && a.tv.section == tvSectionPair)

	if snap.PairingSuccessSeq > a.lastPairingSuccessSeq {
		a.lastPairingSuccessSeq = snap.PairingSuccessSeq
		// Backend has consumed the one-time secret and stopped the pairing listener.
		a.clearPairingCode()
		if showingQR {
			if snap.PairingSuccess != nil {
				cp := *snap.PairingSuccess
				a.pairSuccessPeer = &cp
			} else {
				a.pairSuccessPeer = &model.PairingSuccessInfo{}
			}
			a.pairErr = ""
		} else {
			a.pairSuccessPeer = nil
		}
	}

	if !showingQR {
		if a.pairSuccessPeer != nil {
			a.pairSuccessPeer = nil
		}
		if a.pairCode != "" && snap.PairingGroupRev != a.pairCodeGroupRev {
			a.clearPairingCode()
		}
	}
}

func (a *App) isPairingCodeExpired() bool {
	if a.pairCode == "" {
		return true
	}
	if a.pairToken != nil && a.pairToken.ExpiresAt > 0 {
		return time.Until(time.UnixMilli(a.pairToken.ExpiresAt)) <= 0
	}
	return false
}

func (a *App) clearPairingCode() {
	a.pairCode = ""
	a.pairToken = nil
	a.pairQRCode = ""
	a.pairQRBitmap = nil
	a.pairCopiedUntil = time.Time{}
}

func (a *App) ensurePairingCode() {
	if a.pairLoading {
		return
	}
	if a.pairCode == "" || a.isPairingCodeExpired() {
		a.startPairingCodeGeneration(false, false)
		return
	}
	_ = a.pairingQRBitmap()
}

func (a *App) generatePairingCode(showToast bool) {
	a.startPairingCodeGeneration(false, showToast)
}

func (a *App) refreshPairingCode() {
	cancelFirst := a.pairCode != ""
	a.pairSuccessPeer = nil
	a.clearPairingCode()
	a.startPairingCodeGeneration(cancelFirst, true)
}

func (a *App) startPairingCodeGeneration(cancelFirst, showToast bool) {
	a.pairGenSeq++
	seq := a.pairGenSeq
	a.pairLoading = true
	a.pairErr = ""
	targetChID := model.NormalizeChannelID(a.pairTargetChannelID)

	a.dispatchAsync(func() {
		if cancelFirst {
			_ = a.state.CancelPairing()
		}
		code, tok, err := a.state.CreateChannelPairingCode(context.Background(), targetChID, 300)
		res := &pairGenResult{
			seq:       seq,
			showToast: showToast,
		}
		if err != nil {
			res.errText = err.Error()
		} else {
			tokCopy := tok
			res.code = code
			res.tok = &tokCopy
			if bmp, qrErr := renderPairingQRBitmap(code, defaultPairingQRSize); qrErr != nil {
				res.errText = qrErr.Error()
			} else {
				res.bmp = bmp
			}
		}
		a.asyncMu.Lock()
		a.pendingPair = res
		a.asyncMu.Unlock()
		a.invalidate()
	})
	a.drainPendingAsync()
}

func (a *App) pairingQRBitmap() *mygoui.Bitmap {
	if a.pairCode == "" {
		a.pairQRCode = ""
		a.pairQRBitmap = nil
		return nil
	}
	if a.pairQRBitmap != nil && a.pairQRCode == a.pairCode {
		return a.pairQRBitmap
	}
	bmp, err := renderPairingQRBitmap(a.pairCode, defaultPairingQRSize)
	if err != nil {
		a.pairErr = err.Error()
		return nil
	}
	a.pairQRCode = a.pairCode
	a.pairQRBitmap = bmp
	return bmp
}

// View builds the full Zen Popover native UI tree for each frame.
func (a *App) View(c *mygoui.Context) {
	a.renderViewWithMobileTab(c, -1)
}

func (a *App) renderViewWithMobileTab(c *mygoui.Context, fixedTab int) {
	if a.win == nil && a.invalidateAll == nil {
		svc := c.Services()
		a.state.SetInvalidate(svc.Invalidate)
		a.media.SetInvalidate(svc.Invalidate)
		a.audio.SetInvalidate(svc.Invalidate)
	}

	a.drainPendingAsync()

	snap := a.state.Snapshot()
	a.syncPairingEventState(snap)
	a.launchCompletedAPKInstalls(snap)
	themePref, dark := a.effectiveTheme(snap)
	c.SetTheme(zenTheme(dark))
	p := zenPal(c)

	a.appearanceMu.Lock()
	var notifyAppearance func(string, bool)
	if !a.hasAppliedTheme || a.lastThemePref != themePref || a.lastThemeDark != dark {
		a.hasAppliedTheme = true
		a.lastThemePref = themePref
		a.lastThemeDark = dark
		notifyAppearance = a.onAppearanceChanged
	}
	a.appearanceMu.Unlock()
	if notifyAppearance != nil {
		notifyAppearance(themePref, dark)
	}

	a.ensureTVDetection()
	if a.tvDetectionPending() {
		// Android, not yet known whether this is a TV: draw only the background
		// so the phone UI never flashes on a TV (bounded by a 2s timeout).
		mygoui.Column(c).Grow(1).Background(p.Bg)
		return
	}
	if a.isTVMode() {
		a.renderTVView(c, snap, p)
		return
	}

	if a.isMobileMode() {
		tab := fixedTab
		if tab < 0 {
			tab = a.mobile.activeTab
		}
		a.renderMobileViewForTab(c, snap, p, tab)
		return
	}

	// Global window shortcuts.
	c.OnShortcut(mygoui.Cmd, mygoui.KeyF, func() {
		a.devicesPopoverOpen = false
		a.channelMembersOpen = false
		a.searchOpen = true
		a.focusSearchPending = true
		a.searchRef.Focus()
	})
	if c.Shortcut(0, mygoui.KeyEscape) && (a.searchOpen || a.searchInput != "") && !a.anyOverlayOpen() {
		a.searchOpen = false
		if a.searchInput != "" {
			a.searchInput = ""
			a.setSearchQuery("")
		}
	}
	if c.Shortcut(mygoui.Cmd, mygoui.KeyEnter) && strings.TrimSpace(a.composer) != "" && !a.anyOverlayOpen() {
		a.submitComposer()
	}

	winW, _ := c.Size()
	a.syncSidebarWidth(winW)

	root := mygoui.Column(c).Fill().Background(p.Bg)

	// Handle direct OS file drops and native transfer drops onto the chat window.
	if dropped := root.DroppedFiles(); len(dropped) > 0 {
		a.sendFiles(dropped)
	}
	if drop, ok := mygoui.DropData(root, transfer.DropOptions{
		Formats:    []transfer.Format{transfer.FileList, transfer.URIList, transfer.Text},
		Operations: transfer.Copy,
	}); ok {
		a.handleDrop(drop)
	}

	dragOver := root.FileDragOver()
	if dragOver {
		root.Border(2, p.Accent)
	}

	var channelMembersBtn, devicesBtn, allDevBtn, headerActions mygoui.Element

	renderChatPaneBody := func() {
		if snap.Update.BannerVisible() {
			a.renderUpdateBanner(c, snap)
		}

		if a.searchOpen || a.searchInput != "" {
			a.renderSearchDrawer(c, snap.Locale)
		}

		if dragOver {
			a.renderDropOverlayHint(c, snap.Locale)
		}

		a.renderTimeline(c, snap)
		a.renderComposer(c, snap.Locale, dragOver)
	}

	root.Children(func() {
		if a.isSplitTitleBar() {
			a.renderSplitTitleBarRow(c, snap)
			mygoui.Row(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				if a.sidebarExpanded {
					allDevBtn = a.renderChannelSidebar(c, snap, 0, mygoui.TitleBar{}, mygo.WindowButtons{}, true)
				}
				mygoui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(func() {
					channelMembersBtn, devicesBtn, headerActions = a.renderSplitAppToolbar(c, snap, winW)
					renderChatPaneBody()
				})
			})
		} else {
			bar := c.TitleBar()
			wb := a.customWindowButtons()
			headerHeight := max(bar.Height, 60)
			mygoui.Row(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				if a.sidebarExpanded {
					allDevBtn = a.renderChannelSidebar(c, snap, headerHeight, bar, wb, false)
				}
				mygoui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(func() {
					channelMembersBtn, devicesBtn, headerActions = a.renderHeader(c, snap, winW)
					renderChatPaneBody()
				})
			})
		}
	})

	if a.devicesPopoverFromSidebar && !a.sidebarExpanded {
		a.devicesPopoverFromSidebar = false
	}
	devAnchor := devicesBtn
	devActionsAnchor := headerActions
	if a.devicesPopoverFromSidebar && allDevBtn != (mygoui.Element{}) {
		devAnchor = allDevBtn
		devActionsAnchor = allDevBtn
	}
	a.renderDevicesPopover(c, devAnchor, devActionsAnchor, snap)
	a.renderChannelMembersPopover(c, channelMembersBtn, headerActions, snap)
	a.renderCreateChannelModal(c, snap)
	a.renderChannelSettingsModal(c, snap)
	a.renderPairingModal(c, snap)
	a.renderSettingsModal(c, snap)
	a.renderClearConfirmModal(c, snap)
	a.renderLightboxModal(c, snap)
	a.renderUpdateModal(c, snap)
	if snap.ToastText != "" {
		a.renderToastOverlay(c, snap)
	}
}

func (a *App) anyOverlayOpen() bool {
	return a.devicesPopoverOpen ||
		a.channelMembersOpen ||
		a.createChannelOpen ||
		a.channelSettingsOpen ||
		a.pairOpen ||
		a.settingsOpen ||
		a.clearConfirmOpen ||
		a.lightboxOpen ||
		a.updateModalOpen
}

func (a *App) syncSidebarWidth(winW float32) {
	if winW <= 0 {
		return
	}
	nowNarrow := winW < 640
	if !a.sidebarInit {
		a.sidebarInit = true
		a.lastViewportNarrow = nowNarrow
		a.sidebarExpanded = !nowNarrow
		return
	}
	if nowNarrow && !a.lastViewportNarrow {
		a.sidebarExpanded = false
	} else if !nowNarrow && a.lastViewportNarrow && !a.sidebarManualCollapsed {
		a.sidebarExpanded = true
	}
	a.lastViewportNarrow = nowNarrow
}

func (a *App) toggleSidebar(winW float32) {
	a.sidebarExpanded = !a.sidebarExpanded
	if winW >= 640 {
		a.sidebarManualCollapsed = !a.sidebarExpanded
	}
}

func channelStatusColors(p *zenPalette, snap ViewSnapshot) (dotColor, textColor, pillBg, pillBorder mygoui.Color) {
	dotColor = p.Offline
	textColor = p.InkMuted
	pillBg = p.InputFill
	pillBorder = p.Border
	if snap.ChannelOnlineCount > 0 {
		switch {
		case snap.ChannelHasLANDirect:
			dotColor = p.LANDirect
			textColor = p.LANDirect
			pillBg = p.LANDirectSoft
			pillBorder = p.LANDirect.Alpha(0.28)
		case snap.ChannelHasCustomDirect:
			dotColor = p.CustomDirect
			textColor = p.CustomDirect
			pillBg = p.CustomDirectSoft
			pillBorder = p.CustomDirectBorder
		case snap.ChannelHasP2PDirect:
			dotColor = p.Direct
			textColor = p.DirectText
			pillBg = p.DirectSoft
			pillBorder = p.Direct.Alpha(0.28)
		default:
			dotColor = p.DERP
			textColor = p.DERPText
			pillBg = p.DERPSoft
			pillBorder = p.DERP.Alpha(0.28)
		}
	}
	return dotColor, textColor, pillBg, pillBorder
}

func headerStatusColors(p *zenPalette, snap ViewSnapshot) (dotColor, textColor, pillBg, pillBorder mygoui.Color) {
	dotColor = p.Offline
	textColor = p.InkMuted
	pillBg = p.InputFill
	pillBorder = p.Border
	if snap.OnlineCount > 0 {
		switch {
		case snap.HasLANDirect:
			dotColor = p.LANDirect
			textColor = p.LANDirect
			pillBg = p.LANDirectSoft
			pillBorder = p.LANDirect.Alpha(0.28)
		case snap.HasCustomDirect:
			dotColor = p.CustomDirect
			textColor = p.CustomDirect
			pillBg = p.CustomDirectSoft
			pillBorder = p.CustomDirectBorder
		case snap.HasP2PDirect:
			dotColor = p.Direct
			textColor = p.DirectText
			pillBg = p.DirectSoft
			pillBorder = p.Direct.Alpha(0.28)
		default:
			dotColor = p.DERP
			textColor = p.DERPText
			pillBg = p.DERPSoft
			pillBorder = p.DERP.Alpha(0.28)
		}
	}
	return dotColor, textColor, pillBg, pillBorder
}

func (a *App) toggleDevicesPopover() {
	a.toggleDevicesPopoverSource(false)
}

func (a *App) toggleDevicesPopoverSource(fromSidebar bool) {
	if a.devicesPopoverOpen && a.devicesPopoverFromSidebar == fromSidebar {
		a.devicesPopoverOpen = false
		a.devicesPopoverFromSidebar = false
		a.expandedDeviceID = ""
		a.deviceDirectInput = ""
		a.deviceDirectErr = ""
		return
	}
	a.devicesPopoverOpen = true
	a.devicesPopoverFromSidebar = fromSidebar
	a.channelMembersOpen = false
	a.pairOpen = false
	a.settingsOpen = false
	a.clearConfirmOpen = false
	a.createChannelOpen = false
	a.channelSettingsOpen = false
	a.devicesErr = ""
	a.deviceDirectErr = ""
}

func (a *App) toggleChannelMembersPopover() {
	a.channelMembersOpen = !a.channelMembersOpen
	if a.channelMembersOpen {
		a.devicesPopoverOpen = false
		a.devicesPopoverFromSidebar = false
		a.pairOpen = false
		a.settingsOpen = false
		a.clearConfirmOpen = false
		a.createChannelOpen = false
		a.channelSettingsOpen = false
		a.channelMembersErr = ""
	}
}

func (a *App) openCreateChannelModal(snap ViewSnapshot) {
	a.devicesPopoverOpen = false
	a.channelMembersOpen = false
	a.pairOpen = false
	a.settingsOpen = false
	a.clearConfirmOpen = false
	a.channelSettingsOpen = false
	a.createChannelName = ""
	a.createChannelErr = ""
	a.createChannelSaving = false
	a.createChannelMembers = make(map[string]bool, len(snap.Devices))
	if snap.Identity.DeviceID != "" {
		a.createChannelMembers[snap.Identity.DeviceID] = true
	}
	a.createChannelOpen = true
}

func (a *App) openChannelSettingsModal(ch model.Channel) {
	a.devicesPopoverOpen = false
	a.channelMembersOpen = false
	a.pairOpen = false
	a.settingsOpen = false
	a.clearConfirmOpen = false
	a.createChannelOpen = false
	a.channelSettingsID = ch.ChannelID
	a.channelRenameInput = ch.Name
	a.channelSettingsErr = ""
	a.channelSettingsSaving = false
	a.channelDeleteConfirming = false
	a.channelSettingsOpen = true
}

func (a *App) selectChannelAsync(channelID string) {
	a.channelMembersOpen = false
	a.channelMembersErr = ""
	a.dispatchAsync(func() {
		a.state.SelectChannel(channelID)
	})
}

func (a *App) renderChannelSidebar(
	c *mygoui.Context,
	snap ViewSnapshot,
	headerHeight float32,
	bar mygoui.TitleBar,
	wb mygo.WindowButtons,
	splitMode bool,
) mygoui.Element {
	p := zenPal(c)
	t := tr(snap.Locale)
	var allDevBtn mygoui.Element

	mygoui.Column(c.Key("channel-sidebar")).
		Width(200).
		Shrink(0).
		FillHeight().
		Background(p.TitleBarBg).
		BorderWidth(0, 1, 0, 0).
		BorderColor(p.Border).
		Children(func() {
			if !splitMode {
				leftBase := float32(14)
				if len(wb.Start) > 0 {
					leftBase = 10
				}
				leftPad := max(bar.Left+10, leftBase)
				mygoui.Row(c.Key("sidebar-brand-bar")).
					Height(headerHeight).
					FillWidth().
					Padding(0, 10, 0, leftPad).
					Gap(6).
					AlignItems(mygoui.Center).
					BorderWidth(0, 0, 1, 0).
					BorderColor(p.Border).
					DragWindow().
					Children(func() {
						if len(wb.Start) > 0 {
							a.renderWindowButtons(c, snap.Locale, wb.Start, "start", false)
						}
						mygoui.Text(c, "TailChat").FontSize(14).Bold().TextColor(p.Ink).NoWrap()
					})
			}

			// Sidebar channels header: "频道 / Channels" + "+" create button.
			mygoui.Row(c.Key("sidebar-channels-header")).
				Padding(10, 10, 6, 12).
				Gap(6).
				AlignItems(mygoui.Center).
				FillWidth().
				Children(func() {
					mygoui.Text(c, t.ChannelsTitle).
						FontSize(11.5).
						FontWeight(650).
						TextColor(p.InkSecondary).
						Grow(1).
						NoWrap()

					addBtn := mygoui.ButtonBase(c.Key("btn-create-channel"))
					addBg := p.Surface
					addFg := p.InkSecondary
					if addBtn.Pressed() {
						addBg = p.ProgressTrack
						addFg = p.Ink
					} else if addBtn.Hovered() {
						addBg = p.SurfaceHover
						addFg = p.Ink
					}
					addBtn.Size(24, 24).
						Radius(7).
						Background(addBg).
						Border(1, p.Border).
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Cursor(mygoui.CursorPointer).
						Label(t.CreateChannelTip).
						Tooltip(t.CreateChannelTip).
						Children(func() {
							mygoui.Icon(c, iconPlus).Size(13, 13).TextColor(addFg)
						})
					if addBtn.Clicked() {
						a.openCreateChannelModal(snap)
					}
				})

			// Scrollable joined channels list (member-only: unjoined channels are hidden).
			mygoui.Scroll(c.Key("sidebar-channels-scroll")).
				Grow(1).
				MinHeight(0).
				FillWidth().
				Children(func() {
					mygoui.Column(c).Padding(2, 8, 8, 8).Gap(3).FillWidth().Children(func() {
						for _, ch := range snap.JoinedChannels {
							a.renderJoinedChannelRow(c, snap, ch)
						}
					})
				})

			// Sidebar footer: compact "全部设备 / All Devices" button.
			poolDot, _, _, _ := headerStatusColors(p, snap)
			mygoui.Column(c).
				Padding(8, 10).
				BorderWidth(1, 0, 0, 0).
				BorderColor(p.Border).
				FillWidth().
				Children(func() {
					btn := mygoui.ButtonBase(c.Key("btn-sidebar-all-devices"))
					bg := p.Surface
					border := p.Border
					fg := p.InkSecondary
					if a.devicesPopoverOpen && a.devicesPopoverFromSidebar {
						bg = p.AccentSoft
						border = p.AccentBorder
						fg = p.Accent
					} else if btn.Pressed() {
						bg = p.ProgressTrack
						fg = p.Ink
					} else if btn.Hovered() {
						bg = p.SurfaceHover
						fg = p.Ink
					}
					btn.Height(34).
						FillWidth().
						Padding(0, 10).
						Gap(7).
						Radius(10).
						Background(bg).
						Border(1, border).
						AlignItems(mygoui.Center).
						Cursor(mygoui.CursorPointer).
						Label(t.AllDevicesBtn).
						Tooltip(snap.ConnectivityTxt).
						Children(func() {
							mygoui.Icon(c, iconSmartphone).Size(14, 14).TextColor(fg)
							mygoui.Text(c, t.AllDevicesBtn).
								FontSize(12).
								FontWeight(600).
								TextColor(fg).
								Grow(1).
								MinWidth(0).
								SingleLine()
							mygoui.Row(c).
								Padding(1.5, 6).
								Gap(4).
								Radius(99).
								Background(p.InputFill).
								AlignItems(mygoui.Center).
								Shrink(0).
								Children(func() {
									mygoui.Box(c).Size(6, 6).Radius(99).Background(poolDot)
									mygoui.Text(c, strconv.Itoa(snap.OnlineCount)).
										FontSize(10.5).
										FontWeight(650).
										TextColor(p.InkSecondary).
										NoWrap()
								})
						})
					if btn.Clicked() {
						a.toggleDevicesPopoverSource(true)
					}
					allDevBtn = btn
				})
		})

	return allDevBtn
}

func (a *App) renderJoinedChannelRow(c *mygoui.Context, snap ViewSnapshot, ch model.Channel) {
	p := zenPal(c)
	active := ch.ChannelID == model.NormalizeChannelID(snap.ActiveChannelID)
	name := ChannelDisplayName(ch, snap.Locale)
	unread := snap.UnreadCounts[ch.ChannelID]

	btn := mygoui.ButtonBase(c.Key("ch-row-" + ch.ChannelID))
	bg := mygoui.RGBA(0, 0, 0, 0)
	border := mygoui.RGBA(0, 0, 0, 0)
	fg := p.InkSecondary
	iconFg := p.InkMuted
	weight := 500
	if active {
		bg = p.AccentSoft
		border = p.AccentBorder
		fg = p.Accent
		iconFg = p.Accent
		weight = 650
		if btn.Hovered() {
			bg = p.AccentSoftHover
		}
	} else {
		if btn.Pressed() {
			bg = p.ProgressTrack
			fg = p.Ink
			iconFg = p.InkSecondary
		} else if btn.Hovered() {
			bg = p.SurfaceHover
			fg = p.Ink
			iconFg = p.InkSecondary
		}
	}

	btn.Height(34).
		FillWidth().
		Padding(0, 8).
		Gap(6).
		Radius(9).
		Background(bg).
		Border(1, border).
		AlignItems(mygoui.Center).
		Cursor(mygoui.CursorPointer).
		Label(name).
		Children(func() {
			mygoui.Icon(c, iconHash).Size(13, 13).TextColor(iconFg)
			mygoui.Text(c, name).
				FontSize(12.5).
				FontWeight(weight).
				TextColor(fg).
				Grow(1).
				MinWidth(0).
				SingleLine()

			if unread > 0 && !active {
				badgeText := strconv.Itoa(unread)
				if unread > 99 {
					badgeText = "99+"
				}
				mygoui.Row(c).
					Padding(1, 6).
					Radius(99).
					Background(p.AccentSolid).
					Shrink(0).
					Children(func() {
						mygoui.Text(c, badgeText).
							FontSize(10).
							FontWeight(700).
							TextColor(p.SelfBubbleInk).
							NoWrap()
					})
			} else {
				mygoui.Text(c, strconv.Itoa(len(ch.Members))).
					FontSize(10.5).
					TextColor(p.InkMuted).
					Shrink(0).
					NoWrap()
			}
		})

	if btn.Clicked() {
		a.selectChannelAsync(ch.ChannelID)
	}
}

func (a *App) renderHeaderActions(c *mygoui.Context, snap ViewSnapshot, compact bool) (mygoui.Element, mygoui.Element, mygoui.Element) {
	t := tr(snap.Locale)
	p := zenPal(c)
	activeCh := snap.ActiveChannel()
	chDotColor, chSubColor, chPillBg, chPillBorder := channelStatusColors(p, snap)

	totalMembers := len(activeCh.Members)
	onlineMembers := snap.ChannelOnlineCount
	if activeCh.HasMember(snap.Identity.DeviceID) {
		onlineMembers++
	}
	if totalMembers < onlineMembers {
		totalMembers = onlineMembers
	}
	membersPillLabel := fmt.Sprintf("%d/%d", onlineMembers, totalMembers)

	gap := float32(6)
	if compact {
		gap = 4
	}

	var channelMembersBtn, devicesBtn mygoui.Element
	headerActions := mygoui.Row(c).Gap(gap).AlignItems(mygoui.Center).Shrink(0).Children(func() {
		// Channel Members Pill: online dot + users icon + online/total.
		mBtn := mygoui.ButtonBase(c.Key("btn-channel-members"))
		mBg := chPillBg
		mBorder := chPillBorder
		mFg := chSubColor
		if a.channelMembersOpen {
			mBg = p.AccentSoft
			mBorder = p.AccentBorder
			mFg = p.Accent
		} else if mBtn.Pressed() {
			mBorder = chSubColor.Alpha(0.5)
		} else if mBtn.Hovered() {
			mBorder = chSubColor.Alpha(0.38)
		}
		mPadX := float32(9)
		if compact {
			mPadX = 7
		}
		mBtn.Height(30).
			Padding(0, mPadX).
			Gap(4).
			Radius(99).
			Background(mBg).
			Border(1, mBorder).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Cursor(mygoui.CursorPointer).
			Label(t.ChannelMembersTitle).
			Tooltip(t.ChannelMembersPillTip).
			Children(func() {
				mygoui.Box(c).Size(6, 6).Radius(99).Background(chDotColor).Shrink(0)
				mygoui.Icon(c, iconUsers).Size(12, 12).TextColor(mFg)
				mygoui.Text(c, membersPillLabel).FontSize(11.5).FontWeight(600).TextColor(mFg).NoWrap()
			})
		if mBtn.Clicked() {
			a.toggleChannelMembersPopover()
		}
		channelMembersBtn = mBtn

		searchActive := a.searchOpen || a.searchInput != ""
		if zenCircleBtn(c, "btn-search", iconSearch, t.SearchMessages, searchActive).Clicked() {
			a.devicesPopoverOpen = false
			a.channelMembersOpen = false
			a.searchOpen = !a.searchOpen
			if a.searchOpen {
				a.focusSearchPending = true
			} else if a.searchInput != "" {
				a.searchInput = ""
				a.setSearchQuery("")
			}
		}

		// When sidebar is collapsed, keep Devices quick-access button in header;
		// when sidebar is expanded, sidebar footer provides "All Devices".
		if !a.sidebarExpanded {
			devicesBtn = zenCircleBtn(c, "btn-devices", iconSmartphone, t.PairedDevices, a.devicesPopoverOpen)
			if devicesBtn.Clicked() {
				a.toggleDevicesPopover()
			}
		}

		if zenCircleBtn(c, "btn-settings", iconSettings, t.SettingsAndDERP, a.settingsOpen).Clicked() {
			a.settingsDraft = NewSettingsDraft(snap.Config)
			a.settingsErr = ""
			a.settingsSaving = false
			a.settingsTab = 0
			a.aiPortInput = strconv.Itoa(snap.Config.EffectiveAIPort())
			a.aiPortInit = true
			a.aiPortErr = ""
			a.aiBusy = false
			a.clearConfirmOpen = false
			a.pendingDirMu.Lock()
			a.pendingDownloadDir = nil
			a.pendingDirMu.Unlock()
			a.devicesPopoverOpen = false
			a.channelMembersOpen = false
			a.createChannelOpen = false
			a.channelSettingsOpen = false
			a.pairOpen = false
			a.settingsOpen = true
		}

		if zenPairHeaderBtn(c, t.Pair, t.PairNewDevice, a.pairOpen && model.NormalizeChannelID(a.pairTargetChannelID) == model.DefaultChannelID).Clicked() {
			a.openPairingFlow(0)
		}
	})
	return channelMembersBtn, devicesBtn, headerActions
}

func (a *App) renderChannelTitleHeaderPart(c *mygoui.Context, snap ViewSnapshot, showBrand bool) {
	p := zenPal(c)
	t := tr(snap.Locale)
	activeCh := snap.ActiveChannel()
	chName := ChannelDisplayName(activeCh, snap.Locale)

	mygoui.Row(c).Gap(5).AlignItems(mygoui.Center).MinWidth(0).Children(func() {
		if showBrand {
			mygoui.Text(c, "TailChat").FontSize(14).Bold().TextColor(p.Ink).NoWrap()
			mygoui.Text(c, "·").FontSize(13).TextColor(p.InkMuted).NoWrap()
		}
		mygoui.Icon(c, iconHash).Size(13, 13).TextColor(p.Accent)
		mygoui.Text(c, chName).
			FontSize(14).
			Bold().
			TextColor(p.Ink).
			Shrink(1).
			MinWidth(0).
			SingleLine()

		editBtn := mygoui.ButtonBase(c.Key("btn-channel-settings"))
		editBg := mygoui.RGBA(0, 0, 0, 0)
		editFg := p.InkMuted
		if a.channelSettingsOpen {
			editBg = p.AccentSoft
			editFg = p.Accent
		} else if editBtn.Pressed() {
			editBg = p.ProgressTrack
			editFg = p.Ink
		} else if editBtn.Hovered() {
			editBg = p.SurfaceHover
			editFg = p.InkSecondary
		}
		editBtn.Size(22, 22).
			Radius(6).
			Background(editBg).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Cursor(mygoui.CursorPointer).
			Label(t.ChannelSettingsTip).
			Tooltip(t.ChannelSettingsTip).
			Children(func() {
				mygoui.Icon(c, iconPencil).Size(12, 12).TextColor(editFg)
			})
		if editBtn.Clicked() {
			a.openChannelSettingsModal(activeCh)
		}
	})
}

func (a *App) renderHeader(c *mygoui.Context, snap ViewSnapshot, winW float32) (mygoui.Element, mygoui.Element, mygoui.Element) {
	p := zenPal(c)
	t := tr(snap.Locale)
	bar := c.TitleBar()
	wb := a.customWindowButtons()
	dotColor, subColor, _, _ := channelStatusColors(p, snap)

	leftPad := float32(12)
	if !a.sidebarExpanded {
		leftBase := float32(16)
		if len(wb.Start) > 0 {
			leftBase = 12
		}
		leftPad = max(bar.Left+10, leftBase)
	}
	rightPad := max(bar.Right+10, 14)
	headerHeight := max(bar.Height, 60)

	var channelMembersBtn, devicesBtn, headerActions mygoui.Element

	mygoui.Row(c).
		Height(headerHeight).
		FillWidth().
		Padding(0, rightPad, 0, leftPad).
		Gap(8).
		AlignItems(mygoui.Center).
		Background(p.Surface).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		DragWindow().
		Children(func() {
			if !a.sidebarExpanded && len(wb.Start) > 0 {
				a.renderWindowButtons(c, snap.Locale, wb.Start, "start", false)
			}

			if zenCircleBtn(c, "btn-toggle-sidebar", iconSidebar, t.ToggleSidebar, a.sidebarExpanded).Clicked() {
				a.toggleSidebar(winW)
			}

			// Channel title & live channel connectivity stack.
			mygoui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				a.renderChannelTitleHeaderPart(c, snap, !a.sidebarExpanded)
				mygoui.Row(c).Gap(5).AlignItems(mygoui.Center).Children(func() {
					mygoui.Box(c).Size(6, 6).Radius(99).Background(dotColor)
					mygoui.Text(c, snap.ChannelConnectivityTxt).
						FontSize(11).
						FontWeight(550).
						TextColor(subColor).
						Grow(1).
						MinWidth(0).
						SingleLine()
				})
			})

			// Right action bar: Channel Members, Search, (Devices when collapsed), Settings, Pair.
			channelMembersBtn, devicesBtn, headerActions = a.renderHeaderActions(c, snap, winW < 500)

			if len(wb.End) > 0 {
				mygoui.Row(c).Gap(6).AlignItems(mygoui.Center).Children(func() {
					mygoui.Box(c).Size(1, 18).Background(p.Border).Margin(0, 4, 0, 0)
					a.renderWindowButtons(c, snap.Locale, wb.End, "end", false)
				})
			}
		})

	return channelMembersBtn, devicesBtn, headerActions
}

func (a *App) renderSplitTitleBarRow(c *mygoui.Context, snap ViewSnapshot) {
	p := zenPal(c)
	bar := c.TitleBar()
	wb := a.customWindowButtons()

	titleHeight := max(bar.Height, 32)
	leftBase := float32(14)
	if len(wb.Start) > 0 {
		leftBase = 10
	}
	leftPad := max(bar.Left+10, leftBase)
	rightPad := max(bar.Right+8, 10)

	mygoui.Row(c.Key("window-titlebar")).
		Height(titleHeight).
		FillWidth().
		Padding(0, rightPad, 0, leftPad).
		Gap(8).
		AlignItems(mygoui.Center).
		Background(p.TitleBarBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		DragWindow().
		Children(func() {
			if len(wb.Start) > 0 {
				a.renderWindowButtons(c, snap.Locale, wb.Start, "start", true)
			}

			mygoui.Row(c).Gap(7).AlignItems(mygoui.Center).Shrink(0).Children(func() {
				if iconSrc := a.appIcon(); iconSrc != nil {
					mygoui.Row(c).
						Size(16, 16).
						Radius(4).
						Clip().
						Shrink(0).
						Children(func() {
							mygoui.Image(c, iconSrc).Size(16, 16).Fit(mygoui.Cover)
						})
				}
				mygoui.Text(c, "TailChat").
					FontSize(12).
					FontWeight(600).
					TextColor(p.InkSecondary).
					NoWrap()
			})

			mygoui.Spacer(c)

			if len(wb.End) > 0 {
				a.renderWindowButtons(c, snap.Locale, wb.End, "end", true)
			}
		})
}

func (a *App) renderSplitAppToolbar(c *mygoui.Context, snap ViewSnapshot, winW float32) (mygoui.Element, mygoui.Element, mygoui.Element) {
	p := zenPal(c)
	t := tr(snap.Locale)
	dotColor, subColor, pillBg, pillBorder := channelStatusColors(p, snap)

	padX := float32(14)
	rowGap := float32(8)
	compact := winW < 480
	if compact {
		padX = 10
		rowGap = 6
	}

	var channelMembersBtn, devicesBtn, headerActions mygoui.Element

	mygoui.Row(c.Key("app-toolbar")).
		Height(48).
		FillWidth().
		Padding(0, padX, 0, padX).
		Gap(rowGap).
		AlignItems(mygoui.Center).
		Background(p.Surface).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Children(func() {
			if zenCircleBtn(c, "btn-toggle-sidebar", iconSidebar, t.ToggleSidebar, a.sidebarExpanded).Clicked() {
				a.toggleSidebar(winW)
			}

			mygoui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
				a.renderChannelTitleHeaderPart(c, snap, false)

				statusBtn := mygoui.ButtonBase(c.Key("btn-status-pill"))
				bg := pillBg
				border := pillBorder
				if statusBtn.Pressed() || a.devicesPopoverOpen {
					border = subColor.Alpha(0.45)
				} else if statusBtn.Hovered() {
					border = subColor.Alpha(0.38)
				}
				statusBtn.
					Padding(1.5, 7).
					Radius(99).
					Gap(5).
					Background(bg).
					Border(1, border).
					AlignItems(mygoui.Center).
					MaxWidthPercent(100).
					MinWidth(0).
					Cursor(mygoui.CursorPointer).
					Label(snap.ChannelConnectivityTxt).
					Tooltip(t.PairedDevices).
					Children(func() {
						mygoui.Box(c).Size(5, 5).Radius(99).Shrink(0).Background(dotColor)
						mygoui.Text(c, snap.ChannelConnectivityTxt).
							FontSize(10.5).
							FontWeight(550).
							TextColor(subColor).
							MinWidth(0).
							SingleLine()
					})
				if statusBtn.Pressed() && a.devicesPopoverOpen {
					a.suppressStatusPillClick = true
				}
				if statusBtn.Clicked() {
					if a.suppressStatusPillClick {
						a.suppressStatusPillClick = false
					} else {
						a.toggleDevicesPopover()
					}
				} else if !statusBtn.Pressed() {
					a.suppressStatusPillClick = false
				}
			})

			channelMembersBtn, devicesBtn, headerActions = a.renderHeaderActions(c, snap, compact)
		})

	return channelMembersBtn, devicesBtn, headerActions
}

func (a *App) renderWindowButtons(c *mygoui.Context, loc Locale, buttons []string, side string, compact bool) {
	t := tr(loc)
	maximized := a.winIsMaximized != nil && a.winIsMaximized()

	mygoui.Row(c).Gap(6).AlignItems(mygoui.Center).Shrink(0).Children(func() {
		for _, kind := range buttons {
			switch kind {
			case "minimize":
				if zenWindowControlBtn(c, "win-btn-"+side+"-minimize", iconWinMinimize, t.WinMinimize, false, compact).Clicked() {
					if a.winMinimize != nil {
						a.winMinimize()
					}
				}
			case "maximize":
				svg := iconWinMaximize
				label := t.WinMaximize
				if maximized {
					svg = iconWinRestore
					label = t.WinRestore
				}
				if zenWindowControlBtn(c, "win-btn-"+side+"-maximize", svg, label, false, compact).Clicked() {
					if a.winToggleMaximize != nil {
						a.winToggleMaximize()
					}
				}
			case "close":
				if zenWindowControlBtn(c, "win-btn-"+side+"-close", iconX, t.WinClose, true, compact).Clicked() {
					if a.winClose != nil {
						a.winClose()
					}
				}
			}
		}
	})
}

func (a *App) renderSearchDrawer(c *mygoui.Context, loc Locale) {
	t := tr(loc)
	p := zenPal(c)
	mygoui.Row(c).
		Padding(8, 16).
		Background(p.Surface).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		AlignItems(mygoui.Center).
		Children(func() {
			mygoui.Row(c).
				Grow(1).
				Radius(10).
				Background(p.InputFill).
				Border(1, p.Border).
				Padding(6, 10).
				Gap(7).
				AlignItems(mygoui.Center).
				Children(func() {
					mygoui.Icon(c, iconSearch).Size(14, 14).TextColor(p.InkMuted)
					in := mygoui.TextInputBase(c.Key("search"), &a.searchInput).
						Placeholder(t.SearchPlaceholder).
						Label(t.SearchMessages).
						AutoFocus().
						Bind(&a.searchRef).
						Grow(1).
						FontSize(12.5).
						TextColor(p.Ink)
					if a.focusSearchPending {
						a.focusSearchPending = false
						a.searchRef.Focus()
					}
					if in.Changed() || in.Submitted() {
						a.setSearchQuery(a.searchInput)
					}
					if a.searchInput != "" {
						clearBtn := mygoui.ButtonBase(c.Key("search-clear")).
							Size(18, 18).
							Radius(99).
							Background(p.TimeChipBg).
							Justify(mygoui.Center).
							AlignItems(mygoui.Center).
							Cursor(mygoui.CursorPointer).
							Label(t.ClearSearch).
							Children(func() {
								mygoui.Icon(c, iconX).Size(11, 11).TextColor(p.InkSecondary)
							})
						if clearBtn.Clicked() {
							a.searchInput = ""
							a.setSearchQuery("")
							a.searchRef.Focus()
						}
					}
				})
		})
}

func (a *App) renderDropOverlayHint(c *mygoui.Context, loc Locale) {
	p := zenPal(c)
	mygoui.Row(c).
		Padding(8, 16).
		Background(p.AccentSoft).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.AccentBorder).
		Justify(mygoui.Center).
		Children(func() {
			mygoui.Text(c, tr(loc).DropOverlayHint).FontSize(12).Bold().TextColor(p.Accent)
		})
}

func (a *App) renderToastOverlay(c *mygoui.Context, snap ViewSnapshot) {
	t := tr(snap.Locale)
	p := zenPal(c)
	bg := p.ToastBg
	border := p.ToastBorder
	if snap.ToastIsErr {
		bg = p.DangerSolid
		border = p.DangerBorder
	}
	safeTop, _, _, _ := c.SafeArea()
	topOffset := safeTop + 68
	if a.isMobileMode() {
		topOffset = safeTop + 58
	} else if a.isSplitTitleBar() {
		topOffset = safeTop + 88
	}
	mygoui.Overlay(c, func() {
		mygoui.Row(c.Key("toast-overlay")).
			Absolute().
			Top(topOffset).
			Left(0).
			Right(0).
			Padding(0, 16).
			Justify(mygoui.Center).
			PassThrough().
			Children(func() {
				mygoui.Row(c).
					Padding(6, 12).
					Gap(8).
					Radius(99).
					Background(bg).
					Border(1, border).
					AlignItems(mygoui.Center).
					MaxWidthPercent(92).
					Shadow(0, 8, 20, 0, p.ShadowModal).
					Children(func() {
						mygoui.Text(c, snap.ToastText).FontSize(12).TextColor(p.SelfBubbleInk).Wrap()
						dismiss := mygoui.ButtonBase(c.Key("toast-dismiss")).
							Size(18, 18).
							Radius(99).
							Background(mygoui.RGBA(255, 255, 255, 0.14)).
							Justify(mygoui.Center).
							AlignItems(mygoui.Center).
							Cursor(mygoui.CursorPointer).
							Label(t.DismissToast).
							Children(func() {
								mygoui.Icon(c, iconX).Size(11, 11).TextColor(p.SelfBubbleInk)
							})
						if dismiss.Clicked() {
							a.state.ClearToast()
						}
					})
			})
	})
}

func (a *App) renderTimeline(c *mygoui.Context, snap ViewSnapshot) {
	p := zenPal(c)
	msgs := snap.Messages
	if snap.SearchQuery != "" {
		msgs = snap.SearchResults
	}

	mygoui.Scroll(c.Key("timeline-scroll")).Grow(1).Children(func() {
		mygoui.Column(c).Padding(16, 16).Gap(14).FillWidth().Children(func() {
			visibleCount := 0
			for _, msg := range msgs {
				if msg.Kind != model.MessageKindTombstone {
					visibleCount++
				}
			}

			if visibleCount == 0 {
				a.renderEmptyState(c, snap)
				return
			}

			var prevTS int64
			for _, msg := range msgs {
				if msg.Kind == model.MessageKindTombstone {
					continue
				}
				if msg.CreatedAt > 0 && (prevTS == 0 || msg.CreatedAt-prevTS > timeChipGapMs) {
					if chip := FormatTimeChipLocale(snap.Locale, msg.CreatedAt); chip != "" {
						mygoui.Row(c).
							AlignSelf(mygoui.Center).
							Padding(3, 10).
							Radius(99).
							Background(p.TimeChipBg).
							Children(func() {
								mygoui.Text(c, chip).FontSize(11).TextColor(p.InkMuted)
							})
					}
				}
				if msg.CreatedAt > 0 {
					prevTS = msg.CreatedAt
				}
				a.renderMessageBubble(c, snap, msg)
			}
		})
	})
}

func (a *App) renderEmptyState(c *mygoui.Context, snap ViewSnapshot) {
	t := tr(snap.Locale)
	p := zenPal(c)
	activeCh := snap.ActiveChannel()
	title := t.EmptyTitle
	subtitle := t.EmptySubtitle
	icon := iconLaptop
	if snap.SearchQuery != "" {
		title = fmt.Sprintf(t.SearchEmptyTitleF, snap.SearchQuery)
		subtitle = t.SearchEmptySub
		icon = iconSearch
	} else if !activeCh.IsDefault && activeCh.ChannelID != model.DefaultChannelID {
		title = fmt.Sprintf(t.ChannelEmptyTitleF, ChannelDisplayName(activeCh, snap.Locale))
		subtitle = t.ChannelEmptySubtitle
		icon = iconHash
	}

	mygoui.Column(c).
		AlignSelf(mygoui.Center).
		MaxWidth(360).
		Margin(32, 0, 0, 0).
		Padding(22, 24).
		Gap(10).
		Radius(16).
		Background(p.Surface).
		Border(1, p.Border).
		Shadow(0, 3, 12, 0, p.ShadowSoft).
		AlignItems(mygoui.Center).
		Children(func() {
			mygoui.Row(c).
				Size(42, 42).
				Radius(12).
				Background(p.AccentSoft).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Children(func() {
					mygoui.Icon(c, icon).Size(20, 20).TextColor(p.Accent)
				})
			mygoui.Text(c, title).FontSize(14).Bold().TextColor(p.Ink)
			mygoui.Text(c, subtitle).FontSize(12).TextColor(p.InkSecondary).Wrap()
		})
}

func (a *App) renderMessageBubble(c *mygoui.Context, snap ViewSnapshot, msg model.Message) {
	t := tr(snap.Locale)
	p := zenPal(c)
	isSelf := snap.Identity.DeviceID != "" && msg.AuthorDeviceID == snap.Identity.DeviceID
	ts := FormatTimestamp(msg.CreatedAt)

	winW, _ := c.Size()
	paneW := winW
	if !a.isMobileMode() && a.sidebarExpanded && paneW > 240 {
		paneW -= 200
	}
	maxBubbleW := (paneW - 32) * 0.84
	if maxBubbleW < 180 {
		maxBubbleW = 180
	}
	maxTextW := maxBubbleW - 28 // bubble horizontal padding (14 * 2)
	if maxTextW < 140 {
		maxTextW = 140
	}

	group := mygoui.Column(c.Key("msg-"+msg.MsgID)).
		Gap(4).
		MinWidth(0).
		MaxWidth(maxBubbleW)
	if isSelf {
		group.AlignSelf(mygoui.End).AlignItems(mygoui.End)
	} else {
		group.AlignSelf(mygoui.Start).AlignItems(mygoui.Start)
	}

	group.Children(func() {
		// Sender label row.
		mygoui.Row(c).Padding(0, 4).Gap(5).AlignItems(mygoui.Center).Children(func() {
			if isSelf {
				label := t.ThisDevice
				if ts != "" {
					label += " · " + ts
				}
				mygoui.Text(c, label).FontSize(11).TextColor(p.InkMuted)
			} else {
				mygoui.Icon(c, deviceIconForAuthor(msg.AuthorDeviceID, snap.Devices)).
					Size(12, 12).
					TextColor(p.InkMuted)
				author := msg.AuthorName
				if author == "" {
					author = shortID(msg.AuthorDeviceID)
				}
				if ts != "" {
					author += " · " + ts
				}
				mygoui.Text(c, author).FontSize(11).TextColor(p.InkMuted)
			}
		})

		// Bubble body.
		switch msg.Kind {
		case model.MessageKindText:
			if isSelf {
				mygoui.Column(c).
					MinWidth(0).
					MaxWidth(maxBubbleW).
					Padding(10, 14).
					Radius(16, 5, 16, 16).
					Background(p.SelfBubbleBg).
					Shadow(0, 2, 8, 0, p.ShadowCard).
					Children(func() {
						mygoui.Text(c, msg.TextBody).
							MinWidth(0).
							MaxWidth(maxTextW).
							FontSize(13.5).
							TextColor(p.SelfBubbleInk).
							Selectable()
					})
			} else {
				mygoui.Column(c).
					MinWidth(0).
					MaxWidth(maxBubbleW).
					Padding(10, 14).
					Radius(5, 16, 16, 16).
					Background(p.Surface).
					Border(1, p.Border).
					Shadow(0, 2, 8, 0, p.ShadowSoft).
					Children(func() {
						mygoui.Text(c, msg.TextBody).
							MinWidth(0).
							MaxWidth(maxTextW).
							FontSize(13.5).
							TextColor(p.Ink).
							Selectable()
					})
			}

		case model.MessageKindFile:
			a.renderFileBubble(c, snap, msg)
		}

		// Subtle micro-action row under each bubble.
		mygoui.Row(c).Gap(4).Padding(0, 2).AlignItems(mygoui.Center).Children(func() {
			if msg.Kind == model.MessageKindText {
				copyLabel := t.Copy
				if a.concealedCopy {
					copyLabel = t.PrivateCopy
				}
				if zenMicroBtn(c, "copy-"+msg.MsgID, iconCopy, copyLabel, false).Clicked() {
					a.copyText(msg.TextBody, a.concealedCopy)
				}
			}
			if zenMicroBtn(c, "del-"+msg.MsgID, iconTrash, t.Delete, true).Clicked() {
				msgID := msg.MsgID
				a.dispatchAsync(func() {
					_ = a.state.DeleteMessage(context.Background(), msgID)
				})
			}
		})
	})
}

func (a *App) renderFileBubble(c *mygoui.Context, snap ViewSnapshot, msg model.Message) {
	t := tr(snap.Locale)
	p := zenPal(c)
	fb := msg.File
	if fb == nil {
		mygoui.Column(c).
			Padding(10, 14).
			Radius(16).
			Background(p.Surface).
			Border(1, p.Border).
			Children(func() {
				mygoui.Text(c, t.FilePrefix+shortID(msg.BlobHash)).FontSize(13).TextColor(p.InkMuted)
			})
		return
	}

	task, hasTask := snap.Transfers[fb.BlobHash]
	isLocal := fb.LocalPath != "" || (hasTask && task.State == model.TransferDone)
	showProgress := hasTask && (task.State == model.TransferRunning ||
		task.State == model.TransferQueued ||
		task.State == model.TransferPaused ||
		task.State == model.TransferFailed)

	switch ClassifyMedia(fb.FileName, fb.MimeType) {
	case MediaImage:
		a.renderImageBubble(c, snap, msg, isLocal, showProgress, task, false)
	case MediaAnimated:
		a.renderImageBubble(c, snap, msg, isLocal, showProgress, task, true)
	case MediaVideo:
		a.renderVideoBubble(c, snap, msg, isLocal, showProgress, task)
	case MediaAudio:
		a.renderAudioBubble(c, snap, msg, isLocal, showProgress, task)
	default:
		a.renderStandardFileBubble(c, snap, msg, isLocal, showProgress, task)
	}
}

func (a *App) renderStandardFileBubble(c *mygoui.Context, snap ViewSnapshot, msg model.Message, isLocal, showProgress bool, task model.TransferTask) {
	t := tr(snap.Locale)
	p := zenPal(c)
	fb := msg.File
	_, hasTask := snap.Transfers[fb.BlobHash]
	ext, tileBg, tileFg := zenFileTileColors(fb.FileName, p.Dark)

	var meta string
	switch {
	case hasTask && (task.State == model.TransferRunning || task.State == model.TransferQueued):
		pct := int(task.Progress() * 100)
		meta = fmt.Sprintf("%s / %s · %d%%", FormatBytes(task.BytesDone), FormatBytes(task.BytesTotal), pct)
	case hasTask && task.State == model.TransferPaused:
		meta = fmt.Sprintf(t.TransferPausedF, FormatBytes(task.BytesDone), FormatBytes(task.BytesTotal))
	case hasTask && task.State == model.TransferFailed:
		meta = fmt.Sprintf(t.TransferFailedF, FormatBytes(fb.FileSize))
		if task.LastError != "" {
			meta += " · " + task.LastError
		}
	default:
		meta = formatSeedersMeta(snap.Locale, FormatBytes(fb.FileSize), len(fb.Seeders))
	}

	footText := t.ClickToDownload
	switch {
	case isLocal:
		footText = t.Blake3Verified
	case hasTask && (task.State == model.TransferRunning || task.State == model.TransferQueued || task.State == model.TransferPaused):
		footText = t.ResumableTransfer
	case hasTask && task.State == model.TransferFailed:
		footText = t.TransferRetryHint
	}

	mygoui.Column(c).
		Width(332).
		MaxWidthPercent(90).
		Padding(12, 14).
		Gap(10).
		Radius(16).
		Background(p.Surface).
		Border(1, p.Border).
		Shadow(0, 3, 12, 0, p.ShadowSoft).
		Clip().
		Children(func() {
			// File header: extension tile + filename & metadata.
			renderHeaderContent := func() {
				mygoui.Row(c).
					Size(44, 44).
					Radius(12).
					Background(tileBg).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Shrink(0).
					Children(func() {
						mygoui.Text(c, ext).
							FontSize(11).
							Bold().
							Font("SF Mono, Menlo, monospace").
							TextColor(tileFg)
					})

				mygoui.Column(c).Grow(1).MinWidth(0).Clip().Gap(2).Children(func() {
					mygoui.Text(c, fb.FileName).
						FontSize(13.5).
						FontWeight(600).
						TextColor(p.Ink).
						FillWidth().
						SingleLine()
					mygoui.Text(c, meta).
						FontSize(11.5).
						TextColor(p.InkSecondary).
						FillWidth().
						SingleLine()
				})
			}

			if isLocal {
				headerBtn := mygoui.ButtonBase(c.Key("open-direct-" + msg.MsgID))
				hdrBg := mygoui.RGBA(0, 0, 0, 0)
				if headerBtn.Pressed() {
					hdrBg = p.InputFill
				} else if headerBtn.Hovered() {
					hdrBg = p.SurfaceSubtle
				}
				headerBtn.Gap(11).
					Padding(4).
					Radius(12).
					Background(hdrBg).
					Justify(mygoui.Start).
					AlignItems(mygoui.Center).
					FillWidth().
					MinWidth(0).
					Clip().
					Cursor(mygoui.CursorPointer).
					Label(t.OpenFileDirectly).
					Tooltip(fb.FileName + "\n" + t.OpenFileDirectly).
					Children(renderHeaderContent)
				if headerBtn.Clicked() {
					a.openFileDirectly(fb)
				}
			} else {
				mygoui.Row(c).Gap(11).AlignItems(mygoui.Center).FillWidth().Clip().Tooltip(fb.FileName).Children(renderHeaderContent)
			}

			// Sleek 6px rounded progress track when actively transferring/paused/failed.
			if showProgress {
				pct := task.Progress()
				if pct < 0 {
					pct = 0
				}
				if pct > 1 {
					pct = 1
				}
				barColor := p.Accent
				if task.State == model.TransferPaused {
					barColor = p.InkMuted
				} else if task.State == model.TransferFailed {
					barColor = p.Danger
				}
				mygoui.Row(c).
					Height(6).
					FillWidth().
					Radius(99).
					Background(p.ProgressTrack).
					Clip().
					Label(t.TransferProgress).
					Children(func() {
						mygoui.Box(c).
							Height(6).
							WidthPercent(float32(pct * 100)).
							Radius(99).
							Background(barColor)
					})
			}

			// Footer status + pill CTA buttons.
			mygoui.Row(c).Gap(8).AlignItems(mygoui.Center).FillWidth().Children(func() {
				mygoui.Text(c, footText).
					FontSize(11.5).
					TextColor(p.InkMuted).
					Grow(1).
					MinWidth(0).
					SingleLine()

				mygoui.Row(c).Gap(6).AlignItems(mygoui.Center).Shrink(0).Children(func() {
					blobHash := fb.BlobHash
					fileSize := fb.FileSize
					switch {
					case isLocal:
						if zenIconPillBtn(c, "reveal-"+msg.MsgID, iconFolderOpen, t.ShowInFolder, false, false).Clicked() {
							a.revealFileInManager(fb)
						}
					case hasTask && (task.State == model.TransferRunning || task.State == model.TransferQueued):
						if zenPillBtn(c, "pause-"+msg.MsgID, t.Pause, false, false).Clicked() {
							a.pauseTransfer(blobHash)
						}
						if zenPillBtn(c, "cancel-"+msg.MsgID, t.Cancel, false, false).Clicked() {
							a.cancelTransfer(blobHash)
						}
					case hasTask && task.State == model.TransferPaused:
						if zenPillBtn(c, "resume-"+msg.MsgID, t.Resume, true, false).Clicked() {
							a.startDownload(blobHash, fileSize)
						}
						if zenPillBtn(c, "cancel-"+msg.MsgID, t.Cancel, false, false).Clicked() {
							a.cancelTransfer(blobHash)
						}
					case hasTask && task.State == model.TransferFailed:
						if zenPillBtn(c, "retry-"+msg.MsgID, t.RetryDownload, true, false).Clicked() {
							a.startDownload(blobHash, fileSize)
						}
					default:
						if zenPillBtn(c, "dl-"+msg.MsgID, t.DownloadNow, true, false).Clicked() {
							a.startDownload(blobHash, fileSize)
						}
					}
				})
			})
		})
}

func (a *App) renderComposer(c *mygoui.Context, loc Locale, dragOver bool) {
	t := tr(loc)
	p := zenPal(c)
	mygoui.Column(c).
		Padding(4, 14, 14, 14).
		Gap(8).
		FillWidth().
		Children(func() {
			// Show drag-and-drop prompt pill only while actively dragging files over the window.
			if dragOver {
				mygoui.Row(c).
					Padding(6, 12).
					Radius(99).
					Background(p.AccentSoft).
					Border(1, p.Accent).
					BorderStyle(mygoui.BorderDashed).
					Justify(mygoui.Center).
					Clip().
					Children(func() {
						mygoui.Text(c, t.DropStripActive).FontSize(11.5).FontWeight(600).TextColor(p.Accent).SingleLine()
					})
			}

			// Floating Capsule (Option A): single sculpted pill containing quick actions, borderless input, lock toggle & send CTA.
			capBorder := p.Border
			capShadow := p.ShadowCard
			if dragOver {
				capBorder = p.Accent
				capShadow = p.Accent.Alpha(0.24)
			}

			mygoui.Row(c).
				Height(52).
				Padding(6, 7, 6, 8).
				Gap(4).
				Radius(26).
				Background(p.Surface).
				Border(1, capBorder).
				Shadow(0, 8, 24, 0, capShadow).
				AlignItems(mygoui.Center).
				FillWidth().
				Children(func() {
					if zenCapsuleIconBtn(c, "btn-attach", iconPlus, t.AttachFiles, 34, 17, false, false).Clicked() {
						a.triggerAttachFile()
					}
					if zenCapsuleIconBtn(c, "btn-paste", iconClipboard, t.PasteClipboard, 34, 15, false, false).Clicked() {
						a.triggerPasteClipboard()
					}

					// Hairline vertical divider separating quick actions from text input.
					mygoui.Row(c).Padding(0, 3).AlignItems(mygoui.Center).Shrink(0).Children(func() {
						mygoui.Box(c).Size(1, 18).Background(p.Border)
					})

					var in mygoui.Element
					mygoui.Row(c).
						Padding(0, 6).
						Grow(1).
						MinWidth(0).
						AlignItems(mygoui.Center).
						Children(func() {
							in = mygoui.TextInputBase(c.Key("composer"), &a.composer).
								Placeholder(t.ComposerPlace).
								Label(t.ComposerLabel).
								Bind(&a.composerRef).
								FillWidth().
								FontSize(13.5).
								TextColor(p.Ink)
						})

					if zenCapsuleIconBtn(c, "btn-concealed", iconLock, t.PrivateCopy, 30, 14, true, a.concealedCopy).Clicked() {
						a.concealedCopy = !a.concealedCopy
						if a.concealedCopy {
							a.state.SetToast(t.PrivateCopyOn, false)
						} else {
							a.state.SetToast(t.PrivateCopyOff, false)
						}
					}

					canSend := strings.TrimSpace(a.composer) != ""
					sendBtn := mygoui.ButtonBase(c.Key("btn-send"))
					sendBg := p.ProgressTrack
					sendFg := p.InkMuted
					if canSend {
						sendBg = p.AccentSolid
						sendFg = p.SelfBubbleInk
						if sendBtn.Pressed() {
							sendBg = p.AccentPressed
						} else if sendBtn.Hovered() {
							sendBg = p.AccentHover
						}
					}
					sendBtn.Size(36, 36).
						Radius(99).
						Background(sendBg).
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Shrink(0).
						Disabled(!canSend).
						Label(t.Send).
						Tooltip(t.SendTooltip)
					if canSend {
						sendBtn.Cursor(mygoui.CursorPointer).
							Shadow(0, 3, 10, 0, p.AccentSolid.Alpha(0.32))
					}
					sendBtn.Children(func() {
						mygoui.Icon(c, iconArrowUp).Size(16, 16).TextColor(sendFg)
					})

					if (sendBtn.Clicked() || in.Submitted()) && canSend {
						a.submitComposer()
					}
				})
		})
}

func (a *App) dispatchAsync(fn func()) {
	if a.runAsync != nil {
		a.runAsync(fn)
		return
	}
	go fn()
}

func (a *App) startDownload(blobHash string, fileSize int64) {
	if blobHash == "" {
		return
	}
	a.state.MarkTransferStarting(blobHash, fileSize)
	a.markAPKAutoInstall(blobHash)
	a.dispatchAsync(func() {
		_ = a.state.DownloadFile(context.Background(), blobHash)
	})
}

func (a *App) pauseTransfer(blobHash string) {
	if blobHash == "" {
		return
	}
	a.dispatchAsync(func() {
		_ = a.state.PauseTransfer(blobHash)
	})
}

func (a *App) cancelTransfer(blobHash string) {
	if blobHash == "" {
		return
	}
	a.dispatchAsync(func() {
		_ = a.state.CancelTransfer(blobHash)
	})
}

func (a *App) setSearchQuery(query string) {
	trimmed, seq, needRun := a.state.BeginSearchQuery(query)
	if !needRun {
		return
	}
	a.dispatchAsync(func() {
		a.state.RunSearchQuery(trimmed, seq)
	})
}

func (a *App) applySettingsAsync(cfg model.AppConfig, hotSwitchDERP bool) {
	if a.settingsSaving {
		return
	}
	a.settingsSaving = true
	a.settingsErr = ""
	a.dispatchAsync(func() {
		err := a.state.ApplySettings(context.Background(), cfg, hotSwitchDERP)
		a.asyncMu.Lock()
		a.pendingSettingsDone = true
		if err != nil {
			a.pendingSettingsErr = err.Error()
			a.pendingSettingsClose = false
		} else {
			a.pendingSettingsErr = ""
			a.pendingSettingsClose = true
		}
		a.asyncMu.Unlock()
		a.invalidate()
	})
	a.drainPendingAsync()
}

func (a *App) savePeerDirectAddrAsync(deviceID, rawAddr string) {
	if a.deviceDirectSaving {
		return
	}
	// Fast synchronous format validation so invalid input shows an inline error immediately.
	if _, err := model.NormalizeDirectAddr(rawAddr, model.DefaultDirectPort); err != nil {
		a.deviceDirectErr = tr(a.state.Locale()).ErrInvalidPeerDirect
		return
	}
	a.deviceDirectSaving = true
	a.deviceDirectErr = ""
	devID := deviceID
	val := rawAddr
	a.dispatchAsync(func() {
		_, err := a.state.SetPeerDirectAddr(context.Background(), devID, val)
		a.asyncMu.Lock()
		a.pendingPeerDirectDone = true
		a.pendingPeerDirectDev = devID
		if err != nil {
			a.pendingPeerDirectErr = err.Error()
		} else {
			a.pendingPeerDirectErr = ""
		}
		a.asyncMu.Unlock()
		a.invalidate()
	})
	a.drainPendingAsync()
}

func (a *App) triggerOpenExternalURL(rawURL string) {
	if a.openExternalURL == nil || strings.TrimSpace(rawURL) == "" {
		return
	}
	a.dispatchAsync(func() {
		if err := a.openExternalURL(rawURL); err != nil {
			a.state.SetToast(tr(a.state.Locale()).OpenURLFailPref+err.Error(), true)
		}
	})
}

func (a *App) submitComposer() {
	text := strings.TrimSpace(a.composer)
	if text == "" {
		return
	}
	a.composer = ""
	a.dispatchAsync(func() {
		_ = a.state.SendText(context.Background(), text)
	})
}

func (a *App) copyText(text string, concealed bool) {
	t := tr(a.state.Locale())
	if err := a.writeClipboardText(text, concealed); err != nil {
		a.state.SetToast(t.CopyFailedPref+err.Error(), true)
		return
	}
	if concealed {
		a.state.SetToast(t.CopiedPrivateToast, false)
	} else {
		a.state.SetToast(t.CopiedToast, false)
	}
}

func (a *App) triggerAttachFile() {
	if a.openFileDialog == nil {
		return
	}
	a.dispatchAsync(func() {
		paths, err := a.openFileDialog()
		if err != nil {
			a.state.SetToast(tr(a.state.Locale()).OpenDialogFailPref+err.Error(), true)
			return
		}
		if len(paths) > 0 {
			a.sendFilesSync(paths)
		}
	})
}

func (a *App) triggerTakePhoto() {
	if a.takePhotoDialog == nil {
		return
	}
	a.dispatchAsync(func() {
		paths, err := a.takePhotoDialog(context.Background())
		if err != nil {
			ms := mobileTR(a.state.Locale())
			switch {
			case errors.Is(err, mobilebridge.ErrCameraPermissionDenied):
				a.state.SetToast(ms.CameraPermDeniedToast, true)
			case errors.Is(err, mobilebridge.ErrPickerUnavailable):
				a.state.SetToast(ms.CameraUnavailableToast, true)
			default:
				a.state.SetToast(tr(a.state.Locale()).OpenDialogFailPref+err.Error(), true)
			}
			return
		}
		if len(paths) > 0 {
			a.sendFilesSync(paths)
		}
	})
}

func (a *App) triggerPickPhotoLibrary() {
	if a.pickPhotoLibraryDialog == nil {
		return
	}
	a.dispatchAsync(func() {
		paths, err := a.pickPhotoLibraryDialog(context.Background())
		if err != nil {
			ms := mobileTR(a.state.Locale())
			if errors.Is(err, mobilebridge.ErrPickerUnavailable) {
				a.state.SetToast(ms.PhotoLibraryUnavailableToast, true)
			} else {
				a.state.SetToast(tr(a.state.Locale()).OpenDialogFailPref+err.Error(), true)
			}
			return
		}
		if len(paths) > 0 {
			a.sendFilesSync(paths)
		}
	})
}

func (a *App) triggerPasteClipboard() {
	if a.readClipboardImage != nil {
		if img := a.readClipboardImage(); len(img) > 0 {
			name := fmt.Sprintf("clipboard-%s.png", time.Now().Format("20060102-150405"))
			imgCopy := append([]byte(nil), img...)
			a.state.SetToast(tr(a.state.Locale()).ToastSendingFilePref+name, false)
			a.dispatchAsync(func() {
				_ = a.state.SendBytes(context.Background(), name, "image/png", imgCopy)
			})
			return
		}
	}
	if a.readClipboardFiles != nil {
		if files, err := a.readClipboardFiles(); err == nil && len(files) > 0 {
			a.sendFiles(files)
			return
		}
	}
	if a.readClipboardText != nil {
		if txt := a.readClipboardText(); txt != "" {
			if a.composer == "" {
				a.composer = txt
			} else {
				a.composer += "\n" + txt
			}
			a.composerRef.Focus()
			return
		}
	}
	a.state.SetToast(tr(a.state.Locale()).ClipboardEmpty, false)
}

func (a *App) sendFiles(paths []string) {
	cleaned := make([]string, 0, len(paths))
	for _, p := range paths {
		clean := filepath.Clean(p)
		if clean == "" || clean == "." {
			continue
		}
		cleaned = append(cleaned, clean)
	}
	if len(cleaned) == 0 {
		return
	}
	a.dispatchAsync(func() {
		a.sendFilesSync(cleaned)
	})
}

func (a *App) sendFilesSync(paths []string) {
	t := tr(a.state.Locale())
	for _, p := range paths {
		clean := filepath.Clean(p)
		if clean == "" || clean == "." {
			continue
		}
		a.state.SetToast(t.ToastSendingFilePref+filepath.Base(clean), false)
		_ = a.state.SendFile(context.Background(), clean)
	}
}

func (a *App) handleDrop(drop transfer.Drop) {
	if paths, err := drop.Data.Files(); err == nil && len(paths) > 0 {
		a.sendFiles(paths)
		return
	}
	if b, err := drop.Data.Read(transfer.Text); err == nil && len(b) > 0 {
		if a.composer == "" {
			a.composer = string(b)
		} else {
			a.composer += "\n" + string(b)
		}
	}
}

func (a *App) resolveFilePath(fb *model.FileBlob) (string, error) {
	if fb == nil {
		return "", fmt.Errorf("missing file metadata")
	}
	if fb.BlobHash != "" {
		path, err := a.state.ResolveLocalFile(context.Background(), fb.BlobHash)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(path) != "" {
			return path, nil
		}
	}
	if strings.TrimSpace(fb.LocalPath) != "" {
		return fb.LocalPath, nil
	}
	return "", fmt.Errorf("local file unavailable")
}

func (a *App) openFileDirectly(fb *model.FileBlob) {
	if fb == nil {
		return
	}
	if a.canInstallAPK(fb) {
		a.installAPKFile(fb)
		return
	}
	fbCopy := *fb
	a.dispatchAsync(func() {
		t := tr(a.state.Locale())
		path, err := a.resolveFilePath(&fbCopy)
		if err != nil {
			a.state.SetToast(t.OpenFileFailedPref+err.Error(), true)
			return
		}
		if a.openLocalPath == nil {
			return
		}
		if err := a.openLocalPath(path); err != nil {
			a.state.SetToast(t.OpenFileFailedPref+err.Error(), true)
		}
	})
}

func (a *App) revealFileInManager(fb *model.FileBlob) {
	if fb == nil {
		return
	}
	fbCopy := *fb
	a.dispatchAsync(func() {
		t := tr(a.state.Locale())
		path, err := a.resolveFilePath(&fbCopy)
		if err != nil {
			a.state.SetToast(t.ShowInFolderFailPref+err.Error(), true)
			return
		}
		if a.showInFolder == nil {
			return
		}
		if err := a.showInFolder(path); err != nil {
			a.state.SetToast(t.ShowInFolderFailPref+err.Error(), true)
		}
	})
}

func (a *App) appIcon() mygoui.ImageSource {
	a.appIconOnce.Do(func() {
		if len(dockIconPNG) == 0 {
			return
		}
		if bmp, err := mygoui.DecodeBitmapScaled(dockIconPNG, 136); err == nil && bmp != nil {
			a.appIconSrc = bmp
			return
		}
		if bmp, err := mygoui.DecodeBitmap(dockIconPNG); err == nil && bmp != nil {
			a.appIconSrc = bmp
		}
	})
	return a.appIconSrc
}

func deviceIconForAuthor(deviceID string, devices []model.Device) *mygoui.SVG {
	for _, d := range devices {
		if d.DeviceID == deviceID {
			p := strings.ToLower(d.Platform)
			switch {
			case strings.Contains(p, "ios") || strings.Contains(p, "android") || strings.Contains(p, "iphone"):
				return iconSmartphone
			case strings.Contains(p, "linux") || strings.Contains(p, "server") || strings.Contains(p, "nas"):
				return iconServer
			default:
				return iconLaptop
			}
		}
	}
	return iconSmartphone
}

func shortID(id string) string {
	if len(id) <= 10 {
		return id
	}
	return id[:10] + "..."
}
