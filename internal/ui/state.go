package ui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"tailchat/internal/aiapi"
	"tailchat/internal/model"
	"tailchat/internal/updater"
	"tailchat/plugins/mobilebridge"
)

// ViewSnapshot is an immutable point-in-time copy of UI state for lock-free rendering.
type ViewSnapshot struct {
	Identity               model.LocalIdentity
	Config                 model.AppConfig
	Locale                 Locale
	Channels               []model.Channel
	JoinedChannels         []model.Channel
	ActiveChannelID        string
	UnreadCounts           map[string]int
	Messages               []model.Message
	SearchQuery            string
	SearchResults          []model.Message
	Devices                []model.Device
	LocalDirectAddrs       []string
	Peers                  map[string]model.PeerConnStatus
	Transfers              map[string]model.TransferTask
	Update                 updater.Status
	AIStatus               aiapi.Status
	AIAvailable            bool
	AICLIPath              string
	AIDataDir              string
	ToastText              string
	ToastIsErr             bool
	ToastExpiresAt         time.Time
	OnlineCount            int
	HasCustomDirect        bool
	HasLANDirect           bool
	HasP2PDirect           bool
	HasDirect              bool
	HasDERP                bool
	ConnectivityTxt        string
	ChannelOnlineCount     int
	ChannelHasCustomDirect bool
	ChannelHasLANDirect    bool
	ChannelHasP2PDirect    bool
	ChannelHasDirect       bool
	ChannelHasDERP         bool
	ChannelConnectivityTxt string
	PairingSuccessSeq      uint64
	PairingSuccess         *model.PairingSuccessInfo
	PairingGroupRev        uint64
}

// ActiveChannel returns the currently active channel metadata or a default fallback.
func (v ViewSnapshot) ActiveChannel() model.Channel {
	id := model.NormalizeChannelID(v.ActiveChannelID)
	for _, ch := range v.Channels {
		if ch.ChannelID == id {
			return ch
		}
	}
	return model.Channel{
		ChannelID: id,
		IsDefault: id == model.DefaultChannelID,
	}
}

// ChannelDisplayName returns the user-facing display name for a channel.
func ChannelDisplayName(ch model.Channel, loc Locale) string {
	if (ch.IsDefault || ch.ChannelID == model.DefaultChannelID) && strings.TrimSpace(ch.Name) == "" {
		return tr(loc).DefaultChannelName
	}
	return ch.Name
}

// State is the thread-safe UI view-model backed by model.AppAPI.
type State struct {
	api model.AppAPI

	mu                     sync.RWMutex
	identity               model.LocalIdentity
	config                 model.AppConfig
	channels               []model.Channel
	activeChannelID        string
	unreadCounts           map[string]int
	messages               []model.Message
	searchQuery            string
	searchSeq              uint64
	searchResults          []model.Message
	devices                []model.Device
	localDirectAddrs       []string
	peers                  map[string]model.PeerConnStatus
	transfers              map[string]model.TransferTask
	updater                *updater.Manager
	aiCtrl                 AIController
	aiStatus               aiapi.Status
	toastText              string
	toastIsErr             bool
	toastExpiresAt         time.Time
	pairingSuccessSeq      uint64
	pairingSuccess         *model.PairingSuccessInfo
	pairingGroupRev        uint64
	onInvalidate           func()
	onRemoteMessage        func(model.Message)
	onConfigChanged        func(model.AppConfig)
	onActiveChannelChanged func(string)

	subMu      sync.Mutex
	unsub      func()
	cancelLoop context.CancelFunc
	loopDone   chan struct{}
	started    bool
}

// NewState creates a new UI view-model backed by api.
func NewState(api model.AppAPI) *State {
	s := &State{
		api:             api,
		config:          model.AppConfig{Language: model.LanguageAuto, Theme: model.ThemeAuto, MinimizeToTray: true},
		activeChannelID: model.DefaultChannelID,
		unreadCounts:    make(map[string]int),
		peers:           make(map[string]model.PeerConnStatus),
		transfers:       make(map[string]model.TransferTask),
	}
	s.updater = updater.NewManager(updater.Options{
		InstallAPK: mobilebridge.InstallAPK,
		OnChange: func(updater.Status) {
			s.notifyInvalidate()
		},
	})
	return s
}

// SetInvalidate registers the callback invoked whenever background state changes
// require the window to repaint (e.g. win.Invalidate or services.Invalidate).
func (s *State) SetInvalidate(fn func()) {
	s.mu.Lock()
	s.onInvalidate = fn
	s.mu.Unlock()
}

// SetOnRemoteMessage registers a callback fired when a message authored by another
// device arrives via EventMessageAdded.
func (s *State) SetOnRemoteMessage(fn func(model.Message)) {
	s.mu.Lock()
	s.onRemoteMessage = fn
	s.mu.Unlock()
}

// SetOnConfigChanged registers a callback fired whenever AppConfig updates.
func (s *State) SetOnConfigChanged(fn func(model.AppConfig)) {
	s.mu.Lock()
	s.onConfigChanged = fn
	s.mu.Unlock()
}

// SetOnActiveChannelChanged registers a callback fired whenever the active channel switches.
func (s *State) SetOnActiveChannelChanged(fn func(string)) {
	s.mu.Lock()
	s.onActiveChannelChanged = fn
	s.mu.Unlock()
}

// ActiveChannelID returns the currently selected normalized channel ID.
func (s *State) ActiveChannelID() string {
	s.mu.RLock()
	id := model.NormalizeChannelID(s.activeChannelID)
	s.mu.RUnlock()
	return id
}

// ChannelDisplayNameForID resolves the localized display name for channelID.
func (s *State) ChannelDisplayNameForID(channelID string) string {
	id := model.NormalizeChannelID(channelID)
	s.mu.RLock()
	loc := resolvedAppLocale(s.config.Language)
	var found *model.Channel
	for i := range s.channels {
		if s.channels[i].ChannelID == id {
			ch := s.channels[i]
			found = &ch
			break
		}
	}
	s.mu.RUnlock()
	if found != nil {
		return ChannelDisplayName(*found, loc)
	}
	if id == model.DefaultChannelID {
		return tr(loc).DefaultChannelName
	}
	return id
}

