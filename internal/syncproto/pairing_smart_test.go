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
	// Under member-only channels, phone (not yet in #Office) cannot self-join #Office,
	// whereas an existing member (pcWork) can add phone to #Office cleanly.
	if err := phone.svc.AddChannelMember(ctx, officeCh.ChannelID, idPhone); err == nil {
		t.Fatalf("expected non-member self-join on #Office to be rejected")
	}
	if err := pcWork.svc.AddChannelMember(ctx, officeCh.ChannelID, idPhone); err != nil {
		t.Fatalf("pcWork.AddChannelMember on #Office after switch: %v", err)
	}
	waitUntil(t, 3*time.Second, "phone added to #Office by pcWork", func() bool {
		ch, _ := phone.svc.GetChannel(officeCh.ChannelID)
		return ch != nil && ch.HasMember(idPhone)
	})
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

// Repro for user bug: Mac revokes all other devices, then iPhone re-scans Mac's QR.
// Both online-revoked (iPhone knew it was revoked) and offline-revoked (iPhone still
// had Mac active in same group) paths must un-revoke iPhone on Mac, restore it to the
// default channel, and resume bidirectional messaging.
func TestRePairPreviouslyRevokedDevice(t *testing.T) {
	ctx := context.Background()

	t.Run("mac revokes iphone while connected, then iphone rescans mac", func(t *testing.T) {
		net := newMemNetwork()
		mac := newRealStoreTestNode(t, net, "Mac", 10*1024*1024)
		iphone := newRealStoreTestNode(t, net, "iPhone", 10*1024*1024)
		idMac := mac.svc.Identity().DeviceID
		idIPhone := iphone.svc.Identity().DeviceID

		code1, _, err := mac.svc.CreatePairingCode(ctx, 120)
		if err != nil {
			t.Fatalf("mac.CreatePairingCode: %v", err)
		}
		if err := iphone.svc.JoinWithPairingCode(ctx, code1); err != nil {
			t.Fatalf("initial pair: %v", err)
		}

		// Mac revokes iPhone (now Mac has 0 active peers).
		if err := mac.svc.RevokeDevice(ctx, idIPhone); err != nil {
			t.Fatalf("mac.RevokeDevice(iPhone): %v", err)
		}
		if hasActiveDevice(mac.svc, idIPhone) {
			t.Fatalf("iPhone should be revoked on Mac immediately")
		}

		// Mac creates a new QR code and iPhone re-scans it.
		code2, _, err := mac.svc.CreatePairingCode(ctx, 120)
		if err != nil {
			t.Fatalf("mac.CreatePairingCode (re-pair): %v", err)
		}
		if err := iphone.svc.JoinWithPairingCode(ctx, code2); err != nil {
			t.Fatalf("iPhone re-pair JoinWithPairingCode: %v", err)
		}

		// Mac must see iPhone as active (Revoked == false) and in default channel.
		if !hasActiveDevice(mac.svc, idIPhone) {
			devs, _ := mac.svc.ListDevices(true)
			t.Fatalf("Mac still hides re-paired iPhone! all devices=%+v", devs)
		}
		if !hasActiveDevice(iphone.svc, idMac) {
			devs, _ := iphone.svc.ListDevices(true)
			t.Fatalf("iPhone does not see Mac after re-pair! all devices=%+v", devs)
		}
		if defMac, _ := mac.svc.GetChannel(model.DefaultChannelID); defMac == nil || !defMac.HasMember(idIPhone) {
			t.Fatalf("expected iPhone restored to Mac's default channel; got %+v", defMac)
		}
		if defIP, _ := iphone.svc.GetChannel(model.DefaultChannelID); defIP == nil || !defIP.HasMember(idIPhone) {
			t.Fatalf("expected iPhone restored to its own default channel; got %+v", defIP)
		}

		// Bidirectional messaging must work again after re-pair.
		msg, err := iphone.svc.SendText(ctx, "back after re-pair")
		if err != nil {
			t.Fatalf("iphone.SendText: %v", err)
		}
		waitUntil(t, 3*time.Second, "Mac receives message from re-paired iPhone", func() bool {
			got, _ := mac.store.GetMessage(msg.MsgID)
			return got != nil && got.TextBody == "back after re-pair"
		})
	})

	t.Run("mac revokes iphone while offline (sameGroup), then iphone rescans mac", func(t *testing.T) {
		net := newMemNetwork()
		mac := newRealStoreTestNode(t, net, "Mac", 10*1024*1024)
		iphone := newRealStoreTestNode(t, net, "iPhone", 10*1024*1024)
		idMac := mac.svc.Identity().DeviceID
		idIPhone := iphone.svc.Identity().DeviceID

		code1, _, err := mac.svc.CreatePairingCode(ctx, 120)
		if err != nil {
			t.Fatalf("mac.CreatePairingCode: %v", err)
		}
		if err := iphone.svc.JoinWithPairingCode(ctx, code1); err != nil {
			t.Fatalf("initial pair: %v", err)
		}
		// Keep Mac as an established group with a custom channel, just like the user's Mac.
		if _, err := mac.svc.CreateChannel(ctx, "Mobile", []string{idMac}); err != nil {
			t.Fatalf("mac.CreateChannel: %v", err)
		}

		// Partition iPhone offline, then Mac revokes iPhone so iPhone misses the revoke event.
		iphone.tr.SetOffline(true)
		if err := mac.svc.RevokeDevice(ctx, idIPhone); err != nil {
			t.Fatalf("mac.RevokeDevice(iPhone): %v", err)
		}
		// Bring iPhone back online; iPhone still believes it is in Mac's group with Mac active.
		iphone.tr.SetOffline(false)

		code2, _, err := mac.svc.CreatePairingCode(ctx, 120)
		if err != nil {
			t.Fatalf("mac.CreatePairingCode (re-pair): %v", err)
		}
		if err := iphone.svc.JoinWithPairingCode(ctx, code2); err != nil {
			t.Fatalf("iPhone re-pair JoinWithPairingCode: %v", err)
		}

		if !hasActiveDevice(mac.svc, idIPhone) {
			devs, _ := mac.svc.ListDevices(true)
			t.Fatalf("Mac still has iPhone revoked after same-group re-pair! devices=%+v", devs)
		}
		if !hasActiveDevice(iphone.svc, idMac) {
			devs, _ := iphone.svc.ListDevices(true)
			t.Fatalf("iPhone does not see Mac after same-group re-pair! devices=%+v", devs)
		}
		msg, err := mac.svc.SendText(ctx, "hello re-paired iphone")
		if err != nil {
			t.Fatalf("mac.SendText: %v", err)
		}
		waitUntil(t, 3*time.Second, "iPhone receives message from Mac after re-pair", func() bool {
			got, _ := iphone.store.GetMessage(msg.MsgID)
			return got != nil && got.TextBody == "hello re-paired iphone"
		})
	})

	t.Run("iphone revokes mac while offline, then iphone rescans mac", func(t *testing.T) {
		net := newMemNetwork()
		mac := newRealStoreTestNode(t, net, "Mac", 10*1024*1024)
		iphone := newRealStoreTestNode(t, net, "iPhone", 10*1024*1024)
		idMac := mac.svc.Identity().DeviceID
		idIPhone := iphone.svc.Identity().DeviceID

		code1, _, err := mac.svc.CreatePairingCode(ctx, 120)
		if err != nil {
			t.Fatalf("mac.CreatePairingCode: %v", err)
		}
		if err := iphone.svc.JoinWithPairingCode(ctx, code1); err != nil {
			t.Fatalf("initial pair: %v", err)
		}

		// Partition Mac offline; iPhone revokes Mac locally.
		mac.tr.SetOffline(true)
		if err := iphone.svc.RevokeDevice(ctx, idMac); err != nil {
			t.Fatalf("iphone.RevokeDevice(Mac): %v", err)
		}
		mac.tr.SetOffline(false)

		// Now iPhone scans Mac's QR code -> must un-revoke Mac on iPhone and restore connectivity.
		code2, _, err := mac.svc.CreatePairingCode(ctx, 120)
		if err != nil {
			t.Fatalf("mac.CreatePairingCode: %v", err)
		}
		if err := iphone.svc.JoinWithPairingCode(ctx, code2); err != nil {
			t.Fatalf("iphone.JoinWithPairingCode: %v", err)
		}

		if !hasActiveDevice(iphone.svc, idMac) {
			devs, _ := iphone.svc.ListDevices(true)
			t.Fatalf("iPhone still has Mac revoked after re-pair! devices=%+v", devs)
		}
		if !hasActiveDevice(mac.svc, idIPhone) {
			devs, _ := mac.svc.ListDevices(true)
			t.Fatalf("Mac does not see iPhone after re-pair! devices=%+v", devs)
		}
		msg, err := iphone.svc.SendText(ctx, "re-paired after local revoke")
		if err != nil {
			t.Fatalf("iphone.SendText: %v", err)
		}
		waitUntil(t, 3*time.Second, "Mac receives message after local revoke re-pair", func() bool {
			got, _ := mac.store.GetMessage(msg.MsgID)
			return got != nil && got.TextBody == "re-paired after local revoke"
		})
	})
}

