package syncproto_test

import (
	"context"
	"crypto/ed25519"
	"path/filepath"
	"testing"
	"time"

	"tailchat/internal/model"
	"tailchat/internal/store"
	"tailchat/internal/syncproto"
)

// Reproduces clock-skew silent failure: when an existing channel event has a
// CreatedAt ahead of the local clock, subsequent AddChannelMember and
// RemoveChannelMember must still take effect rather than sorting before it.
func TestChannelMemberMutationSurvivesFutureEventTimestamp(t *testing.T) {
	ctx := context.Background()
	net := newMemNetwork()
	a := newRealStoreTestNode(t, net, "Mac", 10*1024*1024)
	b := newRealStoreTestNode(t, net, "iPhone", 10*1024*1024)

	code, _, err := a.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("CreatePairingCode: %v", err)
	}
	if err := b.svc.JoinWithPairingCode(ctx, code); err != nil {
		t.Fatalf("JoinWithPairingCode: %v", err)
	}
	idA := a.svc.Identity().DeviceID
	idB := b.svc.Identity().DeviceID
	waitUntil(t, 3*time.Second, "A and B connected", func() bool {
		return isPeerConnected(a.svc, idB) && isPeerConnected(b.svc, idA)
	})

	// Simulate a channel created by a peer whose clock is 2 minutes ahead.
	id := a.svc.Identity()
	chID := model.NewULID()
	futureTS := time.Now().Add(2 * time.Minute).UnixMilli()
	createEv := model.ChannelEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		ChannelID:      chID,
		Kind:           model.ChannelEventCreate,
		Name:           "FutureClock",
		Members:        []string{idA},
		IssuerDeviceID: idA,
		CreatedAt:      futureTS,
	}
	if err := model.SignChannelEvent(&createEv, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		t.Fatalf("SignChannelEvent: %v", err)
	}
	if _, err := a.store.SaveChannelEvent(createEv); err != nil {
		t.Fatalf("SaveChannelEvent: %v", err)
	}
	if err := a.store.UpsertChannel(model.Channel{
		ChannelID: chID,
		Name:      "FutureClock",
		Members:   []string{idA},
		CreatedAt: futureTS,
		UpdatedAt: futureTS,
	}); err != nil {
		t.Fatalf("UpsertChannel: %v", err)
	}

	if err := a.svc.AddChannelMember(ctx, chID, idB); err != nil {
		t.Fatalf("AddChannelMember: %v", err)
	}
	ch, err := a.svc.GetChannel(chID)
	if err != nil || ch == nil {
		t.Fatalf("GetChannel after add: ch=%+v err=%v", ch, err)
	}
	if !ch.HasMember(idB) {
		t.Fatalf("expected %s to be added despite future create timestamp; members=%v", idB, ch.Members)
	}

	if err := a.svc.RemoveChannelMember(ctx, chID, idB); err != nil {
		t.Fatalf("RemoveChannelMember: %v", err)
	}
	ch, err = a.svc.GetChannel(chID)
	if err != nil || ch == nil {
		t.Fatalf("GetChannel after remove: ch=%+v err=%v", ch, err)
	}
	if ch.HasMember(idB) {
		t.Fatalf("expected %s to be removed despite future timestamp; members=%v", idB, ch.Members)
	}
}

