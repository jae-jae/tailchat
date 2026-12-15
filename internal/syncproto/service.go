package syncproto

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"tailchat/internal/model"
)

var (
	// ErrNotStarted is returned when operations require Start to have been called first.
	ErrNotStarted = errors.New("syncproto: service not started")
	// ErrTransferPaused is returned by DownloadFile when paused via PauseTransfer.
	ErrTransferPaused = errors.New("syncproto: transfer paused")
	// ErrTransferCancelled is returned by DownloadFile when cancelled via CancelTransfer.
	ErrTransferCancelled = errors.New("syncproto: transfer cancelled")
)

// Options configures a Service instance.
type Options struct {
	Platform          string
	DefaultDeviceName string
	DownloadDir       string
	IdentityGenerator func(name, platform string) (model.LocalIdentity, error)

	// AntiEntropyInterval overrides the background sync tick interval (default 15s).
	AntiEntropyInterval time.Duration
	// DownloadWorkers overrides concurrent chunk workers per file (default 4).
	DownloadWorkers int
}

type transferStopAction int

const (
	stopNone transferStopAction = iota
	stopPause
	stopCancel
)

type activeTransfer struct {
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	action transferStopAction
}

func (a *activeTransfer) setAction(act transferStopAction) {
	a.mu.Lock()
	a.action = act
	a.mu.Unlock()
}

func (a *activeTransfer) getAction() transferStopAction {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.action
}

type pairingSession struct {
	secret    string
	channelID string
	expiresAt int64
}

// Service implements model.AppAPI by coordinating storage, CAS, transport, gossip, and transfers.
type Service struct {
	store model.Store
	cas   model.CASStore
	tr    model.PeerTransportProvider
	opts  Options

	mu       sync.RWMutex
	started  bool
	closed   bool
	identity model.LocalIdentity
	cfg      model.AppConfig
	route    model.RouteRecord

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	pairMu   sync.Mutex
	pair     *pairingSession
	memberMu sync.Mutex

	peerMu          sync.RWMutex
	connectedPeers  map[string]bool
	learnedDirectMu sync.RWMutex
	learnedDirect   map[string][]string

	transfersMu     sync.Mutex
	activeTransfers map[string]*activeTransfer
	resumeWakeCh    chan struct{}

	limiter *rateLimiter

	subsMu    sync.RWMutex
	nextSubID uint64
	subs      map[uint64]chan model.AppEvent
}

var (
	_ model.AppAPI             = (*Service)(nil)
	_ model.DirectInfoProvider = (*Service)(nil)
)

// NewService constructs a Service wired to the provided store, CAS, and peer transport.
func NewService(st model.Store, cas model.CASStore, tr model.PeerTransportProvider, opts Options) (*Service, error) {
	if st == nil {
		return nil, errors.New("syncproto: store is nil")
	}
	if cas == nil {
		return nil, errors.New("syncproto: cas is nil")
	}
	if tr == nil {
		return nil, errors.New("syncproto: transport is nil")
	}
	if opts.AntiEntropyInterval <= 0 {
		opts.AntiEntropyInterval = 15 * time.Second
	}
	if opts.DownloadWorkers <= 0 {
		opts.DownloadWorkers = 4
	}
	return &Service{
		store:           st,
		cas:             cas,
		tr:              tr,
		opts:            opts,
		connectedPeers:  make(map[string]bool),
		learnedDirect:   make(map[string][]string),
		activeTransfers: make(map[string]*activeTransfer),
		resumeWakeCh:    make(chan struct{}, 1),
		limiter:         newRateLimiter(0),
		subs:            make(map[uint64]chan model.AppEvent),
	}, nil
}

// Start loads or initializes local identity/config, starts transport, and launches background loops.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	if s.closed {
		s.mu.Unlock()
		return errors.New("syncproto: service already closed")
	}
	s.mu.Unlock()

	id, err := s.loadOrCreateIdentity()
	if err != nil {
		return fmt.Errorf("load identity: %w", err)
	}
	cfg, err := s.loadOrCreateConfig(id)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	s.limiter.SetLimit(cfg.MaxDownloadBytesPerS)

	runCtx, runCancel := context.WithCancel(context.Background())

	s.mu.Lock()
	s.identity = id
	s.cfg = cfg
	s.ctx = runCtx
	s.cancel = runCancel
	s.started = true
	s.mu.Unlock()

	// Register handlers before starting transport so no early streams/events are missed.
	s.tr.SetStreamHandler(s.handleStream)
	s.tr.SetPeerStatusHandler(s.handlePeerStatus)

	route, err := s.tr.Start(ctx, id, cfg.DERP)
	if err != nil {
		runCancel()
		s.mu.Lock()
		s.started = false
		s.mu.Unlock()
		return fmt.Errorf("start transport: %w", err)
	}

	route, err = s.ensureSignedRoute(id, cfg.DERP, route)
	if err != nil {
		_ = s.tr.Close(ctx)
		runCancel()
		s.mu.Lock()
		s.started = false
		s.mu.Unlock()
		return fmt.Errorf("sign self route: %w", err)
	}

	if route.RouteEpoch > id.RouteEpoch {
		id.RouteEpoch = route.RouteEpoch
		if err := s.store.SaveIdentity(id); err != nil {
			_ = s.tr.Close(ctx)
			runCancel()
			s.mu.Lock()
			s.started = false
			s.mu.Unlock()
			return fmt.Errorf("save identity epoch: %w", err)
		}
	}

	s.mu.Lock()
	s.identity = id
	s.route = route
	s.mu.Unlock()

	if err := s.ensureSelfDeviceAndEvent(id, cfg, route); err != nil {
		_ = s.tr.Close(ctx)
		runCancel()
		s.mu.Lock()
		s.started = false
		s.mu.Unlock()
		return fmt.Errorf("bootstrap self device: %w", err)
	}

	s.memberMu.Lock()
	reconcileErr := s.reconcileDevicesWithGroupEventsLocked()
	s.memberMu.Unlock()
	if reconcileErr != nil {
		log.Printf("syncproto: reconcile devices on startup warning: %v", reconcileErr)
	}

	if err := s.ensureChannelsInitialized(); err != nil {
		_ = s.tr.Close(ctx)
		runCancel()
		s.mu.Lock()
		s.started = false
		s.mu.Unlock()
		return fmt.Errorf("bootstrap channels: %w", err)
	}

	if err := s.applyDirectTransportConfig(); err != nil {
		log.Printf("syncproto: direct transport init warning: %v", err)
	}
	s.refreshTransportPeers()

	// Seed connectedPeers from initial PeerStatuses snapshot.
	for _, st := range s.tr.PeerStatuses() {
		if st.Connected {
			s.peerMu.Lock()
			s.connectedPeers[st.DeviceID] = true
			s.peerMu.Unlock()
		}
	}

	s.wg.Add(1)
	go s.antiEntropyLoop(runCtx)

	return nil
}

// Close gracefully cancels background workers, pauses active transfers, and shuts down transport and store.
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	wasStarted := s.started
	cancel := s.cancel
	s.mu.Unlock()

	if !wasStarted {
		return nil
	}

	// Cancel active pairing if running.
	_ = s.CancelPairing()

	// Pause all running transfers cleanly so their bitmaps are persisted before store.Close().
	s.pauseAllActiveTransfers()

	// Cancel background loops and wait for them to finish.
	if cancel != nil {
		cancel()
	}

	waitDone := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-ctx.Done():
	}

	trErr := s.tr.Close(ctx)
	stErr := s.store.Close()

	// Close subscriber channels cleanly after workers have stopped.
	s.subsMu.Lock()
	for id, ch := range s.subs {
		delete(s.subs, id)
		close(ch)
	}
	s.subsMu.Unlock()

	if trErr != nil {
		return trErr
	}
	return stErr
}

// Identity returns a copy of the local device identity.
func (s *Service) Identity() model.LocalIdentity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id := s.identity
	id.SignPublicKey = cloneBytes(id.SignPublicKey)
	id.SignPrivateKey = cloneBytes(id.SignPrivateKey)
	id.GroupPublicKey = cloneBytes(id.GroupPublicKey)
	id.GroupPrivateKey = cloneBytes(id.GroupPrivateKey)
	return id
}

// Config returns a deep copy of the current runtime configuration.
func (s *Service) Config() model.AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Clone()
}