// SetAIController attaches the desktop-only AI integration controller to state.
func (s *State) SetAIController(ctrl AIController) {
	s.mu.Lock()
	s.aiCtrl = ctrl
	if ctrl != nil {
		s.aiStatus = ctrl.Status()
	} else {
		s.aiStatus = aiapi.Status{}
	}
	s.mu.Unlock()

	if ctrl != nil {
		ctrl.SetOnChange(func(st aiapi.Status) {
			s.mu.Lock()
			s.aiStatus = st
			s.mu.Unlock()
			s.notifyInvalidate()
		})
	}
	s.notifyInvalidate()
}

func (s *State) notifyConfigChanged(cfg model.AppConfig) {
	s.mu.RLock()
	fn := s.onConfigChanged
	s.mu.RUnlock()
	if fn != nil {
		fn(cfg)
	}
}

func (s *State) notifyInvalidate() {
	s.mu.RLock()
	fn := s.onInvalidate
	s.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// Start performs the initial snapshot load and begins listening to AppAPI events.
func (s *State) Start(ctx context.Context) {
	s.subMu.Lock()
	if s.started {
		s.subMu.Unlock()
		return
	}
	s.started = true
	loopCtx, cancel := context.WithCancel(ctx)
	s.cancelLoop = cancel
	ch, unsub := s.api.Subscribe()
	s.unsub = unsub
	done := make(chan struct{})
	s.loopDone = done
	s.subMu.Unlock()

	s.RefreshAll()

	go func() {
		defer close(done)
		for {
			select {
			case <-loopCtx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				s.handleEvent(ev)
			}
		}
	}()
}

// Stop unsubscribes from AppAPI events and waits for the event goroutine to exit.
func (s *State) Stop() {
	s.subMu.Lock()
	if !s.started {
		s.subMu.Unlock()
		return
	}
	s.started = false
	cancel := s.cancelLoop
	unsub := s.unsub
	done := s.loopDone
	s.cancelLoop = nil
	s.unsub = nil
	s.loopDone = nil
	s.subMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if unsub != nil {
		unsub()
	}
	if done != nil {
		<-done
	}
}

func (s *State) fetchLocalDirectAddrs() []string {
	if p, ok := s.api.(model.DirectInfoProvider); ok {
		return p.LocalDirectAddrs()
	}
	return nil
}

// RefreshAll reloads identity, config, channels, messages, devices, peers, and transfers from AppAPI.
func (s *State) RefreshAll() {
	id := s.api.Identity()
	cfg := s.api.Config()
	chs, chErr := s.api.ListChannels()
	devs, _ := s.api.ListDevices(false)
	localDirect := s.fetchLocalDirectAddrs()
	peers := s.api.PeerStatuses()
	transfers, _ := s.api.ListTransfers()

	s.mu.Lock()
	s.identity = id
	s.config = cfg.Clone()
	if chErr == nil {
		s.channels = sortChannels(chs)
	}
	switched, activeID := s.reconcileActiveChannelLocked()
	if switched && s.unreadCounts != nil {
		delete(s.unreadCounts, activeID)
	}
	s.devices = devs
	s.localDirectAddrs = localDirect
	s.peers = make(map[string]model.PeerConnStatus, len(peers))
	for _, p := range peers {
		s.peers[p.DeviceID] = p
	}
	s.transfers = make(map[string]model.TransferTask, len(transfers))
	for _, t := range transfers {
		s.transfers[t.BlobHash] = t
	}
	q := s.searchQuery
	cb := s.onActiveChannelChanged
	s.mu.Unlock()

	msgs, _ := s.api.ListChannelMessages(activeID, 200, "")
	sortMessagesAsc(msgs)
	s.mu.Lock()
	if model.NormalizeChannelID(s.activeChannelID) == activeID {
		s.messages = msgs
	}
	s.mu.Unlock()

	if switched && cb != nil {
		cb(activeID)
	}
	if q != "" {
		s.refreshSearchLocked(q)
	}
	s.notifyInvalidate()
}

// SelectChannel switches the active channel, clears its unread count, and reloads messages.
func (s *State) SelectChannel(channelID string) {
	target := model.NormalizeChannelID(channelID)
	s.mu.Lock()
	s.activeChannelID = target
	if s.unreadCounts != nil {
		delete(s.unreadCounts, target)
	}
	q := s.searchQuery
	cb := s.onActiveChannelChanged
	s.mu.Unlock()

	if msgs, err := s.api.ListChannelMessages(target, 200, ""); err == nil {
		sortMessagesAsc(msgs)
		s.mu.Lock()
		if model.NormalizeChannelID(s.activeChannelID) == target {
			s.messages = msgs
		}
		s.mu.Unlock()
	}
	if q != "" {
		s.refreshSearchLocked(q)
	}
	if cb != nil {
		cb(target)
	}
	s.notifyInvalidate()
}

func (s *State) reloadChannelsAndReconcile() {
	chs, err := s.api.ListChannels()
	if err != nil {
		return
	}
	s.mu.Lock()
	s.channels = sortChannels(chs)
	switched, newID := s.reconcileActiveChannelLocked()
	if switched && s.unreadCounts != nil {
		delete(s.unreadCounts, newID)
	}
	activeSearch := s.searchQuery
	cb := s.onActiveChannelChanged
	s.mu.Unlock()

	if switched {
		if msgs, msgErr := s.api.ListChannelMessages(newID, 200, ""); msgErr == nil {
			sortMessagesAsc(msgs)
			s.mu.Lock()
			if model.NormalizeChannelID(s.activeChannelID) == newID {
				s.messages = msgs
			}
			s.mu.Unlock()
		}
		if activeSearch != "" {
			s.refreshSearchLocked(activeSearch)
		}
		if cb != nil {
			cb(newID)
		}
	}
	s.notifyInvalidate()
}

func (s *State) handleEvent(ev model.AppEvent) {
	switch ev.Type {
	case model.EventMessageAdded:
		if ev.Message != nil {
			msg := *ev.Message
			msgChID := model.NormalizeChannelID(msg.ChannelID)
			var remoteCb func(model.Message)
			var isRemote bool
			var activeSearch string
			var inActive bool

			s.mu.Lock()
			activeID := model.NormalizeChannelID(s.activeChannelID)
			inActive = msgChID == activeID
			isRemote = s.identity.DeviceID != "" && msg.AuthorDeviceID != s.identity.DeviceID && msg.Kind != model.MessageKindTombstone
			if inActive {
				s.upsertMessageLocked(msg)
			} else if isRemote {
				if s.unreadCounts == nil {
					s.unreadCounts = make(map[string]int)
				}
				s.unreadCounts[msgChID]++
			}
			remoteCb = s.onRemoteMessage
			activeSearch = s.searchQuery
			s.mu.Unlock()

			if inActive && activeSearch != "" {
				s.refreshSearchLocked(activeSearch)
			}
			if isRemote && remoteCb != nil {
				remoteCb(msg)
			}
		}
	case model.EventMessageDeleted:
		if ev.Message != nil {
			target := ev.Message.TargetMsgID
			if target == "" {
				target = ev.Message.MsgID
			}
			s.mu.Lock()
			s.deleteMessageLocked(target)
			activeSearch := s.searchQuery
			s.mu.Unlock()
			if activeSearch != "" {
				s.refreshSearchLocked(activeSearch)
			}
		}
	case model.EventTransferUpdated:
		if ev.Transfer != nil {
			t := *ev.Transfer
			s.mu.Lock()
			s.transfers[t.BlobHash] = t
			activeSearch := s.searchQuery
			activeID := model.NormalizeChannelID(s.activeChannelID)
			s.mu.Unlock()
			if t.State == model.TransferDone {
				if msgs, err := s.api.ListChannelMessages(activeID, 200, ""); err == nil {
					sortMessagesAsc(msgs)
					s.mu.Lock()
					if model.NormalizeChannelID(s.activeChannelID) == activeID {
						s.messages = msgs
					}
					s.mu.Unlock()
				}
				if activeSearch != "" {
					s.refreshSearchLocked(activeSearch)
				}
			}
		}
	case model.EventChannelsUpdated:
		s.mu.Lock()
		s.pairingGroupRev++
		s.mu.Unlock()
		s.reloadChannelsAndReconcile()
		return
	case model.EventDevicesUpdated:
		devs, _ := s.api.ListDevices(false)
		localDirect := s.fetchLocalDirectAddrs()
		peers := s.api.PeerStatuses()
		s.mu.Lock()
		s.devices = devs
		s.localDirectAddrs = localDirect
		for _, p := range peers {
			s.peers[p.DeviceID] = p
		}
		s.pairingGroupRev++
		s.mu.Unlock()
	case model.EventPairingSucceeded:
		var infoCopy *model.PairingSuccessInfo
		if ev.Pairing != nil {
			cp := *ev.Pairing
			infoCopy = &cp
		} else {
			infoCopy = &model.PairingSuccessInfo{ChannelID: ev.ChannelID}
		}
		s.mu.Lock()
		s.pairingSuccessSeq++
		s.pairingSuccess = infoCopy
		s.pairingGroupRev++
		s.mu.Unlock()
	case model.EventPeerStatus:
		if ev.Peer != nil {
			p := *ev.Peer
			s.mu.Lock()
			s.peers[p.DeviceID] = p
			s.mu.Unlock()
		}
	case model.EventConfigUpdated:
		cfg := s.api.Config()
		localDirect := s.fetchLocalDirectAddrs()
		s.mu.Lock()
		s.config = cfg.Clone()
		s.localDirectAddrs = localDirect
		s.mu.Unlock()
		s.notifyConfigChanged(cfg.Clone())
	case model.EventError:
		if ev.ErrText != "" {
			s.SetToast(ev.ErrText, true)
			return
		}
	}
	s.notifyInvalidate()
}

func (s *State) upsertMessageLocked(msg model.Message) {
	if msg.Kind == model.MessageKindTombstone {
		if msg.TargetMsgID != "" {
			s.deleteMessageLocked(msg.TargetMsgID)
		}
		return
	}
	for i := range s.messages {
		if s.messages[i].MsgID == msg.MsgID {
			s.messages[i] = msg
			return
		}
	}
	s.messages = append(s.messages, msg)
	sortMessagesAsc(s.messages)
}

func (s *State) deleteMessageLocked(msgID string) {
	if msgID == "" {
		return
	}
	out := s.messages[:0]
	for _, m := range s.messages {
		if m.MsgID != msgID {
			out = append(out, m)
		}
	}
	s.messages = out
}

// Config returns the latest cached AppConfig.
func (s *State) Config() model.AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config.Clone()
}

