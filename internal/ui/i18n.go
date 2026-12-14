package ui

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"tailchat/internal/model"
)

// Locale represents a resolved UI display language.
type Locale string

const (
	LocaleEN Locale = "en"
	LocaleZH Locale = "zh"
)

var (
	systemLocaleMu      sync.RWMutex
	systemLocaleReady   bool
	cachedSystemLocale  Locale
	runtimeSystemLocale Locale

	// systemLocaleDetector can be overridden in tests for deterministic Auto resolution.
	systemLocaleDetector = detectSystemLocaleCached

	// platformLocaleDetector queries OS-native locale APIs (overridable in tests).
	platformLocaleDetector = detectPlatformLocale
)

// SetRuntimeSystemLocale records the OS preferred language tags supplied by the native
// host runtime (e.g. mygo.App.PreferredLanguages on iOS, Android, macOS, Windows, Linux).
// This enables automatic locale detection on mobile platforms where POSIX env vars are unset.
func SetRuntimeSystemLocale(tags ...string) {
	var resolved Locale
	for _, tag := range tags {
		raw := strings.TrimSpace(tag)
		if isNeutralLocaleEnv(raw) {
			continue
		}
		resolved = parseSystemLocale(raw)
		break
	}
	systemLocaleMu.Lock()
	runtimeSystemLocale = resolved
	systemLocaleReady = false
	systemLocaleMu.Unlock()
}

// resolvedAppLocale resolves the active app locale. Mobile platforms always follow
// the OS system language (falling back to English), while desktop honors user preference.
func resolvedAppLocale(pref string) Locale {
	if !isDesktopPlatform() {
		return ResolveLocale(model.LanguageAuto)
	}
	return ResolveLocale(pref)
}

// ResolveLocale resolves a user language preference ("auto", "en", "zh") to a concrete UI Locale.
// Unknown values default to "auto"; unsupported system locales fall back to English (LocaleEN).
func ResolveLocale(pref string) Locale {
	switch model.NormalizeLanguage(pref) {
	case model.LanguageChinese:
		return LocaleZH
	case model.LanguageEnglish:
		return LocaleEN
	default:
		if systemLocaleDetector != nil {
			if loc := systemLocaleDetector(); loc == LocaleZH || loc == LocaleEN {
				return loc
			}
		}
		return LocaleEN
	}
}

func detectSystemLocaleCached() Locale {
	systemLocaleMu.RLock()
	if systemLocaleReady {
		loc := cachedSystemLocale
		systemLocaleMu.RUnlock()
		return loc
	}
	systemLocaleMu.RUnlock()

	loc := detectSystemLocale()
	systemLocaleMu.Lock()
	cachedSystemLocale = loc
	systemLocaleReady = true
	systemLocaleMu.Unlock()
	return loc
}

func detectSystemLocale() Locale {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE"} {
		raw := strings.TrimSpace(os.Getenv(key))
		if isNeutralLocaleEnv(raw) {
			continue
		}
		return parseSystemLocale(raw)
	}

	systemLocaleMu.RLock()
	rtLoc := runtimeSystemLocale
	systemLocaleMu.RUnlock()
	if rtLoc == LocaleZH || rtLoc == LocaleEN {
		return rtLoc
	}

	if platformLocaleDetector != nil {
		if raw := strings.TrimSpace(platformLocaleDetector()); !isNeutralLocaleEnv(raw) {
			return parseSystemLocale(raw)
		}
	}

	return LocaleEN
}

// isNeutralLocaleEnv reports whether a locale env value is empty or contains only
// POSIX neutral identifiers (such as "C", "POSIX", "C.UTF-8", "POSIX.UTF-8").
func isNeutralLocaleEnv(raw string) bool {
	for _, part := range strings.Split(raw, ":") {
		s := normalizeLocaleToken(part)
		if s != "" && s != "c" && s != "posix" {
			return false
		}
	}
	return true
}

func normalizeLocaleToken(part string) string {
	s := strings.ToLower(strings.TrimSpace(part))
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	return strings.ReplaceAll(s, "_", "-")
}

func extractFirstAppleLanguage(out string) string {
	for _, line := range strings.Split(out, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || s == "(" || s == ")" {
			continue
		}
		s = strings.Trim(s, `", `)
		if s != "" {
			return s
		}
	}
	return ""
}

// extractFirstUTF16MultiString extracts the first non-empty NUL-terminated string
// from a Windows double-NUL-terminated UTF-16 multi-string buffer (REG_MULTI_SZ / PZZWSTR).
func extractFirstUTF16MultiString(buf []uint16) string {
	start := 0
	for i, r := range buf {
		if r == 0 {
			if i == start {
				// Double NUL (or leading NUL) terminates the multi-string.
				return ""
			}
			if s := strings.TrimSpace(string(utf16.Decode(buf[start:i]))); s != "" {
				return s
			}
			start = i + 1
		}
	}
	if start < len(buf) {
		return strings.TrimSpace(string(utf16.Decode(buf[start:])))
	}
	return ""
}

// langIDToLocaleTag maps a Win32 LANGID primary language identifier to a locale tag.
func langIDToLocaleTag(langID uint16) string {
	if langID == 0 {
		return ""
	}
	// Primary language ID occupies the low 10 bits; LANG_CHINESE == 0x04.
	if langID&0x03FF == 0x04 {
		return "zh"
	}
	return "en"
}

// parseSystemLocale maps any OS locale identifier to LocaleZH for Chinese locales
// and falls back to LocaleEN for all other or empty locales.
func parseSystemLocale(raw string) Locale {
	for _, part := range strings.Split(raw, ":") {
		s := normalizeLocaleToken(part)
		if s == "" || s == "c" || s == "posix" {
			continue
		}
		if s == "zh" || strings.HasPrefix(s, "zh-") {
			return LocaleZH
		}
		return LocaleEN
	}
	return LocaleEN
}