// UpdateConfig persists updated configuration, applying direct connection settings, DERP changes, and rate limits.
func (s *Service) UpdateConfig(ctx context.Context, cfg model.AppConfig) error {
	if err := s.requireStarted(); err != nil {
		return err
	}

	oldCfg := s.Config()
	if cfg.DeviceName == "" {
		cfg.DeviceName = oldCfg.DeviceName
	}
	rawDownloadDir := cfg.DownloadDir
	trimmedDownloadDir := strings.TrimSpace(rawDownloadDir)
	if isIOSSandboxPlatform(s.Identity().Platform) && strings.TrimSpace(s.opts.DownloadDir) != "" {
		cfg.DownloadDir = filepath.Clean(s.opts.DownloadDir)
	} else if trimmedDownloadDir == "" {
		cfg.DownloadDir = oldCfg.DownloadDir
		if strings.TrimSpace(cfg.DownloadDir) == "" {
			cfg.DownloadDir = s.opts.DownloadDir
		}
	} else {
		if relocated, ok := s.relocateLocalPath(trimmedDownloadDir); ok {
			trimmedDownloadDir = relocated
		}
		expanded, err := expandAndCleanDir(trimmedDownloadDir)
		if err != nil {
			return fmt.Errorf("invalid download directory %q: %w", rawDownloadDir, err)
		}
		cfg.DownloadDir = expanded
		if cfg.DownloadDir != oldCfg.DownloadDir || rawDownloadDir != cfg.DownloadDir {
			if err := ensureWritableDir(cfg.DownloadDir); err != nil {
				return fmt.Errorf("invalid download directory %q: %w", cfg.DownloadDir, err)
			}
		}
	}
	if cfg.DERP.Mode == "" {
		cfg.DERP = oldCfg.DERP
	}
	if cfg.Language == "" {
		cfg.Language = model.NormalizeLanguage(oldCfg.Language)
	} else {
		cfg.Language = model.NormalizeLanguage(cfg.Language)
	}
	if cfg.Theme == "" {
		cfg.Theme = model.NormalizeTheme(oldCfg.Theme)
	} else {
		cfg.Theme = model.NormalizeTheme(cfg.Theme)
	}

	if cfg.DirectListenPort < 0 || cfg.DirectListenPort > 65535 {
		return fmt.Errorf("invalid direct listen port %d", cfg.DirectListenPort)
	}
	if !cfg.DirectListenDisabled && cfg.DirectListenPort == 0 {
		cfg.DirectListenPort = model.DefaultDirectPort
	}
	if cfg.AIPort != 0 && (cfg.AIPort < 1024 || cfg.AIPort > 65535) {
		return fmt.Errorf("invalid AI listen port %d (must be 1024-65535)", cfg.AIPort)
	}
	cfg.AIToken = strings.TrimSpace(cfg.AIToken)
	if len(cfg.PeerDirectAddrs) > 0 {
		cleaned := make(map[string]string, len(cfg.PeerDirectAddrs))
		for devID, raw := range cfg.PeerDirectAddrs {
			idTrim := strings.TrimSpace(devID)
			valTrim := strings.TrimSpace(raw)
			if idTrim == "" || valTrim == "" {
				continue
			}
			norm, err := model.NormalizeDirectAddr(valTrim, model.DefaultDirectPort)
			if err != nil {
				return err
			}
			cleaned[idTrim] = norm
		}
		if len(cleaned) > 0 {
			cfg.PeerDirectAddrs = cleaned
		} else {
			cfg.PeerDirectAddrs = nil
		}
	} else {
		cfg.PeerDirectAddrs = nil
	}

	derpChanged := cfg.DERP != oldCfg.DERP
	directChanged := cfg.DirectListenPort != oldCfg.DirectListenPort ||
		cfg.DirectListenDisabled != oldCfg.DirectListenDisabled ||
		!stringMapsEqual(cfg.PeerDirectAddrs, oldCfg.PeerDirectAddrs)

	if err := s.store.SaveConfig(cfg); err != nil {
		return err
	}
	s.limiter.SetLimit(cfg.MaxDownloadBytesPerS)

	s.mu.Lock()
	s.cfg = cfg.Clone()
	id := s.identity
	runCtx := s.ctx
	nameChanged := cfg.DeviceName != id.DeviceName
	if nameChanged {
		id.DeviceName = cfg.DeviceName
		s.identity = id
	}
	s.mu.Unlock()

	if nameChanged {
		_ = s.store.SaveIdentity(id)
		s.memberMu.Lock()
		updated := false
		if dev, err := s.store.GetDevice(id.DeviceID); err == nil && dev != nil {
			dev.Name = cfg.DeviceName
			_ = s.store.UpsertDevice(*dev)
			updated = true
		}
		s.memberMu.Unlock()
		if updated {
			s.emit(model.AppEvent{Type: model.EventDevicesUpdated})
		}
		if runCtx != nil {
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.syncAllPeers(runCtx)
			}()
		}
	}

	var directErr error
	if directChanged {
		directErr = s.applyDirectTransportConfig()
	}

	s.emit(model.AppEvent{Type: model.EventConfigUpdated})

	if derpChanged {
		if err := s.UpdateDERP(ctx, cfg.DERP); err != nil {
			return err
		}
	}
	return directErr
}

// UpdateDERP hot-switches DERP settings, increments RouteEpoch, signs MemberEventRoute, and gossips it.
func (s *Service) UpdateDERP(ctx context.Context, derp model.DERPConfig) error {
	if err := s.requireStarted(); err != nil {
		return err
	}

	route, err := s.tr.UpdateDERP(ctx, derp)
	if err != nil {
		return fmt.Errorf("transport update DERP: %w", err)
	}

	s.mu.Lock()
	id := s.identity
	cfg := s.cfg
	prevEpoch := id.RouteEpoch
	if s.route.RouteEpoch > prevEpoch {
		prevEpoch = s.route.RouteEpoch
	}
	if route.RouteEpoch <= prevEpoch {
		route.RouteEpoch = prevEpoch + 1
	}
	route.DeviceID = id.DeviceID
	route.SignPublicKey = cloneBytes(id.SignPublicKey)
	route.DERP = derp
	route.UpdatedAt = time.Now().UnixMilli()
	if err := model.SignRouteRecord(&route, ed25519.PrivateKey(id.SignPrivateKey)); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("sign updated route: %w", err)
	}

	id.RouteEpoch = route.RouteEpoch
	cfg.DERP = derp
	s.identity = id
	s.cfg = cfg
	s.route = route
	s.mu.Unlock()

	if err := s.store.SaveIdentity(id); err != nil {
		return err
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		return err
	}
	s.emit(model.AppEvent{Type: model.EventConfigUpdated})

	ev := model.MemberEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		Kind:           model.MemberEventRoute,
		TargetDeviceID: id.DeviceID,
		DeviceName:     cfg.DeviceName,
		Platform:       id.Platform,
		SignPublicKey:  cloneBytes(id.SignPublicKey),
		Route:          &route,
		Epoch:          route.RouteEpoch,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      time.Now().UnixMilli(),
	}
	if err := model.SignMemberEvent(&ev, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		return fmt.Errorf("sign member route event: %w", err)
	}

	if _, err := s.applyMemberEvent(ev, ""); err != nil {
		return err
	}

	s.gossipMemberEvents(ctx, []model.MemberEvent{ev}, "")
	return nil
}

// --- Channels ---

// ListChannels returns all non-deleted channels that this device belongs to.
func (s *Service) ListChannels() ([]model.Channel, error) {
	channels, err := s.store.ListChannels(false)
	if err != nil {
		return nil, err
	}
	selfID := s.Identity().DeviceID
	out := make([]model.Channel, 0, len(channels))
	for _, ch := range channels {
		if ch.HasMember(selfID) {
			out = append(out, ch.Clone())
		}
	}
	return out, nil
}

// GetChannel returns a channel by ID (normalizing empty to DefaultChannelID).
func (s *Service) GetChannel(channelID string) (*model.Channel, error) {
	chID := model.NormalizeChannelID(channelID)
	ch, err := s.store.GetChannel(chID)
	if err != nil || ch == nil {
		return ch, err
	}
	cp := ch.Clone()
	return &cp, nil
}

// nextChannelEventCreatedAtLocked returns a monotonic UnixMilli timestamp strictly
// greater than any existing event for channelID in the current group, preventing
// clock skew on another peer from causing new local channel mutations to sort behind
// older events and be silently ignored or overwritten. Caller must hold s.memberMu.
func (s *Service) nextChannelEventCreatedAtLocked(groupID, channelID string) int64 {
	now := time.Now().UnixMilli()
	chID := model.NormalizeChannelID(channelID)
	events, err := s.store.ListChannelEvents()
	if err != nil {
		return now
	}
	maxTS := int64(0)
	for _, ev := range events {
		if ev.GroupID != groupID {
			continue
		}
		if model.NormalizeChannelID(ev.ChannelID) == chID && ev.CreatedAt > maxTS {
			maxTS = ev.CreatedAt
		}
	}
	if maxTS >= now {
		return maxTS + 1
	}
	return now
}

// CreateChannel creates, signs, persists, and gossips a new custom channel.
func (s *Service) CreateChannel(ctx context.Context, name string, memberDeviceIDs []string) (*model.Channel, error) {
	if err := s.requireStarted(); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, errors.New("channel name cannot be empty")
	}

	id := s.Identity()

	s.memberMu.Lock()
	memberSet := make(map[string]struct{}, len(memberDeviceIDs)+1)
	for _, raw := range memberDeviceIDs {
		devID := strings.TrimSpace(raw)
		if devID == "" {
			continue
		}
		dev, err := s.store.GetDevice(devID)
		if err != nil {
			s.memberMu.Unlock()
			return nil, err
		}
		if dev == nil || dev.Revoked {
			s.memberMu.Unlock()
			return nil, fmt.Errorf("device %s is not an active group member", devID)
		}
		memberSet[devID] = struct{}{}
	}
	if len(memberSet) == 0 {
		memberSet[id.DeviceID] = struct{}{}
	}
	members := make([]string, 0, len(memberSet))
	for devID := range memberSet {
		members = append(members, devID)
	}
	sort.Strings(members)

	chID := model.NewULID()
	ev := model.ChannelEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		ChannelID:      chID,
		Kind:           model.ChannelEventCreate,
		Name:           trimmed,
		Members:        members,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      s.nextChannelEventCreatedAtLocked(id.GroupID, chID),
	}
	if err := model.SignChannelEvent(&ev, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		s.memberMu.Unlock()
		return nil, fmt.Errorf("sign channel create event: %w", err)
	}
	applied, removedOrDeleted, newlyJoined, peersGained, err := s.applyChannelEventLocked(ev)
	s.memberMu.Unlock()
	if err != nil {
		return nil, err
	}
	if applied {
		s.postChannelMutationEffects(ctx, []model.ChannelEvent{ev}, "", removedOrDeleted, newlyJoined, peersGained)
	}

	return s.GetChannel(chID)
}

// RenameChannel updates the display name of an existing non-deleted channel (including default).
func (s *Service) RenameChannel(ctx context.Context, channelID, newName string) error {
	if err := s.requireStarted(); err != nil {
		return err
	}
	chID := model.NormalizeChannelID(channelID)
	trimmed := strings.TrimSpace(newName)
	if trimmed == "" {
		return errors.New("channel name cannot be empty")
	}

	id := s.Identity()

	s.memberMu.Lock()
	ch, err := s.store.GetChannel(chID)
	if err != nil {
		s.memberMu.Unlock()
		return err
	}
	if ch == nil || ch.Deleted {
		s.memberMu.Unlock()
		return fmt.Errorf("channel %s not found", chID)
	}
	if !ch.HasMember(id.DeviceID) {
		s.memberMu.Unlock()
		return fmt.Errorf("only channel members can rename channel %s", chID)
	}
	ev := model.ChannelEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		ChannelID:      chID,
		Kind:           model.ChannelEventRename,
		Name:           trimmed,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      s.nextChannelEventCreatedAtLocked(id.GroupID, chID),
	}
	if err := model.SignChannelEvent(&ev, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		s.memberMu.Unlock()
		return fmt.Errorf("sign channel rename event: %w", err)
	}
	applied, removedOrDeleted, newlyJoined, peersGained, err := s.applyChannelEventLocked(ev)
	s.memberMu.Unlock()
	if err != nil {
		return err
	}
	if applied {
		s.postChannelMutationEffects(ctx, []model.ChannelEvent{ev}, "", removedOrDeleted, newlyJoined, peersGained)
	}
	return nil
}

