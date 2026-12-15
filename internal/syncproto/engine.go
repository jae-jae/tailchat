package syncproto

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"tailchat/internal/model"
)

const (
	msgBatchLimit                = 50
	maxSyncMessagesOnce          = 2000
	streamIOTimeout              = 15 * time.Second
	chunkHeaderTimeout           = 15 * time.Second
	chunkIOTimeout               = 45 * time.Second
	chunkFetchMaxRounds          = 4
	downloadMaxPasses            = 3
	transferProgressEmitInterval = 80 * time.Millisecond
)

// goBackground safely spawns a goroutine tracked by s.wg without racing Close().
func (s *Service) goBackground(fn func(ctx context.Context)) {
	s.mu.RLock()
	if !s.started || s.closed || s.ctx == nil {
		s.mu.RUnlock()
		return
	}
	ctx := s.ctx
	s.wg.Add(1)
	s.mu.RUnlock()

	go func() {
		defer s.wg.Done()
		fn(ctx)
	}()
}

func (s *Service) signalResume() {
	select {
	case s.resumeWakeCh <- struct{}{}:
	default:
	}
}

func (s *Service) antiEntropyLoop(ctx context.Context) {
	defer s.wg.Done()

	ticker := time.NewTicker(s.opts.AntiEntropyInterval)
	defer ticker.Stop()

	// Check for any queued/interrupted transfers shortly after start.
	s.resumePendingTransfers(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.resumeWakeCh:
			s.resumePendingTransfers(ctx)
		case <-ticker.C:
			s.syncAllPeers(ctx)
			s.resumePendingTransfers(ctx)
		}
	}
}

func (s *Service) handlePeerStatus(status model.PeerConnStatus) {
	if status.DeviceID == "" {
		return
	}

	s.peerMu.Lock()
	wasConnected := s.connectedPeers[status.DeviceID]
	s.connectedPeers[status.DeviceID] = status.Connected
	s.peerMu.Unlock()

	stCopy := status
	s.emit(model.AppEvent{
		Type: model.EventPeerStatus,
		Peer: &stCopy,
	})

	if status.Connected {
		s.memberMu.Lock()
		allowed := false
		if dev, err := s.store.GetDevice(status.DeviceID); err == nil && dev != nil && !dev.Revoked {
			dev.LastSeenAt = time.Now().UnixMilli()
			_ = s.store.UpsertDevice(*dev)
			allowed = true
		}
		s.memberMu.Unlock()

		if allowed && !wasConnected {
			peerID := status.DeviceID
			s.goBackground(func(ctx context.Context) {
				s.syncWithPeer(ctx, peerID)
			})
			s.signalResume()
		}
	}
}

func (s *Service) handleStream(ctx context.Context, peerDeviceID string, kind model.StreamKind, stream io.ReadWriteCloser) {
	defer stream.Close()

	if err := s.requireStarted(); err != nil {
		return
	}
	if !s.isPeerAllowed(peerDeviceID) {
		return
	}

	switch kind {
	case model.StreamKindControl:
		s.handleControlStream(ctx, peerDeviceID, stream)
	case model.StreamKindChunkData:
		s.handleChunkStream(ctx, peerDeviceID, stream)
	}
}

func (s *Service) handleControlStream(ctx context.Context, peerDeviceID string, stream io.ReadWriteCloser) {
	for {
		var frame ControlFrame
		if err := ReadFrame(stream, &frame); err != nil {
			return
		}
		if !s.isPeerAllowed(peerDeviceID) {
			return
		}

		switch frame.Type {
		case FrameHello:
			if frame.Hello == nil {
				return
			}
			s.handleHelloFrame(ctx, peerDeviceID, frame.Hello, stream)
			// Close stream cleanly after responding to Hello so the initiator's ReadFrame loop gets EOF.
			return

		case FrameMemberEvents:
			if frame.MemberEvents != nil && len(frame.MemberEvents.Events) > 0 {
				s.applyMemberEvents(ctx, frame.MemberEvents.Events, peerDeviceID)
			}

		case FrameChannelEvents:
			if frame.ChannelEvents != nil && len(frame.ChannelEvents.Events) > 0 {
				s.applyChannelEvents(ctx, frame.ChannelEvents.Events, peerDeviceID)
			}

		case FrameMsgSyncRequest:
			if frame.MsgSyncRequest == nil {
				return
			}
			chID := model.NormalizeChannelID(frame.MsgSyncRequest.ChannelID)
			if s.canSyncChannelWithPeer(chID, peerDeviceID) {
				s.writeMessagesAfterClock(stream, chID, frame.MsgSyncRequest.VectorClock)
			}
			return

		case FrameMsgBatch:
			if frame.MsgBatch != nil && len(frame.MsgBatch.Messages) > 0 {
				s.ingestRemoteMessages(frame.MsgBatch.Messages, peerDeviceID)
			}

		case FrameBlobHave:
			if frame.BlobHave != nil && frame.BlobHave.BlobHash != "" {
				_ = s.store.AddBlobSeeder(frame.BlobHave.BlobHash, peerDeviceID)
				s.signalResume()
			}
		}
	}
}

func (s *Service) updatePeerFromHello(peerDeviceID string, hello *HelloPayload) bool {
	if hello == nil {
		return false
	}
	s.memberMu.Lock()
	dev, err := s.store.GetDevice(peerDeviceID)
	if err != nil || dev == nil || dev.Revoked {
		s.memberMu.Unlock()
		return false
	}
	dev.LastSeenAt = time.Now().UnixMilli()
	metadataChanged := false
	if name := strings.TrimSpace(hello.DeviceName); name != "" && name != dev.Name {
		dev.Name = name
		metadataChanged = true
	}
	if hello.Route.DeviceID == peerDeviceID &&
		bytes.Equal(hello.Route.SignPublicKey, dev.SignPublicKey) &&
		model.VerifyRouteRecord(hello.Route) &&
		hello.Route.RouteEpoch > dev.RouteEpoch {
		dev.Route = hello.Route
		dev.RouteEpoch = hello.Route.RouteEpoch
		metadataChanged = true
	}
	_ = s.store.UpsertDevice(*dev)
	s.memberMu.Unlock()

	if metadataChanged {
		s.emit(model.AppEvent{Type: model.EventDevicesUpdated})
	}
	return true
}

func (s *Service) handleHelloFrame(ctx context.Context, peerDeviceID string, hello *HelloPayload, stream io.ReadWriteCloser) {
	id := s.Identity()
	if hello.GroupID != id.GroupID {
		return
	}

	if !s.updatePeerFromHello(peerDeviceID, hello) {
		return
	}

	if len(hello.DirectAddrs) > 0 {
		s.recordLearnedDirectAddrs(peerDeviceID, hello.DirectAddrs)
	}

	// Send member events this peer doesn't have yet.
	missingEvents := s.missingEventsFor(id.GroupID, hello.MemberEventIDs)
	if len(missingEvents) > 0 {
		_ = WriteFrame(stream, ControlFrame{
			Type: FrameMemberEvents,
			MemberEvents: &MemberEventsPayload{
				Events: missingEvents,
			},
		})
	}

	// Send channel events this peer doesn't have yet BEFORE channel messages so membership is up-to-date.
	missingChEvents := s.missingChannelEventsFor(id.GroupID, hello.ChannelEventIDs)
	if len(missingChEvents) > 0 {
		_ = WriteFrame(stream, ControlFrame{
			Type: FrameChannelEvents,
			ChannelEvents: &ChannelEventsPayload{
				Events: missingChEvents,
			},
		})
	}

	// Send messages after peer's per-channel VectorClock for shared non-deleted channels only.
	for _, ch := range s.sharedChannelsWith(peerDeviceID) {
		peerVC, ok := peerChannelClock(hello, ch.ChannelID)
		if !ok {
			continue
		}
		s.writeMessagesAfterClock(stream, ch.ChannelID, peerVC)
	}

	// Reply with our own Hello so initiator can push anything we are missing.
	if !hello.IsReply {
		myHello, err := s.buildHelloPayload(true)
		if err == nil {
			_ = WriteFrame(stream, ControlFrame{
				Type:  FrameHello,
				Hello: myHello,
			})
		}
	}
}

func (s *Service) writeMessagesAfterClock(w io.Writer, channelID string, vc model.VectorClock) {
	msgs, err := s.store.MessagesAfterClock(channelID, vc, maxSyncMessagesOnce)
	if err != nil || len(msgs) == 0 {
		return
	}
	s.writeMessageBatches(w, msgs)
}

func (s *Service) writeMessageBatches(w io.Writer, msgs []model.Message) bool {
	for i := 0; i < len(msgs); i += msgBatchLimit {
		end := i + msgBatchLimit
		if end > len(msgs) {
			end = len(msgs)
		}
		batch := make([]model.Message, 0, end-i)
		for _, m := range msgs[i:end] {
			batch = append(batch, s.prepareMessageForWire(m))
		}
		if err := WriteFrame(w, ControlFrame{
			Type:     FrameMsgBatch,
			MsgBatch: &MsgBatchPayload{Messages: batch},
		}); err != nil {
			return false
		}
	}
	return true
}

func (s *Service) buildHelloPayload(isReply bool) (*HelloPayload, error) {
	id := s.Identity()
	cfg := s.Config()
	vc, err := s.store.VectorClock(model.DefaultChannelID)
	if err != nil {
		vc = model.VectorClock{}
	}
	allClocks, err := s.store.ChannelVectorClocks()
	if err != nil {
		allClocks = model.ChannelVectorClock{}
	}
	channels, err := s.store.ListChannels(false)
	if err != nil {
		channels = nil
	}
	channelClocks := make(model.ChannelVectorClock)
	for _, ch := range channels {
		if ch.HasMember(id.DeviceID) {
			if c := allClocks[ch.ChannelID]; c != nil {
				channelClocks[ch.ChannelID] = c
			} else {
				channelClocks[ch.ChannelID] = model.VectorClock{}
			}
		}
	}

	events, err := s.store.ListMemberEvents()
	if err != nil {
		events = nil
	}
	eventIDs := make([]string, 0, len(events))
	for _, ev := range events {
		if ev.GroupID == id.GroupID {
			eventIDs = append(eventIDs, ev.EventID)
		}
	}

	chEvents, err := s.store.ListChannelEvents()
	if err != nil {
		chEvents = nil
	}
	chEventIDs := make([]string, 0, len(chEvents))
	for _, ev := range chEvents {
		if ev.GroupID == id.GroupID {
			chEventIDs = append(chEventIDs, ev.EventID)
		}
	}

	return &HelloPayload{
		DeviceID:        id.DeviceID,
		DeviceName:      cfg.DeviceName,
		Platform:        id.Platform,
		GroupID:         id.GroupID,
		Route:           s.currentRoute(),
		VectorClock:     vc,
		ChannelClocks:   channelClocks,
		MemberEventIDs:  eventIDs,
		ChannelEventIDs: chEventIDs,
		DirectAddrs:     s.LocalDirectAddrs(),
		IsReply:         isReply,
	}, nil
}