// uiStrings holds all localized user-facing UI strings.
type uiStrings struct {
	// Header
	SearchMessages     string
	PairedDevices      string
	SettingsAndDERP    string
	Pair               string
	PairNewDevice      string
	WinMinimize        string
	WinMaximize        string
	WinRestore         string
	WinClose           string

	// Search drawer
	SearchPlaceholder  string
	ClearSearch        string

	// Drop overlay & toast
	DropOverlayHint    string
	DismissToast       string

	// Empty state
	EmptyTitle         string
	EmptySubtitle      string
	SearchEmptyTitleF  string
	SearchEmptySub     string

	// Timeline & bubbles
	TodayPrefix        string
	YesterdayPrefix    string
	ThisDevice         string
	Copy               string
	PrivateCopy        string
	Delete             string
	FilePrefix         string
	TransferPausedF    string
	TransferFailedF    string
	FileSeedersOneF    string
	FileSeedersManyF   string
	ClickToDownload    string
	Blake3Verified     string
	ResumableTransfer  string
	TransferRetryHint  string
	TransferProgress   string
	OpenFile             string
	OpenFileDirectly     string
	ShowInFolder         string
	Pause                string
	Cancel               string
	Resume               string
	DownloadNow          string
	RetryDownload        string
	OpenFileFailedPref   string
	ShowInFolderFailPref string

	// Composer
	DropStripIdle      string
	DropStripActive    string
	AttachFiles        string
	SelectFilesTitle   string
	PasteClipboard     string
	PrivateCopyOn      string
	PrivateCopyOff     string
	ComposerPlace      string
	ComposerLabel      string
	Send               string
	SendTooltip        string
	CopyFailedPref     string
	CopiedPrivateToast string
	CopiedToast        string
	OpenDialogFailPref string
	ClipboardEmpty     string

	// Devices popover
	OnlyThisDevice      string
	OnlineCountBadgeF   string
	NoPairedDevices     string
	Offline             string
	CustomDirect        string
	LANDirect           string
	P2PDirect           string
	DERPRelay           string
	Connecting          string
	Remove              string
	CopyLANShort        string
	DirectListenerOff   string
	EditDirectIPTip     string
	CustomDirectTagF    string
	DeviceDirectTitle   string
	DeviceDirectHint    string
	DeviceDirectPlace   string
	DeviceDirectSave    string
	DeviceDirectReset   string
	DeviceAutoLANLabel  string
	DeviceDirectSavedF  string
	DeviceDirectCleared string
	ErrInvalidPeerDirect string

	// Pairing modal
	PairDeviceTitle    string
	Close              string
	TabScanQR          string
	TabJoinCode        string
	QRExpired          string
	Regenerate         string
	GeneratingQR       string
	ExpiresInF         string
	ExpiredBadge       string
	MeshHint           string
	QRCaption          string
	CopyPairCode       string
	CopiedPairCode     string
	PairSuccessTitle   string
	PairSuccessBodyF   string
	PairSuccessGeneric string
	PairSuccessDone    string
	PairSuccessAnother string
	CopyPairFailPref   string
	PairCodeCopied     string
	RefreshQR          string
	RefreshedQRToast   string
	JoinGroupTitle     string
	JoinGroupDesc      string
	JoinPlaceholder    string
	PairingCodeLabel   string
	PasteFromClipboard string
	ClipboardNoCode    string
	PastedPairCode     string
	JoinNow             string
	Joining             string
	PairConflictTitle   string
	PairConflictBodyF   string
	PairConflictConfirm string
	PairLegacyPeerF     string

	// Settings modal
	SettingsTitle      string
	TabGeneral         string
	TabTransfer        string
	TabNetwork         string
	TabAI              string
	TabAbout           string
	CloseSettings      string
	DeviceName         string
	MyDevicePlace      string
	Language           string
	LanguageAuto       string
	LanguageEnglish    string
	LanguageChinese    string
	Appearance         string
	ThemeAuto          string
	ThemeLight         string
	ThemeDark          string
	DownloadDirLabel   string
	DownloadDirPlace   string
	DownloadDirHint    string
	BrowseDir          string
	ChooseDirTitle     string
	ChooseDirFailPref  string
	DERPServer         string
	DERPHint           string
	DERPModeLabel      string
	DERPDefault        string
	DERPSelfHosted     string
	DERPCustomMap      string
	PreferredRegionID  string
	CustomDERPHost     string
	DERPPort           string
	STUNPort           string
	RegionName         string
	CustomNodePlace    string
	ApplyHotSwitchDERP string
	DirectConnTitle         string
	DirectConnHint          string
	DirectListenEnable      string
	DirectListenPort        string
	LocalLANAddrsLabel      string
	CopyLANAddr             string
	LANAddrCopiedToast      string
	PeerDirectIPsLabel      string
	PeerDirectIPHint        string
	PeerDirectAutoPlaceF    string
	PeerDirectEmptyPlace    string
	NoPeersForDirect        string
	SettingsPeerIPMovedHint string
	AutoDownloadMB          string
	DownloadLimitKBs   string
	TransferPolicyHint string
	MinimizeToTray     string
	ClearHistoryTitle  string
	ClearHistoryNote   string
	ClearAllBtn        string
	ClearConfirmTitle  string
	ClearConfirmBody   string
	ClearConfirmOK     string
	AppTagline         string
	GitHubRepoLabel    string
	SaveSettings       string

	// Desktop AI Integration settings tab
	AIIntegrationTitle  string
	AIIntegrationDesc   string
	AIEnableLabel       string
	AIStatusRunningF    string
	AIStatusStopped     string
	AIStatusErrorPref   string
	AIPortLabel         string
	AIApplyPort         string
	ErrInvalidAIPort    string
	AITokenTitle        string
	AITokenEmptyHint    string
	AICopyToken         string
	AIRegenerateToken   string
	AITokenCopied       string
	AITokenRegenerated  string
	AIQuickConnectTitle string
	AIEnableFirstHint   string
	AIMCPURLLabel       string
	AICopyURL           string
	AIURLCopied         string
	AICopyMCPConfig     string
	AIMCPConfigCopied   string
	AICopyCLI           string
	AICLICopied         string
	AICopyCurl          string
	AICurlCopied        string
	AIEnabledToast      string
	AIDisabledToast     string
	AIPortAppliedToast  string
	AIApplyFailPref     string
	AISkillTitle        string
	AISkillDesc         string
	AISkillPreview      string
	AICopySkillPrompt   string
	AISkillPromptCopied string

	// Settings validation errors
	ErrInvalidRegionID    string
	ErrInvalidDERPPort    string
	ErrInvalidSTUNPort    string
	ErrInvalidDirectPort  string
	ErrInvalidDirectAddrF string
	ErrInvalidAutoDL      string
	ErrInvalidRateLim     string
	ErrNeedCustomHost     string
	ErrNeedDERPMapURL     string

	// State toasts & errors
	ConnOffline         string
	ConnModeDERPF       string
	ConnModeF           string
	ConnDirectDERPF     string
	ConnDirectF         string
	ConnDERPF           string
	ToastSendFailPref   string
	ToastFileFailPref    string
	ToastSendingFilePref string
	ToastFileSentPref    string
	ToastPasteFailPref  string
	ToastSentPref       string
	ToastDelFailPref    string
	ToastClearFailPref  string
	ToastHistoryCleared string
	ToastDLFailPref     string
	ToastPauseFailPref  string
	ToastCancelFailPre  string
	ToastPairFailPref   string
	ErrEmptyPairCode    string
	ToastJoinFailPref   string
	ToastJoinedGroup    string
	ToastRevokeFailPre  string
	ToastRevokedDevice  string
	ToastSaveFailPref   string
	ToastDERPFailPref   string
	ToastDERPSwitched   string
	ToastSettingsSaved  string

	// Desktop tray & notifications
	TrayShowHide      string
	TrayQuickPair     string
	TrayQuit          string
	TrayTooltip       string
	NotifySharedFileF string
	NotifyNewMessage  string

	// Auto-update
	SoftwareUpdates       string
	CurrentVersionF       string
	CheckForUpdates       string
	CheckingUpdates       string
	UpToDate              string
	UpdateAvailableF      string
	UpdateBannerF         string
	UpdateNow             string
	ViewUpdate            string
	DownloadRelease       string
	UpdateModalTitle      string
	UpdateVersionCompareF string
	ReleaseNotesLabel     string
	NoReleaseNotes        string
	InstallingUpdate      string
	InstallingUpdatePctF  string
	UpdateCheckFailedPref  string
	UpdateInstallFailPref  string
	UpdateAllowInstallPerm string
	DismissUpdate         string
	OpenURLFailPref       string

	// Media preview & lightbox
	PreviewImage       string
	LoadingPreview     string
	DownloadAndPreview string
	MediaBadgeGIF      string
	MediaBadgeVideo    string
	MediaBadgeAudio    string
	PlayAudio          string
	PauseAudio         string
	PlayVideo          string
	AudioPlayFailPref  string
	ClosePreview       string
	ClickToZoomHint    string

	// Channels (Scheme D1)
	DefaultChannelName          string
	ChannelsTitle               string
	CreateChannelTip            string
	NewChannelTitle             string
	ChannelNameLabel            string
	ChannelNamePlace            string
	ChannelInitialMembers       string
	CreateChannelBtn            string
	AllDevicesBtn               string
	ToggleSidebar               string
	ChannelSettingsTitle        string
	ChannelSettingsTip          string
	ChannelRenameLabel          string
	ChannelRenameHintDefault    string
	SaveChannelNameBtn          string
	DeleteChannelBtn            string
	DeleteChannelNote           string
	DeleteChannelConfirmTitleF  string
	DeleteChannelConfirmBody    string
	ConfirmDeleteBtn            string
	ChannelMembersTitle         string
	ChannelMembersPillTip       string
	ChannelOnlineSummaryF       string
	PairDeviceToChannel         string
	PairTargetDefaultF          string
	PairTargetChannelF          string
	ClearChannelConfirmTitleF   string
	ClearChannelConfirmBodyF    string
	ErrChannelNameEmpty         string
	ErrChannelMinOneMember      string
	ToastChannelCreatedF        string
	ToastChannelCreateFailPref  string
	ToastChannelRenamed         string
	ToastChannelRenameFailPref  string
	ToastChannelDeleted         string
	ToastChannelDeleteFailPref  string
	ToastChannelMemberFailPref  string
	ChannelEmptyTitleF          string
	ChannelEmptySubtitle        string
}