// DeleteChannel marks a custom channel as deleted, cleans local messages, and gossips deletion.
func (s *Service) DeleteChannel(ctx context.Context, channelID string) error {
	if err := s.requireStarted(); err != nil {
		return err
	}
	chID := model.NormalizeChannelID(channelID)
	if chID == model.DefaultChannelID {
		return errors.New("cannot delete default channel")
	}

	id := s.Identity()

	s.memberMu.Lock()
	ch, err := s.store.GetChannel(chID)
	if err != nil {
		s.memberMu.Unlock()
		return err
	}
	if ch == nil || ch.Deleted {
		s.memberMu.Unlock()
		return fmt.Errorf("channel %s not found", chID)
	}
	if !ch.HasMember(id.DeviceID) {
		s.memberMu.Unlock()
		return fmt.Errorf("only channel members can delete channel %s", chID)
	}
	ev := model.ChannelEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		ChannelID:      chID,
		Kind:           model.ChannelEventDelete,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      s.nextChannelEventCreatedAtLocked(id.GroupID, chID),
	}
	if err := model.SignChannelEvent(&ev, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		s.memberMu.Unlock()
		return fmt.Errorf("sign channel delete event: %w", err)
	}
	applied, removedOrDeleted, newlyJoined, peersGained, err := s.applyChannelEventLocked(ev)
	s.memberMu.Unlock()
	if err != nil {
		return err
	}
	if applied {
		s.postChannelMutationEffects(ctx, []model.ChannelEvent{ev}, "", removedOrDeleted, newlyJoined, peersGained)
	}
	return nil
}

// AddChannelMember adds an active device to a non-deleted channel and triggers history sync.
func (s *Service) AddChannelMember(ctx context.Context, channelID, deviceID string) error {
	if err := s.requireStarted(); err != nil {
		return err
	}
	chID := model.NormalizeChannelID(channelID)
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return errors.New("device ID is empty")
	}

	id := s.Identity()

	s.memberMu.Lock()
	ch, err := s.store.GetChannel(chID)
	if err != nil {
		s.memberMu.Unlock()
		return err
	}
	if ch == nil || ch.Deleted {
		s.memberMu.Unlock()
		return fmt.Errorf("channel %s not found", chID)
	}
	if !ch.HasMember(id.DeviceID) {
		s.memberMu.Unlock()
		return fmt.Errorf("only channel members can add devices to channel %s", chID)
	}
	dev, err := s.store.GetDevice(deviceID)
	if err != nil {
		s.memberMu.Unlock()
		return err
	}
	if dev == nil || dev.Revoked {
		s.memberMu.Unlock()
		return fmt.Errorf("device %s is not an active group member", deviceID)
	}
	if ch.HasMember(deviceID) {
		s.memberMu.Unlock()
		return nil
	}

	ev := model.ChannelEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		ChannelID:      chID,
		Kind:           model.ChannelEventMemberAdd,
		TargetDeviceID: deviceID,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      s.nextChannelEventCreatedAtLocked(id.GroupID, chID),
	}
	if err := model.SignChannelEvent(&ev, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		s.memberMu.Unlock()
		return fmt.Errorf("sign channel member add event: %w", err)
	}
	applied, removedOrDeleted, newlyJoined, peersGained, err := s.applyChannelEventLocked(ev)
	var updatedCh *model.Channel
	if err == nil {
		updatedCh, _ = s.store.GetChannel(chID)
	}
	s.memberMu.Unlock()
	if err != nil {
		return err
	}
	if applied {
		s.postChannelMutationEffects(ctx, []model.ChannelEvent{ev}, "", removedOrDeleted, newlyJoined, peersGained)
	}
	if updatedCh == nil || !updatedCh.HasMember(deviceID) {
		return fmt.Errorf("channel %s is not active in current group", chID)
	}
	return nil
}

// RemoveChannelMember removes a device from a channel, rejecting removal of the last remaining member.
func (s *Service) RemoveChannelMember(ctx context.Context, channelID, deviceID string) error {
	if err := s.requireStarted(); err != nil {
		return err
	}
	chID := model.NormalizeChannelID(channelID)
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return errors.New("device ID is empty")
	}

	id := s.Identity()

	s.memberMu.Lock()
	ch, err := s.store.GetChannel(chID)
	if err != nil {
		s.memberMu.Unlock()
		return err
	}
	if ch == nil || ch.Deleted {
		s.memberMu.Unlock()
		return fmt.Errorf("channel %s not found", chID)
	}
	if !ch.HasMember(id.DeviceID) {
		s.memberMu.Unlock()
		return fmt.Errorf("only channel members can remove devices from channel %s", chID)
	}
	if !ch.HasMember(deviceID) {
		s.memberMu.Unlock()
		return nil
	}
	activeCount := 0
	for _, m := range ch.Members {
		if dev, err := s.store.GetDevice(m); err == nil && dev != nil && !dev.Revoked {
			activeCount++
		}
	}
	if activeCount <= 1 {
		s.memberMu.Unlock()
		return errors.New("cannot remove the last remaining member from a channel")
	}

	ev := model.ChannelEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		ChannelID:      chID,
		Kind:           model.ChannelEventMemberRemove,
		TargetDeviceID: deviceID,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      s.nextChannelEventCreatedAtLocked(id.GroupID, chID),
	}
	if err := model.SignChannelEvent(&ev, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		s.memberMu.Unlock()
		return fmt.Errorf("sign channel member remove event: %w", err)
	}
	applied, removedOrDeleted, newlyJoined, peersGained, err := s.applyChannelEventLocked(ev)
	var updatedCh *model.Channel
	if err == nil {
		updatedCh, _ = s.store.GetChannel(chID)
	}
	s.memberMu.Unlock()
	if err != nil {
		return err
	}
	if applied {
		s.postChannelMutationEffects(ctx, []model.ChannelEvent{ev}, "", removedOrDeleted, newlyJoined, peersGained)
	}
	if updatedCh != nil && updatedCh.HasMember(deviceID) {
		return fmt.Errorf("failed to remove device %s from channel %s", deviceID, chID)
	}
	return nil
}

func (s *Service) requireChannelMember(channelID string) (string, error) {
	chID := model.NormalizeChannelID(channelID)
	id := s.Identity()
	ch, err := s.store.GetChannel(chID)
	if err != nil {
		return "", err
	}
	if ch == nil || ch.Deleted {
		return "", fmt.Errorf("channel %s not found", chID)
	}
	if !ch.HasMember(id.DeviceID) {
		return "", fmt.Errorf("device is not a member of channel %s", chID)
	}
	return chID, nil
}

// SendText creates, persists, and broadcasts a text message in the default channel.
func (s *Service) SendText(ctx context.Context, text string) (*model.Message, error) {
	return s.SendTextInChannel(ctx, model.DefaultChannelID, text)
}

// SendTextInChannel creates, persists, and broadcasts a text message in channelID.
func (s *Service) SendTextInChannel(ctx context.Context, channelID, text string) (*model.Message, error) {
	if err := s.requireStarted(); err != nil {
		return nil, err
	}
	chID, err := s.requireChannelMember(channelID)
	if err != nil {
		return nil, err
	}
	id := s.Identity()
	cfg := s.Config()

	seq, err := s.store.NextAuthorSeq(id.DeviceID)
	if err != nil {
		return nil, err
	}
	msg := model.Message{
		MsgID:          model.NewULID(),
		ChannelID:      chID,
		AuthorDeviceID: id.DeviceID,
		AuthorName:     cfg.DeviceName,
		AuthorSeq:      seq,
		Kind:           model.MessageKindText,
		TextBody:       text,
		CreatedAt:      time.Now().UnixMilli(),
	}
	if _, err := s.store.SaveMessage(msg); err != nil {
		return nil, err
	}

	msgCopy := cloneMessage(msg)
	s.emit(model.AppEvent{
		Type:      model.EventMessageAdded,
		ChannelID: chID,
		Message:   &msgCopy,
	})
	s.broadcastMessagesAsync([]model.Message{msg})
	return &msg, nil
}

// SendFile ingests a local file into CAS and broadcasts metadata in the default channel.
func (s *Service) SendFile(ctx context.Context, filePath string) (*model.Message, error) {
	return s.SendFileInChannel(ctx, model.DefaultChannelID, filePath)
}

