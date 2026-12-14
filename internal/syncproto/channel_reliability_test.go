package syncproto_test

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"tailchat/internal/model"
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