var stringsEN = uiStrings{
	SearchMessages:     "Search messages",
	PairedDevices:      "Paired Devices",
	SettingsAndDERP:    "Settings & DERP",
	Pair:               "Pair",
	PairNewDevice:      "Pair New Device",
	WinMinimize:        "Minimize",
	WinMaximize:        "Maximize",
	WinRestore:         "Restore",
	WinClose:           "Close window",

	SearchPlaceholder:  "Search text or filenames…",
	ClearSearch:        "Clear search",

	DropOverlayHint:    "Drop files to broadcast to all paired devices",
	DismissToast:       "Dismiss",

	EmptyTitle:         "Sync text & files across your devices",
	EmptySubtitle:      "Type below, drop any file here, or click Pair in the top-right to connect devices.",
	SearchEmptyTitleF:  "No messages matching %q",
	SearchEmptySub:     "Try a different keyword or filename.",

	TodayPrefix:        "Today ",
	YesterdayPrefix:    "Yesterday ",
	ThisDevice:         "This device",
	Copy:               "Copy",
	PrivateCopy:        "Private copy",
	Delete:             "Delete",
	FilePrefix:         "File ",
	TransferPausedF:    "%s / %s · Paused",
	TransferFailedF:    "%s · Failed",
	FileSeedersOneF:    "%s · 1 seeder",
	FileSeedersManyF:   "%s · %d seeders",
	ClickToDownload:    "Click to download on demand",
	Blake3Verified:     "BLAKE3 verified",
	ResumableTransfer:  "Resumable transfer",
	TransferRetryHint:  "Interrupted · Retry anytime",
	TransferProgress:   "Transfer progress",
	OpenFile:             "Open",
	OpenFileDirectly:     "Click to open file",
	ShowInFolder:         "Show in Folder",
	Pause:                "Pause",
	Cancel:               "Cancel",
	Resume:               "Resume",
	DownloadNow:          "Download",
	RetryDownload:        "Retry",
	OpenFileFailedPref:   "Failed to open file: ",
	ShowInFolderFailPref: "Failed to reveal file: ",

	DropStripIdle:      "Drop files here or paste screenshots to broadcast to all devices",
	DropStripActive:    "Release to broadcast files to all devices",
	AttachFiles:        "Attach files",
	SelectFilesTitle:   "Select files to send",
	PasteClipboard:     "Paste clipboard",
	PrivateCopyOn:      "Private copy enabled (excluded from clipboard history)",
	PrivateCopyOff:     "Private copy disabled",
	ComposerPlace:      "Message, or drop files here…",
	ComposerLabel:      "Message input",
	Send:               "Send",
	SendTooltip:        "Send message (Enter)",
	CopyFailedPref:     "Copy failed: ",
	CopiedPrivateToast: "Copied privately (no history)",
	CopiedToast:        "Copied to clipboard",
	OpenDialogFailPref: "Failed to open file picker: ",
	ClipboardEmpty:     "Clipboard has no image, file, or text to send",

	OnlyThisDevice:       "This device",
	OnlineCountBadgeF:    "%d online",
	NoPairedDevices:      "No paired devices yet",
	Offline:              "Offline",
	CustomDirect:         "Custom Direct",
	LANDirect:            "LAN Direct",
	P2PDirect:            "P2P Direct",
	DERPRelay:            "DERP Relay",
	Connecting:           "Connecting…",
	Remove:               "Remove",
	CopyLANShort:         "Copy LAN",
	DirectListenerOff:    "LAN direct listener disabled",
	EditDirectIPTip:      "Configure custom direct IP",
	CustomDirectTagF:     "Custom: %s",
	DeviceDirectTitle:    "Custom Direct IP",
	DeviceDirectHint:     "Blank = auto, default :19840",
	DeviceDirectPlace:    "e.g. 192.168.1.50 or IP:port",
	DeviceDirectSave:     "Save",
	DeviceDirectReset:    "Reset Auto",
	DeviceAutoLANLabel:   "Auto LAN:",
	DeviceDirectSavedF:   "Saved custom direct IP (%s)",
	DeviceDirectCleared:  "Reset to auto LAN discovery",
	ErrInvalidPeerDirect: "Enter a valid IP or IP:port (e.g. 192.168.1.50)",

	PairDeviceTitle:    "Pair Device",
	Close:              "Close",
	TabScanQR:          "Scan QR",
	TabJoinCode:        "Enter Code",
	QRExpired:          "QR code expired",
	Regenerate:         "Regenerate",
	GeneratingQR:       "Generating QR code…",
	ExpiresInF:         "Expires in %d:%02d",
	ExpiredBadge:       "Expired",
	MeshHint:           "Pair once, sync across all devices",
	QRCaption:           "Scan with TailChat on your phone or tablet to connect both devices into the same group.",
	CopyPairCode:        "Copy Pairing Code",
	CopiedPairCode:      "Pairing Code Copied",
	PairSuccessTitle:    "Paired Successfully",
	PairSuccessBodyF:    "Paired with %s. Messages and files will sync automatically.",
	PairSuccessGeneric:  "New device added to your group. Messages and files will sync automatically.",
	PairSuccessDone:     "Done",
	PairSuccessAnother:  "Pair Another Device",
	CopyPairFailPref:    "Failed to copy pairing code: ",
	PairCodeCopied:      "Pairing code copied to clipboard",
	RefreshQR:           "Refresh QR code",
	RefreshedQRToast:    "Pairing QR code refreshed",
	JoinGroupTitle:      "Pair by Code",
	JoinGroupDesc:       "Paste the pairing code from another device to connect into the same device group.",
	JoinPlaceholder:     "Paste tailchat-pair://…",
	PairingCodeLabel:    "Pairing code",
	PasteFromClipboard:  "Paste",
	ClipboardNoCode:     "Clipboard is empty, copy a pairing code first",
	PastedPairCode:      "Pairing code pasted from clipboard",
	JoinNow:             "Join Now",
	Joining:             "Joining…",
	PairConflictTitle:   "Switch Device Group?",
	PairConflictBodyF:   "This device belongs to a group (%d devices), while %s belongs to another group (%d devices). Joining will leave your current group and clear its devices and channels.",
	PairConflictConfirm: "Leave Current & Join",
	PairLegacyPeerF:     "%s is running an older TailChat version and cannot be added automatically. Update it or enter this device's pairing code there.",

	SettingsTitle:      "Settings",
	TabGeneral:         "General",
	TabTransfer:        "Transfer",
	TabNetwork:         "Network",
	TabAI:              "AI",
	TabAbout:           "About",
	CloseSettings:      "Close settings",
	DeviceName:         "Device Name",
	MyDevicePlace:      "My Device",
	Language:           "Language",
	LanguageAuto:       "Auto",
	LanguageEnglish:    "English",
	LanguageChinese:    "中文",
	Appearance:         "Appearance",
	ThemeAuto:          "System",
	ThemeLight:         "Light",
	ThemeDark:          "Dark",
	DownloadDirLabel:   "File Storage Path",
	DownloadDirPlace:   "~/Downloads",
	DownloadDirHint:    "Received files are saved here; leave empty for default",
	BrowseDir:          "Browse",
	ChooseDirTitle:     "Choose File Storage Folder",
	ChooseDirFailPref:  "Failed to choose folder: ",
	DERPServer:         "DERP Relay Server",
	DERPHint:           "Encrypted traffic falls back to DERP relay when direct P2P is unavailable.",
	DERPModeLabel:      "DERP Mode",
	DERPDefault:        "Default tailcat",
	DERPSelfHosted:     "Self-hosted",
	DERPCustomMap:      "Custom Map",
	PreferredRegionID:  "Preferred Region ID",
	CustomDERPHost:     "Self-hosted DERP host",
	DERPPort:           "DERP port",
	STUNPort:           "STUN port",
	RegionName:         "Region name",
	CustomNodePlace:    "Custom node",
	ApplyHotSwitchDERP:      "Apply & Hot-Switch DERP",
	DirectConnTitle:         "LAN & Custom Direct",
	DirectConnHint:          "Tries encrypted direct TCP first (Custom IP > Auto LAN), falling back to DERP seamlessly.",
	DirectListenEnable:      "Listen for direct connections",
	DirectListenPort:        "Port",
	LocalLANAddrsLabel:      "This device LAN:",
	CopyLANAddr:             "Copy",
	LANAddrCopiedToast:      "Local direct address copied",
	PeerDirectIPsLabel:      "Custom Peer IP (optional)",
	PeerDirectIPHint:        "Leave blank for auto LAN discovery. Supports IP or IP:port (default 19840).",
	PeerDirectAutoPlaceF:    "Auto: %s",
	PeerDirectEmptyPlace:    "e.g. 192.168.1.10",
	NoPeersForDirect:        "Pair another device first to configure custom direct IPs.",
	SettingsPeerIPMovedHint: "Per-device custom direct IPs can be configured directly in the Paired Devices list.",
	AutoDownloadMB:          "Auto-download (MB)",
	DownloadLimitKBs:        "Speed limit (KB/s)",
	TransferPolicyHint:      "Files above the threshold wait for manual download; 0 = unlimited speed.",
	MinimizeToTray:          "Minimize to tray when closing window",
	ClearHistoryTitle:       "Clear Current Channel History",
	ClearHistoryNote:        "Clears messages in the current channel across its members; other channels and local files stay intact",
	ClearAllBtn:             "Clear Channel",
	ClearConfirmTitle:       "Clear all chat history?",
	ClearConfirmBody:        "This will sync and clear chat history on this device and all paired devices, while keeping locally saved files.",
	ClearConfirmOK:          "Clear All",
	AppTagline:              "Private P2P Device Mesh",
	GitHubRepoLabel:         "GitHub",
	SaveSettings:            "Save",

	AIIntegrationTitle:  "AI Integration (Send-Only)",
	AIIntegrationDesc:   "Allow local AI tools to send text and files to TailChat via MCP, CLI, or local HTTP API. Reading or deleting history is disabled.",
	AIEnableLabel:       "Enable local AI service",
	AIStatusRunningF:    "Running · %s",
	AIStatusStopped:     "Disabled",
	AIStatusErrorPref:   "Failed · ",
	AIPortLabel:         "Loopback Port",
	AIApplyPort:         "Apply",
	ErrInvalidAIPort:    "Invalid port (must be 1024–65535)",
	AITokenTitle:        "Access Token (Bearer)",
	AITokenEmptyHint:    "Enable AI service to auto-generate a token",
	AICopyToken:         "Copy Token",
	AIRegenerateToken:   "Regenerate",
	AITokenCopied:       "AI token copied",
	AITokenRegenerated:  "AI token regenerated",
	AIQuickConnectTitle: "Quick Connect (MCP & CLI)",
	AIEnableFirstHint:   "Enable the local AI service above to copy ready-to-use MCP and curl configs.",
	AIMCPURLLabel:       "MCP URL:",
	AICopyURL:           "Copy URL",
	AIURLCopied:         "MCP URL copied",
	AICopyMCPConfig:     "Copy MCP Config (JSON)",
	AIMCPConfigCopied:   "MCP config JSON copied",
	AICopyCLI:           "Copy CLI Command",
	AICLICopied:         "CLI command copied",
	AICopyCurl:          "Copy curl Example",
	AICurlCopied:        "curl example copied",
	AIEnabledToast:      "Local AI service enabled",
	AIDisabledToast:     "Local AI service disabled",
	AIPortAppliedToast:  "AI service port updated",
	AIApplyFailPref:     "AI service error: ",
	AISkillTitle:        "Install AI Skill",
	AISkillDesc:         "Copy and send this line to your AI assistant to install the TailChat skill automatically.",
	AISkillPreview:      "Please install this skill: https://raw.githubusercontent.com/jae-jae/tailchat/main/skills/tailchat-send/SKILL.md",
	AICopySkillPrompt:   "Copy Install Skill Prompt",
	AISkillPromptCopied: "Install Skill prompt copied — paste it to your AI assistant",

	ErrInvalidRegionID:    "Invalid Region ID",
	ErrInvalidDERPPort:    "Invalid DERP port",
	ErrInvalidSTUNPort:    "Invalid STUN port",
	ErrInvalidDirectPort:  "Invalid direct listen port (1–65535)",
	ErrInvalidDirectAddrF: "Invalid direct address (%s): %s",
	ErrInvalidAutoDL:      "Invalid auto-download threshold (MB)",
	ErrInvalidRateLim:     "Invalid download speed limit (KB/s)",
	ErrNeedCustomHost:     "Please enter a self-hosted derper hostname or IP",
	ErrNeedDERPMapURL:     "Please enter a custom DERPMap URL",

	ConnOffline:         "Offline · Waiting for peers",
	ConnModeDERPF:       "%d online · %s + DERP",
	ConnModeF:           "%d online · %s",
	ConnDirectDERPF:     "%d online · P2P Direct + DERP",
	ConnDirectF:         "%d online · P2P Direct",
	ConnDERPF:           "%d online · DERP Relay",
	ToastSendFailPref:   "Send failed: ",
	ToastFileFailPref:    "File send failed: ",
	ToastSendingFilePref: "Sending file: ",
	ToastFileSentPref:    "Sent file: ",
	ToastPasteFailPref:  "Failed to send pasted content: ",
	ToastSentPref:       "Sent ",
	ToastDelFailPref:    "Delete failed: ",
	ToastClearFailPref:  "Failed to clear chat history: ",
	ToastHistoryCleared: "Chat history cleared",
	ToastDLFailPref:     "Download failed: ",
	ToastPauseFailPref:  "Pause failed: ",
	ToastCancelFailPre:  "Cancel failed: ",
	ToastPairFailPref:   "Failed to create pairing code: ",
	ErrEmptyPairCode:    "Pairing code cannot be empty",
	ToastJoinFailPref:   "Failed to join group: ",
	ToastJoinedGroup:    "Joined device group",
	ToastRevokeFailPre:  "Failed to remove device: ",
	ToastRevokedDevice:  "Device removed",
	ToastSaveFailPref:   "Failed to save settings: ",
	ToastDERPFailPref:   "Failed to switch DERP: ",
	ToastDERPSwitched:   "DERP server switched",
	ToastSettingsSaved:  "Settings saved",

	TrayShowHide:       "Show / Hide TailChat",
	TrayQuickPair:      "Quick Pair…",
	TrayQuit:           "Quit TailChat",
	TrayTooltip:        "TailChat — Private P2P Device Mesh",
	NotifySharedFileF:  "Shared file: %s (%s)",
	NotifyNewMessage:   "New message received",

	SoftwareUpdates:       "Software Updates",
	CurrentVersionF:       "Current version: v%s",
	CheckForUpdates:       "Check for Updates",
	CheckingUpdates:       "Checking…",
	UpToDate:              "You're up to date",
	UpdateAvailableF:      "Update available: v%s",
	UpdateBannerF:         "TailChat v%s is available",
	UpdateNow:             "Update & Restart",
	ViewUpdate:            "View Update",
	DownloadRelease:       "Download Release",
	UpdateModalTitle:      "Software Update",
	UpdateVersionCompareF: "v%s → v%s",
	ReleaseNotesLabel:     "Release Notes",
	NoReleaseNotes:        "Includes new features and stability improvements.",
	InstallingUpdate:      "Downloading & installing update…",
	InstallingUpdatePctF:  "Downloading update… %d%%",
	UpdateCheckFailedPref:  "Update check failed: ",
	UpdateInstallFailPref:  "Update failed: ",
	UpdateAllowInstallPerm: "Allow 'Install unknown apps' for TailChat, then tap Update again",
	DismissUpdate:         "Dismiss",
	OpenURLFailPref:       "Failed to open link: ",

	PreviewImage:       "Preview image",
	LoadingPreview:     "Loading preview…",
	DownloadAndPreview: "Download & Preview",
	MediaBadgeGIF:      "GIF",
	MediaBadgeVideo:    "VIDEO",
	MediaBadgeAudio:    "AUDIO",
	PlayAudio:          "Play audio",
	PauseAudio:         "Pause audio",
	PlayVideo:          "Open video",
	AudioPlayFailPref:  "Cannot play audio: ",
	ClosePreview:       "Close preview",
	ClickToZoomHint:    "Click image to zoom",

	DefaultChannelName:         "General",
	ChannelsTitle:              "Channels",
	CreateChannelTip:           "Create Channel",
	NewChannelTitle:            "New Channel",
	ChannelNameLabel:           "Channel Name",
	ChannelNamePlace:           "e.g. Work, Photos, Media…",
	ChannelInitialMembers:      "Members",
	CreateChannelBtn:           "Create",
	AllDevicesBtn:              "All Devices",
	ToggleSidebar:              "Toggle Channels Sidebar",
	ChannelSettingsTitle:       "Channel Settings",
	ChannelSettingsTip:         "Channel settings",
	ChannelRenameLabel:         "Channel Name",
	ChannelRenameHintDefault:   "Leave blank to use default localized name (General).",
	SaveChannelNameBtn:         "Save",
	DeleteChannelBtn:           "Delete Channel",
	DeleteChannelNote:          "Permanently hide this channel on all devices",
	DeleteChannelConfirmTitleF: "Delete #%s?",
	DeleteChannelConfirmBody:   "This will remove the channel and hide it on all paired devices.",
	ConfirmDeleteBtn:           "Delete",
	ChannelMembersTitle:        "Channel Members",
	ChannelMembersPillTip:      "Manage channel members",
	ChannelOnlineSummaryF:      "%d/%d online",
	PairDeviceToChannel:        "Pair Device to Channel",
	PairTargetDefaultF:         "Will join: %s",
	PairTargetChannelF:         "Will join: %s + %s",
	ClearChannelConfirmTitleF:  "Clear chat history in #%s?",
	ClearChannelConfirmBodyF:   "This will sync and clear chat history in #%s on this device and all paired devices, while keeping locally saved files.",
	ErrChannelNameEmpty:        "Channel name cannot be empty",
	ErrChannelMinOneMember:     "Channel must keep at least 1 member",
	ToastChannelCreatedF:       "Created #%s",
	ToastChannelCreateFailPref: "Failed to create channel: ",
	ToastChannelRenamed:        "Channel renamed",
	ToastChannelRenameFailPref: "Failed to rename channel: ",
	ToastChannelDeleted:        "Channel deleted",
	ToastChannelDeleteFailPref: "Failed to delete channel: ",
	ToastChannelMemberFailPref: "Failed to update channel members: ",
	ChannelEmptyTitleF:         "No messages in #%s yet",
	ChannelEmptySubtitle:       "Type below or drop files here to share with channel members.",
}