// SendFileInChannel ingests a local file into CAS, creates a file message, and broadcasts metadata in channelID.
func (s *Service) SendFileInChannel(ctx context.Context, channelID, filePath string) (*model.Message, error) {
	if err := s.requireStarted(); err != nil {
		return nil, err
	}
	chID, err := s.requireChannelMember(channelID)
	if err != nil {
		return nil, err
	}
	normPath := normalizeLocalFilePath(filePath)
	if normPath == "" {
		return nil, errors.New("file path is empty")
	}
	info, err := os.Stat(normPath)
	if err != nil {
		return nil, fmt.Errorf("stat file %q: %w", normPath, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("cannot send directory %q", normPath)
	}
	blob, err := s.cas.IngestFile(normPath)
	if err != nil {
		return nil, fmt.Errorf("ingest file: %w", err)
	}
	// Preserve the original local path (with real filename & extension) rather than internal CAS blob path.
	blob.LocalPath = normPath
	return s.publishFileBlob(ctx, chID, blob)
}

// SendBytes ingests in-memory bytes into CAS and broadcasts metadata in the default channel.
func (s *Service) SendBytes(ctx context.Context, fileName, mimeType string, data []byte) (*model.Message, error) {
	return s.SendBytesInChannel(ctx, model.DefaultChannelID, fileName, mimeType, data)
}

// SendBytesInChannel ingests in-memory bytes into CAS, creates a file message, and broadcasts metadata in channelID.
func (s *Service) SendBytesInChannel(ctx context.Context, channelID, fileName, mimeType string, data []byte) (*model.Message, error) {
	if err := s.requireStarted(); err != nil {
		return nil, err
	}
	chID, err := s.requireChannelMember(channelID)
	if err != nil {
		return nil, err
	}
	blob, err := s.cas.IngestBytes(fileName, mimeType, data)
	if err != nil {
		return nil, fmt.Errorf("ingest bytes: %w", err)
	}
	if downloadDir := s.effectiveDownloadDir(); downloadDir != "" {
		if err := os.MkdirAll(downloadDir, 0o755); err == nil {
			if assembledPath, err := s.cas.AssembleFile(*blob, downloadDir); err == nil && assembledPath != "" {
				blob.LocalPath = assembledPath
			}
		}
	}
	return s.publishFileBlob(ctx, chID, blob)
}

func (s *Service) publishFileBlob(ctx context.Context, channelID string, blob *model.FileBlob) (*model.Message, error) {
	id := s.Identity()
	cfg := s.Config()
	chID := model.NormalizeChannelID(channelID)

	if blob.ChunkSize <= 0 {
		blob.ChunkSize = model.DefaultChunkSize
	}
	blob.Seeders = appendUniqueString(blob.Seeders, id.DeviceID)

	if err := s.store.UpsertFileBlob(*blob); err != nil {
		return nil, err
	}
	_ = s.store.AddBlobSeeder(blob.BlobHash, id.DeviceID)

	seq, err := s.store.NextAuthorSeq(id.DeviceID)
	if err != nil {
		return nil, err
	}
	msg := model.Message{
		MsgID:          model.NewULID(),
		ChannelID:      chID,
		AuthorDeviceID: id.DeviceID,
		AuthorName:     cfg.DeviceName,
		AuthorSeq:      seq,
		Kind:           model.MessageKindFile,
		BlobHash:       blob.BlobHash,
		CreatedAt:      time.Now().UnixMilli(),
		File:           cloneFileBlob(blob),
	}
	if _, err := s.store.SaveMessage(msg); err != nil {
		return nil, err
	}

	msgCopy := cloneMessage(msg)
	s.emit(model.AppEvent{
		Type:      model.EventMessageAdded,
		ChannelID: chID,
		Message:   &msgCopy,
	})
	s.broadcastMessagesAsync([]model.Message{msg})
	return &msg, nil
}

// DeleteMessage appends a tombstone message for msgID and broadcasts it to members of that channel.
func (s *Service) DeleteMessage(ctx context.Context, msgID string) error {
	if err := s.requireStarted(); err != nil {
		return err
	}
	chID := model.DefaultChannelID
	if target, err := s.store.GetMessage(msgID); err == nil && target != nil {
		chID = model.NormalizeChannelID(target.ChannelID)
	}
	chID, err := s.requireChannelMember(chID)
	if err != nil {
		return err
	}

	id := s.Identity()
	cfg := s.Config()

	seq, err := s.store.NextAuthorSeq(id.DeviceID)
	if err != nil {
		return err
	}
	msg := model.Message{
		MsgID:          model.NewULID(),
		ChannelID:      chID,
		AuthorDeviceID: id.DeviceID,
		AuthorName:     cfg.DeviceName,
		AuthorSeq:      seq,
		Kind:           model.MessageKindTombstone,
		TargetMsgID:    msgID,
		CreatedAt:      time.Now().UnixMilli(),
	}
	if _, err := s.store.SaveMessage(msg); err != nil {
		return err
	}

	msgCopy := cloneMessage(msg)
	s.emit(model.AppEvent{
		Type:      model.EventMessageDeleted,
		ChannelID: chID,
		Message:   &msgCopy,
	})
	s.broadcastMessagesAsync([]model.Message{msg})
	return nil
}

// ClearAllMessages appends tombstones for all active messages in the default channel and broadcasts them.
func (s *Service) ClearAllMessages(ctx context.Context) error {
	return s.ClearChannelMessages(ctx, model.DefaultChannelID)
}

// ClearChannelMessages appends tombstones for all active messages in channelID and broadcasts them to members
// without removing any local downloaded files or CAS blobs.
func (s *Service) ClearChannelMessages(ctx context.Context, channelID string) error {
	if err := s.requireStarted(); err != nil {
		return err
	}
	chID, err := s.requireChannelMember(channelID)
	if err != nil {
		return err
	}
	msgs, err := s.store.ListMessages(chID, 1_000_000, "")
	if err != nil {
		return fmt.Errorf("list messages: %w", err)
	}
	if len(msgs) == 0 {
		return nil
	}

	alreadyDeleted := make(map[string]struct{})
	for _, m := range msgs {
		if m.Kind == model.MessageKindTombstone && m.TargetMsgID != "" {
			alreadyDeleted[m.TargetMsgID] = struct{}{}
		}
	}

	id := s.Identity()
	cfg := s.Config()
	now := time.Now().UnixMilli()
	tombstones := make([]model.Message, 0, len(msgs))

	for _, m := range msgs {
		if m.Kind == model.MessageKindTombstone {
			continue
		}
		if _, done := alreadyDeleted[m.MsgID]; done {
			continue
		}
		seq, err := s.store.NextAuthorSeq(id.DeviceID)
		if err != nil {
			return err
		}
		tombstone := model.Message{
			MsgID:          model.NewULID(),
			ChannelID:      chID,
			AuthorDeviceID: id.DeviceID,
			AuthorName:     cfg.DeviceName,
			AuthorSeq:      seq,
			Kind:           model.MessageKindTombstone,
			TargetMsgID:    m.MsgID,
			CreatedAt:      now,
		}
		if _, err := s.store.SaveMessage(tombstone); err != nil {
			return err
		}
		msgCopy := cloneMessage(tombstone)
		s.emit(model.AppEvent{
			Type:      model.EventMessageDeleted,
			ChannelID: chID,
			Message:   &msgCopy,
		})
		tombstones = append(tombstones, tombstone)
	}

	if len(tombstones) > 0 {
		s.broadcastMessagesAsync(tombstones)
	}
	return nil
}

// ResolveLocalFile returns a guaranteed-existing, user-facing local file path for blobHash,
// transparently materializing from CAS into DownloadDir when the original path is missing or points to internal CAS storage.
func (s *Service) ResolveLocalFile(ctx context.Context, blobHash string) (string, error) {
	if err := s.requireStarted(); err != nil {
		return "", err
	}
	blobHash = strings.TrimSpace(blobHash)
	if blobHash == "" {
		return "", errors.New("blob hash is empty")
	}

	blob, err := s.store.GetFileBlob(blobHash)
	if err != nil {
		return "", fmt.Errorf("lookup file blob %s: %w", blobHash, err)
	}
	if blob == nil {
		return "", fmt.Errorf("file blob %s not found", blobHash)
	}

	if relocated, ok := s.relocateLocalPath(blob.LocalPath); ok && isUsableLocalFile(relocated, blob.BlobHash) {
		blob.LocalPath = relocated
		_ = s.store.UpsertFileBlob(*blob)
		return blob.LocalPath, nil
	}
	if isUsableLocalFile(blob.LocalPath, blob.BlobHash) {
		return blob.LocalPath, nil
	}

	_, hasComplete := s.cas.HasCompleteBlob(blobHash)
	hasChunks := false
	if !hasComplete && blob.ChunkCount > 0 {
		if _, readErr := s.cas.ReadChunk(blobHash, 0); readErr == nil {
			hasChunks = true
		}
	}
	if !hasComplete && !hasChunks {
		return "", errors.New("file not available locally; please download first")
	}

	downloadDir := s.effectiveDownloadDir()
	if err := os.MkdirAll(downloadDir, 0o755); err != nil {
		return "", fmt.Errorf("prepare download directory %q: %w", downloadDir, err)
	}

	localPath, err := s.cas.AssembleFile(*blob, downloadDir)
	if err != nil {
		return "", fmt.Errorf("file not available locally; please download first (%w)", err)
	}
	if !isUsableLocalFile(localPath, blob.BlobHash) {
		return "", fmt.Errorf("materialized file %q is not accessible", localPath)
	}

	blob.LocalPath = localPath
	if err := s.store.UpsertFileBlob(*blob); err != nil {
		return "", fmt.Errorf("persist resolved file path: %w", err)
	}
	return localPath, nil
}

// ListMessages returns paginated messages from the default channel.
func (s *Service) ListMessages(limit int, beforeMsgID string) ([]model.Message, error) {
	return s.ListChannelMessages(model.DefaultChannelID, limit, beforeMsgID)
}

// ListChannelMessages returns paginated messages from channelID.
func (s *Service) ListChannelMessages(channelID string, limit int, beforeMsgID string) ([]model.Message, error) {
	chID := model.NormalizeChannelID(channelID)
	msgs, err := s.store.ListMessages(chID, limit, beforeMsgID)
	if err != nil {
		return nil, err
	}
	s.repairMessageFilePaths(msgs)
	return msgs, nil
}

// SearchMessages searches messages in the default channel via the local store.
func (s *Service) SearchMessages(query string, limit int) ([]model.Message, error) {
	return s.SearchChannelMessages(model.DefaultChannelID, query, limit)
}

// SearchChannelMessages searches messages in channelID via the local store.
func (s *Service) SearchChannelMessages(channelID, query string, limit int) ([]model.Message, error) {
	chID := model.NormalizeChannelID(channelID)
	msgs, err := s.store.SearchMessages(chID, query, limit)
	if err != nil {
		return nil, err
	}
	s.repairMessageFilePaths(msgs)
	return msgs, nil
}

// DownloadFile downloads missing chunks for blobHash concurrently and assembles the verified file.
func (s *Service) DownloadFile(ctx context.Context, blobHash string) error {
	if err := s.requireStarted(); err != nil {
		return err
	}
	return s.runDownload(ctx, blobHash)
}

// PauseTransfer pauses an active or queued download while preserving its verified chunk bitmap.
func (s *Service) PauseTransfer(blobHash string) error {
	s.transfersMu.Lock()
	at, ok := s.activeTransfers[blobHash]
	s.transfersMu.Unlock()

	if ok {
		at.setAction(stopPause)
		at.cancel()
		<-at.done
		return nil
	}

	task, err := s.store.GetTransferTask(blobHash)
	if err != nil || task == nil {
		return err
	}
	if task.State == model.TransferDone || task.State == model.TransferPaused {
		return nil
	}
	task.State = model.TransferPaused
	task.UpdatedAt = time.Now().UnixMilli()
	if err := s.store.UpsertTransferTask(*task); err != nil {
		return err
	}
	tc := cloneTransferTask(*task)
	s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})
	return nil
}