// Reproduces the exact zombie-channel bug seen on iOS: an orphaned channel row
// whose create event does not belong to the current group must be purged when
// recomputing channels (e.g. after switching groups or restarting).
func TestRecomputeChannelsPurgesOrphanedForeignGroupChannels(t *testing.T) {
	ctx := context.Background()
	net := newMemNetwork()
	a := newRealStoreTestNode(t, net, "Mac", 10*1024*1024)
	idA := a.svc.Identity().DeviceID

	// Seed a custom channel belonging to a foreign group directly in store.
	if err := a.store.UpsertChannel(model.Channel{
		ChannelID: "ch-zombie-001",
		Name:      "Zombie",
		Members:   []string{idA},
		CreatedAt: time.Now().UnixMilli(),
		UpdatedAt: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("UpsertChannel: %v", err)
	}
	// Trigger recompute via a legitimate channel mutation on the real group.
	if _, err := a.svc.CreateChannel(ctx, "RealChannel", []string{idA}); err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	ch, err := a.svc.GetChannel("ch-zombie-001")
	if err != nil {
		t.Fatalf("GetChannel: %v", err)
	}
	if ch != nil {
		t.Fatalf("expected orphaned foreign-group channel to be purged, still got %+v", ch)
	}
}

// Re-pairing a revoked device must propagate un-revocation to third peers and survive
// future-skewed revoke timestamps, while an older out-of-order add event must never
// undo a newer revoke.
func TestMemberRePairPropagatesToThirdPeerAndRespectsEventOrder(t *testing.T) {
	ctx := context.Background()
	net := newMemNetwork()
	a := newRealStoreTestNode(t, net, "Mac", 10*1024*1024)
	b := newRealStoreTestNode(t, net, "iPhone", 10*1024*1024)
	c := newRealStoreTestNode(t, net, "iPad", 10*1024*1024)

	codeAB, _, err := a.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("a.CreatePairingCode(B): %v", err)
	}
	if err := b.svc.JoinWithPairingCode(ctx, codeAB); err != nil {
		t.Fatalf("b.JoinWithPairingCode: %v", err)
	}
	codeAC, _, err := a.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("a.CreatePairingCode(C): %v", err)
	}
	if err := c.svc.JoinWithPairingCode(ctx, codeAC); err != nil {
		t.Fatalf("c.JoinWithPairingCode: %v", err)
	}

	idB := b.svc.Identity().DeviceID
	idC := c.svc.Identity().DeviceID
	waitUntil(t, 3*time.Second, "A, B, C all active", func() bool {
		return hasActiveDevice(a.svc, idB) && hasActiveDevice(a.svc, idC) &&
			hasActiveDevice(c.svc, idB) && isPeerConnected(a.svc, idC)
	})

	// 1. A revokes B; C learns B is revoked.
	if err := a.svc.RevokeDevice(ctx, idB); err != nil {
		t.Fatalf("a.RevokeDevice(B): %v", err)
	}
	waitUntil(t, 3*time.Second, "C marks B revoked", func() bool {
		dev, _ := c.store.GetDevice(idB)
		return dev != nil && dev.Revoked
	})

	// 2. Partition C offline, inject a future-skewed revoke on A, then re-pair B with A.
	c.tr.SetOffline(true)
	id := a.svc.Identity()
	futureRevoke := model.MemberEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		Kind:           model.MemberEventRevoke,
		TargetDeviceID: idB,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      time.Now().Add(2 * time.Minute).UnixMilli(),
	}
	if err := model.SignMemberEvent(&futureRevoke, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		t.Fatalf("SignMemberEvent(futureRevoke): %v", err)
	}
	if _, err := a.store.SaveMemberEvent(futureRevoke); err != nil {
		t.Fatalf("SaveMemberEvent(futureRevoke): %v", err)
	}

	codeRePair, _, err := a.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("a.CreatePairingCode(re-pair): %v", err)
	}
	if err := b.svc.JoinWithPairingCode(ctx, codeRePair); err != nil {
		t.Fatalf("b re-pair: %v", err)
	}
	if !hasActiveDevice(a.svc, idB) {
		t.Fatalf("expected A to un-revoke B even after future-skewed revoke timestamp")
	}

	// 3. Bring C back online -> C receives A's newer add(B) and un-revokes B too!
	c.tr.SetOffline(false)
	waitUntil(t, 5*time.Second, "C un-revokes B after syncing with A", func() bool {
		return hasActiveDevice(c.svc, idB)
	})

	// 4. Now revoke B again, then feed an older stale add(B) event from C's past -> B must stay revoked.
	if err := a.svc.RevokeDevice(ctx, idB); err != nil {
		t.Fatalf("second a.RevokeDevice(B): %v", err)
	}
	waitUntil(t, 3*time.Second, "C revokes B again", func() bool {
		dev, _ := c.store.GetDevice(idB)
		return dev != nil && dev.Revoked
	})
	bDev, _ := a.store.GetDevice(idB)
	staleAdd := model.MemberEvent{
		EventID:        model.NewULID(),
		GroupID:        id.GroupID,
		Kind:           model.MemberEventAdd,
		TargetDeviceID: idB,
		DeviceName:     "iPhone-Stale",
		Platform:       bDev.Platform,
		SignPublicKey:  bDev.SignPublicKey,
		Epoch:          1,
		IssuerDeviceID: id.DeviceID,
		CreatedAt:      1000, // strictly older than the revoke
	}
	if err := model.SignMemberEvent(&staleAdd, ed25519.PrivateKey(id.GroupPrivateKey)); err != nil {
		t.Fatalf("SignMemberEvent(staleAdd): %v", err)
	}
	// Persist on C and force sync to A -> A receives staleAdd out-of-order, B must remain revoked.
	if _, err := c.store.SaveMemberEvent(staleAdd); err != nil {
		t.Fatalf("c.store.SaveMemberEvent(staleAdd): %v", err)
	}
	// Trigger sync by sending a benign text on C.
	if _, err := c.svc.SendText(ctx, "sync after staleAdd"); err != nil {
		t.Fatalf("c.SendText: %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	if hasActiveDevice(a.svc, idB) {
		t.Fatalf("stale older MemberEventAdd must NOT un-revoke B")
	}
}