func (s *Service) syncAllPeers(ctx context.Context) {
	peers := s.onlinePeerIDs("")
	var wg sync.WaitGroup
	for _, peerID := range peers {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(pid string) {
			defer wg.Done()
			s.syncWithPeer(ctx, pid)
		}(peerID)
	}
	wg.Wait()
}

func (s *Service) syncWithPeer(ctx context.Context, peerDeviceID string) {
	if ctx.Err() != nil || !s.isPeerAllowed(peerDeviceID) {
		return
	}
	id := s.Identity()
	if peerDeviceID == id.DeviceID {
		return
	}

	syncCtx, cancel := context.WithTimeout(ctx, streamIOTimeout)
	defer cancel()

	stream, err := s.tr.OpenStream(syncCtx, peerDeviceID, model.StreamKindControl)
	if err != nil {
		return
	}
	stopClose := context.AfterFunc(syncCtx, func() { _ = stream.Close() })

	hello, err := s.buildHelloPayload(false)
	if err != nil {
		stopClose()
		_ = stream.Close()
		return
	}
	if err := WriteFrame(stream, ControlFrame{
		Type:  FrameHello,
		Hello: hello,
	}); err != nil {
		stopClose()
		_ = stream.Close()
		return
	}

	var peerHello *HelloPayload
	for {
		var frame ControlFrame
		if err := ReadFrame(stream, &frame); err != nil {
			break
		}
		switch frame.Type {
		case FrameMemberEvents:
			if frame.MemberEvents != nil && len(frame.MemberEvents.Events) > 0 {
				s.applyMemberEvents(ctx, frame.MemberEvents.Events, peerDeviceID)
			}
		case FrameChannelEvents:
			if frame.ChannelEvents != nil && len(frame.ChannelEvents.Events) > 0 {
				s.applyChannelEvents(ctx, frame.ChannelEvents.Events, peerDeviceID)
			}
		case FrameMsgBatch:
			if frame.MsgBatch != nil && len(frame.MsgBatch.Messages) > 0 {
				s.ingestRemoteMessages(frame.MsgBatch.Messages, peerDeviceID)
			}
		case FrameHello:
			if frame.Hello != nil {
				peerHello = frame.Hello
			}
		}
	}
	stopClose()
	_ = stream.Close()

	if peerHello == nil || peerHello.GroupID != id.GroupID || !s.isPeerAllowed(peerDeviceID) {
		return
	}
	s.updatePeerFromHello(peerDeviceID, peerHello)

	if len(peerHello.DirectAddrs) > 0 {
		s.recordLearnedDirectAddrs(peerDeviceID, peerHello.DirectAddrs)
	}

	// Push any member/channel events or shared-channel messages the remote peer is still missing.
	missingEvents := s.missingEventsFor(id.GroupID, peerHello.MemberEventIDs)
	missingChEvents := s.missingChannelEventsFor(id.GroupID, peerHello.ChannelEventIDs)
	var missingMsgs []model.Message
	for _, ch := range s.sharedChannelsWith(peerDeviceID) {
		peerVC, ok := peerChannelClock(peerHello, ch.ChannelID)
		if !ok {
			continue
		}
		msgs, err := s.store.MessagesAfterClock(ch.ChannelID, peerVC, maxSyncMessagesOnce)
		if err == nil && len(msgs) > 0 {
			missingMsgs = append(missingMsgs, msgs...)
		}
	}
	if len(missingEvents) == 0 && len(missingChEvents) == 0 && len(missingMsgs) == 0 {
		return
	}

	pushCtx, pushCancel := context.WithTimeout(ctx, streamIOTimeout)
	defer pushCancel()

	pushStream, err := s.tr.OpenStream(pushCtx, peerDeviceID, model.StreamKindControl)
	if err != nil {
		return
	}
	defer pushStream.Close()
	stopPush := context.AfterFunc(pushCtx, func() { _ = pushStream.Close() })
	defer stopPush()

	if len(missingEvents) > 0 {
		if err := WriteFrame(pushStream, ControlFrame{
			Type: FrameMemberEvents,
			MemberEvents: &MemberEventsPayload{
				Events: missingEvents,
			},
		}); err != nil {
			return
		}
	}
	if len(missingChEvents) > 0 {
		if err := WriteFrame(pushStream, ControlFrame{
			Type: FrameChannelEvents,
			ChannelEvents: &ChannelEventsPayload{
				Events: missingChEvents,
			},
		}); err != nil {
			return
		}
	}
	s.writeMessageBatches(pushStream, missingMsgs)
}

// localGroupSummary reports this node's active device count (>= 1) and whether any
// non-deleted custom channels exist. A device is considered "solo" iff
// deviceCount <= 1 && !hasCustomChannels.
func (s *Service) localGroupSummary() (deviceCount int, hasCustomChannels bool) {
	devs, err := s.store.ListDevices(false)
	if err == nil {
		for _, d := range devs {
			if !d.Revoked && d.DeviceID != "" {
				deviceCount++
			}
		}
	}
	if deviceCount < 1 {
		deviceCount = 1
	}
	chs, err := s.store.ListChannels(false)
	if err == nil {
		for _, ch := range chs {
			if !ch.Deleted && !ch.IsDefault && model.NormalizeChannelID(ch.ChannelID) != model.DefaultChannelID {
				hasCustomChannels = true
				break
			}
		}
	}
	return deviceCount, hasCustomChannels
}

func isSoloGroup(deviceCount int, hasCustomChannels bool) bool {
	return deviceCount <= 1 && !hasCustomChannels
}

// admitPeerToOwnGroup signs and persists a remote peer into this node's current group
// (and optional targetChannelID alongside default), gossips to other online peers, and
// returns the full group credentials & event snapshot for the admitted peer.
func (s *Service) nextMemberEventCreatedAtLocked(groupID, targetDeviceID string) int64 {
	now := time.Now().UnixMilli()
	events, err := s.store.ListMemberEvents()
	if err != nil {
		return now
	}
	maxTS := int64(0)
	for _, ev := range events {
		if ev.GroupID != groupID || ev.TargetDeviceID != targetDeviceID {
			continue
		}
		if ev.Kind != model.MemberEventAdd && ev.Kind != model.MemberEventRevoke {
			continue
		}
		if ev.CreatedAt > maxTS {
			maxTS = ev.CreatedAt
		}
	}
	if maxTS >= now {
		return maxTS + 1
	}
	return now
}

// isDeviceRevokedFromEventsLocked deterministically derives whether targetDeviceID
// is currently revoked in groupID by ordering all add/revoke events by (CreatedAt, EventID).
// Caller must hold s.memberMu.
func (s *Service) isDeviceRevokedFromEventsLocked(groupID, targetDeviceID string) bool {
	events, err := s.store.ListMemberEvents()
	if err != nil {
		return false
	}
	var (
		hasLatest bool
		latest    model.MemberEvent
	)
	for _, ev := range events {
		if ev.GroupID != groupID || ev.TargetDeviceID != targetDeviceID {
			continue
		}
		if ev.Kind != model.MemberEventAdd && ev.Kind != model.MemberEventRevoke {
			continue
		}
		if !hasLatest ||
			ev.CreatedAt > latest.CreatedAt ||
			(ev.CreatedAt == latest.CreatedAt && ev.EventID > latest.EventID) {
			latest = ev
			hasLatest = true
		}
	}
	return hasLatest && latest.Kind == model.MemberEventRevoke
}

// reconcileDevicesWithGroupEventsLocked removes any non-self device row in the local
// store that has no add/revoke membership events in the current group (such as zombie
// devices left over from pre-v1.14.0 group switches) and reconciles each remaining
// device's Revoked flag against the ordered member_events log. Caller must hold s.memberMu.
func (s *Service) reconcileDevicesWithGroupEventsLocked() error {
	id := s.Identity()
	if id.GroupID == "" {
		return nil
	}
	events, err := s.store.ListMemberEvents()
	if err != nil {
		return err
	}
	type latestState struct {
		createdAt int64
		eventID   string
		revoked   bool
	}
	latestByDev := make(map[string]latestState)
	for _, ev := range events {
		if ev.GroupID != id.GroupID {
			continue
		}
		if ev.Kind != model.MemberEventAdd && ev.Kind != model.MemberEventRevoke {
			continue
		}
		cur, ok := latestByDev[ev.TargetDeviceID]
		if !ok ||
			ev.CreatedAt > cur.createdAt ||
			(ev.CreatedAt == cur.createdAt && ev.EventID > cur.eventID) {
			latestByDev[ev.TargetDeviceID] = latestState{
				createdAt: ev.CreatedAt,
				eventID:   ev.EventID,
				revoked:   ev.Kind == model.MemberEventRevoke,
			}
		}
	}

	devices, err := s.store.ListDevices(true)
	if err != nil {
		return err
	}
	for _, dev := range devices {
		if dev.DeviceID == "" || dev.DeviceID == id.DeviceID {
			continue
		}
		st, belongsToGroup := latestByDev[dev.DeviceID]
		if !belongsToGroup {
			log.Printf("syncproto: purging orphan foreign-group device %q (%s) not in group %s", dev.Name, dev.DeviceID, id.GroupID)
			if err := s.store.DeleteDevice(dev.DeviceID); err != nil {
				return err
			}
			continue
		}
		if dev.Revoked != st.revoked {
			dev.Revoked = st.revoked
			if err := s.store.UpsertDevice(dev); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) admitPeerToOwnGroup(
	ctx context.Context,
	peerDeviceID, peerDeviceName, peerPlatform string,
	peerSignPub []byte,
	peerRoute model.RouteRecord,
	targetChannelID string,
) (
	id model.LocalIdentity,
	devices []model.Device,
	groupEvents []model.MemberEvent,
	groupChEvents []model.ChannelEvent,
	err error,
) {
	id = s.Identity()
	epoch := peerRoute.RouteEpoch
	if epoch == 0 {
		epoch = 1
	}
	s.memberMu.Lock()
	now := s.nextMemberEventCreatedAtLocked(id.GroupID, peerDeviceID)
	s.memberMu.Unlock()
	routeCopy := peerRoute
	ev := model.MemberEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		Kind:           model.MemberEventAdd,
		TargetDeviceID: peerDeviceID,
		DeviceName:     peerDeviceName,
		Platform:       peerPlatform,
		SignPublicKey:  cloneBytes(peerSignPub),
		Route:          &routeCopy,
		Epoch:          epoch,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      now,
	}
	if err = model.SignMemberEvent(&ev, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		return id, nil, nil, nil, fmt.Errorf("failed to sign membership event: %w", err)
	}
	if _, err = s.applyMemberEvent(ev, ""); err != nil {
		return id, nil, nil, nil, fmt.Errorf("failed to persist new member: %w", err)
	}

	var newChannelEvents []model.ChannelEvent
	s.memberMu.Lock()
	defaultTS := s.nextChannelEventCreatedAtLocked(id.GroupID, model.DefaultChannelID)
	s.memberMu.Unlock()
	defaultAddEv := model.ChannelEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		ChannelID:      model.DefaultChannelID,
		Kind:           model.ChannelEventMemberAdd,
		TargetDeviceID: peerDeviceID,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      defaultTS,
	}
	if err = model.SignChannelEvent(&defaultAddEv, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		return id, nil, nil, nil, fmt.Errorf("failed to sign default channel membership event: %w", err)
	}
	if _, err = s.applyChannelEvent(ctx, defaultAddEv, ""); err != nil {
		return id, nil, nil, nil, fmt.Errorf("failed to persist default channel membership: %w", err)
	}
	newChannelEvents = append(newChannelEvents, defaultAddEv)

	targetCh := model.NormalizeChannelID(targetChannelID)
	if targetCh != "" && targetCh != model.DefaultChannelID {
		if ch, chErr := s.store.GetChannel(targetCh); chErr == nil && ch != nil && !ch.Deleted {
			s.memberMu.Lock()
			targetTS := s.nextChannelEventCreatedAtLocked(id.GroupID, targetCh)
			s.memberMu.Unlock()
			targetAddEv := model.ChannelEvent{
				EventID:        model.NewULID(),
				GroupID:        id.GroupID,
				ChannelID:      targetCh,
				Kind:           model.ChannelEventMemberAdd,
				TargetDeviceID: peerDeviceID,
				IssuerDeviceID: id.DeviceID,
				CreatedAt:      targetTS,
			}
			if err = model.SignChannelEvent(&targetAddEv, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
				return id, nil, nil, nil, fmt.Errorf("failed to sign target channel membership event: %w", err)
			}
			if _, err = s.applyChannelEvent(ctx, targetAddEv, ""); err != nil {
				return id, nil, nil, nil, fmt.Errorf("failed to persist target channel membership: %w", err)
			}
			newChannelEvents = append(newChannelEvents, targetAddEv)
		}
	}

	devices, err = s.store.ListDevices(true)
	if err != nil {
		return id, nil, nil, nil, fmt.Errorf("failed to load devices: %w", err)
	}
	allEvents, err := s.store.ListMemberEvents()
	if err != nil {
		return id, nil, nil, nil, fmt.Errorf("failed to load member events: %w", err)
	}
	groupEvents = make([]model.MemberEvent, 0, len(allEvents))
	for _, e := range allEvents {
		if e.GroupID == id.GroupID {
			groupEvents = append(groupEvents, e)
		}
	}
	allChEvents, err := s.store.ListChannelEvents()
	if err != nil {
		return id, nil, nil, nil, fmt.Errorf("failed to load channel events: %w", err)
	}
	groupChEvents = make([]model.ChannelEvent, 0, len(allChEvents))
	for _, e := range allChEvents {
		if e.GroupID == id.GroupID {
			groupChEvents = append(groupChEvents, e)
		}
	}

	s.goBackground(func(bgCtx context.Context) {
		s.gossipMemberEvents(bgCtx, []model.MemberEvent{ev}, peerDeviceID)
		s.gossipChannelEvents(bgCtx, newChannelEvents, peerDeviceID)
	})
	return id, devices, groupEvents, groupChEvents, nil
}

