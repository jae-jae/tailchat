package syncproto_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"tailchat/internal/model"
)

// Story: PC A + Phone A form a group with custom channel #Mobile; then Phone A
// scans solo TV A's QR code from inside #Mobile. TV A must be reverse-invited
// into Phone A's group (and added to #Mobile) without pulling Phone A out.
func TestSmartPairingReverseInviteTVAndPC(t *testing.T) {
	ctx := context.Background()
	net := newMemNetwork()
	pcA := newRealStoreTestNode(t, net, "PC-A", 10*1024*1024)
	phoneA := newRealStoreTestNode(t, net, "Phone-A", 10*1024*1024)
	tvA := newRealStoreTestNode(t, net, "TV-A", 10*1024*1024)

	code1, _, err := pcA.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("pcA.CreatePairingCode: %v", err)
	}
	if err := phoneA.svc.JoinWithPairingCode(ctx, code1); err != nil {
		t.Fatalf("phoneA.JoinWithPairingCode: %v", err)
	}
	idPCA := pcA.svc.Identity().DeviceID
	idPhoneA := phoneA.svc.Identity().DeviceID
	idTVA := tvA.svc.Identity().DeviceID
	groupA := pcA.svc.Identity().GroupID

	waitUntil(t, 4*time.Second, "PC A and Phone A connected", func() bool {
		return isPeerConnected(pcA.svc, idPhoneA) && isPeerConnected(phoneA.svc, idPCA)
	})

	mobileCh, err := phoneA.svc.CreateChannel(ctx, "Mobile", []string{idPCA, idPhoneA})
	if err != nil {
		t.Fatalf("phoneA.CreateChannel(Mobile): %v", err)
	}
	waitUntil(t, 3*time.Second, "PC A learns Mobile channel", func() bool {
		ch, _ := pcA.svc.GetChannel(mobileCh.ChannelID)
		return ch != nil
	})

	// TV A is a fresh solo device showing its QR code.
	tvCode, tvTok, err := tvA.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("tvA.CreatePairingCode: %v", err)
	}
	if !tvTok.SupportReverse || tvTok.GroupSize != 1 || tvTok.HasCustomChannels {
		t.Fatalf("unexpected solo TV token metadata: %+v", tvTok)
	}

	// Phone A (already in 2-device group) scans TV A from inside #Mobile.
	if err := phoneA.svc.JoinWithPairingCodeWithOptions(ctx, tvCode, model.JoinPairingOptions{
		TargetChannelID: mobileCh.ChannelID,
	}); err != nil {
		t.Fatalf("phoneA reverse-invite TV A: %v", err)
	}

	// Phone A must stay in Group A; TV A must adopt Group A.
	if got := phoneA.svc.Identity().GroupID; got != groupA {
		t.Fatalf("Phone A was pulled out of group A! got=%s want=%s", got, groupA)
	}
	if got := tvA.svc.Identity().GroupID; got != groupA {
		t.Fatalf("TV A did not adopt group A! got=%s want=%s", got, groupA)
	}

	waitUntil(t, 5*time.Second, "TV A joins group A, sees PC A, and joins #Mobile", func() bool {
		devsTV, _ := tvA.svc.ListDevices(false)
		chTV, _ := tvA.svc.GetChannel(mobileCh.ChannelID)
		chPC, _ := pcA.svc.GetChannel(mobileCh.ChannelID)
		return len(devsTV) == 3 &&
			chTV != nil && chTV.HasMember(idTVA) && chTV.HasMember(idPCA) &&
			chPC != nil && chPC.HasMember(idTVA)
	})

	// Messages sent from PC A in #Mobile must sync to TV A.
	if _, err := pcA.svc.SendTextInChannel(ctx, mobileCh.ChannelID, "hello tv from pc"); err != nil {
		t.Fatalf("pcA.SendTextInChannel: %v", err)
	}
	waitUntil(t, 5*time.Second, "TV A receives PC A message in #Mobile", func() bool {
		msgs, _ := tvA.svc.ListChannelMessages(mobileCh.ChannelID, 20, "")
		for _, m := range msgs {
			if m.TextBody == "hello tv from pc" {
				return true
			}
		}
		return false
	})
}