// Plan A (member-only channels): a group device that is NOT a member of a custom
// channel must not see it in ListChannels(), must not be able to self-join or mutate
// it, and can only enter when an existing member adds it (or invites via that
// channel's QR code).
func TestNonMemberCannotSeeOrMutateCustomChannel(t *testing.T) {
	ctx := context.Background()
	net := newMemNetwork()
	a := newRealStoreTestNode(t, net, "Mac", 10*1024*1024)
	b := newRealStoreTestNode(t, net, "iPhone", 10*1024*1024)
	c := newRealStoreTestNode(t, net, "TV", 10*1024*1024)

	codeAB, _, err := a.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("a.CreatePairingCode(B): %v", err)
	}
	if err := b.svc.JoinWithPairingCode(ctx, codeAB); err != nil {
		t.Fatalf("b.JoinWithPairingCode: %v", err)
	}
	codeAC, _, err := a.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("a.CreatePairingCode(C): %v", err)
	}
	if err := c.svc.JoinWithPairingCode(ctx, codeAC); err != nil {
		t.Fatalf("c.JoinWithPairingCode: %v", err)
	}

	idA := a.svc.Identity().DeviceID
	idB := b.svc.Identity().DeviceID
	idC := c.svc.Identity().DeviceID
	waitUntil(t, 3*time.Second, "A, B, C connected", func() bool {
		return isPeerConnected(a.svc, idB) && isPeerConnected(a.svc, idC)
	})

	// A creates #Secret with only [A, B]; C is NOT a member.
	secretCh, err := a.svc.CreateChannel(ctx, "Secret", []string{idA, idB})
	if err != nil {
		t.Fatalf("CreateChannel(Secret): %v", err)
	}
	// Wait for channel metadata to replicate to C's underlying store.
	waitUntil(t, 3*time.Second, "C store receives #Secret channel event", func() bool {
		ch, _ := c.svc.GetChannel(secretCh.ChannelID)
		return ch != nil && !ch.HasMember(idC)
	})

	// 1. C's ListChannels() must NOT expose #Secret.
	cChs, err := c.svc.ListChannels()
	if err != nil {
		t.Fatalf("c.ListChannels: %v", err)
	}
	for _, ch := range cChs {
		if ch.ChannelID == secretCh.ChannelID {
			t.Fatalf("non-member C must not see #Secret in ListChannels(); got %+v", cChs)
		}
	}

	// 2. Non-member C cannot self-join, add/remove others, rename, delete, or issue channel QR.
	if err := c.svc.AddChannelMember(ctx, secretCh.ChannelID, idC); err == nil {
		t.Fatal("expected non-member C self-join AddChannelMember to fail")
	}
	if err := c.svc.RemoveChannelMember(ctx, secretCh.ChannelID, idB); err == nil {
		t.Fatal("expected non-member C RemoveChannelMember to fail")
	}
	if err := c.svc.RenameChannel(ctx, secretCh.ChannelID, "Hacked"); err == nil {
		t.Fatal("expected non-member C RenameChannel to fail")
	}
	if err := c.svc.DeleteChannel(ctx, secretCh.ChannelID); err == nil {
		t.Fatal("expected non-member C DeleteChannel to fail")
	}
	if _, _, err := c.svc.CreateChannelPairingCode(ctx, secretCh.ChannelID, 60); err == nil {
		t.Fatal("expected non-member C CreateChannelPairingCode to fail")
	}

	// 3. Existing member A adds C -> C now sees #Secret in ListChannels().
	if err := a.svc.AddChannelMember(ctx, secretCh.ChannelID, idC); err != nil {
		t.Fatalf("member A AddChannelMember(C): %v", err)
	}
	waitUntil(t, 3*time.Second, "C sees #Secret in ListChannels after A adds C", func() bool {
		chs, _ := c.svc.ListChannels()
		for _, ch := range chs {
			if ch.ChannelID == secretCh.ChannelID {
				return true
			}
		}
		return false
	})

	// 4. Same-group channel QR invite: A (member of #VIP) shows channel QR; non-member C scans it ->
	//    listener A adds C to #VIP (no non-member self-join needed) and C immediately sees #VIP.
	vipCh, err := a.svc.CreateChannel(ctx, "VIP", []string{idA})
	if err != nil {
		t.Fatalf("CreateChannel(VIP): %v", err)
	}
	vipCode, _, err := a.svc.CreateChannelPairingCode(ctx, vipCh.ChannelID, 120)
	if err != nil {
		t.Fatalf("a.CreateChannelPairingCode(VIP): %v", err)
	}
	if err := c.svc.JoinWithPairingCode(ctx, vipCode); err != nil {
		t.Fatalf("c.JoinWithPairingCode(vipCode): %v", err)
	}
	waitUntil(t, 3*time.Second, "C sees #VIP in ListChannels after scanning A's VIP QR", func() bool {
		chs, _ := c.svc.ListChannels()
		for _, ch := range chs {
			if ch.ChannelID == vipCh.ChannelID {
				return true
			}
		}
		return false
	})
}