func (s *Service) handlePairingConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))

	var req PairRequest
	if err := ReadFrame(conn, &req); err != nil {
		log.Printf("syncproto: pairing read request failed: %v", err)
		return
	}

	writeErr := func(msg string) {
		log.Printf("syncproto: pairing rejected (mode=%q peer=%q): %s", req.Mode, req.DeviceName, msg)
		_ = WriteFrame(conn, PairResponse{OK: false, Error: msg})
	}

	s.pairMu.Lock()
	sess := s.pair
	if sess == nil || time.Now().UnixMilli() > sess.expiresAt {
		s.pairMu.Unlock()
		writeErr("no active pairing session or pairing code expired")
		return
	}
	if subtle.ConstantTimeCompare([]byte(req.Secret), []byte(sess.secret)) != 1 {
		s.pairMu.Unlock()
		writeErr("invalid pairing secret")
		return
	}
	s.pairMu.Unlock()

	if req.DeviceID == "" || !model.VerifyEd25519KeyLength(req.SignPublicKey) {
		writeErr("invalid device identity in pair request")
		return
	}
	if req.Route.DeviceID != req.DeviceID ||
		!bytes.Equal(req.Route.SignPublicKey, req.SignPublicKey) ||
		!model.VerifyRouteRecord(req.Route) {
		writeErr("invalid route record signature in pair request")
		return
	}

	emitPairingSuccess := func(mode, channelID string) {
		chID := model.NormalizeChannelID(channelID)
		log.Printf("syncproto: pairing succeeded mode=%s peer=%q (%s) channel=%s", mode, req.DeviceName, req.DeviceID, chID)
		s.emit(model.AppEvent{
			Type:      model.EventPairingSucceeded,
			ChannelID: chID,
			Pairing: &model.PairingSuccessInfo{
				DeviceID:   req.DeviceID,
				DeviceName: req.DeviceName,
				Platform:   req.Platform,
				ChannelID:  chID,
			},
		})
	}

	// Same-group idempotent handshake: if either side has the peer (or self) revoked/missing,
	// fall through to standard forward join so the peer is cleanly re-admitted and un-revoked.
	if req.Mode == PairModeSameGroup {
		selfID := s.Identity()
		existingPeer, _ := s.store.GetDevice(req.DeviceID)
		selfDev, _ := s.store.GetDevice(selfID.DeviceID)
		needsReadmit := existingPeer == nil || existingPeer.Revoked || (selfDev != nil && selfDev.Revoked)
		if !needsReadmit {
			var targetChannelID string
			s.pairMu.Lock()
			if s.pair != nil && subtle.ConstantTimeCompare([]byte(req.Secret), []byte(s.pair.secret)) == 1 {
				targetChannelID = model.NormalizeChannelID(s.pair.channelID)
				s.pair = nil
			}
			s.pairMu.Unlock()

			// If this QR code was generated for a specific custom channel, the listener
			// (who is a member of that channel) adds the scanning peer directly.
			if targetChannelID != "" && targetChannelID != model.DefaultChannelID {
				_ = s.AddChannelMember(ctx, targetChannelID, req.DeviceID)
			}

			devices, _ := s.store.ListDevices(true)
			var groupChEvents []model.ChannelEvent
			if allChEvents, chErr := s.store.ListChannelEvents(); chErr == nil {
				for _, e := range allChEvents {
					if e.GroupID == selfID.GroupID {
						groupChEvents = append(groupChEvents, e)
					}
				}
			}
			_ = WriteFrame(conn, PairResponse{
				OK:            true,
				Mode:          PairModeSameGroup,
				GroupID:       selfID.GroupID,
				Devices:       devices,
				ChannelEvents: groupChEvents,
			})
			_ = s.tr.StopPairing()
			emitPairingSuccess(PairModeSameGroup, targetChannelID)
			return
		}
	}

	// Reverse-invite handshake: an established scanner wants to pull this solo device
	// into the scanner's group instead of hijacking the scanner out of its group.
	if req.Mode == PairModeInvite {
		localCount, localHasCustom := s.localGroupSummary()
		if !isSoloGroup(localCount, localHasCustom) {
			log.Printf("syncproto: pairing reverse-invite conflict peer=%q local_size=%d has_custom=%v", req.DeviceName, localCount, localHasCustom)
			_ = WriteFrame(conn, PairResponse{
				OK:    false,
				Mode:  PairModeInvite,
				Error: "remote device already belongs to an established group",
				Conflict: &PairConflictInfo{
					HostName:          s.Config().DeviceName,
					GroupSize:         localCount,
					HasCustomChannels: localHasCustom,
				},
			})
			return
		}
		selfID := s.Identity()
		selfCfg := s.Config()
		selfRoute := s.currentRoute()
		if err := WriteFrame(conn, PairResponse{
			OK:   true,
			Mode: PairModeInvite,
			InviteTarget: &PairInviteTarget{
				DeviceID:      selfID.DeviceID,
				DeviceName:    selfCfg.DeviceName,
				Platform:      selfID.Platform,
				SignPublicKey: cloneBytes(selfID.SignPublicKey),
				Route:         selfRoute,
			},
		}); err != nil {
			log.Printf("syncproto: pairing write invite target failed: %v", err)
			return
		}

		var commit PairInviteCommit
		if err := ReadFrame(conn, &commit); err != nil {
			log.Printf("syncproto: pairing read invite commit failed: %v", err)
			return
		}

		// Consume the pairing secret only once the commit arrives.
		s.pairMu.Lock()
		if s.pair == nil || subtle.ConstantTimeCompare([]byte(req.Secret), []byte(s.pair.secret)) != 1 {
			s.pairMu.Unlock()
			_ = WriteFrame(conn, PairAck{OK: false, Error: "pairing code already used"})
			return
		}
		s.pair = nil
		s.pairMu.Unlock()

		if err := s.adoptGroupCredentialsAndEvents(
			req.DeviceID,
			commit.GroupID,
			commit.GroupPublicKey,
			commit.GroupPrivateKey,
			commit.MemberEvents,
			commit.ChannelEvents,
		); err != nil {
			log.Printf("syncproto: pairing reverse-invite adopt failed: %v", err)
			_ = WriteFrame(conn, PairAck{OK: false, Error: err.Error()})
			return
		}
		_ = WriteFrame(conn, PairAck{OK: true})
		_ = s.tr.StopPairing()
		emitPairingSuccess(PairModeInvite, model.DefaultChannelID)
		return
	}

	// Standard forward join: consume the one-time pairing secret and admit the joiner.
	s.pairMu.Lock()
	if s.pair == nil || subtle.ConstantTimeCompare([]byte(req.Secret), []byte(s.pair.secret)) != 1 {
		s.pairMu.Unlock()
		writeErr("pairing code already used")
		return
	}
	targetChannelID := model.NormalizeChannelID(s.pair.channelID)
	s.pair = nil
	s.pairMu.Unlock()

	id, devices, groupEvents, groupChEvents, err := s.admitPeerToOwnGroup(
		ctx,
		req.DeviceID,
		req.DeviceName,
		req.Platform,
		req.SignPublicKey,
		req.Route,
		targetChannelID,
	)
	if err != nil {
		writeErr(err.Error())
		return
	}

	resp := PairResponse{
		OK:              true,
		Mode:            PairModeJoin,
		GroupID:         id.GroupID,
		GroupPublicKey:  cloneBytes(id.GroupPublicKey),
		GroupPrivateKey: cloneBytes(id.GroupPrivateKey),
		Devices:         devices,
		MemberEvents:    groupEvents,
		ChannelEvents:   groupChEvents,
	}
	_ = WriteFrame(conn, resp)
	_ = s.tr.StopPairing()
	emitPairingSuccess("join", targetChannelID)
}

func (s *Service) applyMemberEvents(ctx context.Context, events []model.MemberEvent, fromPeerID string) {
	sorted := append([]model.MemberEvent(nil), events...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].CreatedAt != sorted[j].CreatedAt {
			return sorted[i].CreatedAt < sorted[j].CreatedAt
		}
		return sorted[i].EventID < sorted[j].EventID
	})

	var newlyApplied []model.MemberEvent
	for _, ev := range sorted {
		applied, err := s.applyMemberEvent(ev, fromPeerID)
		if err == nil && applied {
			newlyApplied = append(newlyApplied, ev)
		}
	}

	if len(newlyApplied) > 0 && fromPeerID != "" {
		s.gossipMemberEvents(ctx, newlyApplied, fromPeerID)
	}
}