// Locale returns the resolved UI Locale. Mobile platforms always follow the OS
// system language (falling back to English); desktop honors AppConfig.Language.
func (s *State) Locale() Locale {
	return resolvedAppLocale(s.Config().Language)
}

// SetToast displays a transient status or error banner in the UI.
func (s *State) SetToast(text string, isErr bool) {
	s.mu.Lock()
	s.toastText = text
	s.toastIsErr = isErr
	if text == "" {
		s.toastExpiresAt = time.Time{}
	} else {
		s.toastExpiresAt = time.Now().Add(5 * time.Second)
	}
	s.mu.Unlock()
	s.notifyInvalidate()
}

// ClearToast clears the active toast banner.
func (s *State) ClearToast() {
	s.SetToast("", false)
}

// Snapshot returns a thread-safe copy of the view state for rendering.
func (s *State) Snapshot() ViewSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	msgs := make([]model.Message, len(s.messages))
	copy(msgs, s.messages)

	var searchRes []model.Message
	if s.searchQuery != "" {
		searchRes = make([]model.Message, len(s.searchResults))
		copy(searchRes, s.searchResults)
	}

	devs := make([]model.Device, len(s.devices))
	for i, d := range s.devices {
		if len(d.DirectAddrs) > 0 {
			d.DirectAddrs = append([]string(nil), d.DirectAddrs...)
		}
		devs[i] = d
	}

	var localDirect []string
	if len(s.localDirectAddrs) > 0 {
		localDirect = append([]string(nil), s.localDirectAddrs...)
	}

	peers := make(map[string]model.PeerConnStatus, len(s.peers))
	onlineCount := 0
	hasCustomDirect := false
	hasLANDirect := false
	hasP2PDirect := false
	hasDERP := false
	for id, p := range s.peers {
		peers[id] = p
		if id == s.identity.DeviceID {
			continue
		}
		if p.Connected {
			onlineCount++
			switch p.PathKind {
			case model.ConnPathCustomDirect:
				hasCustomDirect = true
			case model.ConnPathLAN:
				hasLANDirect = true
			case model.ConnPathDirect:
				hasP2PDirect = true
			case model.ConnPathDERP:
				hasDERP = true
			}
		}
	}
	hasDirect := hasCustomDirect || hasLANDirect || hasP2PDirect

	transfers := make(map[string]model.TransferTask, len(s.transfers))
	for k, v := range s.transfers {
		transfers[k] = v
	}

	loc := resolvedAppLocale(s.config.Language)
	connTxt := formatConnectivityLabel(loc, onlineCount, hasCustomDirect, hasLANDirect, hasP2PDirect, hasDERP)

	activeID := model.NormalizeChannelID(s.activeChannelID)
	joinedChannels := filterJoinedChannels(s.channels, s.identity.DeviceID)
	channels := make([]model.Channel, len(joinedChannels))
	var activeCh *model.Channel
	for i, ch := range joinedChannels {
		cCopy := ch.Clone()
		channels[i] = cCopy
		if cCopy.ChannelID == activeID {
			chVal := cCopy
			activeCh = &chVal
		}
	}
	unreadCounts := make(map[string]int, len(s.unreadCounts))
	for k, v := range s.unreadCounts {
		if v > 0 {
			unreadCounts[k] = v
		}
	}

	chOnlineCount := 0
	chHasCustomDirect := false
	chHasLANDirect := false
	chHasP2PDirect := false
	chHasDERP := false
	if activeCh != nil {
		for _, memberID := range activeCh.Members {
			if memberID == "" || memberID == s.identity.DeviceID {
				continue
			}
			p, ok := s.peers[memberID]
			if !ok || !p.Connected {
				continue
			}
			chOnlineCount++
			switch p.PathKind {
			case model.ConnPathCustomDirect:
				chHasCustomDirect = true
			case model.ConnPathLAN:
				chHasLANDirect = true
			case model.ConnPathDirect:
				chHasP2PDirect = true
			case model.ConnPathDERP:
				chHasDERP = true
			}
		}
	}
	chHasDirect := chHasCustomDirect || chHasLANDirect || chHasP2PDirect
	chConnTxt := formatConnectivityLabel(loc, chOnlineCount, chHasCustomDirect, chHasLANDirect, chHasP2PDirect, chHasDERP)

	toastTxt := s.toastText
	toastErr := s.toastIsErr
	if toastTxt != "" && !s.toastExpiresAt.IsZero() && time.Now().After(s.toastExpiresAt) {
		toastTxt = ""
		toastErr = false
	}

	var updateSt updater.Status
	if s.updater != nil {
		updateSt = s.updater.Status()
	}
	aiAvail := s.aiCtrl != nil
	aiSt := s.aiStatus
	aiCLI := "tailchat"
	aiDataDir := ""
	if s.aiCtrl != nil {
		aiCLI = s.aiCtrl.CLIPath()
		aiDataDir = s.aiCtrl.DataDir()
	}

	var pairSuccess *model.PairingSuccessInfo
	if s.pairingSuccess != nil {
		cp := *s.pairingSuccess
		pairSuccess = &cp
	}

	return ViewSnapshot{
		Identity:               s.identity,
		Config:                 s.config.Clone(),
		Locale:                 loc,
		Channels:               channels,
		JoinedChannels:         joinedChannels,
		ActiveChannelID:        activeID,
		UnreadCounts:           unreadCounts,
		Messages:               msgs,
		SearchQuery:            s.searchQuery,
		SearchResults:          searchRes,
		Devices:                devs,
		LocalDirectAddrs:       localDirect,
		Peers:                  peers,
		Transfers:              transfers,
		Update:                 updateSt,
		AIStatus:               aiSt,
		AIAvailable:            aiAvail,
		AICLIPath:              aiCLI,
		AIDataDir:              aiDataDir,
		ToastText:              toastTxt,
		ToastIsErr:             toastErr,
		ToastExpiresAt:         s.toastExpiresAt,
		OnlineCount:            onlineCount,
		HasCustomDirect:        hasCustomDirect,
		HasLANDirect:           hasLANDirect,
		HasP2PDirect:           hasP2PDirect,
		HasDirect:              hasDirect,
		HasDERP:                hasDERP,
		ConnectivityTxt:        connTxt,
		ChannelOnlineCount:     chOnlineCount,
		ChannelHasCustomDirect: chHasCustomDirect,
		ChannelHasLANDirect:    chHasLANDirect,
		ChannelHasP2PDirect:    chHasP2PDirect,
		ChannelHasDirect:       chHasDirect,
		ChannelHasDERP:         chHasDERP,
		ChannelConnectivityTxt: chConnTxt,
		PairingSuccessSeq:      s.pairingSuccessSeq,
		PairingSuccess:         pairSuccess,
		PairingGroupRev:        s.pairingGroupRev,
	}
}

