package ui

import (
	"context"
	"errors"
	"runtime"
	"strings"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// MobileStyle controls which mobile UI presentation and chrome material are rendered.
type MobileStyle uint8

const (
	// MobileStyleAuto selects iOS Liquid Glass on ios, Android Frosted Blur on android, and Desktop elsewhere.
	MobileStyleAuto MobileStyle = iota
	// MobileStyleDesktop forces the desktop Zen Popover UI.
	MobileStyleDesktop
	// MobileStyleIOSGlass renders the mobile UI with iOS 26 Liquid Glass chrome (plugins/glass Glass + ScrollEdge).
	MobileStyleIOSGlass
	// MobileStyleAndroidFrosted renders the mobile UI with Android frosted translucent blur chrome (plugins/glass Blur).
	MobileStyleAndroidFrosted
)

const (
	mobileTabTransfer = 0
	mobileTabDevices  = 1
	mobileTabSettings = 2
)

// mobileState holds interactive UI state exclusive to the mobile experience.
type mobileState struct {
	styleOverride MobileStyle
	nativeTabs    bool

	activeTab int // 0 = Transfer, 1 = Devices, 2 = Settings

	qrSheetOpen bool
	qrSheetTab  int // 0 = My QR, 1 = Paste Code

	actionSheetOpen bool
	actionSheetMsg  *model.Message

	attachMenuOpen bool

	clearSheetOpen bool

	// Mobile channel switcher & creator bottom sheet state.
	channelSheetOpen       bool
	channelSheetView       int // 0 = List, 1 = Create, 2 = Rename
	channelCreateName      string
	channelCreateMembers   map[string]bool
	channelCreateErr       string
	channelCreateSaving    bool
	channelRenameID        string
	channelRenameName      string
	channelRenameErr       string
	channelRenameSaving    bool
	channelDeleteConfirmID string
	channelSheetErr        string
	channelSheetBusy       bool

	// Mobile Devices channel membership state.
	channelMemberErr  string
	channelMemberBusy map[string]bool // device IDs with a join/leave in flight

	// Device action sheet (tap a device row) and its follow-up sheets.
	deviceSheetOpen       bool
	deviceSheetID         string
	deviceAddrSheetOpen   bool
	deviceUnpairSheetOpen bool
	pairConflictSheetOpen bool

	refreshState    mygoui.RefreshState
	scrollState     mygoui.ScrollState
	scrolledInit    bool
	lastTailID      string
	lastChannelID   string
	focusedField    string
	wasKeyboardOpen bool

	// Interactive horizontal swipe-back state for secondary mobile screens (Devices / Settings).
	swipeBackOffset mygoui.Point
	swipeBackTab    int

	// Async QR scan & channel action handoffs (protected by App.asyncMu).
	scanning            bool
	pendingScanDone     bool
	pendingScanCode     string
	pendingScanErr      string
	pendingScanFall     bool // true when native scanner is unavailable -> open Paste tab
	pendingChActionDone bool
	pendingChActionKind string
	pendingChActionErr  string
	pendingChMemberDone []string // device IDs whose join/leave finished
	pendingChMemberErr  string

	// Mobile settings draft & inline device-name editor state.
	settingsDraftReady bool
	editingDeviceName  bool
}

// SetMobileStyle overrides the runtime mobile/desktop presentation mode (used by tests & previews).
func (a *App) SetMobileStyle(style MobileStyle) {
	a.mobile.styleOverride = style
}

// SetNativeTabs toggles native OS tab-bar hosting (iOS UIKit UITabBarController via mygo.NewTabs).
func (a *App) SetNativeTabs(enabled bool) {
	a.mobile.nativeTabs = enabled
}

// SetActiveMobileTab records which mobile tab is currently focused (kept in sync with mygo.Tabs.OnSelect).
func (a *App) SetActiveMobileTab(tab int) {
	if tab < mobileTabTransfer || tab > mobileTabSettings {
		return
	}
	a.mobile.activeTab = tab
}

// ViewForMobileTab returns a mygo/ui view callback pinned to a specific mobile tab index,
// used when each tab is hosted in its own native UIKit window via mygo.NewTabs.
func (a *App) ViewForMobileTab(tab int) func(*mygoui.Context) {
	return func(c *mygoui.Context) {
		a.renderViewWithMobileTab(c, tab)
	}
}

// resolvedMobileStyle returns the effective platform presentation style.
func (a *App) resolvedMobileStyle() MobileStyle {
	if a.mobile.styleOverride != MobileStyleAuto {
		return a.mobile.styleOverride
	}
	if a.tvDetected() {
		return MobileStyleAndroidTV
	}
	switch runtime.GOOS {
	case "ios":
		return MobileStyleIOSGlass
	case "android":
		return MobileStyleAndroidFrosted
	default:
		return MobileStyleDesktop
	}
}

// isMobileMode reports whether App.View should render the mobile shell instead of desktop Zen Popover.
func (a *App) isMobileMode() bool {
	s := a.resolvedMobileStyle()
	return s == MobileStyleIOSGlass || s == MobileStyleAndroidFrosted
}

// isAndroidUpdateUI reports whether Android-only in-app update UI should be rendered.
// iOS updates are strictly distributed via the App Store and must never render self-update UI.
func (a *App) isAndroidUpdateUI() bool {
	s := a.resolvedMobileStyle()
	return s == MobileStyleAndroidFrosted || s == MobileStyleAndroidTV
}

// openMobileChannelSheet opens the mobile channel switcher & creator bottom sheet.
func (a *App) openMobileChannelSheet() {
	a.mobile.focusedField = ""
	a.mobile.channelSheetView = 0
	a.mobile.channelSheetErr = ""
	a.mobile.channelDeleteConfirmID = ""
	a.mobile.channelCreateErr = ""
	a.mobile.channelRenameErr = ""
	a.mobile.channelSheetOpen = true
}

// openMobileQRSheet opens the mobile QR pairing bottom sheet on the chosen tab (0=My QR, 1=Paste Code),
// automatically targeting the active custom channel when opened from This Channel mode.
func (a *App) mobileDeviceSheetShown() bool {
	return a.mobile.deviceSheetOpen || a.mobile.deviceAddrSheetOpen || a.mobile.deviceUnpairSheetOpen || a.mobile.pairConflictSheetOpen
}

func (a *App) openMobileQRSheet(tab int) {
	targetChID := model.DefaultChannelID
	if a.state != nil {
		if activeID := model.NormalizeChannelID(a.state.ActiveChannelID()); activeID != model.DefaultChannelID {
			targetChID = activeID
		}
	}
	a.openMobileChannelQRSheet(targetChID, tab)
}

// openMobileChannelQRSheet opens the mobile QR pairing bottom sheet targeting a specific channel.
func (a *App) openMobileChannelQRSheet(channelID string, tab int) {
	targetChID := model.NormalizeChannelID(channelID)
	if model.NormalizeChannelID(a.pairTargetChannelID) != targetChID {
		a.clearPairingCode()
	}
	a.pairTargetChannelID = targetChID
	a.pairSuccessPeer = nil
	a.mobile.qrSheetTab = tab
	a.mobile.qrSheetOpen = true
	a.pairErr = ""
	if tab == 0 {
		a.startPairingCodeGeneration(false, false)
	}
}

// startMobileQRScan triggers the native camera QR scanner; if unavailable, opens the Paste Code sheet gracefully.
func (a *App) startMobileQRScan() {
	if a.mobile.scanning {
		return
	}
	if a.scanQRCode == nil {
		a.openMobileQRSheet(1)
		return
	}
	a.mobile.scanning = true
	scanFn := a.scanQRCode
	a.runAsync(func() {
		code, err := scanFn(context.Background())
		a.asyncMu.Lock()
		a.mobile.pendingScanDone = true
		a.mobile.pendingScanCode = strings.TrimSpace(code)
		if err != nil {
			a.mobile.pendingScanErr = err.Error()
			lowerErr := strings.ToLower(err.Error())
			// Treat unavailable scanner or denied camera permission as graceful fallback to Paste Code tab.
			if strings.Contains(lowerErr, "unavailable") || strings.Contains(lowerErr, "permission") {
				a.mobile.pendingScanFall = true
			}
		} else {
			a.mobile.pendingScanErr = ""
			a.mobile.pendingScanFall = false
		}
		a.asyncMu.Unlock()
		a.invalidate()
	})
}

// drainMobileAsync applies completed mobile background results on the UI thread.
func (a *App) drainMobileAsync() {
	a.asyncMu.Lock()
	scanDone := a.mobile.pendingScanDone
	scanCode := a.mobile.pendingScanCode
	scanErr := a.mobile.pendingScanErr
	scanFall := a.mobile.pendingScanFall
	if scanDone {
		a.mobile.pendingScanDone = false
		a.mobile.pendingScanCode = ""
		a.mobile.pendingScanErr = ""
		a.mobile.pendingScanFall = false
	}
	chActionDone := a.mobile.pendingChActionDone
	chActionKind := a.mobile.pendingChActionKind
	chActionErr := a.mobile.pendingChActionErr
	if chActionDone {
		a.mobile.pendingChActionDone = false
		a.mobile.pendingChActionKind = ""
		a.mobile.pendingChActionErr = ""
	}
	chMemDone := a.mobile.pendingChMemberDone
	chMemErr := a.mobile.pendingChMemberErr
	if len(chMemDone) > 0 {
		a.mobile.pendingChMemberDone = nil
		a.mobile.pendingChMemberErr = ""
	}
	a.asyncMu.Unlock()

	if chActionDone {
		switch chActionKind {
		case "create":
			a.mobile.channelCreateSaving = false
			if chActionErr != "" {
				a.mobile.channelCreateErr = chActionErr
			} else {
				a.mobile.channelCreateErr = ""
				a.mobile.channelCreateName = ""
				a.mobile.channelSheetView = 0
				a.mobile.channelSheetOpen = false
			}
		case "rename":
			a.mobile.channelRenameSaving = false
			if chActionErr != "" {
				a.mobile.channelRenameErr = chActionErr
			} else {
				a.mobile.channelRenameErr = ""
				a.mobile.channelRenameID = ""
				a.mobile.channelSheetView = 0
			}
		case "delete":
			a.mobile.channelSheetBusy = false
			if chActionErr != "" {
				a.mobile.channelSheetErr = chActionErr
			} else {
				a.mobile.channelSheetErr = ""
				a.mobile.channelDeleteConfirmID = ""
			}
		}
	}

	if len(chMemDone) > 0 {
		for _, id := range chMemDone {
			delete(a.mobile.channelMemberBusy, id)
		}
		a.mobile.channelMemberErr = chMemErr
	}

	if !scanDone {
		return
	}
	a.mobile.scanning = false
	if scanFall {
		if strings.Contains(strings.ToLower(scanErr), "permission") {
			msg := "Camera permission denied — paste a pairing code instead"
			if a.state.Locale() == LocaleZH {
				msg = "未获得相机权限，可粘贴配对码加入"
			}
			a.state.SetToast(msg, true)
		}
		a.openMobileQRSheet(1)
		return
	}
	if scanErr != "" {
		if !strings.Contains(strings.ToLower(scanErr), "cancel") {
			a.state.SetToast(scanErr, true)
		}
		return
	}
	if scanCode != "" {
		a.joinCodeInput = scanCode
		a.submitPairingJoin(scanCode)
	}
}

// submitPairingJoin parses and joins a pairing code asynchronously (reused by mobile, desktop & TV).
func (a *App) submitPairingJoin(rawCode string) {
	targetCh := model.DefaultChannelID
	if a.state != nil {
		targetCh = a.state.ActiveChannelID()
	}
	a.submitPairingJoinWithOptions(rawCode, model.JoinPairingOptions{
		TargetChannelID: targetCh,
	})
}

func (a *App) submitPairingJoinWithOptions(rawCode string, opts model.JoinPairingOptions) {
	code := strings.TrimSpace(rawCode)
	if code == "" || a.joining {
		return
	}
	a.joining = true
	a.pairErr = ""
	a.pairConflict = nil
	a.mobile.pairConflictSheetOpen = false
	a.dispatchAsync(func() {
		err := a.state.JoinWithPairingCodeWithOptions(context.Background(), code, opts)
		var conflictErr *model.PairingGroupConflictError
		a.asyncMu.Lock()
		a.pendingJoinDone = true
		if errors.As(err, &conflictErr) {
			a.pendingJoinConflict = conflictErr
			a.pendingJoinErr = ""
		} else if err != nil {
			a.pendingJoinErr = err.Error()
			a.pendingJoinConflict = nil
		} else {
			a.pendingJoinErr = ""
			a.pendingJoinConflict = nil
		}
		a.asyncMu.Unlock()
		a.invalidate()
	})
}

func (a *App) confirmPairingConflictSwitch() {
	if a.pairConflict == nil {
		return
	}
	code := a.pairConflict.Code
	a.pairConflict = nil
	a.mobile.pairConflictSheetOpen = false
	targetCh := model.DefaultChannelID
	if a.state != nil {
		targetCh = a.state.ActiveChannelID()
	}
	a.submitPairingJoinWithOptions(code, model.JoinPairingOptions{
		TargetChannelID: targetCh,
		ForceSwitch:     true,
	})
}

func (a *App) cancelPairingConflict() {
	a.pairConflict = nil
	a.mobile.pairConflictSheetOpen = false
}

// mobileStrings holds concise localized strings tailored for the mobile UI.
type mobileStrings struct {
	TabTransfer       string
	TabDevices        string
	TabSettings       string
	Back              string
	ScanPair          string
	ShowMyQR        string
	PastePairCode   string
	MyQRTitle       string
	JoinByCodeTitle string
	InputPlaceholder string
	SearchPlaceholder string
	OnlineCount     func(n int) string
	OfflineLabel    string
	PairedSection   string
	Copy            string
	SaveFile        string
	Delete          string
	Cancel          string
	ConfirmClear    string
	DirectAddrHint  string
	Save            string
	Saved           string
	Appearance        string
	Network           string
	DataSection       string
	About             string
	EditDeviceName    string
	DeviceNameHint    string
	ProjectHomepage   string
	GitHubRepo        string
	IssueFeedback     string
	AutoLANDirect     string
	AutoLANDirectSub  string
	CustomDERPSubOff  string
	ClearHistory      string
	ClearHistorySub   string
	SettingsFooter    string
	PullRefreshing    string
	EmptyTitle        string
	EmptySubtitle     string
	NoDevices          string
	QRScanning         string
	UpdateSection      string
	UpdateTitle        string
	UpdateCheckBtn     string
	UpdateInstallBtn   string
	UpdateDownloadBtn  string
	UpdatePermHint     string
	UpdateBannerAvailF string

	// Mobile channel switcher, devices membership & channel-scoped clear history
	SwitchChannel         string
	ChannelsSheetTitle    string
	NewChannel            string
	RenameChannel         string
	RenameChannelTitle    string
	DeleteChannel         string
	MemberCount           func(n int) string
	NotInChannelF         string
	ChannelMemberAdd      string
	ChannelMemberAdding   string
	RemoveFromChannel     string
	UnpairDevice          string
	UnpairConfirm         string
	UnpairTitleF          string
	UnpairBody            string
	DirectAddr            string
	DirectAddrF           string
	ClearChannelTitleF           string
	ClearChannelSubF             string
	ConfirmClearChannelF         string
	AttachChooseFile             string
	AttachTakePhoto              string
	AttachPhotoLibrary           string
	CameraUnavailableToast       string
	CameraPermDeniedToast        string
	PhotoLibraryUnavailableToast string
}

func mobileTR(loc Locale) mobileStrings {
	if loc == LocaleZH {
		return mobileStrings{
			TabTransfer:       "传输",
			TabDevices:        "设备",
			TabSettings:       "设置",
			Back:              "返回",
			ScanPair:          "扫码配对",
			ShowMyQR:          "出示二维码",
			PastePairCode:     "输入配对码",
			MyQRTitle:         "本机二维码",
			JoinByCodeTitle:   "输入配对码",
			InputPlaceholder:  "发送文字或文件",
			SearchPlaceholder: "搜索记录",
			OnlineCount: func(n int) string {
				if n <= 0 {
					return "离线"
				}
				return strings.TrimSpace(strings.ReplaceAll("N 在线", "N", itoaSmall(n)))
			},
			OfflineLabel:   "离线",
			PairedSection:  "已配对",
			Copy:           "复制",
			SaveFile:       "打开 / 保存",
			Delete:         "删除",
			Cancel:         "取消",
			ConfirmClear:   "确认清空全部记录",
			DirectAddrHint: "自定义 IP:端口",
			Save:           "保存",
			Saved:          "已保存",
			Appearance:       "外观",
			Network:          "网络与传输",
			DataSection:      "数据与存储",
			About:            "关于与反馈",
			EditDeviceName:   "修改设备名称",
			DeviceNameHint:   "输入当前设备名称",
			ProjectHomepage:  "项目主页",
			GitHubRepo:       "GitHub 仓库",
			IssueFeedback:    "问题反馈",
			AutoLANDirect:    "局域网优先直连",
			AutoLANDirectSub: "同一局域网下直连，传输更快",
			CustomDERPSubOff: "使用默认中继节点",
			ClearHistory:     "清空本地记录",
			ClearHistorySub:  "仅清除本机消息与文件缓存",
			SettingsFooter:   "TailChat · 端到端加密跨设备直传",
			PullRefreshing:   "正在刷新...",
			EmptyTitle:       "开始跨设备快传",
			EmptySubtitle:    "点右上角设备图标扫码配对电脑，即可直传文字与文件",
			NoDevices:          "尚未配对任何设备",
			QRScanning:         "正在打开相机...",
			UpdateSection:      "应用更新",
			UpdateTitle:        "版本更新",
			UpdateCheckBtn:     "检查更新",
			UpdateInstallBtn:   "立即更新",
			UpdateDownloadBtn:  "前往下载",
			UpdatePermHint:     "请先允许安装未知应用，返回后再点「立即更新」",
			UpdateBannerAvailF: "发现新版本 v%s",
			SwitchChannel:      "切换频道",
			ChannelsSheetTitle: "频道",
			NewChannel:         "新建频道",
			RenameChannel:      "重命名",
			RenameChannelTitle: "重命名频道",
			DeleteChannel:      "删除频道",
			MemberCount: func(n int) string {
				return itoaSmall(n) + " 台设备"
			},
			NotInChannelF:         "未加入本频道 · %d",
			ChannelMemberAdd:      "加入",
			ChannelMemberAdding:   "加入中…",
			RemoveFromChannel:     "移出本频道",
			UnpairDevice:          "取消配对",
			UnpairConfirm:         "确认取消配对",
			UnpairTitleF:          "取消与「%s」的配对？",
			UnpairBody:            "它会从所有频道中移除，之后需要重新扫码配对。",
			DirectAddr:            "直连地址",
			DirectAddrF:           "直连地址：%s",
			ClearChannelTitleF:           "清空「%s」的记录",
			ClearChannelSubF:             "清空「%s」的聊天记录（保留本地文件）",
			ConfirmClearChannelF:         "确认清空「%s」",
			AttachChooseFile:             "选择文件",
			AttachTakePhoto:              "拍照",
			AttachPhotoLibrary:           "照片图库",
			CameraUnavailableToast:       "当前设备不支持拍照",
			CameraPermDeniedToast:        "相机权限被拒绝，请在系统设置中开启",
			PhotoLibraryUnavailableToast: "当前设备不支持照片图库选择",
		}
	}
	return mobileStrings{
		TabTransfer:       "Transfer",
		TabDevices:        "Devices",
		TabSettings:       "Settings",
		Back:              "Back",
		ScanPair:          "Scan QR",
		ShowMyQR:          "My QR",
		PastePairCode:     "Paste Code",
		MyQRTitle:         "My QR Code",
		JoinByCodeTitle:   "Enter Pairing Code",
		InputPlaceholder:  "Message or file",
		SearchPlaceholder: "Search",
		OnlineCount: func(n int) string {
			if n <= 0 {
				return "Offline"
			}
			return itoaSmall(n) + " online"
		},
		OfflineLabel:     "Offline",
		PairedSection:    "Paired Devices",
		Copy:             "Copy",
		SaveFile:         "Open / Save",
		Delete:           "Delete",
		Cancel:           "Cancel",
		ConfirmClear:     "Clear All History",
		DirectAddrHint:   "Custom IP:Port",
		Save:             "Save",
		Saved:            "Saved",
		Appearance:       "Appearance",
		Network:          "Network & Transfer",
		DataSection:      "Data & Storage",
		About:            "About & Feedback",
		EditDeviceName:   "Rename Device",
		DeviceNameHint:   "Enter device name",
		ProjectHomepage:  "Project Homepage",
		GitHubRepo:       "GitHub Repository",
		IssueFeedback:    "Report an Issue",
		AutoLANDirect:    "Prefer LAN Direct",
		AutoLANDirectSub: "Faster direct transfer on the same LAN",
		CustomDERPSubOff: "Using default relay nodes",
		ClearHistory:     "Clear Local History",
		ClearHistorySub:  "Remove cached messages on this device",
		SettingsFooter:   "TailChat · Encrypted P2P File Transfer",
		PullRefreshing:   "Refreshing...",
		EmptyTitle:       "Ready to Transfer",
		EmptySubtitle:    "Tap Devices in the top right to pair a computer and transfer files",
		NoDevices:          "No paired devices yet",
		QRScanning:         "Opening camera...",
		UpdateSection:      "Software Update",
		UpdateTitle:        "App Version",
		UpdateCheckBtn:     "Check",
		UpdateInstallBtn:   "Update",
		UpdateDownloadBtn:  "Download",
		UpdatePermHint:     "Enable 'Install unknown apps', then tap Update again",
		UpdateBannerAvailF: "v%s available",
		SwitchChannel:      "Switch Channel",
		ChannelsSheetTitle: "Channels",
		NewChannel:         "New Channel",
		RenameChannel:      "Rename",
		RenameChannelTitle: "Rename Channel",
		DeleteChannel:      "Delete Channel",
		MemberCount: func(n int) string {
			if n == 1 {
				return "1 member"
			}
			return itoaSmall(n) + " members"
		},
		NotInChannelF:         "Not in this channel · %d",
		ChannelMemberAdd:      "Add",
		ChannelMemberAdding:   "Adding…",
		RemoveFromChannel:     "Remove from channel",
		UnpairDevice:          "Unpair",
		UnpairConfirm:         "Confirm unpair",
		UnpairTitleF:          "Unpair \"%s\"?",
		UnpairBody:            "It leaves every channel and has to be paired again by scanning.",
		DirectAddr:            "Direct address",
		DirectAddrF:           "Direct address: %s",
		ClearChannelTitleF:           "Clear \"%s\" History",
		ClearChannelSubF:             "Clear \"%s\" history (keeps local files)",
		ConfirmClearChannelF:         "Clear #%s History",
		AttachChooseFile:             "Choose File",
		AttachTakePhoto:              "Take Photo",
		AttachPhotoLibrary:           "Photo Library",
		CameraUnavailableToast:       "Camera unavailable on this device",
		CameraPermDeniedToast:        "Camera permission denied. Enable camera in Settings.",
		PhotoLibraryUnavailableToast: "Photo library unavailable on this device",
	}
}

func itoaSmall(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [16]byte
	i := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