// CancelTransfer cancels an active or queued transfer and marks it cancelled.
func (s *Service) CancelTransfer(blobHash string) error {
	s.transfersMu.Lock()
	at, ok := s.activeTransfers[blobHash]
	s.transfersMu.Unlock()

	if ok {
		at.setAction(stopCancel)
		at.cancel()
		<-at.done
		return nil
	}

	task, err := s.store.GetTransferTask(blobHash)
	if err != nil || task == nil {
		return err
	}
	if task.State == model.TransferDone || task.State == model.TransferCancelled {
		return nil
	}
	task.State = model.TransferCancelled
	task.UpdatedAt = time.Now().UnixMilli()
	if err := s.store.UpsertTransferTask(*task); err != nil {
		return err
	}
	tc := cloneTransferTask(*task)
	s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})
	return nil
}

// GetTransfer returns the persisted transfer task for blobHash.
func (s *Service) GetTransfer(blobHash string) (*model.TransferTask, error) {
	return s.store.GetTransferTask(blobHash)
}

// ListTransfers returns all persisted transfer tasks.
func (s *Service) ListTransfers() ([]model.TransferTask, error) {
	return s.store.ListTransferTasks()
}

// HasActiveTransfers reports whether any transfer is currently queued or running.
func (s *Service) HasActiveTransfers() bool {
	s.transfersMu.Lock()
	active := len(s.activeTransfers) > 0
	s.transfersMu.Unlock()
	if active {
		return true
	}
	tasks, err := s.store.ListTransferTasks()
	if err != nil {
		return false
	}
	for _, t := range tasks {
		if t.State == model.TransferQueued || t.State == model.TransferRunning {
			return true
		}
	}
	return false
}

// ListDevices lists paired devices from the local store and hydrates runtime auto-discovered LAN endpoints.
func (s *Service) ListDevices(includeRevoked bool) ([]model.Device, error) {
	devs, err := s.store.ListDevices(includeRevoked)
	if err != nil {
		return nil, err
	}
	selfID := s.Identity().DeviceID
	localAddrs := s.LocalDirectAddrs()

	s.learnedDirectMu.RLock()
	for i := range devs {
		if devs[i].IsSelf || (selfID != "" && devs[i].DeviceID == selfID) {
			if len(localAddrs) > 0 {
				devs[i].DirectAddrs = append([]string(nil), localAddrs...)
			}
			continue
		}
		if learned := s.learnedDirect[devs[i].DeviceID]; len(learned) > 0 {
			devs[i].DirectAddrs = append([]string(nil), learned...)
		}
	}
	s.learnedDirectMu.RUnlock()
	return devs, nil
}

// LocalDirectAddrs returns the currently advertised local LAN direct endpoints.
func (s *Service) LocalDirectAddrs() []string {
	dtc, ok := s.tr.(model.DirectTransportConfigurer)
	if !ok {
		return nil
	}
	return dtc.LocalDirectAddrs()
}

func (s *Service) applyDirectTransportConfig() error {
	dtc, ok := s.tr.(model.DirectTransportConfigurer)
	if !ok {
		return nil
	}
	cfg := s.Config()
	listenPort := cfg.EffectiveDirectListenPort()

	s.learnedDirectMu.RLock()
	learnedCopy := make(map[string][]string, len(s.learnedDirect))
	for k, v := range s.learnedDirect {
		if len(v) > 0 {
			learnedCopy[k] = append([]string(nil), v...)
		}
	}
	s.learnedDirectMu.RUnlock()

	return dtc.ConfigureDirect(listenPort, cfg.PeerDirectAddrs, learnedCopy)
}

func (s *Service) recordLearnedDirectAddrs(peerDeviceID string, rawAddrs []string) {
	if peerDeviceID == "" || len(rawAddrs) == 0 {
		return
	}
	seen := make(map[string]struct{}, len(rawAddrs))
	cleaned := make([]string, 0, len(rawAddrs))
	for _, raw := range rawAddrs {
		norm, err := model.NormalizeDirectAddr(raw, model.DefaultDirectPort)
		if err != nil || norm == "" {
			continue
		}
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		cleaned = append(cleaned, norm)
	}
	if len(cleaned) == 0 {
		return
	}

	changed := false
	s.learnedDirectMu.Lock()
	if !stringSlicesEqual(s.learnedDirect[peerDeviceID], cleaned) {
		s.learnedDirect[peerDeviceID] = cleaned
		changed = true
	}
	s.learnedDirectMu.Unlock()

	if changed {
		if err := s.applyDirectTransportConfig(); err != nil {
			log.Printf("syncproto: apply learned direct addrs warning: %v", err)
		}
		s.emit(model.AppEvent{Type: model.EventDevicesUpdated})
	}
}

func stringMapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		if vb, ok := b[k]; !ok || va != vb {
			return false
		}
	}
	return true
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// PeerStatuses returns the transport's current peer connectivity snapshot.
func (s *Service) PeerStatuses() []model.PeerConnStatus {
	return s.tr.PeerStatuses()
}

// CreatePairingCode opens a temporary pairing listener targeting the default channel.
func (s *Service) CreatePairingCode(ctx context.Context, ttlSeconds int) (string, model.PairingToken, error) {
	return s.CreateChannelPairingCode(ctx, model.DefaultChannelID, ttlSeconds)
}

// CreateChannelPairingCode opens a temporary pairing listener targeting channelID (alongside default).
func (s *Service) CreateChannelPairingCode(ctx context.Context, channelID string, ttlSeconds int) (string, model.PairingToken, error) {
	if err := s.requireStarted(); err != nil {
		return "", model.PairingToken{}, err
	}
	chID := model.NormalizeChannelID(channelID)
	if chID != model.DefaultChannelID {
		ch, err := s.store.GetChannel(chID)
		if err != nil {
			return "", model.PairingToken{}, err
		}
		if ch == nil || ch.Deleted {
			return "", model.PairingToken{}, fmt.Errorf("channel %s not found", chID)
		}
		if !ch.HasMember(s.Identity().DeviceID) {
			return "", model.PairingToken{}, fmt.Errorf("only channel members can create a pairing code for channel %s", chID)
		}
	}
	if ttlSeconds <= 0 {
		ttlSeconds = 300
	}

	secret, err := model.RandomSecret(24)
	if err != nil {
		return "", model.PairingToken{}, fmt.Errorf("generate pairing secret: %w", err)
	}

	addr, port, err := s.tr.StartPairing(ctx, s.handlePairingConn)
	if err != nil {
		return "", model.PairingToken{}, fmt.Errorf("start pairing listener: %w", err)
	}

	expiresAt := time.Now().Add(time.Duration(ttlSeconds) * time.Second).UnixMilli()
	s.pairMu.Lock()
	s.pair = &pairingSession{
		secret:    secret,
		channelID: chID,
		expiresAt: expiresAt,
	}
	s.pairMu.Unlock()

	id := s.Identity()
	cfg := s.Config()
	groupSize, hasCustom := s.localGroupSummary()
	tok := model.PairingToken{
		Version:           1,
		GroupID:           id.GroupID,
		HostDevID:         id.DeviceID,
		HostName:          cfg.DeviceName,
		TailcatAddr:       addr,
		PairingPort:       port,
		Secret:            secret,
		DERP:              cfg.DERP,
		ExpiresAt:         expiresAt,
		GroupSize:         groupSize,
		HasCustomChannels: hasCustom,
		SupportReverse:    true,
	}
	if chID != model.DefaultChannelID {
		tok.ChannelID = chID
	}
	code, err := tok.Encode()
	if err != nil {
		_ = s.CancelPairing()
		return "", model.PairingToken{}, err
	}
	log.Printf("syncproto: pairing listener started channel=%s group_size=%d has_custom=%v ttl=%ds", chID, groupSize, hasCustom, ttlSeconds)
	return code, tok, nil
}

// CancelPairing invalidates any active pairing code and closes the pairing listener.
func (s *Service) CancelPairing() error {
	s.pairMu.Lock()
	s.pair = nil
	s.pairMu.Unlock()
	return s.tr.StopPairing()
}

// JoinWithPairingCode connects to a pairing host, negotiates group direction, and syncs.
func (s *Service) JoinWithPairingCode(ctx context.Context, code string) error {
	return s.JoinWithPairingCodeWithOptions(ctx, code, model.JoinPairingOptions{})
}