func (s *Service) applyMemberEvent(ev model.MemberEvent, fromPeerID string) (bool, error) {
	s.memberMu.Lock()
	defer s.memberMu.Unlock()

	id := s.Identity()
	if ev.GroupID != id.GroupID {
		return false, errors.New("member event group mismatch")
	}
	if !model.VerifyMemberEvent(ev, ed25519.PublicKey(id.GroupPublicKey)) {
		return false, errors.New("invalid member event signature")
	}
	if ev.Route != nil {
		if ev.Route.DeviceID != ev.TargetDeviceID || !model.VerifyRouteRecord(*ev.Route) {
			return false, errors.New("invalid route signature in member event")
		}
	}

	inserted, err := s.store.SaveMemberEvent(ev)
	if err != nil {
		return false, err
	}
	if !inserted {
		return false, nil
	}

	existing, err := s.store.GetDevice(ev.TargetDeviceID)
	if err != nil {
		return false, err
	}

	changed := false
	switch ev.Kind {
	case model.MemberEventAdd:
		dev := model.Device{
			DeviceID:      ev.TargetDeviceID,
			Name:          ev.DeviceName,
			Platform:      ev.Platform,
			SignPublicKey: cloneBytes(ev.SignPublicKey),
			AddedAt:       ev.CreatedAt,
			IsSelf:        ev.TargetDeviceID == id.DeviceID,
		}
		if existing != nil {
			dev = *existing
			if ev.DeviceName != "" {
				dev.Name = ev.DeviceName
			}
			if ev.Platform != "" {
				dev.Platform = ev.Platform
			}
			if len(ev.SignPublicKey) > 0 {
				dev.SignPublicKey = cloneBytes(ev.SignPublicKey)
			}
			if dev.AddedAt == 0 {
				dev.AddedAt = ev.CreatedAt
			}
			dev.IsSelf = ev.TargetDeviceID == id.DeviceID
		}
		dev.Revoked = s.isDeviceRevokedFromEventsLocked(id.GroupID, ev.TargetDeviceID)
		if ev.Route != nil && (ev.Route.RouteEpoch > dev.RouteEpoch || (ev.Route.RouteEpoch == dev.RouteEpoch && ev.Route.UpdatedAt >= dev.Route.UpdatedAt)) {
			dev.Route = *ev.Route
			dev.RouteEpoch = ev.Route.RouteEpoch
		}
		// Check if any higher-epoch route_update event arrived out-of-order earlier.
		if allEvents, err := s.store.ListMemberEvents(); err == nil {
			for _, prior := range allEvents {
				if prior.GroupID == id.GroupID &&
					prior.Kind == model.MemberEventRoute &&
					prior.TargetDeviceID == dev.DeviceID &&
					prior.Route != nil &&
					bytes.Equal(prior.Route.SignPublicKey, dev.SignPublicKey) &&
					prior.Route.RouteEpoch > dev.RouteEpoch {
					dev.Route = *prior.Route
					dev.RouteEpoch = prior.Route.RouteEpoch
				}
			}
		}
		if err := s.store.UpsertDevice(dev); err != nil {
			return false, err
		}
		changed = true

	case model.MemberEventRevoke:
		revoked := s.isDeviceRevokedFromEventsLocked(id.GroupID, ev.TargetDeviceID)
		dev := model.Device{
			DeviceID: ev.TargetDeviceID,
			Revoked:  revoked,
			AddedAt:  ev.CreatedAt,
			IsSelf:   ev.TargetDeviceID == id.DeviceID,
		}
		if existing != nil {
			dev = *existing
			dev.Revoked = revoked
		}
		if err := s.store.UpsertDevice(dev); err != nil {
			return false, err
		}
		if revoked && ev.TargetDeviceID != id.DeviceID {
			s.peerMu.Lock()
			delete(s.connectedPeers, ev.TargetDeviceID)
			s.peerMu.Unlock()
			s.tr.RevokePeer(ev.TargetDeviceID)
		}
		if existing == nil || existing.Revoked != revoked || revoked {
			changed = true
		}

	case model.MemberEventRoute:
		if existing != nil && !existing.Revoked && ev.Route != nil {
			if len(existing.SignPublicKey) > 0 && !bytes.Equal(ev.Route.SignPublicKey, existing.SignPublicKey) {
				return false, errors.New("route update signer mismatch")
			}
			if ev.Route.RouteEpoch > existing.RouteEpoch ||
				(ev.Route.RouteEpoch == existing.RouteEpoch && ev.Route.UpdatedAt > existing.Route.UpdatedAt) {
				existing.Route = *ev.Route
				existing.RouteEpoch = ev.Route.RouteEpoch
				if ev.DeviceName != "" {
					existing.Name = ev.DeviceName
				}
				if err := s.store.UpsertDevice(*existing); err != nil {
					return false, err
				}
				changed = true
			}
		}
	}

	var (
		removedOrDeleted []string
		newlyJoined      []string
		peersGained      []string
		chChanged        bool
	)
	if changed && (ev.Kind == model.MemberEventAdd || ev.Kind == model.MemberEventRevoke) {
		removedOrDeleted, newlyJoined, peersGained, chChanged, _ = s.recomputeChannelsLocked()
	}

	if changed {
		s.refreshTransportPeers()
		s.emit(model.AppEvent{Type: model.EventDevicesUpdated})
	}
	for _, chID := range removedOrDeleted {
		_ = s.store.DeleteMessagesByChannel(chID)
	}
	if chChanged {
		s.emit(model.AppEvent{Type: model.EventChannelsUpdated})
	}
	if len(newlyJoined) > 0 || len(peersGained) > 0 {
		s.triggerChannelSync(newlyJoined, peersGained)
	}
	return true, nil
}

func (s *Service) refreshTransportPeers() {
	id := s.Identity()
	devices, err := s.store.ListDevices(false)
	if err != nil {
		return
	}
	activePeers := make([]model.Device, 0, len(devices))
	for _, d := range devices {
		if d.Revoked || d.DeviceID == id.DeviceID {
			continue
		}
		activePeers = append(activePeers, d)
	}
	s.tr.SetAllowedPeers(activePeers)
	s.tr.SyncPeers(activePeers)
}

func (s *Service) missingEventsFor(groupID string, remoteIDs []string) []model.MemberEvent {
	known := make(map[string]struct{}, len(remoteIDs))
	for _, eid := range remoteIDs {
		known[eid] = struct{}{}
	}
	all, err := s.store.ListMemberEvents()
	if err != nil {
		return nil
	}
	var missing []model.MemberEvent
	for _, ev := range all {
		if ev.GroupID != groupID {
			continue
		}
		if _, ok := known[ev.EventID]; !ok {
			missing = append(missing, ev)
		}
	}
	sort.Slice(missing, func(i, j int) bool {
		if missing[i].CreatedAt != missing[j].CreatedAt {
			return missing[i].CreatedAt < missing[j].CreatedAt
		}
		return missing[i].EventID < missing[j].EventID
	})
	return missing
}

func (s *Service) gossipMemberEvents(ctx context.Context, events []model.MemberEvent, excludePeerID string) {
	if len(events) == 0 {
		return
	}
	frame := ControlFrame{
		Type: FrameMemberEvents,
		MemberEvents: &MemberEventsPayload{
			Events: events,
		},
	}
	s.broadcastControlFrame(ctx, frame, excludePeerID)
}

func (s *Service) ensureChannelsInitialized() error {
	s.memberMu.Lock()
	removedOrDeleted, _, _, changed, err := s.recomputeChannelsLocked()
	s.memberMu.Unlock()
	if err != nil {
		return err
	}
	for _, chID := range removedOrDeleted {
		_ = s.store.DeleteMessagesByChannel(chID)
	}
	if changed {
		s.emit(model.AppEvent{Type: model.EventChannelsUpdated})
	}
	return nil
}

func (s *Service) applyChannelEvents(ctx context.Context, events []model.ChannelEvent, fromPeerID string) {
	sorted := append([]model.ChannelEvent(nil), events...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].CreatedAt != sorted[j].CreatedAt {
			return sorted[i].CreatedAt < sorted[j].CreatedAt
		}
		return sorted[i].EventID < sorted[j].EventID
	})

	var newlyApplied []model.ChannelEvent
	var allRemoved []string
	var allJoined []string
	peersGainedSet := make(map[string]struct{})
	anyChanged := false

	for _, ev := range sorted {
		s.memberMu.Lock()
		applied, removed, joined, peersGained, err := s.applyChannelEventLocked(ev)
		s.memberMu.Unlock()
		if err == nil && applied {
			anyChanged = true
			newlyApplied = append(newlyApplied, ev)
			allRemoved = append(allRemoved, removed...)
			allJoined = append(allJoined, joined...)
			for _, pid := range peersGained {
				peersGainedSet[pid] = struct{}{}
			}
		}
	}

	if !anyChanged {
		return
	}
	peersGained := make([]string, 0, len(peersGainedSet))
	for pid := range peersGainedSet {
		peersGained = append(peersGained, pid)
	}
	sort.Strings(peersGained)
	s.postChannelMutationEffects(ctx, newlyApplied, fromPeerID, allRemoved, allJoined, peersGained)
}

func (s *Service) applyChannelEvent(ctx context.Context, ev model.ChannelEvent, fromPeerID string) (bool, error) {
	s.memberMu.Lock()
	applied, removed, joined, peersGained, err := s.applyChannelEventLocked(ev)
	s.memberMu.Unlock()
	if err != nil || !applied {
		return applied, err
	}
	s.postChannelMutationEffects(ctx, []model.ChannelEvent{ev}, fromPeerID, removed, joined, peersGained)
	return true, nil
}

func (s *Service) applyChannelEventLocked(ev model.ChannelEvent) (applied bool, removedOrDeleted []string, newlyJoined []string, peersGained []string, err error) {
	id := s.Identity()
	if ev.EventID == "" {
		return false, nil, nil, nil, errors.New("channel event id is empty")
	}
	if ev.GroupID != id.GroupID {
		return false, nil, nil, nil, errors.New("channel event group mismatch")
	}
	if !model.VerifyChannelEvent(ev, ed25519.PublicKey(id.GroupPublicKey)) {
		return false, nil, nil, nil, errors.New("invalid channel event signature")
	}
	switch ev.Kind {
	case model.ChannelEventCreate,
		model.ChannelEventRename,
		model.ChannelEventDelete,
		model.ChannelEventMemberAdd,
		model.ChannelEventMemberRemove:
	default:
		return false, nil, nil, nil, fmt.Errorf("unknown channel event kind %q", ev.Kind)
	}

	inserted, err := s.store.SaveChannelEvent(ev)
	if err != nil {
		return false, nil, nil, nil, err
	}
	if !inserted {
		return false, nil, nil, nil, nil
	}

	removedOrDeleted, newlyJoined, peersGained, _, err = s.recomputeChannelsLocked()
	if err != nil {
		return false, nil, nil, nil, err
	}
	return true, removedOrDeleted, newlyJoined, peersGained, nil
}