var stringsZH = uiStrings{
	SearchMessages:     "搜索消息",
	PairedDevices:      "已配对设备",
	SettingsAndDERP:    "设置与 DERP",
	Pair:               "配对",
	PairNewDevice:      "配对新设备",
	WinMinimize:        "最小化",
	WinMaximize:        "最大化",
	WinRestore:         "还原窗口",
	WinClose:           "关闭窗口",

	SearchPlaceholder:  "搜索文字或文件名…",
	ClearSearch:        "清除搜索",

	DropOverlayHint:    "松开鼠标，将文件广播给所有已配对设备",
	DismissToast:       "关闭提示",

	EmptyTitle:         "随时跨设备同步文字与文件",
	EmptySubtitle:      "在下方输入文字、直接拖入任意文件到此窗口，或点击右上角「配对」按钮快速配对。",
	SearchEmptyTitleF:  "未找到包含 %q 的消息",
	SearchEmptySub:     "试试更换关键词或文件名重新搜索。",

	TodayPrefix:        "今天 ",
	YesterdayPrefix:    "昨天 ",
	ThisDevice:         "本机",
	Copy:               "复制",
	PrivateCopy:        "隐私复制",
	Delete:             "删除",
	FilePrefix:         "文件 ",
	TransferPausedF:    "%s / %s · 已暂停",
	TransferFailedF:    "%s · 传输失败",
	FileSeedersOneF:    "%s · 1 台设备有源",
	FileSeedersManyF:   "%s · %d 台设备有源",
	ClickToDownload:    "点击按需下载",
	Blake3Verified:     "BLAKE3 校验通过",
	ResumableTransfer:  "支持断点续传",
	TransferRetryHint:  "传输中断 · 可重新下载",
	TransferProgress:   "传输进度",
	OpenFile:             "打开文件",
	OpenFileDirectly:     "点击直接打开文件",
	ShowInFolder:         "打开所在目录",
	Pause:                "暂停",
	Cancel:               "取消",
	Resume:               "继续",
	DownloadNow:          "立即下载",
	RetryDownload:        "重试下载",
	OpenFileFailedPref:   "无法打开文件：",
	ShowInFolderFailPref: "无法打开所在目录：",

	DropStripIdle:      "拖入任意文件到此窗口，或点击粘贴截图广播给所有设备",
	DropStripActive:    "松开鼠标立即广播文件给所有设备",
	AttachFiles:        "选择文件",
	SelectFilesTitle:   "选择要发送的文件",
	PasteClipboard:     "粘贴剪贴板",
	PrivateCopyOn:      "已开启隐私复制（不写入剪贴板历史）",
	PrivateCopyOff:     "已关闭隐私复制",
	ComposerPlace:      "发消息，或直接拖入文件…",
	ComposerLabel:      "输入消息",
	Send:               "发送",
	SendTooltip:        "发送消息 (Enter)",
	CopyFailedPref:     "复制失败：",
	CopiedPrivateToast: "已隐私复制（不留历史）",
	CopiedToast:        "已复制到剪贴板",
	OpenDialogFailPref: "打开文件选择器失败：",
	ClipboardEmpty:     "剪贴板中没有可发送的图片、文件或文字",

	OnlyThisDevice:       "仅本机",
	OnlineCountBadgeF:    "%d 台在线",
	NoPairedDevices:      "暂无已配对设备",
	Offline:              "离线",
	CustomDirect:         "IP 直连",
	LANDirect:            "局域网直连",
	P2PDirect:            "P2P 直连",
	DERPRelay:            "DERP 中继",
	Connecting:           "正在连接…",
	Remove:               "移除",
	CopyLANShort:         "复制 LAN",
	DirectListenerOff:    "局域网直连监听已关闭",
	EditDirectIPTip:      "配置自定义直连 IP",
	CustomDirectTagF:     "自定义: %s",
	DeviceDirectTitle:    "自定义直连 IP",
	DeviceDirectHint:     "留空走自动发现，默认端口 19840",
	DeviceDirectPlace:    "如 192.168.1.50 或 IP:端口",
	DeviceDirectSave:     "保存",
	DeviceDirectReset:    "恢复自动",
	DeviceAutoLANLabel:   "自动发现：",
	DeviceDirectSavedF:   "已保存自定义直连 IP（%s）",
	DeviceDirectCleared:  "已恢复自动发现直连",
	ErrInvalidPeerDirect: "请输入有效的 IP 或 IP:端口（如 192.168.1.50）",

	PairDeviceTitle:    "配对设备",
	Close:              "关闭",
	TabScanQR:          "扫码配对",
	TabJoinCode:        "输入配对码加入",
	QRExpired:          "配对二维码已过期",
	Regenerate:         "重新生成",
	GeneratingQR:       "正在生成二维码…",
	ExpiresInF:         "有效剩余 %d:%02d",
	ExpiredBadge:       "已过期",
	MeshHint:           "一次配对，全群自动互通",
	QRCaption:           "用手机或平板上的 TailChat 扫一扫，即可把两台设备连入同一个设备群。",
	CopyPairCode:        "一键复制配对码",
	CopiedPairCode:      "已复制配对码",
	PairSuccessTitle:    "配对成功",
	PairSuccessBodyF:    "已与 %s 完成配对，消息和文件将自动同步。",
	PairSuccessGeneric:  "新设备已加入你的设备组，消息和文件将自动同步。",
	PairSuccessDone:     "完成",
	PairSuccessAnother:  "继续配对其他设备",
	CopyPairFailPref:    "复制配对码失败：",
	PairCodeCopied:      "配对码已复制到剪贴板",
	RefreshQR:           "刷新二维码",
	RefreshedQRToast:    "已刷新配对二维码",
	JoinGroupTitle:      "通过配对码连接",
	JoinGroupDesc:       "粘贴另一台设备的配对码，系统会自动把两台设备连入同一个设备群。",
	JoinPlaceholder:     "粘贴 tailchat-pair://…",
	PairingCodeLabel:    "配对码",
	PasteFromClipboard:  "从剪贴板粘贴",
	ClipboardNoCode:     "剪贴板为空，请先复制配对码",
	PastedPairCode:      "已从剪贴板填入配对码",
	JoinNow:             "立即加入",
	Joining:             "加入中…",
	PairConflictTitle:   "切换设备群？",
	PairConflictBodyF:   "当前设备所在群组有 %d 台设备，%s 属于另一群组（%d 台设备）。确认加入将退出当前群组，并清理旧群的设备与频道。",
	PairConflictConfirm: "退出旧群并加入",
	PairLegacyPeerF:     "%s 的 TailChat 版本较旧，无法直接拉入当前设备群。请升级对方应用，或在对方设备上输入本机配对码。",

	SettingsTitle:      "设置",
	TabGeneral:         "通用",
	TabTransfer:        "传输",
	TabNetwork:         "网络",
	TabAI:              "AI",
	TabAbout:           "关于",
	CloseSettings:      "关闭设置",
	DeviceName:         "设备名称",
	MyDevicePlace:      "我的设备",
	Language:           "语言",
	LanguageAuto:       "自动",
	LanguageEnglish:    "English",
	LanguageChinese:    "中文",
	Appearance:         "外观主题",
	ThemeAuto:          "跟随系统",
	ThemeLight:         "浅色",
	ThemeDark:          "深色",
	DownloadDirLabel:   "文件存储路径",
	DownloadDirPlace:   "~/Downloads",
	DownloadDirHint:    "接收的文件将保存到此目录，留空使用默认下载目录",
	BrowseDir:          "选择目录",
	ChooseDirTitle:     "选择文件存储目录",
	ChooseDirFailPref:  "选择目录失败：",
	DERPServer:         "DERP 中继服务器",
	DERPHint:           "P2P 直连受限时，加密流量将自动经由 DERP 中继转发。",
	DERPModeLabel:      "DERP 模式",
	DERPDefault:        "默认 tailcat",
	DERPSelfHosted:     "自建 derper",
	DERPCustomMap:      "自定义 DERPMap",
	PreferredRegionID:  "首选 Region ID",
	CustomDERPHost:     "自建 DERP 域名",
	DERPPort:           "DERP 端口",
	STUNPort:           "STUN 端口",
	RegionName:         "区域名称",
	CustomNodePlace:    "自建节点",
	ApplyHotSwitchDERP:      "应用并热切 DERP",
	DirectConnTitle:         "局域网 / 自定义直连",
	DirectConnHint:          "优先尝试加密直连（自定义 IP > 自动发现局域网 IP），不可达时自动无缝回退至 DERP 中继。",
	DirectListenEnable:      "启用局域网/自定义直连监听",
	DirectListenPort:        "端口",
	LocalLANAddrsLabel:      "本机局域网地址：",
	CopyLANAddr:             "复制",
	LANAddrCopiedToast:      "已复制本机直连地址",
	PeerDirectIPsLabel:      "设备自定义直连 IP（可选）",
	PeerDirectIPHint:        "留空则自动发现；支持填写 IP 或 IP:端口（默认 19840）。",
	PeerDirectAutoPlaceF:    "自动：%s",
	PeerDirectEmptyPlace:    "如 192.168.1.10",
	NoPeersForDirect:        "配对其他设备后，可在此为每台设备配置自定义直连 IP。",
	SettingsPeerIPMovedHint: "逐设备的自定义直连 IP 请在顶部「已配对设备」列表中直接点击配置。",
	AutoDownloadMB:          "自动下载阈值 (MB)",
	DownloadLimitKBs:        "下载限速 (KB/s)",
	TransferPolicyHint:      "超过阈值的文件需手动点击下载；限速填 0 表示不限速。",
	MinimizeToTray:          "关闭窗口时最小化到托盘",
	ClearHistoryTitle:       "清空当前频道聊天记录",
	ClearHistoryNote:        "仅同步清空当前频道的聊天记录，其他频道与本地文件不受影响",
	ClearAllBtn:             "清空本频道",
	ClearConfirmTitle:       "确认清空所有聊天记录？",
	ClearConfirmBody:        "此操作将同步清空当前设备及所有已配对设备的聊天记录，但会保留本地已保存的文件。",
	ClearConfirmOK:          "确认清空",
	AppTagline:              "私有 P2P 设备互联",
	GitHubRepoLabel:         "GitHub",
	SaveSettings:            "保存设置",

	AIIntegrationTitle:  "AI 集成（仅发送）",
	AIIntegrationDesc:   "允许本机 AI 工具通过 MCP、CLI 或本地 HTTP API 向 TailChat 发送文本与文件，不开放历史读取与删除。",
	AIEnableLabel:       "启用本地 AI 服务",
	AIStatusRunningF:    "运行中 · %s",
	AIStatusStopped:     "未启用",
	AIStatusErrorPref:   "启动失败 · ",
	AIPortLabel:         "本机端口",
	AIApplyPort:         "应用",
	ErrInvalidAIPort:    "端口无效（需在 1024–65535 之间）",
	AITokenTitle:        "访问凭证（Bearer Token）",
	AITokenEmptyHint:    "启用本地 AI 服务后将自动生成访问凭证",
	AICopyToken:         "复制 Token",
	AIRegenerateToken:   "重新生成",
	AITokenCopied:       "已复制 AI 访问凭证",
	AITokenRegenerated:  "已重新生成 AI 访问凭证",
	AIQuickConnectTitle: "快速接入（MCP & CLI）",
	AIEnableFirstHint:   "请先启用上方本地 AI 服务，再一键复制 MCP 或 curl 接入配置。",
	AIMCPURLLabel:       "MCP 地址：",
	AICopyURL:           "复制 URL",
	AIURLCopied:         "已复制 MCP 地址",
	AICopyMCPConfig:     "复制 MCP 配置 (JSON)",
	AIMCPConfigCopied:   "已复制 MCP 配置 JSON",
	AICopyCLI:           "复制 CLI 命令",
	AICLICopied:         "已复制 CLI 命令",
	AICopyCurl:          "复制 curl 示例",
	AICurlCopied:        "已复制 curl 示例",
	AIEnabledToast:      "已启用本地 AI 服务",
	AIDisabledToast:     "已关闭本地 AI 服务",
	AIPortAppliedToast:  "已应用 AI 服务端口",
	AIApplyFailPref:     "AI 服务操作失败：",
	AISkillTitle:        "安装 AI Skill",
	AISkillDesc:         "复制下方这句话发给你的 AI 助手，即可自动安装 TailChat Skill。",
	AISkillPreview:      "请帮我安装这个 Skill：https://raw.githubusercontent.com/jae-jae/tailchat/main/skills/tailchat-send/SKILL.md",
	AICopySkillPrompt:   "复制安装 Skill 提示词",
	AISkillPromptCopied: "已复制安装 Skill 提示词，发送给 AI 即可自动安装",

	ErrInvalidRegionID:    "Region ID 无效",
	ErrInvalidDERPPort:    "DERP 端口无效",
	ErrInvalidSTUNPort:    "STUN 端口无效",
	ErrInvalidDirectPort:  "直连监听端口无效（1–65535）",
	ErrInvalidDirectAddrF: "直连地址无效（%s）：%s",
	ErrInvalidAutoDL:      "自动下载阈值 (MB) 无效",
	ErrInvalidRateLim:     "下载限速 (KB/s) 无效",
	ErrNeedCustomHost:     "请输入自建 derper 服务器域名或 IP",
	ErrNeedDERPMapURL:     "请输入自定义 DERPMap URL",

	ConnOffline:         "离线 · 等待设备连接",
	ConnModeDERPF:       "%d 台设备在线 · %s + DERP",
	ConnModeF:           "%d 台设备在线 · %s",
	ConnDirectDERPF:     "%d 台设备在线 · P2P 直连 + DERP",
	ConnDirectF:         "%d 台设备在线 · P2P 直连",
	ConnDERPF:           "%d 台设备在线 · DERP 中继",
	ToastSendFailPref:   "发送失败：",
	ToastFileFailPref:    "发送文件失败：",
	ToastSendingFilePref: "正在发送文件：",
	ToastFileSentPref:    "已发送文件：",
	ToastPasteFailPref:  "发送粘贴内容失败：",
	ToastSentPref:       "已发送 ",
	ToastDelFailPref:    "删除失败：",
	ToastClearFailPref:  "清空聊天记录失败：",
	ToastHistoryCleared: "已清空所有聊天记录",
	ToastDLFailPref:     "下载失败：",
	ToastPauseFailPref:  "暂停失败：",
	ToastCancelFailPre:  "取消失败：",
	ToastPairFailPref:   "生成配对码失败：",
	ErrEmptyPairCode:    "配对码不能为空",
	ToastJoinFailPref:   "加入设备群失败：",
	ToastJoinedGroup:    "已加入设备群",
	ToastRevokeFailPre:  "移除设备失败：",
	ToastRevokedDevice:  "已移除设备",
	ToastSaveFailPref:   "保存设置失败：",
	ToastDERPFailPref:   "DERP 切换失败：",
	ToastDERPSwitched:   "已切换 DERP 服务器",
	ToastSettingsSaved:  "设置已保存",

	TrayShowHide:       "显示 / 隐藏 TailChat",
	TrayQuickPair:      "快速配对…",
	TrayQuit:           "退出 TailChat",
	TrayTooltip:        "TailChat — 私有 P2P 设备互联",
	NotifySharedFileF:  "发送了文件：%s (%s)",
	NotifyNewMessage:   "收到一条新消息",

	SoftwareUpdates:       "软件更新",
	CurrentVersionF:       "当前版本：v%s",
	CheckForUpdates:       "检查更新",
	CheckingUpdates:       "检查中…",
	UpToDate:              "已是最新版本",
	UpdateAvailableF:      "发现新版本：v%s",
	UpdateBannerF:         "发现 TailChat v%s 新版本",
	UpdateNow:             "立即更新并重启",
	ViewUpdate:            "查看更新",
	DownloadRelease:       "前往下载页",
	UpdateModalTitle:      "发现新版本",
	UpdateVersionCompareF: "v%s → v%s",
	ReleaseNotesLabel:     "更新内容",
	NoReleaseNotes:        "包含新特性与稳定性优化。",
	InstallingUpdate:      "正在下载并安装更新…",
	InstallingUpdatePctF:  "正在下载更新… %d%%",
	UpdateCheckFailedPref:  "检查更新失败：",
	UpdateInstallFailPref:  "安装更新失败：",
	UpdateAllowInstallPerm: "请开启「允许安装未知应用」权限后再次点击更新",
	DismissUpdate:         "暂不提醒",
	OpenURLFailPref:       "无法打开链接：",

	PreviewImage:       "查看大图",
	LoadingPreview:     "正在加载预览…",
	DownloadAndPreview: "下载并预览",
	MediaBadgeGIF:      "动图",
	MediaBadgeVideo:    "视频",
	MediaBadgeAudio:    "音频",
	PlayAudio:          "播放音频",
	PauseAudio:         "暂停播放",
	PlayVideo:          "播放视频",
	AudioPlayFailPref:  "无法播放音频：",
	ClosePreview:       "关闭预览",
	ClickToZoomHint:    "点击图片查看大图",

	DefaultChannelName:         "默认频道",
	ChannelsTitle:              "频道",
	CreateChannelTip:           "新建频道",
	NewChannelTitle:            "新建频道",
	ChannelNameLabel:           "频道名称",
	ChannelNamePlace:           "例如：工作、截图传输、影音…",
	ChannelInitialMembers:      "选择成员设备",
	CreateChannelBtn:           "创建",
	AllDevicesBtn:              "全部设备",
	ToggleSidebar:              "展开 / 收起频道栏",
	ChannelSettingsTitle:       "频道设置",
	ChannelSettingsTip:         "频道设置",
	ChannelRenameLabel:         "频道名称",
	ChannelRenameHintDefault:   "留空将使用默认本地化名称（默认频道）。",
	SaveChannelNameBtn:         "保存",
	DeleteChannelBtn:           "删除频道",
	DeleteChannelNote:          "从所有已配对设备移除此频道",
	DeleteChannelConfirmTitleF: "确认删除 #%s？",
	DeleteChannelConfirmBody:   "删除后该频道将在所有已配对设备上隐藏。",
	ConfirmDeleteBtn:           "确认删除",
	ChannelMembersTitle:        "频道成员",
	ChannelMembersPillTip:      "管理频道成员",
	ChannelOnlineSummaryF:      "%d/%d 在线",
	PairDeviceToChannel:        "扫码配对加入本频道",
	PairTargetDefaultF:         "配对后将加入：%s",
	PairTargetChannelF:         "配对后将加入：%s + %s",
	ClearChannelConfirmTitleF:  "清空「%s」的聊天记录？",
	ClearChannelConfirmBodyF:   "此操作将同步清空「%s」频道在当前设备及所有已配对设备上的聊天记录，但会保留本地已保存的文件。",
	ErrChannelNameEmpty:        "频道名称不能为空",
	ErrChannelMinOneMember:     "频道至少保留 1 个成员",
	ToastChannelCreatedF:       "已创建频道 #%s",
	ToastChannelCreateFailPref: "创建频道失败：",
	ToastChannelRenamed:        "已更新频道名称",
	ToastChannelRenameFailPref: "重命名频道失败：",
	ToastChannelDeleted:        "已删除频道",
	ToastChannelDeleteFailPref: "删除频道失败：",
	ToastChannelMemberFailPref: "更新频道成员失败：",
	ChannelEmptyTitleF:         "#%s 暂无消息",
	ChannelEmptySubtitle:       "在下方输入文字或拖入文件，发送给本频道成员。",
}

func tr(loc Locale) uiStrings {
	if loc == LocaleZH {
		return stringsZH
	}
	return stringsEN
}

func formatSeedersMeta(loc Locale, sizeStr string, seederCount int) string {
	t := tr(loc)
	if seederCount <= 0 {
		return sizeStr
	}
	if seederCount == 1 {
		return fmt.Sprintf(t.FileSeedersOneF, sizeStr)
	}
	return fmt.Sprintf(t.FileSeedersManyF, sizeStr, seederCount)
}

// FormatTimeChipLocale formats a UnixMilli timestamp into a localized timeline pill label.
func FormatTimeChipLocale(loc Locale, unixMilli int64) string {
	if unixMilli <= 0 {
		return ""
	}
	t := time.UnixMilli(unixMilli).Local()
	now := time.Now().Local()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	yesterdayStart := todayStart.AddDate(0, 0, -1)
	s := tr(loc)
	switch {
	case !t.Before(todayStart):
		return s.TodayPrefix + t.Format("15:04")
	case !t.Before(yesterdayStart):
		return s.YesterdayPrefix + t.Format("15:04")
	default:
		return t.Format("01-02 15:04")
	}
}