// JoinWithPairingCodeWithOptions pairs using smart group-state negotiation:
//   - Solo + Solo or Solo + Established: forward join (scanner adopts listener's group).
//   - Established + Solo (v2 listener): reverse invite (solo listener adopts scanner's group).
//   - Same group: idempotent; adds peer to TargetChannelID if requested.
//   - Established + Legacy peer: blocks silent hijack with *model.PairingLegacyPeerError.
//   - Established + Different Established: blocks with *model.PairingGroupConflictError
//     unless opts.ForceSwitch is true, in which case old group state is purged before switching.
func (s *Service) JoinWithPairingCodeWithOptions(ctx context.Context, code string, opts model.JoinPairingOptions) error {
	if err := s.requireStarted(); err != nil {
		return err
	}

	tok, err := model.DecodePairingToken(code)
	if err != nil {
		return err
	}
	if tok.IsExpired(time.Now()) {
		return errors.New("pairing code has expired")
	}

	id := s.Identity()
	if tok.HostDevID == id.DeviceID {
		return errors.New("cannot pair a device with itself")
	}

	localSize, localHasCustom := s.localGroupSummary()
	localSolo := isSoloGroup(localSize, localHasCustom)
	sameGroup := tok.GroupID != "" && tok.GroupID == id.GroupID
	remoteSolo := tok.SupportReverse && isSoloGroup(tok.GroupSize, tok.HasCustomChannels)

	// Decide pairing mode before dialing so conflicts/legacy blocks never consume
	// the remote one-time pairing secret.
	mode := PairModeJoin
	switch {
	case sameGroup:
		if selfDev, err := s.store.GetDevice(id.DeviceID); err == nil && selfDev != nil && selfDev.Revoked {
			mode = PairModeJoin
		} else {
			mode = PairModeSameGroup
		}
	case localSolo:
		mode = PairModeJoin
	case !tok.SupportReverse:
		if !opts.ForceSwitch {
			return &model.PairingLegacyPeerError{HostName: tok.HostName}
		}
		mode = PairModeJoin
	case remoteSolo:
		mode = PairModeInvite
	default:
		if !opts.ForceSwitch {
			return &model.PairingGroupConflictError{
				Code:                    code,
				LocalDeviceCount:        localSize,
				LocalHasCustomChannels:  localHasCustom,
				RemoteHostName:          tok.HostName,
				RemoteDeviceCount:       tok.GroupSize,
				RemoteHasCustomChannels: tok.HasCustomChannels,
			}
		}
		mode = PairModeJoin
	}

	log.Printf("syncproto: pairing dial host=%q mode=%q same_group=%v local_solo=%v remote_solo=%v", tok.HostName, mode, sameGroup, localSolo, remoteSolo)
	conn, err := s.tr.DialPairing(ctx, tok.TailcatAddr, tok.PairingPort, tok.DERP)
	if err != nil {
		log.Printf("syncproto: pairing dial host=%q failed: %v", tok.HostName, err)
		return fmt.Errorf("dial pairing host: %w", err)
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	}

	cfg := s.Config()
	route := s.currentRoute()

	req := PairRequest{
		Mode:          mode,
		Secret:        tok.Secret,
		DeviceID:      id.DeviceID,
		DeviceName:    cfg.DeviceName,
		Platform:      id.Platform,
		SignPublicKey: cloneBytes(id.SignPublicKey),
		Route:         route,
	}
	if err := WriteFrame(conn, req); err != nil {
		return fmt.Errorf("write pair request: %w", err)
	}

	var resp PairResponse
	if err := ReadFrame(conn, &resp); err != nil {
		return fmt.Errorf("read pair response: %w", err)
	}
	if !resp.OK {
		if resp.Conflict != nil && !opts.ForceSwitch {
			remoteName := resp.Conflict.HostName
			if remoteName == "" {
				remoteName = tok.HostName
			}
			return &model.PairingGroupConflictError{
				Code:                    code,
				LocalDeviceCount:        localSize,
				LocalHasCustomChannels:  localHasCustom,
				RemoteHostName:          remoteName,
				RemoteDeviceCount:       resp.Conflict.GroupSize,
				RemoteHasCustomChannels: resp.Conflict.HasCustomChannels,
			}
		}
		if resp.Error == "" {
			resp.Error = "pairing rejected by host"
		}
		return errors.New(resp.Error)
	}

	// Same-group idempotent pairing: only when the listener confirmed PairModeSameGroup
	// (if the listener discovered this peer was revoked, it replies with Mode=PairModeJoin
	// and full credentials/events so we fall through to adoptGroupCredentialsAndEvents).
	if resp.Mode == PairModeSameGroup {
		if err := s.ensureSameGroupPeerActive(ctx, tok.HostDevID, resp.Devices, opts.TargetChannelID); err != nil {
			return err
		}
		if len(resp.ChannelEvents) > 0 {
			s.applyChannelEvents(ctx, resp.ChannelEvents, tok.HostDevID)
		}
		targetCh := model.NormalizeChannelID(opts.TargetChannelID)
		if targetCh != "" && targetCh != model.DefaultChannelID {
			if err := s.AddChannelMember(ctx, targetCh, tok.HostDevID); err != nil {
				return err
			}
		}
		return nil
	}

	// Reverse-invite pairing: admit the solo listener into this device's established group.
	if mode == PairModeInvite {
		target := resp.InviteTarget
		if target == nil || target.DeviceID == "" || !model.VerifyEd25519KeyLength(target.SignPublicKey) {
			return errors.New("invalid invite target identity in pair response")
		}
		if target.Route.DeviceID != target.DeviceID ||
			!bytes.Equal(target.Route.SignPublicKey, target.SignPublicKey) ||
			!model.VerifyRouteRecord(target.Route) {
			return errors.New("invalid invite target route signature in pair response")
		}

		ownID, devices, groupEvents, groupChEvents, err := s.admitPeerToOwnGroup(
			ctx,
			target.DeviceID,
			target.DeviceName,
			target.Platform,
			target.SignPublicKey,
			target.Route,
			opts.TargetChannelID,
		)
		if err != nil {
			return err
		}

		commit := PairInviteCommit{
			GroupID:         ownID.GroupID,
			GroupPublicKey:  cloneBytes(ownID.GroupPublicKey),
			GroupPrivateKey: cloneBytes(ownID.GroupPrivateKey),
			Devices:         devices,
			MemberEvents:    groupEvents,
			ChannelEvents:   groupChEvents,
		}
		if err := WriteFrame(conn, commit); err != nil {
			return fmt.Errorf("write pair invite commit: %w", err)
		}

		var ack PairAck
		if err := ReadFrame(conn, &ack); err != nil {
			return fmt.Errorf("read pair invite ack: %w", err)
		}
		if !ack.OK {
			if ack.Error == "" {
				ack.Error = "remote device rejected group invite"
			}
			return errors.New(ack.Error)
		}
		s.refreshTransportPeers()
		s.emit(model.AppEvent{Type: model.EventDevicesUpdated})
		s.emit(model.AppEvent{Type: model.EventChannelsUpdated})
		return nil
	}

	// Forward join (or same-group re-admission upgraded to PairModeJoin by listener):
	// adopt the listener's group credentials and events.
	if err := s.adoptGroupCredentialsAndEvents(
		tok.HostDevID,
		resp.GroupID,
		resp.GroupPublicKey,
		resp.GroupPrivateKey,
		resp.MemberEvents,
		resp.ChannelEvents,
	); err != nil {
		return err
	}
	if sameGroup {
		if err := s.ensureSameGroupPeerActive(ctx, tok.HostDevID, resp.Devices, opts.TargetChannelID); err != nil {
			return err
		}
		targetCh := model.NormalizeChannelID(opts.TargetChannelID)
		if targetCh != "" && targetCh != model.DefaultChannelID {
			if err := s.AddChannelMember(ctx, targetCh, tok.HostDevID); err != nil {
				return err
			}
		}
	}
	return nil
}

// ensureSameGroupPeerActive re-admits hostDevID if the local store currently marks
// it as missing or revoked (e.g. local device previously revoked host while host was
// offline, then re-scanned host's QR code).
func (s *Service) ensureSameGroupPeerActive(
	ctx context.Context,
	hostDevID string,
	remoteDevices []model.Device,
	targetChannelID string,
) error {
	existing, err := s.store.GetDevice(hostDevID)
	if err != nil {
		return err
	}
	if existing != nil && !existing.Revoked {
		return nil
	}
	var hostDev *model.Device
	for i := range remoteDevices {
		if remoteDevices[i].DeviceID == hostDevID {
			cp := remoteDevices[i]
			hostDev = &cp
			break
		}
	}
	if hostDev == nil && existing != nil {
		cp := *existing
		hostDev = &cp
	}
	if hostDev == nil || !model.VerifyEd25519KeyLength(hostDev.SignPublicKey) {
		return nil
	}
	if _, _, _, _, err := s.admitPeerToOwnGroup(
		ctx,
		hostDev.DeviceID,
		hostDev.Name,
		hostDev.Platform,
		hostDev.SignPublicKey,
		hostDev.Route,
		targetChannelID,
	); err != nil {
		return err
	}
	s.refreshTransportPeers()
	s.emit(model.AppEvent{Type: model.EventDevicesUpdated})
	s.emit(model.AppEvent{Type: model.EventChannelsUpdated})
	s.goBackground(func(bgCtx context.Context) {
		s.syncAllPeers(bgCtx)
	})
	return nil
}