func (s *Service) postChannelMutationEffects(ctx context.Context, events []model.ChannelEvent, excludePeerID string, removedOrDeleted, newlyJoined, peersGained []string) {
	for _, chID := range removedOrDeleted {
		_ = s.store.DeleteMessagesByChannel(chID)
	}
	s.emit(model.AppEvent{Type: model.EventChannelsUpdated})

	if len(events) > 0 && excludePeerID != "" {
		// Re-gossip newly received events to other online peers.
		s.gossipChannelEvents(ctx, events, excludePeerID)
	} else if len(events) > 0 && excludePeerID == "" {
		// Locally originated event: gossip in the background so slow/stalled peers never
		// block local UI responsiveness (local state & EventChannelsUpdated are already emitted).
		evCopy := append([]model.ChannelEvent(nil), events...)
		s.goBackground(func(bgCtx context.Context) {
			s.gossipChannelEvents(bgCtx, evCopy, "")
		})
	}

	if len(newlyJoined) > 0 || len(peersGained) > 0 {
		s.triggerChannelSync(newlyJoined, peersGained)
	}
}

func (s *Service) triggerChannelSync(newlyJoined, peersGained []string) {
	if len(newlyJoined) > 0 {
		s.goBackground(func(bgCtx context.Context) {
			s.syncAllPeers(bgCtx)
		})
		return
	}
	for _, pid := range peersGained {
		peerID := pid
		s.goBackground(func(bgCtx context.Context) {
			s.syncWithPeer(bgCtx, peerID)
		})
	}
}

// recomputeChannelsLocked deterministically projects channel state from active non-revoked
// devices and ordered channel events. Caller must hold s.memberMu.
func (s *Service) recomputeChannelsLocked() (removedOrDeleted []string, newlyJoined []string, peersGained []string, changed bool, err error) {
	id := s.Identity()
	selfID := id.DeviceID

	oldChannels, err := s.store.ListChannels(true)
	if err != nil {
		return nil, nil, nil, false, err
	}
	oldByID := make(map[string]model.Channel, len(oldChannels))
	for _, ch := range oldChannels {
		oldByID[model.NormalizeChannelID(ch.ChannelID)] = ch
	}

	devices, err := s.store.ListDevices(false)
	if err != nil {
		return nil, nil, nil, false, err
	}
	activeSet := make(map[string]bool, len(devices))
	for _, d := range devices {
		if !d.Revoked && d.DeviceID != "" {
			activeSet[d.DeviceID] = true
		}
	}

	events, err := s.store.ListChannelEvents()
	if err != nil {
		return nil, nil, nil, false, err
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].CreatedAt != events[j].CreatedAt {
			return events[i].CreatedAt < events[j].CreatedAt
		}
		return events[i].EventID < events[j].EventID
	})

	type channelState struct {
		channelID string
		name      string
		isDefault bool
		members   map[string]bool
		deleted   bool
		createdAt int64
		updatedAt int64
	}

	states := make(map[string]*channelState)
	defaultMembers := make(map[string]bool, len(activeSet))
	for devID := range activeSet {
		defaultMembers[devID] = true
	}
	states[model.DefaultChannelID] = &channelState{
		channelID: model.DefaultChannelID,
		name:      "",
		isDefault: true,
		members:   defaultMembers,
	}

	for _, ev := range events {
		if ev.GroupID != id.GroupID {
			continue
		}
		chID := model.NormalizeChannelID(ev.ChannelID)
		switch ev.Kind {
		case model.ChannelEventCreate:
			if chID == model.DefaultChannelID || states[chID] != nil {
				continue
			}
			mset := make(map[string]bool, len(ev.Members))
			for _, m := range ev.Members {
				if activeSet[m] {
					mset[m] = true
				}
			}
			states[chID] = &channelState{
				channelID: chID,
				name:      strings.TrimSpace(ev.Name),
				isDefault: false,
				members:   mset,
				createdAt: ev.CreatedAt,
				updatedAt: ev.CreatedAt,
			}

		case model.ChannelEventRename:
			st := states[chID]
			if st == nil || st.deleted {
				continue
			}
			st.name = strings.TrimSpace(ev.Name)
			if ev.CreatedAt > st.updatedAt {
				st.updatedAt = ev.CreatedAt
			}

		case model.ChannelEventDelete:
			if chID == model.DefaultChannelID {
				continue
			}
			st := states[chID]
			if st == nil {
				continue
			}
			st.deleted = true
			st.members = make(map[string]bool)
			if ev.CreatedAt > st.updatedAt {
				st.updatedAt = ev.CreatedAt
			}

		case model.ChannelEventMemberAdd:
			st := states[chID]
			if st == nil || st.deleted {
				continue
			}
			if ev.TargetDeviceID != "" && activeSet[ev.TargetDeviceID] {
				st.members[ev.TargetDeviceID] = true
				if ev.CreatedAt > st.updatedAt {
					st.updatedAt = ev.CreatedAt
				}
			}

		case model.ChannelEventMemberRemove:
			st := states[chID]
			if st == nil || st.deleted {
				continue
			}
			if ev.TargetDeviceID != "" {
				delete(st.members, ev.TargetDeviceID)
				if ev.CreatedAt > st.updatedAt {
					st.updatedAt = ev.CreatedAt
				}
			}
		}
	}

	peersGainedSet := make(map[string]struct{})
	for chID, st := range states {
		members := make([]string, 0, len(st.members))
		if !st.deleted {
			for devID := range st.members {
				if activeSet[devID] {
					members = append(members, devID)
				}
			}
			sort.Strings(members)
		}
		newCh := model.Channel{
			ChannelID: st.channelID,
			Name:      st.name,
			IsDefault: st.isDefault,
			Members:   members,
			Deleted:   st.deleted,
			CreatedAt: st.createdAt,
			UpdatedAt: st.updatedAt,
		}

		oldCh, existed := oldByID[chID]
		if !existed || !channelsEqual(oldCh, newCh) {
			if err := s.store.UpsertChannel(newCh); err != nil {
				return nil, nil, nil, false, err
			}
			changed = true
		}

		wasMember := existed && oldCh.HasMember(selfID)
		isMember := newCh.HasMember(selfID)
		if (wasMember && !isMember) || ((!existed || !oldCh.Deleted) && newCh.Deleted) {
			removedOrDeleted = append(removedOrDeleted, chID)
		}
		if !wasMember && isMember {
			newlyJoined = append(newlyJoined, chID)
		}
		if isMember {
			for _, m := range newCh.Members {
				if m == selfID {
					continue
				}
				if !existed || !oldCh.HasMember(m) {
					peersGainedSet[m] = struct{}{}
				}
			}
		}
	}

	// Purge any orphaned non-default channel rows (e.g. left over from a previous group)
	// that are no longer backed by any event in the current group.
	for chID := range oldByID {
		if chID == model.DefaultChannelID || states[chID] != nil {
			continue
		}
		if err := s.store.DeleteChannel(chID); err != nil {
			return nil, nil, nil, false, err
		}
		removedOrDeleted = append(removedOrDeleted, chID)
		changed = true
	}

	for pid := range peersGainedSet {
		peersGained = append(peersGained, pid)
	}
	sort.Strings(peersGained)
	sort.Strings(removedOrDeleted)
	sort.Strings(newlyJoined)
	return removedOrDeleted, newlyJoined, peersGained, changed, nil
}

func channelsEqual(a, b model.Channel) bool {
	return a.ChannelID == b.ChannelID &&
		a.Name == b.Name &&
		a.IsDefault == b.IsDefault &&
		a.Deleted == b.Deleted &&
		a.CreatedAt == b.CreatedAt &&
		a.UpdatedAt == b.UpdatedAt &&
		stringSlicesEqual(a.Members, b.Members)
}

func (s *Service) missingChannelEventsFor(groupID string, remoteIDs []string) []model.ChannelEvent {
	known := make(map[string]struct{}, len(remoteIDs))
	for _, eid := range remoteIDs {
		known[eid] = struct{}{}
	}
	all, err := s.store.ListChannelEvents()
	if err != nil {
		return nil
	}
	var missing []model.ChannelEvent
	for _, ev := range all {
		if ev.GroupID != groupID {
			continue
		}
		if _, ok := known[ev.EventID]; !ok {
			missing = append(missing, ev)
		}
	}
	sort.Slice(missing, func(i, j int) bool {
		if missing[i].CreatedAt != missing[j].CreatedAt {
			return missing[i].CreatedAt < missing[j].CreatedAt
		}
		return missing[i].EventID < missing[j].EventID
	})
	return missing
}

func (s *Service) gossipChannelEvents(ctx context.Context, events []model.ChannelEvent, excludePeerID string) {
	if len(events) == 0 {
		return
	}
	frame := ControlFrame{
		Type: FrameChannelEvents,
		ChannelEvents: &ChannelEventsPayload{
			Events: events,
		},
	}
	s.broadcastControlFrame(ctx, frame, excludePeerID)
}

func (s *Service) sharedChannelsWith(peerDeviceID string) []model.Channel {
	selfID := s.Identity().DeviceID
	channels, err := s.store.ListChannels(false)
	if err != nil {
		return nil
	}
	var shared []model.Channel
	for _, ch := range channels {
		if !ch.Deleted && ch.HasMember(selfID) && ch.HasMember(peerDeviceID) {
			shared = append(shared, ch)
		}
	}
	return shared
}

func (s *Service) canSyncChannelWithPeer(channelID, peerDeviceID string) bool {
	selfID := s.Identity().DeviceID
	ch, err := s.store.GetChannel(model.NormalizeChannelID(channelID))
	return err == nil && ch != nil && !ch.Deleted && ch.HasMember(selfID) && ch.HasMember(peerDeviceID)
}

func peerChannelClock(hello *HelloPayload, channelID string) (model.VectorClock, bool) {
	if hello == nil {
		return nil, false
	}
	if len(hello.ChannelClocks) > 0 {
		return hello.ChannelClocks[channelID], true
	}
	if hello.ChannelClocks == nil && channelID == model.DefaultChannelID {
		return hello.VectorClock, true
	}
	return nil, false
}

func (s *Service) broadcastMessagesAsync(msgs []model.Message) {
	if len(msgs) == 0 {
		return
	}
	cloned := make([]model.Message, len(msgs))
	for i := range msgs {
		cloned[i] = cloneMessage(msgs[i])
	}
	s.goBackground(func(bgCtx context.Context) {
		s.broadcastMessages(bgCtx, cloned)
	})
}