// SetUpdater replaces the updater manager (useful in unit tests).
func (s *State) SetUpdater(mgr *updater.Manager) {
	s.mu.Lock()
	s.updater = mgr
	s.mu.Unlock()
	if mgr != nil {
		mgr.SetOnChange(func(updater.Status) {
			s.notifyInvalidate()
		})
	}
	s.notifyInvalidate()
}

// CheckForUpdates asynchronously queries for a newer release.
func (s *State) CheckForUpdates(ctx context.Context, manual bool) {
	s.mu.RLock()
	mgr := s.updater
	s.mu.RUnlock()
	if mgr == nil {
		return
	}
	go func() {
		st, err := mgr.Check(ctx, manual)
		if !manual {
			return
		}
		t := tr(s.Locale())
		if err != nil {
			s.SetToast(t.UpdateCheckFailedPref+err.Error(), true)
			return
		}
		if st.Available {
			s.SetToast(fmt.Sprintf(t.UpdateAvailableF, st.LatestVersion), false)
		} else {
			s.SetToast(t.UpToDate, false)
		}
	}()
}

// InstallUpdate downloads, verifies, and installs a pending native signed MyGo update.
func (s *State) InstallUpdate(ctx context.Context) {
	s.mu.RLock()
	mgr := s.updater
	s.mu.RUnlock()
	if mgr == nil {
		return
	}
	go func() {
		if err := mgr.InstallAndRelaunch(ctx); err != nil {
			t := tr(s.Locale())
			s.SetToast(t.UpdateInstallFailPref+err.Error(), true)
			return
		}
		if mgr.Status().NeedsInstallPermission {
			t := tr(s.Locale())
			s.SetToast(t.UpdateAllowInstallPerm, false)
		}
	}()
}

// DismissUpdate hides the top banner for the currently discovered version.
func (s *State) DismissUpdate() {
	s.mu.RLock()
	mgr := s.updater
	s.mu.RUnlock()
	if mgr != nil {
		mgr.Dismiss()
	}
}