// adoptGroupCredentialsAndEvents switches this device to the supplied group credentials
// and replays its verified member and channel events, purging any foreign group state
// when switching from a different GroupID.
func (s *Service) adoptGroupCredentialsAndEvents(
	remotePeerID string,
	groupID string,
	groupPub []byte,
	groupPriv []byte,
	memberEvents []model.MemberEvent,
	channelEvents []model.ChannelEvent,
) error {
	if groupID == "" || !model.VerifyEd25519KeyLength(groupPub) || len(groupPriv) != ed25519.PrivateKeySize {
		return errors.New("invalid group credentials in pair response")
	}

	route := s.currentRoute()

	s.mu.Lock()
	prevGroupID := s.identity.GroupID
	selfDeviceID := s.identity.DeviceID
	s.mu.Unlock()

	if prevGroupID != "" && prevGroupID != groupID {
		s.memberMu.Lock()
		err := s.store.ResetForeignGroupState(groupID, selfDeviceID)
		s.memberMu.Unlock()
		if err != nil {
			return fmt.Errorf("reset previous group state: %w", err)
		}
	}

	// Adopt the target group's credentials.
	s.mu.Lock()
	s.identity.GroupID = groupID
	s.identity.GroupPublicKey = cloneBytes(groupPub)
	s.identity.GroupPrivateKey = cloneBytes(groupPriv)
	updatedID := s.identity
	s.mu.Unlock()

	if err := s.store.SaveIdentity(updatedID); err != nil {
		return fmt.Errorf("save adopted group identity: %w", err)
	}
	if gi, ok := s.tr.(interface{ SetGroupIdentity(string, []byte) }); ok {
		gi.SetGroupIdentity(updatedID.GroupID, updatedID.GroupPrivateKey)
	} else if gs, ok := s.tr.(interface{ SetGroupSecret([]byte) }); ok {
		gs.SetGroupSecret(updatedID.GroupPrivateKey)
	}

	// Sort and replay all verified member events from the peer.
	events := append([]model.MemberEvent(nil), memberEvents...)
	sort.Slice(events, func(i, j int) bool {
		if events[i].CreatedAt != events[j].CreatedAt {
			return events[i].CreatedAt < events[j].CreatedAt
		}
		return events[i].EventID < events[j].EventID
	})

	for _, ev := range events {
		if ev.GroupID != groupID {
			continue
		}
		if _, err := s.applyMemberEvent(ev, remotePeerID); err != nil {
			return fmt.Errorf("apply member event %s: %w", ev.EventID, err)
		}
	}

	// Sort and replay all verified channel events right after member events.
	chEvents := append([]model.ChannelEvent(nil), channelEvents...)
	sort.Slice(chEvents, func(i, j int) bool {
		if chEvents[i].CreatedAt != chEvents[j].CreatedAt {
			return chEvents[i].CreatedAt < chEvents[j].CreatedAt
		}
		return chEvents[i].EventID < chEvents[j].EventID
	})

	s.memberMu.Lock()
	_ = s.reconcileDevicesWithGroupEventsLocked()
	var chChanged bool
	var removedOrDeleted []string
	for _, ev := range chEvents {
		if ev.GroupID != groupID {
			continue
		}
		applied, rem, _, _, err := s.applyChannelEventLocked(ev)
		if err != nil {
			s.memberMu.Unlock()
			return fmt.Errorf("apply channel event %s: %w", ev.EventID, err)
		}
		if applied {
			chChanged = true
			removedOrDeleted = append(removedOrDeleted, rem...)
		}
	}
	// Always recompute channels so default membership and any purged foreign rows settle cleanly.
	if rem, _, _, changed, err := s.recomputeChannelsLocked(); err == nil {
		if changed {
			chChanged = true
		}
		removedOrDeleted = append(removedOrDeleted, rem...)
	}
	// Ensure self device row is marked IsSelf and carries our latest route.
	if dev, err := s.store.GetDevice(updatedID.DeviceID); err == nil && dev != nil {
		dev.IsSelf = true
		if route.RouteEpoch >= dev.RouteEpoch {
			dev.Route = route
			dev.RouteEpoch = route.RouteEpoch
		}
		_ = s.store.UpsertDevice(*dev)
	}
	s.memberMu.Unlock()

	for _, chID := range removedOrDeleted {
		_ = s.store.DeleteMessagesByChannel(chID)
	}

	s.refreshTransportPeers()
	if err := s.applyDirectTransportConfig(); err != nil {
		log.Printf("syncproto: direct transport post-pair warning: %v", err)
	}
	s.emit(model.AppEvent{Type: model.EventDevicesUpdated})
	if chChanged || prevGroupID != groupID {
		s.emit(model.AppEvent{Type: model.EventChannelsUpdated})
	}

	// Trigger anti-entropy sync with all active peers asynchronously.
	s.goBackground(func(bgCtx context.Context) {
		s.syncAllPeers(bgCtx)
	})

	return nil
}

// RevokeDevice signs a revocation event, revokes the peer locally, and gossips to remaining peers.
func (s *Service) RevokeDevice(ctx context.Context, deviceID string) error {
	if err := s.requireStarted(); err != nil {
		return err
	}
	id := s.Identity()
	if deviceID == "" {
		return errors.New("device ID is empty")
	}
	if deviceID == id.DeviceID {
		return errors.New("cannot revoke self device")
	}

	s.memberMu.Lock()
	createdAt := s.nextMemberEventCreatedAtLocked(id.GroupID, deviceID)
	s.memberMu.Unlock()
	ev := model.MemberEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		Kind:           model.MemberEventRevoke,
		TargetDeviceID: deviceID,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      createdAt,
	}
	if err := model.SignMemberEvent(&ev, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		return fmt.Errorf("sign revoke event: %w", err)
	}

	if _, err := s.applyMemberEvent(ev, ""); err != nil {
		return err
	}

	s.gossipMemberEvents(ctx, []model.MemberEvent{ev}, "")
	return nil
}

// Subscribe registers a non-blocking buffered event observer channel.
func (s *Service) Subscribe() (<-chan model.AppEvent, func()) {
	ch := make(chan model.AppEvent, 512)
	s.subsMu.Lock()
	s.nextSubID++
	subID := s.nextSubID
	s.subs[subID] = ch
	s.subsMu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			s.subsMu.Lock()
			if c, ok := s.subs[subID]; ok {
				delete(s.subs, subID)
				close(c)
			}
			s.subsMu.Unlock()
		})
	}
	return ch, unsub
}

func (s *Service) emit(ev model.AppEvent) {
	s.subsMu.RLock()
	defer s.subsMu.RUnlock()
	for _, ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *Service) requireStarted() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.started || s.closed {
		return ErrNotStarted
	}
	return nil
}

func (s *Service) currentRoute() model.RouteRecord {
	s.mu.RLock()
	r := s.route
	s.mu.RUnlock()
	if trRoute := s.tr.CurrentRoute(); trRoute.TailcatAddr != "" && trRoute.RouteEpoch >= r.RouteEpoch {
		if model.VerifyRouteRecord(trRoute) {
			return trRoute
		}
	}
	return r
}

func (s *Service) loadOrCreateIdentity() (model.LocalIdentity, error) {
	existing, err := s.store.LoadIdentity()
	if err != nil {
		return model.LocalIdentity{}, err
	}
	if existing != nil && existing.DeviceID != "" {
		id := *existing
		if isPlaceholderDeviceName(id.DeviceName) {
			if candidate := strings.TrimSpace(s.opts.DefaultDeviceName); !isPlaceholderDeviceName(candidate) {
				id.DeviceName = candidate
				if err := s.store.SaveIdentity(id); err != nil {
					return model.LocalIdentity{}, err
				}
			}
		}
		return id, nil
	}
	if s.opts.IdentityGenerator == nil {
		return model.LocalIdentity{}, errors.New("no stored identity and IdentityGenerator is nil")
	}

	name := s.opts.DefaultDeviceName
	if name == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			name = h
		} else {
			name = "tailchat-device"
		}
	}
	platform := s.opts.Platform
	if platform == "" {
		platform = runtime.GOOS
	}

	id, err := s.opts.IdentityGenerator(name, platform)
	if err != nil {
		return model.LocalIdentity{}, err
	}
	if id.DeviceName == "" {
		id.DeviceName = name
	}
	if id.Platform == "" {
		id.Platform = platform
	}
	if len(id.SignPublicKey) == 0 || len(id.SignPrivateKey) == 0 {
		pub, priv, err := model.GenerateEd25519Keypair()
		if err != nil {
			return model.LocalIdentity{}, err
		}
		id.SignPublicKey = pub
		id.SignPrivateKey = priv
	}
	if id.GroupID == "" {
		id.GroupID = model.NewULID()
	}
	if len(id.GroupPublicKey) == 0 || len(id.GroupPrivateKey) == 0 {
		pub, priv, err := model.GenerateEd25519Keypair()
		if err != nil {
			return model.LocalIdentity{}, err
		}
		id.GroupPublicKey = pub
		id.GroupPrivateKey = priv
	}
	if id.RouteEpoch == 0 {
		id.RouteEpoch = 1
	}

	if err := s.store.SaveIdentity(id); err != nil {
		return model.LocalIdentity{}, err
	}
	return id, nil
}

func (s *Service) loadOrCreateConfig(id model.LocalIdentity) (model.AppConfig, error) {
	existing, err := s.store.LoadConfig()
	if err != nil {
		return model.AppConfig{}, err
	}
	if existing != nil {
		cfg := *existing
		changed := false
		if cfg.DeviceName == "" || (isPlaceholderDeviceName(cfg.DeviceName) && !isPlaceholderDeviceName(id.DeviceName)) {
			cfg.DeviceName = id.DeviceName
			changed = true
		}
		if strings.TrimSpace(cfg.DownloadDir) == "" && s.opts.DownloadDir != "" {
			cfg.DownloadDir = s.opts.DownloadDir
			changed = true
		} else if relocated, ok := s.relocateLocalPath(cfg.DownloadDir); ok && relocated != cfg.DownloadDir {
			cfg.DownloadDir = relocated
			changed = true
		}
		if isIOSSandboxPlatform(id.Platform) && strings.TrimSpace(s.opts.DownloadDir) != "" {
			wantDir := filepath.Clean(s.opts.DownloadDir)
			if filepath.Clean(strings.TrimSpace(cfg.DownloadDir)) != wantDir {
				cfg.DownloadDir = wantDir
				changed = true
			}
		}
		if cfg.DERP.Mode == "" {
			cfg.DERP = model.DefaultDERPConfig()
			changed = true
		}
		if normLang := model.NormalizeLanguage(cfg.Language); cfg.Language != normLang {
			cfg.Language = normLang
			changed = true
		}
		if normTheme := model.NormalizeTheme(cfg.Theme); cfg.Theme != normTheme {
			cfg.Theme = normTheme
			changed = true
		}
		if !cfg.DirectListenDisabled && cfg.DirectListenPort == 0 {
			cfg.DirectListenPort = model.DefaultDirectPort
			changed = true
		}
		if changed {
			if err := s.store.SaveConfig(cfg); err != nil {
				return model.AppConfig{}, err
			}
		}
		return cfg, nil
	}

	autoDownload := int64(model.DefaultAutoDownloadDesktopBytes)
	if id.Platform == "ios" || id.Platform == "android" {
		autoDownload = model.DefaultAutoDownloadMobileBytes
	}
	cfg := model.AppConfig{
		DeviceName:           id.DeviceName,
		Language:             model.LanguageAuto,
		Theme:                model.ThemeAuto,
		DERP:                 model.DefaultDERPConfig(),
		DirectListenPort:     model.DefaultDirectPort,
		AutoDownloadMaxBytes: autoDownload,
		DownloadDir:          s.opts.DownloadDir,
		MinimizeToTray:       true,
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		return model.AppConfig{}, err
	}
	return cfg, nil
}