// Listener must emit EventPairingSucceeded with peer info for forward join,
// reverse invite, and same-group handshakes so the QR-showing device can switch
// immediately to a "Paired Successfully" state view and discard the one-time QR.
func TestPairingListenerEmitsPairingSucceededEvent(t *testing.T) {
	ctx := context.Background()

	waitEvent := func(t *testing.T, ch <-chan model.AppEvent, wantPeerID string) model.PairingSuccessInfo {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-ch:
				if ev.Type == model.EventPairingSucceeded && ev.Pairing != nil && ev.Pairing.DeviceID == wantPeerID {
					return *ev.Pairing
				}
			case <-deadline:
				t.Fatalf("timed out waiting for EventPairingSucceeded for peer %s", wantPeerID)
			}
		}
	}

	net := newMemNetwork()
	mac := newRealStoreTestNode(t, net, "Mac", 10*1024*1024)
	iphone := newRealStoreTestNode(t, net, "iPhone", 10*1024*1024)
	tv := newRealStoreTestNode(t, net, "TV", 10*1024*1024)

	macEvs, unsubMac := mac.svc.Subscribe()
	defer unsubMac()
	tvEvs, unsubTV := tv.svc.Subscribe()
	defer unsubTV()

	// 1. Forward join: iPhone scans Mac's QR.
	code1, _, err := mac.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("mac.CreatePairingCode: %v", err)
	}
	if err := iphone.svc.JoinWithPairingCode(ctx, code1); err != nil {
		t.Fatalf("iphone forward join: %v", err)
	}
	info1 := waitEvent(t, macEvs, iphone.svc.Identity().DeviceID)
	if info1.DeviceName != "iPhone" {
		t.Fatalf("expected peer name iPhone, got %+v", info1)
	}

	// 2. Reverse invite: established iPhone scans solo TV's QR -> TV emits EventPairingSucceeded.
	codeTV, _, err := tv.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("tv.CreatePairingCode: %v", err)
	}
	if err := iphone.svc.JoinWithPairingCode(ctx, codeTV); err != nil {
		t.Fatalf("iphone reverse-invite TV: %v", err)
	}
	info2 := waitEvent(t, tvEvs, iphone.svc.Identity().DeviceID)
	if info2.DeviceName != "iPhone" {
		t.Fatalf("expected peer name iPhone on TV reverse invite, got %+v", info2)
	}

	// 3. Same-group handshake: iPhone re-scans Mac's QR -> Mac emits EventPairingSucceeded.
	codeSame, _, err := mac.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("mac.CreatePairingCode (same group): %v", err)
	}
	if err := iphone.svc.JoinWithPairingCode(ctx, codeSame); err != nil {
		t.Fatalf("iphone same-group scan: %v", err)
	}
	info3 := waitEvent(t, macEvs, iphone.svc.Identity().DeviceID)
	if info3.DeviceName != "iPhone" {
		t.Fatalf("expected peer name iPhone on same-group handshake, got %+v", info3)
	}
}