// Re-scanning a device already in the same group is idempotent and adds it to
// TargetChannelID if invoked from a custom channel.
func TestSmartPairingSameGroupIdempotentAndAddsTargetChannel(t *testing.T) {
	ctx := context.Background()
	net := newMemNetwork()
	pcA := newRealStoreTestNode(t, net, "PC-A", 10*1024*1024)
	phoneA := newRealStoreTestNode(t, net, "Phone-A", 10*1024*1024)

	code1, _, err := pcA.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("pcA.CreatePairingCode: %v", err)
	}
	if err := phoneA.svc.JoinWithPairingCode(ctx, code1); err != nil {
		t.Fatalf("phoneA.JoinWithPairingCode: %v", err)
	}
	idPCA := pcA.svc.Identity().DeviceID
	idPhoneA := phoneA.svc.Identity().DeviceID
	groupA := pcA.svc.Identity().GroupID
	waitUntil(t, 3*time.Second, "connected", func() bool {
		return isPeerConnected(pcA.svc, idPhoneA) && isPeerConnected(phoneA.svc, idPCA)
	})

	workCh, err := phoneA.svc.CreateChannel(ctx, "Work", []string{idPhoneA})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	code2, _, err := pcA.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("pcA.CreatePairingCode #2: %v", err)
	}
	if err := phoneA.svc.JoinWithPairingCodeWithOptions(ctx, code2, model.JoinPairingOptions{
		TargetChannelID: workCh.ChannelID,
	}); err != nil {
		t.Fatalf("same-group scan: %v", err)
	}

	if phoneA.svc.Identity().GroupID != groupA || pcA.svc.Identity().GroupID != groupA {
		t.Fatalf("group ID must not change on same-group scan")
	}
	ch, err := phoneA.svc.GetChannel(workCh.ChannelID)
	if err != nil || ch == nil || !ch.HasMember(idPCA) {
		t.Fatalf("expected PC A added to #Work on same-group scan, got ch=%+v err=%v", ch, err)
	}
}

// Two distinct established groups collide: first attempt returns a typed
// PairingGroupConflictError without consuming the pairing code; confirmed
// ForceSwitch switches groups and purges all old-group devices and channels.
func TestSmartPairingDualGroupConflictRequiresConfirmationAndCleansUp(t *testing.T) {
	ctx := context.Background()
	net := newMemNetwork()
	pcHome := newRealStoreTestNode(t, net, "Home-PC", 10*1024*1024)
	phone := newRealStoreTestNode(t, net, "Phone", 10*1024*1024)
	pcWork := newRealStoreTestNode(t, net, "Work-PC", 10*1024*1024)
	laptopWork := newRealStoreTestNode(t, net, "Work-Laptop", 10*1024*1024)

	// Group 1: Home-PC + Phone + #Home channel + message.
	c1, _, err := pcHome.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("pcHome.CreatePairingCode: %v", err)
	}
	if err := phone.svc.JoinWithPairingCode(ctx, c1); err != nil {
		t.Fatalf("phone join Home: %v", err)
	}
	idPhone := phone.svc.Identity().DeviceID
	idHomePC := pcHome.svc.Identity().DeviceID
	groupHome := pcHome.svc.Identity().GroupID
	homeCh, err := phone.svc.CreateChannel(ctx, "Home", []string{idHomePC, idPhone})
	if err != nil {
		t.Fatalf("CreateChannel(Home): %v", err)
	}
	if _, err := phone.svc.SendTextInChannel(ctx, homeCh.ChannelID, "home secret"); err != nil {
		t.Fatalf("SendTextInChannel(Home): %v", err)
	}

	// Group 2: Work-PC + Work-Laptop + #Office channel.
	c2, _, err := pcWork.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("pcWork.CreatePairingCode: %v", err)
	}
	if err := laptopWork.svc.JoinWithPairingCode(ctx, c2); err != nil {
		t.Fatalf("laptopWork join Work: %v", err)
	}
	idWorkPC := pcWork.svc.Identity().DeviceID
	idWorkLaptop := laptopWork.svc.Identity().DeviceID
	groupWork := pcWork.svc.Identity().GroupID
	officeCh, err := pcWork.svc.CreateChannel(ctx, "Office", []string{idWorkPC, idWorkLaptop})
	if err != nil {
		t.Fatalf("CreateChannel(Office): %v", err)
	}

	workCode, _, err := pcWork.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("pcWork.CreatePairingCode for phone: %v", err)
	}

	// 1. Without ForceSwitch: must return PairingGroupConflictError and NOT switch.
	err = phone.svc.JoinWithPairingCodeWithOptions(ctx, workCode, model.JoinPairingOptions{})
	var conflictErr *model.PairingGroupConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("expected *model.PairingGroupConflictError, got %T: %v", err, err)
	}
	if conflictErr.LocalDeviceCount != 2 || conflictErr.RemoteDeviceCount != 2 || conflictErr.RemoteHostName != "Work-PC" {
		t.Fatalf("unexpected conflict details: %+v", conflictErr)
	}
	if phone.svc.Identity().GroupID != groupHome {
		t.Fatalf("phone must stay in Home group on unconfirmed conflict")
	}

	// 2. With ForceSwitch: the SAME workCode still works, switches to Work group,
	//    and purges Home-PC and #Home (no zombie channels!).
	if err := phone.svc.JoinWithPairingCodeWithOptions(ctx, workCode, model.JoinPairingOptions{
		ForceSwitch: true,
	}); err != nil {
		t.Fatalf("confirmed ForceSwitch failed: %v", err)
	}
	if phone.svc.Identity().GroupID != groupWork {
		t.Fatalf("phone did not switch to Work group; got=%s want=%s", phone.svc.Identity().GroupID, groupWork)
	}
	if ch, _ := phone.svc.GetChannel(homeCh.ChannelID); ch != nil {
		t.Fatalf("old group #Home channel must be purged, still got %+v", ch)
	}
	if devs, _ := phone.svc.ListDevices(false); len(devs) != 3 {
		t.Fatalf("expected exactly 3 Work group devices (no Home-PC zombie), got %d: %+v", len(devs), devs)
	}
	for _, d := range func() []model.Device { ds, _ := phone.svc.ListDevices(false); return ds }() {
		if d.DeviceID == idHomePC {
			t.Fatalf("old group peer Home-PC must be purged")
		}
	}
	// Phone can immediately manage members in #Office after switching.
	if err := phone.svc.AddChannelMember(ctx, officeCh.ChannelID, idPhone); err != nil {
		t.Fatalf("AddChannelMember on #Office after switch: %v", err)
	}
	if ch, _ := phone.svc.GetChannel(officeCh.ChannelID); ch == nil || !ch.HasMember(idPhone) {
		t.Fatalf("expected phone added to #Office; got %+v", ch)
	}
}