func (s *Service) broadcastMessages(ctx context.Context, msgs []model.Message) {
	if len(msgs) == 0 {
		return
	}
	byChannel := make(map[string][]model.Message)
	var channelOrder []string
	for _, m := range msgs {
		chID := model.NormalizeChannelID(m.ChannelID)
		if _, exists := byChannel[chID]; !exists {
			channelOrder = append(channelOrder, chID)
		}
		m.ChannelID = chID
		byChannel[chID] = append(byChannel[chID], m)
	}

	online := s.onlinePeerIDs("")
	if len(online) == 0 {
		return
	}

	for _, chID := range channelOrder {
		ch, err := s.store.GetChannel(chID)
		if err != nil || ch == nil || ch.Deleted {
			continue
		}
		var targetPeers []string
		for _, pid := range online {
			if ch.HasMember(pid) {
				targetPeers = append(targetPeers, pid)
			}
		}
		if len(targetPeers) == 0 {
			continue
		}

		chMsgs := byChannel[chID]
		for i := 0; i < len(chMsgs); i += msgBatchLimit {
			end := i + msgBatchLimit
			if end > len(chMsgs) {
				end = len(chMsgs)
			}
			prepared := make([]model.Message, 0, end-i)
			for _, m := range chMsgs[i:end] {
				prepared = append(prepared, s.prepareMessageForWire(m))
			}
			frame := ControlFrame{
				Type:     FrameMsgBatch,
				MsgBatch: &MsgBatchPayload{Messages: prepared},
			}
			s.broadcastControlFrameToPeers(ctx, frame, targetPeers)
		}
	}
}

func (s *Service) broadcastBlobHave(ctx context.Context, blobHash string) {
	id := s.Identity()
	frame := ControlFrame{
		Type: FrameBlobHave,
		BlobHave: &BlobHavePayload{
			BlobHash: blobHash,
			DeviceID: id.DeviceID,
		},
	}
	chIDs, err := s.store.BlobChannelIDs(blobHash)
	if err != nil {
		return
	}
	if len(chIDs) == 0 {
		s.broadcastControlFrame(ctx, frame, "")
		return
	}

	online := s.onlinePeerIDs("")
	if len(online) == 0 {
		return
	}
	allowedPeers := make(map[string]struct{})
	for _, chID := range chIDs {
		ch, chErr := s.store.GetChannel(chID)
		if chErr != nil || ch == nil || ch.Deleted || !ch.HasMember(id.DeviceID) {
			continue
		}
		for _, pid := range online {
			if ch.HasMember(pid) {
				allowedPeers[pid] = struct{}{}
			}
		}
	}
	if len(allowedPeers) == 0 {
		return
	}
	targets := make([]string, 0, len(allowedPeers))
	for pid := range allowedPeers {
		targets = append(targets, pid)
	}
	sort.Strings(targets)
	s.broadcastControlFrameToPeers(ctx, frame, targets)
}

func (s *Service) broadcastControlFrame(ctx context.Context, frame ControlFrame, excludePeerID string) {
	s.broadcastControlFrameToPeers(ctx, frame, s.onlinePeerIDs(excludePeerID))
}

func (s *Service) broadcastControlFrameToPeers(ctx context.Context, frame ControlFrame, peers []string) {
	if len(peers) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, peerID := range peers {
		wg.Add(1)
		go func(pid string) {
			defer wg.Done()
			if err := s.sendControlFrame(ctx, pid, frame); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("syncproto: broadcast %s to %s failed: %v", frame.Type, pid, err)
			}
		}(peerID)
	}
	wg.Wait()
}

func (s *Service) sendControlFrame(ctx context.Context, peerDeviceID string, frame ControlFrame) error {
	if !s.isPeerAllowed(peerDeviceID) {
		return errors.New("peer not allowed")
	}
	sendCtx, cancel := context.WithTimeout(ctx, streamIOTimeout)
	defer cancel()

	stream, err := s.tr.OpenStream(sendCtx, peerDeviceID, model.StreamKindControl)
	if err != nil {
		return err
	}
	defer stream.Close()
	stop := context.AfterFunc(sendCtx, func() { _ = stream.Close() })
	defer stop()

	return WriteFrame(stream, frame)
}

func (s *Service) ingestRemoteMessages(msgs []model.Message, fromPeerID string) {
	cfg := s.Config()
	selfID := s.Identity().DeviceID

	channelAccessCache := make(map[string]bool)
	canAcceptForChannel := func(chID string) bool {
		if ok, cached := channelAccessCache[chID]; cached {
			return ok
		}
		ch, err := s.store.GetChannel(chID)
		allowed := err == nil && ch != nil && !ch.Deleted && ch.HasMember(selfID) && ch.HasMember(fromPeerID)
		channelAccessCache[chID] = allowed
		return allowed
	}

	for _, msg := range msgs {
		msg.ChannelID = model.NormalizeChannelID(msg.ChannelID)
		if !canAcceptForChannel(msg.ChannelID) {
			continue
		}

		var autoDownloadHash string

		if msg.Kind == model.MessageKindFile && msg.File != nil {
			blob := *cloneFileBlob(msg.File)
			blob.LocalPath = "" // Never trust remote filesystem paths.

			if existing, err := s.store.GetFileBlob(blob.BlobHash); err == nil && existing != nil {
				existingPath := existing.LocalPath
				if relocated, ok := s.relocateLocalPath(existingPath); ok {
					existingPath = relocated
				}
				if isUsableLocalFile(existingPath, blob.BlobHash) {
					blob.LocalPath = existingPath
				}
				for _, seeder := range existing.Seeders {
					blob.Seeders = appendUniqueString(blob.Seeders, seeder)
				}
			}
			if blob.LocalPath == "" {
				if p, ok := s.cas.HasCompleteBlob(blob.BlobHash); ok && isUsableLocalFile(p, blob.BlobHash) {
					blob.LocalPath = p
				}
			}
			if msg.AuthorDeviceID != "" {
				blob.Seeders = appendUniqueString(blob.Seeders, msg.AuthorDeviceID)
			}
			if err := s.store.UpsertFileBlob(blob); err == nil {
				for _, seeder := range blob.Seeders {
					_ = s.store.AddBlobSeeder(blob.BlobHash, seeder)
				}
			}
			msg.File = &blob

			if blob.LocalPath == "" && cfg.AutoDownloadMaxBytes > 0 && blob.FileSize <= cfg.AutoDownloadMaxBytes {
				autoDownloadHash = blob.BlobHash
			}
		}

		inserted, err := s.store.SaveMessage(msg)
		if err != nil || !inserted {
			continue
		}

		evType := model.EventMessageAdded
		if msg.Kind == model.MessageKindTombstone {
			evType = model.EventMessageDeleted
		}
		msgCopy := cloneMessage(msg)
		s.emit(model.AppEvent{
			Type:      evType,
			ChannelID: msg.ChannelID,
			Message:   &msgCopy,
		})

		if autoDownloadHash != "" {
			hash := autoDownloadHash
			s.goBackground(func(ctx context.Context) {
				_ = s.DownloadFile(ctx, hash)
			})
		} else if msg.Kind == model.MessageKindFile && msg.File != nil && msg.File.LocalPath == "" {
			// When a peer re-sends a large file (> auto-download threshold) whose previous
			// attempt failed, clear the stale red error while keeping already-downloaded chunks
			// intact so the new card looks ready to resume/download rather than failing instantly.
			s.resetStaleFailedTransfer(msg.File.BlobHash)
		}
	}
}

func (s *Service) resetStaleFailedTransfer(blobHash string) {
	if blobHash == "" {
		return
	}
	s.transfersMu.Lock()
	_, active := s.activeTransfers[blobHash]
	s.transfersMu.Unlock()
	if active {
		return
	}
	task, err := s.store.GetTransferTask(blobHash)
	if err != nil || task == nil || task.State != model.TransferFailed {
		return
	}
	task.LastError = ""
	task.UpdatedAt = time.Now().UnixMilli()
	if task.BytesDone > 0 {
		task.State = model.TransferPaused
	} else {
		task.State = model.TransferCancelled
	}
	if err := s.store.UpsertTransferTask(*task); err == nil {
		tc := cloneTransferTask(*task)
		s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})
	}
}

func (s *Service) prepareMessageForWire(msg model.Message) model.Message {
	out := cloneMessage(msg)
	if out.Kind == model.MessageKindFile {
		if out.File == nil && out.BlobHash != "" {
			if b, err := s.store.GetFileBlob(out.BlobHash); err == nil && b != nil {
				out.File = cloneFileBlob(b)
			}
		}
		if out.File != nil {
			out.File.LocalPath = ""
		}
	}
	return out
}

func (s *Service) handleChunkStream(ctx context.Context, peerDeviceID string, stream io.ReadWriteCloser) {
	for {
		var req ChunkRequest
		if err := ReadFrame(stream, &req); err != nil {
			return
		}
		if !s.isPeerAllowed(peerDeviceID) {
			return
		}

		resp := ChunkResponse{
			BlobHash: req.BlobHash,
			Index:    req.Index,
		}
		if !s.isPeerAuthorizedForBlob(peerDeviceID, req.BlobHash) {
			resp.Error = "access denied: peer not in blob channel"
			if err := WriteFrame(stream, resp); err != nil {
				log.Printf("syncproto: serve chunk write failed blob=%s idx=%d peer=%s: %v", shortHashForLog(req.BlobHash), req.Index, shortHashForLog(peerDeviceID), err)
				return
			}
			continue
		}
		data, err := s.cas.ReadChunk(req.BlobHash, req.Index)
		if err != nil {
			log.Printf("syncproto: serve chunk read failed blob=%s idx=%d peer=%s: %v", shortHashForLog(req.BlobHash), req.Index, shortHashForLog(peerDeviceID), err)
			resp.Error = err.Error()
		} else {
			resp.Data = data
			resp.Hash = model.Blake3Hex(data)
		}
		if err := WriteFrame(stream, resp); err != nil {
			log.Printf("syncproto: serve chunk write failed blob=%s idx=%d peer=%s: %v", shortHashForLog(req.BlobHash), req.Index, shortHashForLog(peerDeviceID), err)
			return
		}
	}
}

func (s *Service) isPeerAuthorizedForBlob(peerDeviceID, blobHash string) bool {
	if blobHash == "" {
		return false
	}
	chIDs, err := s.store.BlobChannelIDs(blobHash)
	if err != nil {
		return false
	}
	if len(chIDs) == 0 {
		return true
	}
	selfID := s.Identity().DeviceID
	for _, chID := range chIDs {
		ch, err := s.store.GetChannel(chID)
		if err == nil && ch != nil && !ch.Deleted && ch.HasMember(selfID) && ch.HasMember(peerDeviceID) {
			return true
		}
	}
	return false
}

func shortHashForLog(v string) string {
	if len(v) <= 16 {
		return v
	}
	return v[:16] + "…"
}