func formatConnectivityLabel(loc Locale, onlineCount int, hasCustomDirect, hasLANDirect, hasP2PDirect, hasDERP bool) string {
	t := tr(loc)
	if onlineCount == 0 {
		return t.ConnOffline
	}
	directLabel := ""
	switch {
	case hasLANDirect:
		directLabel = t.LANDirect
	case hasCustomDirect:
		directLabel = t.CustomDirect
	case hasP2PDirect:
		directLabel = t.P2PDirect
	}
	if directLabel != "" && hasDERP {
		return fmt.Sprintf(t.ConnModeDERPF, onlineCount, directLabel)
	}
	if directLabel != "" {
		return fmt.Sprintf(t.ConnModeF, onlineCount, directLabel)
	}
	return fmt.Sprintf(t.ConnDERPF, onlineCount)
}

// SetSearchQuery updates the live FTS5 search query and synchronously reloads matching messages.
func (s *State) SetSearchQuery(query string) {
	trimmed, seq, needRun := s.BeginSearchQuery(query)
	if !needRun {
		return
	}
	s.RunSearchQuery(trimmed, seq)
}

// BeginSearchQuery updates the active query string in memory without touching storage,
// returning a monotonic sequence number so callers can run FTS5 asynchronously without blocking the UI.
func (s *State) BeginSearchQuery(query string) (trimmed string, seq uint64, needRun bool) {
	trimmed = strings.TrimSpace(query)
	s.mu.Lock()
	s.searchSeq++
	seq = s.searchSeq
	s.searchQuery = trimmed
	if trimmed == "" {
		s.searchResults = nil
		s.mu.Unlock()
		s.notifyInvalidate()
		return "", seq, false
	}
	s.mu.Unlock()
	return trimmed, seq, true
}

// RunSearchQuery executes an FTS5 search off the UI thread and applies the result only if seq is still current.
func (s *State) RunSearchQuery(query string, seq uint64) {
	chID := s.ActiveChannelID()
	res, err := s.api.SearchChannelMessages(chID, query, 200)
	if err != nil {
		return
	}
	sortMessagesAsc(res)
	applied := false
	s.mu.Lock()
	if s.searchSeq == seq && s.searchQuery == query && model.NormalizeChannelID(s.activeChannelID) == chID {
		s.searchResults = res
		applied = true
	}
	s.mu.Unlock()
	if applied {
		s.notifyInvalidate()
	}
}

func (s *State) refreshSearchLocked(query string) {
	chID := s.ActiveChannelID()
	res, err := s.api.SearchChannelMessages(chID, query, 200)
	if err != nil {
		return
	}
	sortMessagesAsc(res)
	s.mu.Lock()
	if s.searchQuery == query && model.NormalizeChannelID(s.activeChannelID) == chID {
		s.searchResults = res
	}
	s.mu.Unlock()
}

// SendText sends a text message in the active channel via AppAPI and updates local state immediately.
func (s *State) SendText(ctx context.Context, text string) error {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	chID := s.ActiveChannelID()
	msg, err := s.api.SendTextInChannel(ctx, chID, trimmed)
	if err != nil {
		log.Printf("ui: SendText failed: %v", err)
		s.SetToast(tr(s.Locale()).ToastSendFailPref+err.Error(), true)
		return err
	}
	if msg != nil && model.NormalizeChannelID(msg.ChannelID) == s.ActiveChannelID() {
		s.mu.Lock()
		s.upsertMessageLocked(*msg)
		s.mu.Unlock()
		s.notifyInvalidate()
	}
	return nil
}

// SendFile ingests and broadcasts a local file in the active channel via AppAPI.
func (s *State) SendFile(ctx context.Context, path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	t := tr(s.Locale())
	chID := s.ActiveChannelID()
	msg, err := s.api.SendFileInChannel(ctx, chID, path)
	if err != nil {
		log.Printf("ui: SendFile(%q) failed: %v", path, err)
		s.SetToast(t.ToastFileFailPref+err.Error(), true)
		return err
	}
	if msg != nil {
		if model.NormalizeChannelID(msg.ChannelID) == s.ActiveChannelID() {
			s.mu.Lock()
			s.upsertMessageLocked(*msg)
			s.mu.Unlock()
		}
		s.SetToast(t.ToastFileSentPref+fileDisplayName(msg, path), false)
	}
	return nil
}

// SendBytes ingests and broadcasts in-memory bytes (e.g., pasted clipboard image) in the active channel.
func (s *State) SendBytes(ctx context.Context, fileName, mimeType string, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	t := tr(s.Locale())
	chID := s.ActiveChannelID()
	msg, err := s.api.SendBytesInChannel(ctx, chID, fileName, mimeType, data)
	if err != nil {
		log.Printf("ui: SendBytes(%q, %d bytes) failed: %v", fileName, len(data), err)
		s.SetToast(t.ToastPasteFailPref+err.Error(), true)
		return err
	}
	if msg != nil {
		if model.NormalizeChannelID(msg.ChannelID) == s.ActiveChannelID() {
			s.mu.Lock()
			s.upsertMessageLocked(*msg)
			s.mu.Unlock()
		}
		s.SetToast(t.ToastSentPref+fileName, false)
	}
	return nil
}

// DeleteMessage deletes a message via AppAPI.
func (s *State) DeleteMessage(ctx context.Context, msgID string) error {
	if err := s.api.DeleteMessage(ctx, msgID); err != nil {
		log.Printf("ui: DeleteMessage(%q) failed: %v", msgID, err)
		s.SetToast(tr(s.Locale()).ToastDelFailPref+err.Error(), true)
		return err
	}
	s.mu.Lock()
	s.deleteMessageLocked(msgID)
	s.mu.Unlock()
	s.notifyInvalidate()
	return nil
}

// ClearActiveChannel clears chat messages in the currently active channel while preserving local files.
func (s *State) ClearActiveChannel(ctx context.Context) error {
	t := tr(s.Locale())
	chID := s.ActiveChannelID()
	if err := s.api.ClearChannelMessages(ctx, chID); err != nil {
		log.Printf("ui: ClearChannelMessages(%q) failed: %v", chID, err)
		s.SetToast(t.ToastClearFailPref+err.Error(), true)
		return err
	}
	s.mu.Lock()
	if model.NormalizeChannelID(s.activeChannelID) == chID {
		s.messages = nil
		s.searchResults = nil
	}
	s.mu.Unlock()
	s.SetToast(t.ToastHistoryCleared, false)
	return nil
}

// ClearAllMessages clears chat messages in the currently active channel (alias preserved for compatibility).
func (s *State) ClearAllMessages(ctx context.Context) error {
	return s.ClearActiveChannel(ctx)
}

