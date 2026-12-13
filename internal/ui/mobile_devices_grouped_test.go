package ui

import (
	"context"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// newGroupedDevicesTestApp opens the iOS Devices tab on channel "Work", whose
// only member is this device; iPhone 16 (online) and iPad Air (offline) are not
// in it yet.
func newGroupedDevicesTestApp(t *testing.T, channelID string) (*App, *State, *mockAppAPI, *mygoui.Tester) {
	t.Helper()
	api := newMockAppAPI()
	now := time.Now().UnixMilli()
	api.devices = append(api.devices, model.Device{DeviceID: "dev-peer-003", Name: "iPad Air", Platform: "ios"})
	api.channels = append(api.channels, model.Channel{
		ChannelID: "ch-work",
		Name:      "Work",
		Members:   []string{"dev-self-001"},
		CreatedAt: now,
		UpdatedAt: now,
	})
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)
	state.SelectChannel(channelID)

	app := NewApp(state)
	app.SetMobileStyle(MobileStyleIOSGlass)
	app.runAsync = func(fn func()) { fn() }

	tester := mygoui.NewTester(app.View, 402, 874)
	tester.SetInsets(59, 0, 34, 0)
	tester.Frame()
	if err := tester.Click("设备"); err != nil {
		t.Fatalf("open Devices tab: %v", err)
	}
	tester.Frame()
	return app, state, api, tester
}

func TestMobileDevicesGroupedByChannelMembership(t *testing.T) {
	app, state, _, tester := newGroupedDevicesTestApp(t, "ch-work")

	// No tabs: members on top, everyone else below.
	for _, gone := range []string{"本频道成员", "全部设备"} {
		if tester.HasText(gone) {
			t.Fatalf("segmented tab %q must be gone; texts=%v", gone, tester.Texts())
		}
	}
	for _, want := range []string{"Work", "未加入本频道 · 2", "配对后将加入：默认频道 + Work"} {
		if !tester.HasText(want) {
			t.Fatalf("expected %q; texts=%v", want, tester.Texts())
		}
	}

	// Add iPhone 16: it moves to the members group.
	if err := tester.Click("加入 iPhone 16"); err != nil {
		t.Fatalf("click 加入 iPhone 16: %v", err)
	}
	tester.Frame()
	if !state.Snapshot().ActiveChannel().HasMember("dev-peer-002") {
		t.Fatalf("expected iPhone 16 added to Work")
	}
	if !tester.HasText("未加入本频道 · 1") {
		t.Fatalf("expected one device left outside; texts=%v", tester.Texts())
	}

	// Members have no pill: tapping the row opens the device's action sheet.
	openDeviceSheet(t, tester, "iPhone 16")
	if !app.mobile.deviceSheetOpen || app.mobile.deviceSheetID != "dev-peer-002" {
		t.Fatalf("expected iPhone 16 action sheet, got open=%v id=%q", app.mobile.deviceSheetOpen, app.mobile.deviceSheetID)
	}
	for _, want := range []string{"移出本频道", "直连地址", "取消配对"} {
		if !tester.HasText(want) {
			t.Fatalf("expected sheet action %q; texts=%v", want, tester.Texts())
		}
	}
	if err := tester.Click("移出本频道"); err != nil {
		t.Fatalf("click 移出本频道: %v; texts=%v", err, tester.Texts())
	}
	tester.Frame()
	if state.Snapshot().ActiveChannel().HasMember("dev-peer-002") {
		t.Fatalf("expected iPhone 16 removed from Work")
	}
	settle(tester)
	if app.mobile.deviceSheetOpen {
		t.Fatalf("sheet should close after choosing an action")
	}
	if !tester.HasText("未加入本频道 · 2") {
		t.Fatalf("expected two devices outside again; texts=%v", tester.Texts())
	}

	// My QR pairs new devices into this channel too.
	if err := tester.Click("出示二维码"); err != nil {
		t.Fatalf("click 出示二维码: %v", err)
	}
	tester.Frame()
	tester.Frame()
	if !app.mobile.qrSheetOpen || app.pairTargetChannelID != "ch-work" {
		t.Fatalf("expected QR sheet targeting ch-work, got open=%v target=%q", app.mobile.qrSheetOpen, app.pairTargetChannelID)
	}
}