func (s *Service) ensureSignedRoute(id model.LocalIdentity, derp model.DERPConfig, route model.RouteRecord) (model.RouteRecord, error) {
	if route.DeviceID == "" {
		route.DeviceID = id.DeviceID
	}
	if len(route.SignPublicKey) == 0 {
		route.SignPublicKey = cloneBytes(id.SignPublicKey)
	}
	if route.RouteEpoch == 0 {
		if id.RouteEpoch > 0 {
			route.RouteEpoch = id.RouteEpoch
		} else {
			route.RouteEpoch = 1
		}
	}
	if route.DERP.Mode == "" {
		route.DERP = derp
	}
	if route.UpdatedAt == 0 {
		route.UpdatedAt = time.Now().UnixMilli()
	}
	if !model.VerifyRouteRecord(route) {
		if err := model.SignRouteRecord(&route, ed25519.PrivateKey(id.SignPrivateKey)); err != nil {
			return model.RouteRecord{}, err
		}
	}
	return route, nil
}

func (s *Service) ensureSelfDeviceAndEvent(id model.LocalIdentity, cfg model.AppConfig, route model.RouteRecord) error {
	now := time.Now().UnixMilli()
	existing, err := s.store.GetDevice(id.DeviceID)
	if err != nil {
		return err
	}
	addedAt := now
	if existing != nil && existing.AddedAt > 0 {
		addedAt = existing.AddedAt
	}
	selfDev := model.Device{
		DeviceID:      id.DeviceID,
		Name:          cfg.DeviceName,
		Platform:      id.Platform,
		SignPublicKey: cloneBytes(id.SignPublicKey),
		Route:         route,
		RouteEpoch:    route.RouteEpoch,
		Revoked:       false,
		AddedAt:       addedAt,
		LastSeenAt:    now,
		IsSelf:        true,
	}
	if err := s.store.UpsertDevice(selfDev); err != nil {
		return err
	}

	events, err := s.store.ListMemberEvents()
	if err != nil {
		return err
	}
	hasSelfAdd := false
	for _, ev := range events {
		if ev.GroupID == id.GroupID && ev.Kind == model.MemberEventAdd && ev.TargetDeviceID == id.DeviceID {
			hasSelfAdd = true
			break
		}
	}
	if !hasSelfAdd {
		ev := model.MemberEvent{
			EventID:        model.NewULID(),
			GroupID:        id.GroupID,
			Kind:           model.MemberEventAdd,
			TargetDeviceID: id.DeviceID,
			DeviceName:     cfg.DeviceName,
			Platform:       id.Platform,
			SignPublicKey:  cloneBytes(id.SignPublicKey),
			Route:          &route,
			Epoch:          route.RouteEpoch,
			IssuerDeviceID: id.DeviceID,
			CreatedAt:      now,
		}
		if err := model.SignMemberEvent(&ev, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
			return err
		}
		if _, err := s.store.SaveMemberEvent(ev); err != nil {
			return err
		}
	}
	return nil
}

func cloneBytes(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func appendUniqueString(slice []string, val string) []string {
	if val == "" {
		return slice
	}
	for _, s := range slice {
		if s == val {
			return slice
		}
	}
	return append(slice, val)
}

func (s *Service) effectiveDownloadDir() string {
	s.mu.RLock()
	platform := s.identity.Platform
	cfgDir := strings.TrimSpace(s.cfg.DownloadDir)
	s.mu.RUnlock()

	if isIOSSandboxPlatform(platform) {
		if d := strings.TrimSpace(s.opts.DownloadDir); d != "" {
			return filepath.Clean(d)
		}
	}
	if cfgDir != "" {
		if relocated, ok := s.relocateLocalPath(cfgDir); ok {
			return relocated
		}
		return cfgDir
	}
	if d := strings.TrimSpace(s.opts.DownloadDir); d != "" {
		return filepath.Clean(d)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if isIOSSandboxPlatform(platform) {
			return filepath.Join(home, "Documents", "Downloads")
		}
		return filepath.Join(home, "Downloads")
	}
	return "."
}

func isIOSSandboxPlatform(platform string) bool {
	return runtime.GOOS == "ios" || strings.EqualFold(strings.TrimSpace(platform), "ios")
}

func isPlaceholderDeviceName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "localhost", "localhost.localdomain", "ip6-localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

const iosSandboxContainerMarker = "/Containers/Data/Application/"

// splitIOSSandboxContainerPath splits an iOS app data container path such as
// "/private/var/mobile/Containers/Data/Application/<UUID>/Documents/Downloads"
// into its container root, container UUID, and container-relative path.
func splitIOSSandboxContainerPath(p string) (containerRoot, containerID, rel string, ok bool) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", "", "", false
	}
	slashed := path.Clean(filepath.ToSlash(trimmed))
	idx := strings.Index(slashed, iosSandboxContainerMarker)
	if idx < 0 {
		return "", "", "", false
	}
	prefix := slashed[:idx+len(iosSandboxContainerMarker)]
	rest := slashed[idx+len(iosSandboxContainerMarker):]
	if rest == "" {
		return "", "", "", false
	}
	slashIdx := strings.IndexByte(rest, '/')
	if slashIdx < 0 {
		containerID = rest
		rel = ""
	} else {
		containerID = rest[:slashIdx]
		rel = strings.TrimPrefix(rest[slashIdx+1:], "/")
	}
	if containerID == "" || containerID == "." || containerID == ".." {
		return "", "", "", false
	}
	return prefix + containerID, containerID, rel, true
}

// relocateIOSSandboxPath rewrites a stored iOS sandbox path whose container UUID
// has rotated across app updates to match the container root in currentBase.
func relocateIOSSandboxPath(storedPath, currentBase string) (string, bool) {
	_, oldID, oldRel, okOld := splitIOSSandboxContainerPath(storedPath)
	if !okOld {
		return storedPath, false
	}
	newRoot, newID, _, okNew := splitIOSSandboxContainerPath(currentBase)
	if !okNew || strings.EqualFold(oldID, newID) {
		return storedPath, false
	}
	relocated := filepath.FromSlash(newRoot)
	if oldRel != "" {
		relocated = filepath.Join(relocated, filepath.FromSlash(oldRel))
	}
	return filepath.Clean(relocated), true
}

func (s *Service) currentSandboxContainerHint() string {
	if _, _, _, ok := splitIOSSandboxContainerPath(s.opts.DownloadDir); ok {
		return s.opts.DownloadDir
	}
	if home, err := os.UserHomeDir(); err == nil {
		if _, _, _, ok := splitIOSSandboxContainerPath(home); ok {
			return home
		}
	}
	return ""
}

func (s *Service) relocateLocalPath(raw string) (string, bool) {
	hint := s.currentSandboxContainerHint()
	if hint == "" {
		return raw, false
	}
	return relocateIOSSandboxPath(raw, hint)
}

func (s *Service) repairMessageFilePaths(msgs []model.Message) {
	hint := s.currentSandboxContainerHint()
	if hint == "" {
		return
	}
	for i := range msgs {
		if msgs[i].File == nil || strings.TrimSpace(msgs[i].File.LocalPath) == "" {
			continue
		}
		if relocated, ok := relocateIOSSandboxPath(msgs[i].File.LocalPath, hint); ok {
			msgs[i].File.LocalPath = relocated
		}
	}
}

func expandAndCleanDir(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if p == "~" {
			p = home
		} else {
			p = filepath.Join(home, p[2:])
		}
	}
	return filepath.Clean(p), nil
}

func ensureWritableDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("path is not a directory")
	}
	probe, err := os.CreateTemp(dir, ".tailchat-write-probe-*")
	if err != nil {
		return fmt.Errorf("directory is not writable: %w", err)
	}
	probePath := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probePath)
	return nil
}

func normalizeLocalFilePath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(p), "file://") {
		if u, err := url.Parse(p); err == nil && strings.EqualFold(u.Scheme, "file") {
			decoded := u.Path
			if u.RawPath != "" {
				if unesc, err := url.PathUnescape(u.RawPath); err == nil {
					decoded = unesc
				}
			}
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				decoded = "//" + u.Host + decoded
			}
			if runtime.GOOS == "windows" && len(decoded) >= 3 && decoded[0] == '/' &&
				((decoded[1] >= 'A' && decoded[1] <= 'Z') || (decoded[1] >= 'a' && decoded[1] <= 'z')) &&
				decoded[2] == ':' {
				decoded = decoded[1:]
			}
			p = filepath.FromSlash(decoded)
		} else {
			trimmed := p[len("file://"):]
			if unesc, err := url.PathUnescape(trimmed); err == nil {
				trimmed = unesc
			}
			p = filepath.FromSlash(trimmed)
		}
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if expanded, err := expandAndCleanDir(p); err == nil && expanded != "" {
			p = expanded
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

func isInternalCASBlobPath(localPath, blobHash string) bool {
	p := strings.TrimSpace(localPath)
	if p == "" || blobHash == "" {
		return false
	}
	slashed := filepath.ToSlash(filepath.Clean(p))
	base := path.Base(slashed)
	if !strings.EqualFold(base, blobHash) || path.Ext(base) != "" {
		return false
	}
	lower := strings.ToLower(slashed)
	return strings.Contains(lower, "/blobs/") || strings.HasPrefix(lower, "blobs/")
}

func isUsableLocalFile(localPath, blobHash string) bool {
	p := strings.TrimSpace(localPath)
	if p == "" || isInternalCASBlobPath(p, blobHash) {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