// ResolveLocalFile resolves the verified local filesystem path for blobHash and updates
// cached in-memory message metadata if the resolved path changed.
func (s *State) ResolveLocalFile(ctx context.Context, blobHash string) (string, error) {
	path, err := s.api.ResolveLocalFile(ctx, blobHash)
	if err != nil {
		return "", err
	}
	if path != "" {
		changed := false
		s.mu.Lock()
		for i := range s.messages {
			if fb := s.messages[i].File; fb != nil && fb.BlobHash == blobHash && fb.LocalPath != path {
				fbCopy := *fb
				fbCopy.LocalPath = path
				s.messages[i].File = &fbCopy
				changed = true
			}
		}
		for i := range s.searchResults {
			if fb := s.searchResults[i].File; fb != nil && fb.BlobHash == blobHash && fb.LocalPath != path {
				fbCopy := *fb
				fbCopy.LocalPath = path
				s.searchResults[i].File = &fbCopy
				changed = true
			}
		}
		s.mu.Unlock()
		if changed {
			s.notifyInvalidate()
		}
	}
	return path, nil
}

// MarkTransferStarting optimistically records a TransferRunning state so the UI
// immediately displays the progress bar and Pause/Cancel controls on the very next frame.
func (s *State) MarkTransferStarting(blobHash string, totalBytes int64) {
	if blobHash == "" {
		return
	}
	s.mu.Lock()
	existing, ok := s.transfers[blobHash]
	if ok && existing.State == model.TransferDone {
		s.mu.Unlock()
		return
	}
	task := model.TransferTask{
		BlobHash:   blobHash,
		Direction:  model.TransferDownload,
		State:      model.TransferRunning,
		BytesTotal: totalBytes,
		UpdatedAt:  time.Now().UnixMilli(),
	}
	if ok {
		task.ChunkCount = existing.ChunkCount
		task.ChunkBitmap = existing.ChunkBitmap
		if existing.State != model.TransferCancelled {
			task.BytesDone = existing.BytesDone
		}
		if existing.BytesTotal > 0 {
			task.BytesTotal = existing.BytesTotal
		}
	}
	s.transfers[blobHash] = task
	s.mu.Unlock()
	s.notifyInvalidate()
}

// DownloadFile starts or resumes downloading a content-addressed file blob.
func (s *State) DownloadFile(ctx context.Context, blobHash string) error {
	if err := s.api.DownloadFile(ctx, blobHash); err != nil {
		log.Printf("ui: DownloadFile(%s) failed: %v", blobHash, err)
		if t, getErr := s.api.GetTransfer(blobHash); getErr == nil && t != nil {
			s.mu.Lock()
			s.transfers[blobHash] = *t
			s.mu.Unlock()
		} else {
			s.mu.Lock()
			if cur, ok := s.transfers[blobHash]; ok && cur.State == model.TransferRunning {
				cur.State = model.TransferFailed
				cur.LastError = err.Error()
				cur.UpdatedAt = time.Now().UnixMilli()
				s.transfers[blobHash] = cur
			}
			s.mu.Unlock()
		}
		s.SetToast(tr(s.Locale()).ToastDLFailPref+err.Error(), true)
		return err
	}
	if t, err := s.api.GetTransfer(blobHash); err == nil && t != nil {
		s.mu.Lock()
		s.transfers[blobHash] = *t
		s.mu.Unlock()
		s.notifyInvalidate()
	}
	return nil
}

// PauseTransfer pauses an in-flight download.
func (s *State) PauseTransfer(blobHash string) error {
	if err := s.api.PauseTransfer(blobHash); err != nil {
		s.SetToast(tr(s.Locale()).ToastPauseFailPref+err.Error(), true)
		return err
	}
	if t, err := s.api.GetTransfer(blobHash); err == nil && t != nil {
		s.mu.Lock()
		s.transfers[blobHash] = *t
		s.mu.Unlock()
		s.notifyInvalidate()
	}
	return nil
}

// CancelTransfer cancels an in-flight or paused download.
func (s *State) CancelTransfer(blobHash string) error {
	if err := s.api.CancelTransfer(blobHash); err != nil {
		s.SetToast(tr(s.Locale()).ToastCancelFailPre+err.Error(), true)
		return err
	}
	if t, err := s.api.GetTransfer(blobHash); err == nil && t != nil {
		s.mu.Lock()
		s.transfers[blobHash] = *t
		s.mu.Unlock()
		s.notifyInvalidate()
	}
	return nil
}

// CreatePairingCode opens a short-lived pairing session and returns the encoded token.
func (s *State) CreatePairingCode(ctx context.Context, ttlSeconds int) (string, model.PairingToken, error) {
	code, tok, err := s.api.CreatePairingCode(ctx, ttlSeconds)
	if err != nil {
		s.SetToast(tr(s.Locale()).ToastPairFailPref+err.Error(), true)
		return "", model.PairingToken{}, err
	}
	return code, tok, nil
}

// CreateChannelPairingCode opens a short-lived pairing session targeting channelID.
func (s *State) CreateChannelPairingCode(ctx context.Context, channelID string, ttlSeconds int) (string, model.PairingToken, error) {
	code, tok, err := s.api.CreateChannelPairingCode(ctx, model.NormalizeChannelID(channelID), ttlSeconds)
	if err != nil {
		s.SetToast(tr(s.Locale()).ToastPairFailPref+err.Error(), true)
		return "", model.PairingToken{}, err
	}
	return code, tok, nil
}

// CreateChannel creates a new channel with the specified initial member device IDs.
func (s *State) CreateChannel(ctx context.Context, name string, memberDeviceIDs []string) (*model.Channel, error) {
	t := tr(s.Locale())
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, fmt.Errorf("%s", t.ErrChannelNameEmpty)
	}
	ch, err := s.api.CreateChannel(ctx, trimmed, memberDeviceIDs)
	if err != nil {
		s.SetToast(t.ToastChannelCreateFailPref+err.Error(), true)
		return nil, err
	}
	s.reloadChannelsAndReconcile()
	dispName := trimmed
	if ch != nil {
		dispName = ChannelDisplayName(*ch, s.Locale())
	}
	s.SetToast(fmt.Sprintf(t.ToastChannelCreatedF, dispName), false)
	return ch, nil
}

