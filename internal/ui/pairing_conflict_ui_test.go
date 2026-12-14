package ui

import (
	"testing"

	"tailchat/internal/model"
)

// Mobile: scanning/submitting a pairing code from another established group
// opens a confirmation ActionSheet; confirming retries with ForceSwitch: true.
func TestMobilePairingConflictOpensSheetAndConfirmForcesSwitch(t *testing.T) {
	app, _, api, tester := newGroupedDevicesTestApp(t, "ch-work")
	api.joinErrFn = func(code string, opts model.JoinPairingOptions) error {
		if !opts.ForceSwitch {
			return &model.PairingGroupConflictError{
				Code:              code,
				LocalDeviceCount:  3,
				RemoteHostName:    "Work-PC",
				RemoteDeviceCount: 2,
			}
		}
		return nil
	}

	app.submitPairingJoin("tailchat-pair://conflict-code")
	settle(tester)

	if app.pairConflict == nil || !app.mobile.pairConflictSheetOpen {
		t.Fatalf("expected conflict sheet open, conflict=%+v open=%v", app.pairConflict, app.mobile.pairConflictSheetOpen)
	}
	for _, want := range []string{"切换设备群？", "Work-PC", "退出旧群并加入"} {
		if !tester.HasText(want) {
			t.Fatalf("expected conflict sheet text %q; texts=%v", want, tester.Texts())
		}
	}

	if err := tester.Click("退出旧群并加入"); err != nil {
		t.Fatalf("click confirm switch: %v; texts=%v", err, tester.Texts())
	}
	settle(tester)

	api.mu.Lock()
	calls := len(api.joinedOpts)
	var first, second model.JoinPairingOptions
	if calls >= 2 {
		first = api.joinedOpts[0]
		second = api.joinedOpts[1]
	}
	api.mu.Unlock()

	if calls != 2 || first.ForceSwitch || !second.ForceSwitch {
		t.Fatalf("expected initial non-forced call then ForceSwitch=true, got calls=%d opts=[%+v, %+v]", calls, first, second)
	}
	if first.TargetChannelID != "ch-work" || second.TargetChannelID != "ch-work" {
		t.Fatalf("expected TargetChannelID=ch-work propagated, got first=%q second=%q", first.TargetChannelID, second.TargetChannelID)
	}
	if app.pairConflict != nil || app.mobile.pairConflictSheetOpen {
		t.Fatalf("conflict sheet must close after confirmed switch")
	}
}

// Mobile: scanning a legacy peer while already in a group shows a clear localized
// error instead of opening a switch sheet or silently failing.
func TestMobilePairingLegacyPeerShowsLocalizedError(t *testing.T) {
	app, _, api, tester := newGroupedDevicesTestApp(t, "ch-work")
	api.joinErrFn = func(code string, opts model.JoinPairingOptions) error {
		return &model.PairingLegacyPeerError{HostName: "Old-TV"}
	}

	app.submitPairingJoin("tailchat-pair://legacy-code")
	tester.Frame()
	tester.Frame()

	if app.pairConflict != nil || app.mobile.pairConflictSheetOpen {
		t.Fatalf("legacy peer must not open conflict switch sheet")
	}
	if !tester.HasText("Old-TV 的 TailChat 版本较旧") {
		t.Fatalf("expected localized legacy peer toast; texts=%v", tester.Texts())
	}
}