// Established group scanning a legacy token (SupportReverse == false) must be
// blocked with PairingLegacyPeerError instead of hijacking the scanner out of its group.
func TestSmartPairingLegacyPeerBlockedWhenLocalIsEstablished(t *testing.T) {
	ctx := context.Background()
	net := newMemNetwork()
	pcA := newRealStoreTestNode(t, net, "PC-A", 10*1024*1024)
	phoneA := newRealStoreTestNode(t, net, "Phone-A", 10*1024*1024)
	oldTV := newRealStoreTestNode(t, net, "Old-TV", 10*1024*1024)

	c1, _, err := pcA.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("pcA.CreatePairingCode: %v", err)
	}
	if err := phoneA.svc.JoinWithPairingCode(ctx, c1); err != nil {
		t.Fatalf("phoneA join: %v", err)
	}
	groupA := pcA.svc.Identity().GroupID

	_, tok, err := oldTV.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("oldTV.CreatePairingCode: %v", err)
	}
	// Strip new v2 metadata fields to simulate an older TailChat version.
	tok.SupportReverse = false
	tok.GroupSize = 0
	tok.HasCustomChannels = false
	legacyCode, err := tok.Encode()
	if err != nil {
		t.Fatalf("Encode legacy token: %v", err)
	}

	err = phoneA.svc.JoinWithPairingCode(ctx, legacyCode)
	var legacyErr *model.PairingLegacyPeerError
	if !errors.As(err, &legacyErr) {
		t.Fatalf("expected *model.PairingLegacyPeerError, got %T: %v", err, err)
	}
	if phoneA.svc.Identity().GroupID != groupA {
		t.Fatalf("phoneA must stay in group A when blocked on legacy peer")
	}
}

// Q1 solo rule: a 1-device node that already created a custom channel is NOT
// considered solo; scanning a truly solo device reverse-invites it (preserving
// the custom channel), while scanning another 1-device node with its own custom
// channel triggers a conflict prompt.
func TestSmartPairingSoloCustomChannelGuard(t *testing.T) {
	ctx := context.Background()
	net := newMemNetwork()
	devX := newRealStoreTestNode(t, net, "Dev-X", 10*1024*1024)
	devY := newRealStoreTestNode(t, net, "Dev-Y", 10*1024*1024)
	devZ := newRealStoreTestNode(t, net, "Dev-Z", 10*1024*1024)

	notesCh, err := devX.svc.CreateChannel(ctx, "Notes", []string{devX.svc.Identity().DeviceID})
	if err != nil {
		t.Fatalf("devX.CreateChannel(Notes): %v", err)
	}
	if _, err := devZ.svc.CreateChannel(ctx, "Diary", []string{devZ.svc.Identity().DeviceID}); err != nil {
		t.Fatalf("devZ.CreateChannel(Diary): %v", err)
	}

	// X (1 device + #Notes) scans Z (1 device + #Diary) -> conflict!
	codeZ, _, err := devZ.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("devZ.CreatePairingCode: %v", err)
	}
	err = devX.svc.JoinWithPairingCode(ctx, codeZ)
	var conflictErr *model.PairingGroupConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("expected conflict when both 1-device nodes have custom channels, got %T: %v", err, err)
	}

	// X (1 device + #Notes) scans Y (truly solo) -> Y joins X's group, #Notes preserved!
	codeY, _, err := devY.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("devY.CreatePairingCode: %v", err)
	}
	if err := devX.svc.JoinWithPairingCode(ctx, codeY); err != nil {
		t.Fatalf("devX reverse-invite solo Y: %v", err)
	}
	if devY.svc.Identity().GroupID != devX.svc.Identity().GroupID {
		t.Fatalf("expected Y to adopt X's group")
	}
	if ch, _ := devX.svc.GetChannel(notesCh.ChannelID); ch == nil {
		t.Fatalf("expected X's #Notes channel preserved")
	}
}