func (s *Service) runDownload(ctx context.Context, blobHash string) error {
	startedAt := time.Now()
	blob, err := s.store.GetFileBlob(blobHash)
	if err != nil {
		return err
	}
	if blob == nil {
		return fmt.Errorf("blob %s not found", blobHash)
	}

	// Fast path if already complete locally with a usable user-facing path.
	localCandidate := blob.LocalPath
	if relocated, ok := s.relocateLocalPath(localCandidate); ok {
		localCandidate = relocated
	}
	if isUsableLocalFile(localCandidate, blob.BlobHash) {
		return s.markBlobComplete(ctx, blob, localCandidate)
	}
	if localPath, ok := s.cas.HasCompleteBlob(blobHash); ok {
		if isUsableLocalFile(localPath, blob.BlobHash) {
			return s.markBlobComplete(ctx, blob, localPath)
		}
		downloadDir := s.effectiveDownloadDir()
		if err := os.MkdirAll(downloadDir, 0o755); err == nil {
			if assembledPath, err := s.cas.AssembleFile(*blob, downloadDir); err == nil && isUsableLocalFile(assembledPath, blob.BlobHash) {
				return s.markBlobComplete(ctx, blob, assembledPath)
			}
		}
	}

	// Register single active transfer controller per blobHash.
	dlCtx, dlCancel := context.WithCancel(ctx)
	at := &activeTransfer{
		cancel: dlCancel,
		done:   make(chan struct{}),
	}

	s.transfersMu.Lock()
	if existing, ok := s.activeTransfers[blobHash]; ok {
		s.transfersMu.Unlock()
		dlCancel()
		select {
		case <-existing.done:
			t, _ := s.store.GetTransferTask(blobHash)
			if t != nil && t.State == model.TransferDone {
				return nil
			}
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.activeTransfers[blobHash] = at
	s.transfersMu.Unlock()

	defer func() {
		dlCancel()
		s.transfersMu.Lock()
		delete(s.activeTransfers, blobHash)
		s.transfersMu.Unlock()
		close(at.done)
	}()

	chunkSize := blob.ChunkSize
	if chunkSize <= 0 {
		chunkSize = model.DefaultChunkSize
	}

	task, err := s.store.GetTransferTask(blobHash)
	if err != nil {
		return err
	}
	if task == nil {
		task = &model.TransferTask{
			BlobHash:    blobHash,
			Direction:   model.TransferDownload,
			State:       model.TransferRunning,
			ChunkCount:  blob.ChunkCount,
			ChunkBitmap: model.NewChunkBitmap(blob.ChunkCount),
			BytesDone:   0,
			BytesTotal:  blob.FileSize,
			UpdatedAt:   time.Now().UnixMilli(),
		}
	} else {
		if task.State == model.TransferCancelled {
			task.ChunkBitmap = model.NewChunkBitmap(blob.ChunkCount)
			task.BytesDone = 0
		}
		if len(task.ChunkBitmap) < (blob.ChunkCount+7)/8 {
			grown := model.NewChunkBitmap(blob.ChunkCount)
			copy(grown, task.ChunkBitmap)
			task.ChunkBitmap = grown
		}
		task.ChunkCount = blob.ChunkCount
		task.BytesTotal = blob.FileSize
		task.BytesDone = computeBytesDone(task.ChunkBitmap, blob.ChunkCount, chunkSize, blob.FileSize)
		task.State = model.TransferRunning
		task.LastError = ""
		task.UpdatedAt = time.Now().UnixMilli()
	}

	// Reclaim any already-verified chunks sitting on disk in CAS (e.g., after a prior
	// interrupted or reset transfer) before fetching anything over the network.
	if reclaimed := s.reclaimVerifiedCASChunks(blob, task, chunkSize); reclaimed > 0 {
		task.BytesDone = computeBytesDone(task.ChunkBitmap, blob.ChunkCount, chunkSize, blob.FileSize)
		task.UpdatedAt = time.Now().UnixMilli()
		log.Printf("syncproto: reclaimed %d verified local chunks for file=%q blob=%s (%d/%d bytes)",
			reclaimed, blob.FileName, shortHashForLog(blobHash), task.BytesDone, task.BytesTotal)
	}

	if err := s.store.UpsertTransferTask(*task); err != nil {
		return err
	}
	{
		tc := cloneTransferTask(*task)
		s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})
	}

	var lastPassErr error
	for pass := 0; pass < downloadMaxPasses; pass++ {
		missing := model.MissingChunks(task.ChunkBitmap, blob.ChunkCount)
		if len(missing) == 0 {
			lastPassErr = nil
			break
		}

		candidates := s.selectCandidatePeers(blob.Seeders)
		if len(candidates) == 0 {
			log.Printf("syncproto: download queued (no online peers) file=%q blob=%s size=%d", blob.FileName, shortHashForLog(blobHash), blob.FileSize)
			task.State = model.TransferQueued
			task.LastError = "waiting for online seeder peers"
			task.UpdatedAt = time.Now().UnixMilli()
			_ = s.store.UpsertTransferTask(*task)
			tc := cloneTransferTask(*task)
			s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})
			return errors.New("no online peers available for download")
		}

		log.Printf("syncproto: download pass %d/%d start file=%q blob=%s size=%d missing=%d/%d peers=%d",
			pass+1, downloadMaxPasses, blob.FileName, shortHashForLog(blobHash), blob.FileSize, len(missing), blob.ChunkCount, len(candidates))

		workers := s.opts.DownloadWorkers
		if workers > len(missing) {
			workers = len(missing)
		}

		jobs := make(chan int, len(missing))
		for _, idx := range missing {
			jobs <- idx
		}
		close(jobs)

		var (
			taskMu           sync.Mutex
			lastProgressEmit time.Time
			passSucceeded    int
			errMu            sync.Mutex
			firstErr         error
			wg               sync.WaitGroup
		)

		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					if dlCtx.Err() != nil {
						return
					}
					var expectedHash string
					if idx >= 0 && idx < len(blob.ChunkHashes) {
						expectedHash = blob.ChunkHashes[idx]
					}
					data, fetchErr := s.fetchChunkFromPeers(dlCtx, blobHash, idx, candidates)
					if fetchErr != nil {
						if dlCtx.Err() != nil {
							return
						}
						errMu.Lock()
						if firstErr == nil {
							firstErr = fetchErr
						}
						errMu.Unlock()
						continue
					}

					if err := s.limiter.Wait(dlCtx, len(data)); err != nil {
						return
					}

					if writeErr := s.cas.WriteChunk(blobHash, idx, expectedHash, data); writeErr != nil {
						errMu.Lock()
						if firstErr == nil {
							firstErr = writeErr
						}
						errMu.Unlock()
						continue
					}

					var (
						snap       model.TransferTask
						shouldEmit bool
					)
					taskMu.Lock()
					task.ChunkBitmap = model.SetChunk(task.ChunkBitmap, idx)
					task.BytesDone = computeBytesDone(task.ChunkBitmap, blob.ChunkCount, chunkSize, blob.FileSize)
					passSucceeded++
					now := time.Now()
					task.UpdatedAt = now.UnixMilli()
					_ = s.store.UpsertTransferTask(*task)
					if lastProgressEmit.IsZero() || now.Sub(lastProgressEmit) >= transferProgressEmitInterval || task.BytesDone >= task.BytesTotal {
						lastProgressEmit = now
						snap = cloneTransferTask(*task)
						shouldEmit = true
					}
					taskMu.Unlock()

					if shouldEmit {
						s.emit(model.AppEvent{
							Type:     model.EventTransferUpdated,
							Transfer: &snap,
						})
					}
				}
			}()
		}
		wg.Wait()

		// Handle pause/cancel/context termination before attempting another pass or assembly.
		switch at.getAction() {
		case stopPause:
			task.State = model.TransferPaused
			task.UpdatedAt = time.Now().UnixMilli()
			_ = s.store.UpsertTransferTask(*task)
			tc := cloneTransferTask(*task)
			s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})
			return ErrTransferPaused

		case stopCancel:
			task.State = model.TransferCancelled
			task.UpdatedAt = time.Now().UnixMilli()
			_ = s.store.UpsertTransferTask(*task)
			tc := cloneTransferTask(*task)
			s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})
			return ErrTransferCancelled
		}

		if dlCtx.Err() != nil {
			task.State = model.TransferPaused
			task.UpdatedAt = time.Now().UnixMilli()
			_ = s.store.UpsertTransferTask(*task)
			tc := cloneTransferTask(*task)
			s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})
			return dlCtx.Err()
		}

		remaining := model.MissingChunks(task.ChunkBitmap, blob.ChunkCount)
		if len(remaining) == 0 {
			lastPassErr = nil
			break
		}
		lastPassErr = firstErr
		if passSucceeded > 0 && pass+1 < downloadMaxPasses {
			log.Printf("syncproto: download pass %d/%d made progress (%d chunks), retrying %d remaining chunks for file=%q blob=%s",
				pass+1, downloadMaxPasses, passSucceeded, len(remaining), blob.FileName, shortHashForLog(blobHash))
			continue
		}
		break
	}

	if remaining := model.MissingChunks(task.ChunkBitmap, blob.ChunkCount); len(remaining) > 0 {
		if lastPassErr == nil {
			lastPassErr = errors.New("incomplete chunk download")
		}
		log.Printf("syncproto: download failed file=%q blob=%s done=%d/%d remaining_chunks=%d err=%v",
			blob.FileName, shortHashForLog(blobHash), task.BytesDone, task.BytesTotal, len(remaining), lastPassErr)
		task.State = model.TransferFailed
		task.LastError = lastPassErr.Error()
		task.UpdatedAt = time.Now().UnixMilli()
		_ = s.store.UpsertTransferTask(*task)
		tc := cloneTransferTask(*task)
		s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})
		return lastPassErr
	}

	// All chunks verified on disk; assemble into DownloadDir.
	downloadDir := s.effectiveDownloadDir()
	_ = os.MkdirAll(downloadDir, 0o755)
	localPath, err := s.cas.AssembleFile(*blob, downloadDir)
	if err != nil {
		log.Printf("syncproto: assemble failed file=%q blob=%s err=%v", blob.FileName, shortHashForLog(blobHash), err)
		task.State = model.TransferFailed
		task.LastError = err.Error()
		task.UpdatedAt = time.Now().UnixMilli()
		_ = s.store.UpsertTransferTask(*task)
		tc := cloneTransferTask(*task)
		s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})
		return fmt.Errorf("assemble file: %w", err)
	}

	log.Printf("syncproto: download complete file=%q blob=%s size=%d elapsed=%s path=%q",
		blob.FileName, shortHashForLog(blobHash), blob.FileSize, time.Since(startedAt).Round(time.Millisecond), localPath)
	return s.markBlobComplete(ctx, blob, localPath)
}

func (s *Service) reclaimVerifiedCASChunks(blob *model.FileBlob, task *model.TransferTask, chunkSize int) int {
	if blob == nil || task == nil || blob.ChunkCount <= 0 {
		return 0
	}
	missing := model.MissingChunks(task.ChunkBitmap, blob.ChunkCount)
	if len(missing) == 0 {
		return 0
	}
	reclaimed := 0
	for _, idx := range missing {
		data, err := s.cas.ReadChunk(blob.BlobHash, idx)
		if err != nil {
			continue
		}
		expectedLen := int64(chunkSize)
		if idx == blob.ChunkCount-1 {
			rem := blob.FileSize - int64(idx)*int64(chunkSize)
			if rem >= 0 {
				expectedLen = rem
			}
		}
		if int64(len(data)) != expectedLen {
			continue
		}
		if idx >= 0 && idx < len(blob.ChunkHashes) && blob.ChunkHashes[idx] != "" {
			if model.Blake3Hex(data) != blob.ChunkHashes[idx] {
				continue
			}
		}
		task.ChunkBitmap = model.SetChunk(task.ChunkBitmap, idx)
		reclaimed++
	}
	return reclaimed
}