// RenameChannel updates the display name of an existing channel.
func (s *State) RenameChannel(ctx context.Context, channelID, newName string) error {
	t := tr(s.Locale())
	chID := model.NormalizeChannelID(channelID)
	trimmed := strings.TrimSpace(newName)
	if chID != model.DefaultChannelID && trimmed == "" {
		return fmt.Errorf("%s", t.ErrChannelNameEmpty)
	}
	if err := s.api.RenameChannel(ctx, chID, trimmed); err != nil {
		s.SetToast(t.ToastChannelRenameFailPref+err.Error(), true)
		return err
	}
	s.reloadChannelsAndReconcile()
	s.SetToast(t.ToastChannelRenamed, false)
	return nil
}

// DeleteChannel deletes a custom channel and falls back if it was active.
func (s *State) DeleteChannel(ctx context.Context, channelID string) error {
	t := tr(s.Locale())
	chID := model.NormalizeChannelID(channelID)
	if err := s.api.DeleteChannel(ctx, chID); err != nil {
		s.SetToast(t.ToastChannelDeleteFailPref+err.Error(), true)
		return err
	}
	s.reloadChannelsAndReconcile()
	s.SetToast(t.ToastChannelDeleted, false)
	return nil
}

// AddChannelMember adds deviceID to channelID.
func (s *State) AddChannelMember(ctx context.Context, channelID, deviceID string) error {
	t := tr(s.Locale())
	chID := model.NormalizeChannelID(channelID)
	if err := s.api.AddChannelMember(ctx, chID, deviceID); err != nil {
		s.SetToast(t.ToastChannelMemberFailPref+err.Error(), true)
		return err
	}
	s.reloadChannelsAndReconcile()
	return nil
}

// RemoveChannelMember removes deviceID from channelID and reconciles active channel if self left.
func (s *State) RemoveChannelMember(ctx context.Context, channelID, deviceID string) error {
	t := tr(s.Locale())
	chID := model.NormalizeChannelID(channelID)
	if err := s.api.RemoveChannelMember(ctx, chID, deviceID); err != nil {
		s.SetToast(t.ToastChannelMemberFailPref+err.Error(), true)
		return err
	}
	s.reloadChannelsAndReconcile()
	return nil
}

// CancelPairing stops any active pairing listener.
func (s *State) CancelPairing() error {
	return s.api.CancelPairing()
}

// JoinWithPairingCode joins an existing group using a pairing code.
func (s *State) JoinWithPairingCode(ctx context.Context, code string) error {
	return s.JoinWithPairingCodeWithOptions(ctx, code, model.JoinPairingOptions{})
}

// JoinWithPairingCodeWithOptions pairs with another device using smart group-state negotiation.
func (s *State) JoinWithPairingCodeWithOptions(ctx context.Context, code string, opts model.JoinPairingOptions) error {
	t := tr(s.Locale())
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return fmt.Errorf("%s", t.ErrEmptyPairCode)
	}
	if err := s.api.JoinWithPairingCodeWithOptions(ctx, trimmed, opts); err != nil {
		var conflictErr *model.PairingGroupConflictError
		if errors.As(err, &conflictErr) {
			return err
		}
		var legacyErr *model.PairingLegacyPeerError
		if errors.As(err, &legacyErr) {
			name := strings.TrimSpace(legacyErr.HostName)
			if name == "" {
				name = "TailChat"
			}
			msg := fmt.Sprintf(t.PairLegacyPeerF, name)
			s.SetToast(msg, true)
			return errors.New(msg)
		}
		s.SetToast(t.ToastJoinFailPref+err.Error(), true)
		return err
	}
	s.RefreshAll()
	s.SetToast(t.ToastJoinedGroup, false)
	return nil
}

// RevokeDevice revokes a paired device and disconnects its tunnels.
func (s *State) RevokeDevice(ctx context.Context, deviceID string) error {
	t := tr(s.Locale())
	if err := s.api.RevokeDevice(ctx, deviceID); err != nil {
		s.SetToast(t.ToastRevokeFailPre+err.Error(), true)
		return err
	}
	s.RefreshAll()
	s.SetToast(t.ToastRevokedDevice, false)
	return nil
}

// ApplySettings persists config updates and optionally hot-switches DERP settings.
func (s *State) ApplySettings(ctx context.Context, cfg model.AppConfig, hotSwitchDERP bool) error {
	// Preserve live AI integration settings owned by the immediate-apply AI tab so
	// saving General/Transfer/Network never clobbers AIEnabled/AIPort/AIToken.
	liveCfg := s.api.Config()
	cfg.AIEnabled = liveCfg.AIEnabled
	cfg.AIPort = liveCfg.AIPort
	cfg.AIToken = liveCfg.AIToken

	if err := s.api.UpdateConfig(ctx, cfg); err != nil {
		s.SetToast(tr(s.Locale()).ToastSaveFailPref+err.Error(), true)
		return err
	}
	if hotSwitchDERP {
		if err := s.api.UpdateDERP(ctx, cfg.DERP); err != nil {
			s.SetToast(tr(s.Locale()).ToastDERPFailPref+err.Error(), true)
			return err
		}
	}
	newCfg := s.api.Config()
	newID := s.api.Identity()
	newDevs, devErr := s.api.ListDevices(false)
	localDirect := s.fetchLocalDirectAddrs()
	s.mu.Lock()
	s.config = newCfg.Clone()
	s.identity = newID
	if devErr == nil {
		s.devices = newDevs
	}
	s.localDirectAddrs = localDirect
	s.mu.Unlock()
	s.notifyConfigChanged(newCfg.Clone())
	t := tr(resolvedAppLocale(newCfg.Language))
	if hotSwitchDERP {
		s.SetToast(t.ToastDERPSwitched, false)
	} else {
		s.SetToast(t.ToastSettingsSaved, false)
	}
	return nil
}

// SetPeerDirectAddr sets or clears (when rawAddr is blank) a single peer's custom direct TCP address,
// persists AppConfig without disturbing other settings, and triggers live transport reconfiguration.
func (s *State) SetPeerDirectAddr(ctx context.Context, deviceID, rawAddr string) (string, error) {
	t := tr(s.Locale())
	devID := strings.TrimSpace(deviceID)
	if devID == "" {
		return "", fmt.Errorf("missing device id")
	}

	norm, err := model.NormalizeDirectAddr(rawAddr, model.DefaultDirectPort)
	if err != nil {
		return "", fmt.Errorf("%s", t.ErrInvalidPeerDirect)
	}

	cfg := s.api.Config().Clone()
	if norm == "" {
		if cfg.PeerDirectAddrs != nil {
			delete(cfg.PeerDirectAddrs, devID)
			if len(cfg.PeerDirectAddrs) == 0 {
				cfg.PeerDirectAddrs = nil
			}
		}
	} else {
		if cfg.PeerDirectAddrs == nil {
			cfg.PeerDirectAddrs = make(map[string]string, 1)
		}
		cfg.PeerDirectAddrs[devID] = norm
	}

	if err := s.api.UpdateConfig(ctx, cfg); err != nil {
		s.SetToast(t.ToastSaveFailPref+err.Error(), true)
		return "", err
	}

	newCfg := s.api.Config()
	localDirect := s.fetchLocalDirectAddrs()
	s.mu.Lock()
	s.config = newCfg.Clone()
	s.localDirectAddrs = localDirect
	s.mu.Unlock()
	s.notifyConfigChanged(newCfg.Clone())

	t = tr(ResolveLocale(newCfg.Language))
	if norm == "" {
		s.SetToast(t.DeviceDirectCleared, false)
	} else {
		s.SetToast(fmt.Sprintf(t.DeviceDirectSavedF, norm), false)
	}
	return norm, nil
}