// One slow join must not lock the other devices' Join buttons.
func TestMobileDevicesJoinBusyIsPerDevice(t *testing.T) {
	app, _, api, tester := newGroupedDevicesTestApp(t, "ch-work")
	var queued []func()
	app.runAsync = func(fn func()) { queued = append(queued, fn) }

	if err := tester.Click("加入 iPhone 16"); err != nil {
		t.Fatalf("click 加入 iPhone 16: %v", err)
	}
	tester.Frame()
	if !tester.HasText("加入中…") {
		t.Fatalf("expected iPhone 16 to show 加入中…; texts=%v", tester.Texts())
	}
	if err := tester.Click("加入 iPad Air"); err != nil {
		t.Fatalf("click 加入 iPad Air while iPhone is busy: %v", err)
	}
	tester.Frame()
	if len(queued) != 2 {
		t.Fatalf("expected both joins dispatched, got %d", len(queued))
	}
	for _, fn := range queued {
		fn()
	}
	tester.Frame()
	tester.Frame()
	api.mu.Lock()
	var work model.Channel
	for _, ch := range api.channels {
		if ch.ChannelID == "ch-work" {
			work = ch
		}
	}
	api.mu.Unlock()
	if !work.HasMember("dev-peer-002") || !work.HasMember("dev-peer-003") {
		t.Fatalf("expected both devices added, members=%v", work.Members)
	}
	if tester.HasText("加入中…") {
		t.Fatalf("busy state must clear after completion; texts=%v", tester.Texts())
	}
}

// The default channel always has every device: one plain group, and unpairing
// needs a confirmation.
func TestMobileDevicesDefaultChannelAndUnpairConfirm(t *testing.T) {
	app, _, api, tester := newGroupedDevicesTestApp(t, model.DefaultChannelID)

	if tester.HasText("未加入本频道") || tester.HasText("全部设备") {
		t.Fatalf("default channel shows a single group; texts=%v", tester.Texts())
	}
	if !tester.HasText("配对后将加入：默认频道") {
		t.Fatalf("expected default pairing target; texts=%v", tester.Texts())
	}

	openDeviceSheet(t, tester, "iPhone 16")
	if tester.HasText("移出本频道") {
		t.Fatalf("default channel cannot remove members; texts=%v", tester.Texts())
	}
	if err := tester.Click("取消配对"); err != nil {
		t.Fatalf("click 取消配对: %v; texts=%v", err, tester.Texts())
	}
	settle(tester)
	if len(api.revokedIDs) != 0 {
		t.Fatalf("unpair must ask for confirmation first, revoked=%v", api.revokedIDs)
	}
	if !app.mobile.deviceUnpairSheetOpen || !tester.HasText("取消与「iPhone 16」的配对？") {
		t.Fatalf("expected unpair confirmation sheet; texts=%v", tester.Texts())
	}
	if err := tester.Click("确认取消配对"); err != nil {
		t.Fatalf("click 确认取消配对: %v; texts=%v", err, tester.Texts())
	}
	tester.Frame()
	if len(api.revokedIDs) != 1 || api.revokedIDs[0] != "dev-peer-002" {
		t.Fatalf("expected iPhone 16 unpaired, revoked=%v", api.revokedIDs)
	}
}

// Direct address lives in its own sheet: titled input, Save, then it closes.
func TestMobileDeviceDirectAddrSheet(t *testing.T) {
	app, state, _, tester := newGroupedDevicesTestApp(t, model.DefaultChannelID)

	openDeviceSheet(t, tester, "iPhone 16")
	if err := tester.Click("直连地址"); err != nil {
		t.Fatalf("click 直连地址: %v; texts=%v", err, tester.Texts())
	}
	settle(tester)
	if !app.mobile.deviceAddrSheetOpen || !tester.HasText("自定义直连 IP") {
		t.Fatalf("expected direct address sheet; texts=%v", tester.Texts())
	}
	app.deviceDirectInput = "192.168.1.50"
	tester.Frame()
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("click 保存: %v; texts=%v", err, tester.Texts())
	}
	tester.Frame()
	tester.Frame()
	if got := state.Snapshot().Config.PeerDirectAddrs["dev-peer-002"]; got == "" {
		t.Fatalf("expected direct address saved for iPhone 16")
	}
	settle(tester)
	if app.mobile.deviceAddrSheetOpen {
		t.Fatalf("direct address sheet should close after saving")
	}

	// The device sheet then shows the saved address on its action.
	openDeviceSheet(t, tester, "iPhone 16")
	if !tester.HasText("直连地址：192.168.1.50") {
		t.Fatalf("expected saved address in the action label; texts=%v", tester.Texts())
	}
}

func openDeviceSheet(t *testing.T, tester *mygoui.Tester, name string) {
	t.Helper()
	if err := tester.Click(name); err != nil {
		t.Fatalf("tap %s row: %v", name, err)
	}
	settle(tester)
}

func settle(tester *mygoui.Tester) {
	for i := 0; i < 4; i++ {
		tester.Frame()
		tester.Advance(300 * time.Millisecond)
	}
	tester.Frame()
}