func (s *Service) markBlobComplete(ctx context.Context, blob *model.FileBlob, localPath string) error {
	id := s.Identity()
	blob.LocalPath = localPath
	blob.Seeders = appendUniqueString(blob.Seeders, id.DeviceID)
	if err := s.store.UpsertFileBlob(*blob); err != nil {
		return err
	}
	_ = s.store.AddBlobSeeder(blob.BlobHash, id.DeviceID)

	bitmap := model.NewChunkBitmap(blob.ChunkCount)
	for i := 0; i < blob.ChunkCount; i++ {
		bitmap = model.SetChunk(bitmap, i)
	}
	task := model.TransferTask{
		BlobHash:    blob.BlobHash,
		Direction:   model.TransferDownload,
		State:       model.TransferDone,
		ChunkCount:  blob.ChunkCount,
		ChunkBitmap: bitmap,
		BytesDone:   blob.FileSize,
		BytesTotal:  blob.FileSize,
		UpdatedAt:   time.Now().UnixMilli(),
	}
	if err := s.store.UpsertTransferTask(task); err != nil {
		return err
	}
	tc := cloneTransferTask(task)
	s.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &tc})

	s.goBackground(func(bgCtx context.Context) {
		s.broadcastBlobHave(bgCtx, blob.BlobHash)
	})
	return nil
}

type sessionResettable interface {
	ResetSession()
}

func resetStreamSession(stream io.ReadWriteCloser) {
	if sr, ok := stream.(sessionResettable); ok {
		sr.ResetSession()
	}
}

func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func (s *Service) fetchChunkFromPeers(ctx context.Context, blobHash string, index int, candidates []string) ([]byte, error) {
	if len(candidates) == 0 {
		return nil, errors.New("no candidate peers")
	}
	start := index % len(candidates)
	var lastErr error

	for round := 0; round < chunkFetchMaxRounds; round++ {
		if round > 0 {
			backoff := time.Duration(round) * 300 * time.Millisecond
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}

		for attempt := 0; attempt < len(candidates); attempt++ {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			peerID := candidates[(start+attempt)%len(candidates)]

			reqCtx, cancel := context.WithTimeout(ctx, chunkHeaderTimeout+chunkIOTimeout)
			stream, err := s.tr.OpenStream(reqCtx, peerID, model.StreamKindChunkData)
			if err != nil {
				cancel()
				lastErr = err
				log.Printf("syncproto: chunk open failed blob=%s idx=%d round=%d/%d peer=%s err=%v",
					shortHashForLog(blobHash), index, round+1, chunkFetchMaxRounds, shortHashForLog(peerID), err)
				continue
			}
			stop := context.AfterFunc(reqCtx, func() { _ = stream.Close() })

			err = WriteFrame(stream, ChunkRequest{
				BlobHash: blobHash,
				Index:    index,
			})
			if err != nil {
				timedOut := reqCtx.Err() != nil && ctx.Err() == nil
				stop()
				_ = stream.Close()
				cancel()
				if ctx.Err() == nil {
					resetStreamSession(stream)
				}
				if timedOut {
					err = fmt.Errorf("chunk request timed out: %w", reqCtx.Err())
				}
				lastErr = err
				log.Printf("syncproto: chunk request write failed blob=%s idx=%d round=%d/%d peer=%s err=%v",
					shortHashForLog(blobHash), index, round+1, chunkFetchMaxRounds, shortHashForLog(peerID), err)
				continue
			}

			var resp ChunkResponse
			err = ReadFrameWithTimeouts(stream, &resp, chunkHeaderTimeout, chunkIOTimeout)
			timedOut := (reqCtx.Err() != nil && ctx.Err() == nil) || isTimeoutError(err)
			stop()
			_ = stream.Close()
			cancel()

			if err != nil {
				if ctx.Err() == nil && (timedOut || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
					resetStreamSession(stream)
				}
				if timedOut && !isTimeoutError(err) {
					err = fmt.Errorf("chunk response timed out: %w", reqCtx.Err())
				}
				lastErr = err
				log.Printf("syncproto: chunk read failed blob=%s idx=%d round=%d/%d peer=%s err=%v",
					shortHashForLog(blobHash), index, round+1, chunkFetchMaxRounds, shortHashForLog(peerID), err)
				continue
			}
			if resp.Error != "" {
				lastErr = errors.New(resp.Error)
				log.Printf("syncproto: chunk remote error blob=%s idx=%d round=%d/%d peer=%s err=%s",
					shortHashForLog(blobHash), index, round+1, chunkFetchMaxRounds, shortHashForLog(peerID), resp.Error)
				continue
			}
			if resp.BlobHash != blobHash || resp.Index != index {
				lastErr = errors.New("mismatched chunk response metadata")
				continue
			}
			return resp.Data, nil
		}
	}

	if lastErr == nil {
		lastErr = errors.New("failed to fetch chunk from all peers")
	}
	return nil, lastErr
}

func (s *Service) resumePendingTransfers(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	tasks, err := s.store.ListTransferTasks()
	if err != nil {
		return
	}
	for _, t := range tasks {
		if t.State != model.TransferQueued && t.State != model.TransferRunning {
			continue
		}
		s.transfersMu.Lock()
		_, running := s.activeTransfers[t.BlobHash]
		s.transfersMu.Unlock()
		if running {
			continue
		}
		if len(s.onlinePeerIDs("")) == 0 {
			return
		}
		hash := t.BlobHash
		s.goBackground(func(bgCtx context.Context) {
			_ = s.DownloadFile(bgCtx, hash)
		})
	}
}

func (s *Service) pauseAllActiveTransfers() {
	s.transfersMu.Lock()
	active := make([]*activeTransfer, 0, len(s.activeTransfers))
	for _, at := range s.activeTransfers {
		at.setAction(stopPause)
		at.cancel()
		active = append(active, at)
	}
	s.transfersMu.Unlock()

	for _, at := range active {
		<-at.done
	}
}

func (s *Service) isPeerAllowed(peerDeviceID string) bool {
	if peerDeviceID == "" {
		return false
	}
	id := s.Identity()
	if peerDeviceID == id.DeviceID {
		return false
	}
	dev, err := s.store.GetDevice(peerDeviceID)
	if err != nil || dev == nil || dev.Revoked {
		return false
	}
	return true
}

func (s *Service) onlinePeerIDs(excludePeerID string) []string {
	id := s.Identity()
	devices, err := s.store.ListDevices(false)
	if err != nil {
		return nil
	}
	allowed := make(map[string]struct{}, len(devices))
	for _, d := range devices {
		if !d.Revoked && d.DeviceID != id.DeviceID && d.DeviceID != excludePeerID {
			allowed[d.DeviceID] = struct{}{}
		}
	}

	connected := make(map[string]struct{})
	s.peerMu.RLock()
	for pid, ok := range s.connectedPeers {
		if ok {
			if _, isAllowed := allowed[pid]; isAllowed {
				connected[pid] = struct{}{}
			}
		}
	}
	s.peerMu.RUnlock()

	for _, st := range s.tr.PeerStatuses() {
		if st.Connected {
			if _, isAllowed := allowed[st.DeviceID]; isAllowed {
				connected[st.DeviceID] = struct{}{}
			}
		}
	}

	out := make([]string, 0, len(connected))
	for pid := range connected {
		out = append(out, pid)
	}
	sort.Strings(out)
	return out
}

func (s *Service) selectCandidatePeers(seeders []string) []string {
	online := s.onlinePeerIDs("")
	if len(online) == 0 {
		return nil
	}
	onlineSet := make(map[string]struct{}, len(online))
	for _, pid := range online {
		onlineSet[pid] = struct{}{}
	}

	preferred := make([]string, 0, len(seeders))
	seen := make(map[string]struct{}, len(online))
	for _, sid := range seeders {
		if _, ok := onlineSet[sid]; ok {
			if _, dup := seen[sid]; !dup {
				seen[sid] = struct{}{}
				preferred = append(preferred, sid)
			}
		}
	}
	// Append remaining online peers as fallback.
	for _, pid := range online {
		if _, dup := seen[pid]; !dup {
			preferred = append(preferred, pid)
		}
	}
	return preferred
}

func computeBytesDone(bitmap []byte, chunkCount, chunkSize int, fileSize int64) int64 {
	if chunkCount <= 0 || fileSize <= 0 {
		return 0
	}
	var done int64
	for i := 0; i < chunkCount; i++ {
		if !model.HasChunk(bitmap, i) {
			continue
		}
		if i < chunkCount-1 {
			done += int64(chunkSize)
		} else {
			rem := fileSize - int64(chunkCount-1)*int64(chunkSize)
			if rem > 0 {
				done += rem
			}
		}
	}
	if done > fileSize {
		done = fileSize
	}
	return done
}

func cloneFileBlob(b *model.FileBlob) *model.FileBlob {
	if b == nil {
		return nil
	}
	cp := *b
	if len(b.ChunkHashes) > 0 {
		cp.ChunkHashes = append([]string(nil), b.ChunkHashes...)
	}
	cp.ThumbnailWebP = cloneBytes(b.ThumbnailWebP)
	if len(b.Seeders) > 0 {
		cp.Seeders = append([]string(nil), b.Seeders...)
	}
	return &cp
}

func cloneMessage(m model.Message) model.Message {
	cp := m
	cp.File = cloneFileBlob(m.File)
	return cp
}

func cloneTransferTask(t model.TransferTask) model.TransferTask {
	cp := t
	cp.ChunkBitmap = cloneBytes(t.ChunkBitmap)
	return cp
}

// rateLimiter is a lightweight stdlib token-bucket limiter for download throttling.
type rateLimiter struct {
	mu           sync.Mutex
	bytesPerSec  int64
	tokens       float64
	lastRefillAt time.Time
}

func newRateLimiter(bytesPerSec int64) *rateLimiter {
	return &rateLimiter{
		bytesPerSec:  bytesPerSec,
		lastRefillAt: time.Now(),
	}
}

func (r *rateLimiter) SetLimit(bytesPerSec int64) {
	r.mu.Lock()
	r.bytesPerSec = bytesPerSec
	if bytesPerSec > 0 {
		r.tokens = float64(bytesPerSec)
	}
	r.lastRefillAt = time.Now()
	r.mu.Unlock()
}

func (r *rateLimiter) Wait(ctx context.Context, n int) error {
	if n <= 0 {
		return nil
	}
	for {
		r.mu.Lock()
		limit := r.bytesPerSec
		if limit <= 0 {
			r.mu.Unlock()
			return nil
		}
		now := time.Now()
		elapsed := now.Sub(r.lastRefillAt).Seconds()
		r.lastRefillAt = now

		burst := float64(limit)
		if float64(n) > burst {
			burst = float64(n)
		}
		r.tokens += elapsed * float64(limit)
		if r.tokens > burst {
			r.tokens = burst
		}
		if r.tokens >= float64(n) {
			r.tokens -= float64(n)
			r.mu.Unlock()
			return nil
		}
		deficit := float64(n) - r.tokens
		waitDur := time.Duration((deficit / float64(limit)) * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		r.mu.Unlock()

		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