// Repro for zombie foreign-group device (e.g., Huawei TV left over from pre-v1.14.0
// group switch): on startup, any non-self device in the devices table that has NO
// member_events in the current group must be purged and excluded from channels,
// while legitimate current-group peers remain intact.
func TestStartupPurgesOrphanForeignGroupDevicesAndReconcilesChannels(t *testing.T) {
	ctx := context.Background()
	net := newMemNetwork()
	a := newRealStoreTestNode(t, net, "iPhone", 10*1024*1024)
	b := newRealStoreTestNode(t, net, "Mac", 10*1024*1024)

	code, _, err := a.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("CreatePairingCode: %v", err)
	}
	if err := b.svc.JoinWithPairingCode(ctx, code); err != nil {
		t.Fatalf("JoinWithPairingCode: %v", err)
	}
	idA := a.svc.Identity().DeviceID
	idB := b.svc.Identity().DeviceID
	mobileCh, err := a.svc.CreateChannel(ctx, "移动端", []string{idA, idB})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	// Inject a pre-v1.14.0 orphan foreign-group device (e.g. Huawei TV) directly into A's DB,
	// plus a channel member_add event referencing it, with NO member_event in A's current group.
	orphanTVID := "nodekey:61654b911b32a2fe000000000000000000000000000000000000000000000000"
	if err := a.store.UpsertDevice(model.Device{
		DeviceID: orphanTVID,
		Name:     "华为Vision智慧屏 5",
		Platform: "android",
		Revoked:  false,
		AddedAt:  time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("seed orphan TV device: %v", err)
	}
	if err := a.svc.AddChannelMember(ctx, mobileCh.ChannelID, orphanTVID); err != nil {
		t.Fatalf("seed orphan TV in #移动端: %v", err)
	}
	// Verify orphan TV is currently polluting A's device list and #移动端 before restart.
	if !hasActiveDevice(a.svc, orphanTVID) {
		t.Fatalf("precondition: expected orphan TV present before restart")
	}

	// Close and restart A's Service against the SAME SQLite store (simulating app upgrade & relaunch).
	baseDir := filepath.Dir(a.dlDir)
	if err := a.svc.Close(ctx); err != nil {
		t.Fatalf("a.svc.Close: %v", err)
	}
	aStore2, err := store.Open(filepath.Join(baseDir, "tailchat.db"))
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	aCAS2, err := store.NewCAS(filepath.Join(baseDir, "cas"))
	if err != nil {
		_ = aStore2.Close()
		t.Fatalf("reopen cas: %v", err)
	}
	aTr2 := newMemTransport(net)
	aSvc2, err := syncproto.NewService(aStore2, aCAS2, aTr2, syncproto.Options{
		DownloadDir:       a.dlDir,
		Platform:          "ios",
		DefaultDeviceName: "iPhone",
	})
	if err != nil {
		t.Fatalf("NewService after restart: %v", err)
	}
	if err := aSvc2.Start(ctx); err != nil {
		t.Fatalf("aSvc2.Start: %v", err)
	}
	t.Cleanup(func() { _ = aSvc2.Close(context.Background()) })

	// 1. Orphan TV must be purged from devices (even includeRevoked=true).
	if dev, _ := aStore2.GetDevice(orphanTVID); dev != nil {
		t.Fatalf("expected orphan foreign-group TV purged on startup, still got %+v", dev)
	}
	// 2. Orphan TV must be gone from default and #移动端 channels.
	if defCh, _ := aSvc2.GetChannel(model.DefaultChannelID); defCh == nil || defCh.HasMember(orphanTVID) {
		t.Fatalf("orphan TV must not remain in default channel: %+v", defCh)
	}
	if mCh, _ := aSvc2.GetChannel(mobileCh.ChannelID); mCh == nil || mCh.HasMember(orphanTVID) {
		t.Fatalf("orphan TV must not remain in #移动端 channel: %+v", mCh)
	}
	// 3. Legitimate group peer B (Mac) must remain intact in devices and #移动端!
	if !hasActiveDevice(aSvc2, idB) {
		t.Fatalf("legitimate group peer Mac must remain active after restart")
	}
	if mCh, _ := aSvc2.GetChannel(mobileCh.ChannelID); mCh == nil || !mCh.HasMember(idB) {
		t.Fatalf("legitimate peer Mac must remain in #移动端 channel: %+v", mCh)
	}
}