// SetAIEnabled toggles desktop AI integration immediately without closing Settings.
func (s *State) SetAIEnabled(ctx context.Context, enabled bool) error {
	s.mu.RLock()
	ctrl := s.aiCtrl
	s.mu.RUnlock()
	if ctrl == nil {
		return fmt.Errorf("AI integration unavailable")
	}
	err := ctrl.SetEnabled(ctx, enabled)
	s.syncAIStateLocked(ctrl)
	t := tr(s.Locale())
	if err != nil {
		s.SetToast(t.AIApplyFailPref+err.Error(), true)
		return err
	}
	if enabled {
		s.SetToast(t.AIEnabledToast, false)
	} else {
		s.SetToast(t.AIDisabledToast, false)
	}
	return nil
}

// SetAIPort persists and applies a new loopback port for desktop AI integration.
func (s *State) SetAIPort(ctx context.Context, port int) error {
	s.mu.RLock()
	ctrl := s.aiCtrl
	s.mu.RUnlock()
	if ctrl == nil {
		return fmt.Errorf("AI integration unavailable")
	}
	err := ctrl.SetPort(ctx, port)
	s.syncAIStateLocked(ctrl)
	t := tr(s.Locale())
	if err != nil {
		s.SetToast(t.AIApplyFailPref+err.Error(), true)
		return err
	}
	s.SetToast(t.AIPortAppliedToast, false)
	return nil
}

// RegenerateAIToken rotates the desktop AI bearer token immediately.
func (s *State) RegenerateAIToken(ctx context.Context) error {
	s.mu.RLock()
	ctrl := s.aiCtrl
	s.mu.RUnlock()
	if ctrl == nil {
		return fmt.Errorf("AI integration unavailable")
	}
	err := ctrl.RegenerateToken(ctx)
	s.syncAIStateLocked(ctrl)
	t := tr(s.Locale())
	if err != nil {
		s.SetToast(t.AIApplyFailPref+err.Error(), true)
		return err
	}
	s.SetToast(t.AITokenRegenerated, false)
	return nil
}

func (s *State) syncAIStateLocked(ctrl AIController) {
	newCfg := s.api.Config()
	st := ctrl.Status()
	s.mu.Lock()
	s.config = newCfg.Clone()
	s.aiStatus = st
	s.mu.Unlock()
	s.notifyInvalidate()
}

func sortChannels(chs []model.Channel) []model.Channel {
	out := make([]model.Channel, 0, len(chs))
	for _, ch := range chs {
		if ch.Deleted {
			continue
		}
		out = append(out, ch.Clone())
	}
	sort.SliceStable(out, func(i, j int) bool {
		di := out[i].IsDefault || out[i].ChannelID == model.DefaultChannelID
		dj := out[j].IsDefault || out[j].ChannelID == model.DefaultChannelID
		if di != dj {
			return di
		}
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ChannelID < out[j].ChannelID
	})
	return out
}

func filterJoinedChannels(channels []model.Channel, selfDeviceID string) []model.Channel {
	var joined []model.Channel
	for _, ch := range channels {
		if ch.HasMember(selfDeviceID) {
			joined = append(joined, ch.Clone())
		}
	}
	return joined
}

func (s *State) reconcileActiveChannelLocked() (bool, string) {
	cur := model.NormalizeChannelID(s.activeChannelID)
	if len(s.channels) == 0 {
		s.activeChannelID = model.DefaultChannelID
		return cur != model.DefaultChannelID, model.DefaultChannelID
	}
	joined := filterJoinedChannels(s.channels, s.identity.DeviceID)
	for _, ch := range joined {
		if ch.ChannelID == cur {
			s.activeChannelID = cur
			return false, cur
		}
	}
	for _, ch := range joined {
		if ch.IsDefault || ch.ChannelID == model.DefaultChannelID {
			s.activeChannelID = ch.ChannelID
			return cur != ch.ChannelID, ch.ChannelID
		}
	}
	if len(joined) > 0 {
		s.activeChannelID = joined[0].ChannelID
		return cur != joined[0].ChannelID, joined[0].ChannelID
	}
	s.activeChannelID = model.DefaultChannelID
	return cur != model.DefaultChannelID, model.DefaultChannelID
}

func sortMessagesAsc(msgs []model.Message) {
	sort.SliceStable(msgs, func(i, j int) bool {
		if msgs[i].CreatedAt != msgs[j].CreatedAt {
			return msgs[i].CreatedAt < msgs[j].CreatedAt
		}
		return msgs[i].MsgID < msgs[j].MsgID
	})
}

func fileDisplayName(msg *model.Message, fallback string) string {
	if msg != nil && msg.File != nil && msg.File.FileName != "" {
		return msg.File.FileName
	}
	return fallback
}

// FormatBytes formats a byte size into a compact human-readable string.
func FormatBytes(n int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n < 0:
		return "0 B"
	case n < kb:
		return fmt.Sprintf("%d B", n)
	case n < mb:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(kb))
	case n < gb:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	default:
		return fmt.Sprintf("%.2f GB", float64(n)/float64(gb))
	}
}

// FormatTimestamp formats a UnixMilli timestamp into a compact clock string.
func FormatTimestamp(unixMilli int64) string {
	if unixMilli <= 0 {
		return ""
	}
	return time.UnixMilli(unixMilli).Local().Format("15:04")
}

// FormatTimeChip formats a UnixMilli timestamp into a Zen Popover timeline pill label
// using the auto-detected locale (falling back to English).
func FormatTimeChip(unixMilli int64) string {
	return FormatTimeChipLocale(ResolveLocale(model.LanguageAuto), unixMilli)
}
