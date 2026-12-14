package ui

import (
	"fmt"
	"strings"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// OWNER: track tv-pages.

type tvPairJoinTrackerKey struct{ app *App }

type tvPairJoinTracker struct {
	wasJoining bool
}

// renderTVPair renders the Pair section into the content area right of the
// rail (tvGroupContent items; confirm dialogs use tvGroupOverlay).
func (a *App) renderTVPair(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	a.syncPairingEventState(snap)
	t := tr(snap.Locale)

	if a.pairSuccessPeer != nil {
		a.renderTVPairSuccess(c, snap, p, t)
		return
	}

	normActive := model.NormalizeChannelID(snap.ActiveChannelID)
	if model.NormalizeChannelID(a.pairTargetChannelID) != normActive {
		a.pairTargetChannelID = normActive
		a.clearPairingCode()
	}
	if !a.pairLoading && a.pairErr == "" && (a.pairCode == "" || a.isPairingCodeExpired()) {
		a.ensurePairingCode()
	}

	tracker := mygoui.Local(c.Root(), tvPairJoinTrackerKey{a}, func() tvPairJoinTracker { return tvPairJoinTracker{} })
	if tracker != nil {
		if a.tv.pairInputEditing && tracker.wasJoining && !a.joining && a.pairErr == "" {
			a.tv.pairInputEditing = false
			a.tv.pairCodeInput = ""
		}
		tracker.wasJoining = a.joining
	}

	var rem time.Duration
	expired := !a.pairLoading && a.pairCode == ""
	if !a.pairLoading && !expired && a.pairToken != nil && a.pairToken.ExpiresAt > 0 {
		rem = time.Until(time.UnixMilli(a.pairToken.ExpiresAt))
		if rem <= 0 {
			expired = true
		}
	}

	var qrBmp *mygoui.Bitmap
	if !a.pairLoading && !expired {
		qrBmp = a.pairingQRBitmap()
	}

	_, pairTargetBadge := mobilePairingTargetInfo(snap, a.pairTargetChannelID)

	mygoui.Column(c.Key("tv-pair-root")).
		Fill().
		Padding(tvSafeY, tvSafeX, tvSafeY+tvHintBarH, 28).
		Justify(mygoui.Center).
		Children(func() {
			mygoui.Row(c).
				FillWidth().
				Gap(36).
				AlignItems(mygoui.Center).
				Children(func() {
					// Left: large QR code on crisp white card.
					mygoui.Column(c.Key("tv-pair-qr-card")).
						Size(224, 224).
						Padding(16).
						Radius(16).
						Background(p.QRCardBg).
						Border(1, p.Border).
						Shadow(0, 12, 32, 0, p.ShadowCard).
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Shrink(0).
						Children(func() {
							if a.pairLoading {
								mygoui.Text(c, t.GeneratingQR).
									FontSize(tvFontBody).
									TextColor(mygoui.Hex("#475569")).
									TextAlign(mygoui.Center)
							} else if expired {
								mygoui.Text(c, t.QRExpired).
									FontSize(tvFontBody).
									FontWeight(600).
									TextColor(mygoui.Hex("#0F172A")).
									TextAlign(mygoui.Center)
							} else if qrBmp != nil {
								mygoui.Image(c, qrBmp).Size(192, 192)
							} else {
								mygoui.Text(c, t.GeneratingQR).
									FontSize(tvFontBody).
									TextColor(mygoui.Hex("#475569")).
									TextAlign(mygoui.Center)
							}
						})

					// Right: title, instructions, pairing code, action buttons, status.
					mygoui.Column(c.Key("tv-pair-info")).
						Grow(1).
						MinWidth(0).
						Gap(10).
						Children(func() {
							mygoui.Row(c).FillWidth().Gap(10).AlignItems(mygoui.Center).Children(func() {
								mygoui.Text(c, tvText(snap.Locale, "Scan with your phone to pair", "用手机扫码配对")).
									FontSize(tvFontTitle).
									Bold().
									TextColor(p.Ink).
									Shrink(1)

								mygoui.Row(c.Key("tv-pair-target-badge")).
									Padding(4, 10).
									Gap(5).
									Radius(99).
									Background(p.AccentSoft).
									Border(1, p.AccentBorder).
									AlignItems(mygoui.Center).
									Shrink(0).
									Children(func() {
										mygoui.Icon(c, iconHash).Size(12, 12).TextColor(p.Accent)
										mygoui.Text(c, pairTargetBadge).
											FontSize(12).
											FontWeight(600).
											TextColor(p.Accent).
											SingleLine()
									})
							})

							mygoui.Text(c, tvText(snap.Locale,
								"This TV has no camera. Scan the QR code on the left with a paired phone or computer to add this TV to your device group.",
								"这台电视没有摄像头，请用已配对的手机或电脑扫描左侧二维码，把电视加入你的设备组。",
							)).
								FontSize(tvFontBody).
								TextColor(p.InkSecondary).
								Wrap()

							mygoui.Column(c).FillWidth().Gap(7).Padding(2, 0, 2, 0).Children(func() {
								tvPairStepRow(c, p, "1", tvText(snap.Locale,
									"In TailChat on your phone, tap Pair → Scan QR",
									"在手机 TailChat 中点 配对 → 扫码",
								))
								tvPairStepRow(c, p, "2", tvText(snap.Locale,
									"Point your phone at the QR code on the TV",
									"对准电视上的二维码",
								))
								tvPairStepRow(c, p, "3", tvText(snap.Locale,
									"Once paired, messages and files sync automatically",
									"配对完成后，消息和文件会自动同步到电视",
								))
							})

							// Monospace pairing code box.
							codeText := a.pairCode
							if codeText == "" {
								codeText = t.GeneratingQR
							}
							mygoui.Row(c.Key("tv-pair-code-box")).
								FillWidth().
								Padding(10, 14).
								Radius(10).
								Background(p.Surface).
								Border(1, p.Border).
								Children(func() {
									mygoui.Text(c, codeText).
										FontSize(13.5).
										Font("SF Mono, Menlo, monospace").
										TextColor(p.InkSecondary).
										FillWidth().
										SingleLine().
										TruncateMiddle()
								})

							a.renderTVPairActions(c, snap, p, t)

							if a.tv.pairInputEditing {
								a.renderTVPairCodeInput(c, snap, p, t)
							}

							if a.pairConflict != nil {
								a.renderTVPairConflictCard(c, snap, p, t)
							}

							if a.pairErr != "" {
								mygoui.Text(c, a.pairErr).
									FontSize(14).
									TextColor(p.Danger).
									Wrap().
									FillWidth()
							}

							a.renderTVPairStatusLine(c, snap, p, t, expired, rem)
						})
				})
		})

	if tracker != nil {
		tracker.wasJoining = a.joining
	}
}

func tvPairStepRow(c *mygoui.Context, p *zenPalette, num, text string) {
	mygoui.Row(c).FillWidth().Gap(10).AlignItems(mygoui.Center).Children(func() {
		mygoui.Row(c).
			Size(24, 24).
			Radius(99).
			Background(p.AccentSoft).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Children(func() {
				mygoui.Text(c, num).
					FontSize(13).
					Bold().
					TextColor(p.Accent).
					NoWrap()
			})
		mygoui.Text(c, text).
			FontSize(tvFontBody).
			TextColor(p.Ink).
			Grow(1).
			MinWidth(0).
			Wrap()
	})
}

func (a *App) renderTVPairActions(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, t uiStrings) {
	refreshLabel := tvText(snap.Locale, "Refresh QR", "刷新二维码")
	enterCodeLabel := tvText(snap.Locale, "Enter Pairing Code", "输入配对码")

	onRefresh := func() {
		if !a.pairLoading {
			a.refreshPairingCode()
		}
	}
	onEnterCode := func() {
		a.pairErr = ""
		a.tv.pairInputEditing = true
	}

	mygoui.Row(c).FillWidth().Gap(12).Padding(2, 0, 2, 0).AlignItems(mygoui.Center).Children(func() {
		refFocused := a.tv.nav.Item(tvGroupContent, "tv-pair-refresh", 0, 0, onRefresh)
		refBg := p.SurfaceSubtle
		if refFocused {
			refBg = p.SurfaceHover
		}
		refBtn := mygoui.ButtonBase(c.Key("tv-pair-refresh-btn")).
			Height(48).
			Padding(0, 18).
			Gap(8).
			Radius(10).
			Background(refBg).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Disabled(a.pairLoading).
			Cursor(mygoui.CursorPointer).
			Label(refreshLabel).
			Children(func() {
				mygoui.Icon(c, iconRefreshCw).Size(16, 16).TextColor(p.Ink)
				mygoui.Text(c, refreshLabel).
					FontSize(15).
					FontWeight(600).
					TextColor(p.Ink).
					NoWrap()
			})
		tvFocusStyle(refBtn, p, refFocused)
		if refBtn.Clicked() {
			onRefresh()
		}

		codeFocused := a.tv.nav.Item(tvGroupContent, "tv-pair-enter-code", 0, 1, onEnterCode)
		codeBg := p.SurfaceSubtle
		if a.tv.pairInputEditing {
			codeBg = p.AccentSoft
		} else if codeFocused {
			codeBg = p.SurfaceHover
		}
		codeBtn := mygoui.ButtonBase(c.Key("tv-pair-enter-code-btn")).
			Height(48).
			Padding(0, 18).
			Gap(8).
			Radius(10).
			Background(codeBg).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Cursor(mygoui.CursorPointer).
			Label(enterCodeLabel).
			Children(func() {
				mygoui.Icon(c, iconLink).Size(16, 16).TextColor(p.Ink)
				mygoui.Text(c, enterCodeLabel).
					FontSize(15).
					FontWeight(600).
					TextColor(p.Ink).
					NoWrap()
			})
		tvFocusStyle(codeBtn, p, codeFocused)
		if codeBtn.Clicked() {
			onEnterCode()
		}
	})
}

func (a *App) renderTVPairCodeInput(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, t uiStrings) {
	var in, joinBtn, cancelBtn mygoui.Element

	mygoui.Column(c.Key("tv-pair-edit-panel")).
		FillWidth().
		Padding(12, 14).
		Gap(8).
		Radius(tvRadius).
		Background(p.Surface).
		Border(2, p.AccentSolid).
		Children(func() {
			mygoui.Row(c).FillWidth().Gap(10).AlignItems(mygoui.Center).Children(func() {
				mygoui.Row(c).
					Grow(1).
					MinWidth(0).
					Radius(10).
					Background(p.InputFill).
					Border(1, p.BorderStrong).
					Padding(10, 12).
					AlignItems(mygoui.Center).
					Children(func() {
						in = mygoui.TextInputBase(c.Key("tv-pair-code-input"), &a.tv.pairCodeInput).
							Placeholder("tailchat-pair://...").
							Label(t.PairingCodeLabel).
							FillWidth().
							FontSize(15).
							TextColor(p.Ink).
							Focus()
					})

				joinLabel := t.JoinNow
				if a.joining {
					joinLabel = t.Joining
				}
				joinBtn = mygoui.ButtonBase(c.Key("tv-pair-join-submit")).
					Height(42).
					Padding(0, 16).
					Radius(10).
					Background(p.AccentSolid).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Disabled(a.joining).
					Cursor(mygoui.CursorPointer).
					Label(joinLabel).
					Children(func() {
						mygoui.Text(c, joinLabel).FontSize(15).FontWeight(600).TextColor(mygoui.Hex("#FFFFFF")).NoWrap()
					})

				cancelLabel := tvText(snap.Locale, "Cancel", "取消")
				cancelBtn = mygoui.ButtonBase(c.Key("tv-pair-join-cancel")).
					Height(42).
					Padding(0, 14).
					Radius(10).
					Background(p.SurfaceSubtle).
					Border(1, p.BorderStrong).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(cancelLabel).
					Children(func() {
						mygoui.Text(c, cancelLabel).FontSize(15).FontWeight(600).TextColor(p.Ink).NoWrap()
					})
			})

			mygoui.Text(c, tvText(snap.Locale, "Press Enter to join · Back to cancel", "按确认键加入 · 按返回键取消")).
				FontSize(13).
				TextColor(p.InkMuted)
		})

	if cancelBtn.Clicked() {
		a.tv.pairInputEditing = false
		a.pairErr = ""
		return
	}

	if (in.Submitted() || joinBtn.Clicked()) && !a.joining {
		if strings.TrimSpace(a.tv.pairCodeInput) == "" {
			a.pairErr = t.ErrEmptyPairCode
			return
		}
		a.submitPairingJoin(a.tv.pairCodeInput)
		a.drainPendingAsync()
		if !a.joining && a.pairErr == "" {
			a.tv.pairInputEditing = false
			a.tv.pairCodeInput = ""
		}
	}
}

func (a *App) renderTVPairStatusLine(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	t uiStrings,
	expired bool,
	rem time.Duration,
) {
	mygoui.Row(c).FillWidth().Gap(8).AlignItems(mygoui.Center).Padding(4, 0, 0, 0).Children(func() {
		switch {
		case a.pairLoading:
			mygoui.Box(c).Size(8, 8).Radius(99).Background(p.Accent).Shrink(0)
			mygoui.Text(c, tvText(snap.Locale, "Generating pairing QR code…", "正在生成配对二维码…")).
				FontSize(14).
				TextColor(p.InkSecondary)
		case expired:
			mygoui.Box(c).Size(8, 8).Radius(99).Background(p.Danger).Shrink(0)
			mygoui.Text(c, tvText(snap.Locale, "Pairing QR expired — refresh to continue", "二维码已过期，请刷新二维码")).
				FontSize(14).
				TextColor(p.Danger)
		case a.pairToken != nil && a.pairToken.ExpiresAt > 0:
			c.After(time.Second)
			mins := int(rem.Minutes())
			secs := int(rem.Seconds()) % 60
			if secs < 0 {
				secs = 0
			}
			mygoui.Box(c).Size(8, 8).Radius(99).Background(p.LANDirect).Shrink(0)
			mygoui.Text(c, tvText(snap.Locale,
				fmt.Sprintf("Waiting for scan… Expires in %02d:%02d", mins, secs),
				fmt.Sprintf("等待其他设备扫码… 二维码 %02d:%02d 后过期", mins, secs),
			)).
				FontSize(14).
				TextColor(p.InkSecondary)
		default:
			mygoui.Box(c).Size(8, 8).Radius(99).Background(p.LANDirect).Shrink(0)
			mygoui.Text(c, tvText(snap.Locale, "Waiting for another device to scan…", "等待其他设备扫码…")).
				FontSize(14).
				TextColor(p.InkSecondary)
		}
	})
}

// tvPairBack handles the remote's Back while the Pair section is shown. It
// returns true when it consumed Back by closing section-local state (an
// input being edited, a confirmation, a sub-view); false lets the shell go
// back to the Messages section.
func (a *App) renderTVPairConflictCard(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, t uiStrings) {
	cf := a.pairConflict
	if cf == nil {
		return
	}
	remoteName := strings.TrimSpace(cf.RemoteHostName)
	if remoteName == "" {
		remoteName = "TailChat"
	}
	cancelLabel := tvText(snap.Locale, "Cancel", "取消")
	mygoui.Column(c.Key("tv-pair-conflict")).
		FillWidth().
		Padding(12, 14).
		Gap(8).
		Radius(tvRadius).
		Background(p.DangerSoft).
		Border(2, p.DangerBorder).
		Children(func() {
			mygoui.Text(c, t.PairConflictTitle).FontSize(16).Bold().TextColor(p.Danger)
			mygoui.Text(c, fmt.Sprintf(t.PairConflictBodyF, cf.LocalDeviceCount, remoteName, cf.RemoteDeviceCount)).
				FontSize(14).
				TextColor(p.Ink).
				Wrap()
			mygoui.Row(c).FillWidth().Gap(12).Children(func() {
				confirmFocused := a.tv.nav.Item(tvGroupContent, "tv-pair-conflict-confirm", 1, 0, a.confirmPairingConflictSwitch)
				confirmBtn := mygoui.ButtonBase(c.Key("tv-pair-conflict-confirm-btn")).
					Height(44).
					Padding(0, 18).
					Radius(10).
					Background(p.DangerSolid).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(t.PairConflictConfirm).
					Children(func() {
						mygoui.Text(c, t.PairConflictConfirm).FontSize(14).FontWeight(600).TextColor(mygoui.Hex("#FFFFFF")).NoWrap()
					})
				tvFocusStyle(confirmBtn, p, confirmFocused)
				if confirmBtn.Clicked() {
					a.confirmPairingConflictSwitch()
				}

				cancelFocused := a.tv.nav.Item(tvGroupContent, "tv-pair-conflict-cancel", 1, 1, a.cancelPairingConflict)
				cancelBtn := mygoui.ButtonBase(c.Key("tv-pair-conflict-cancel-btn")).
					Height(44).
					Padding(0, 18).
					Radius(10).
					Background(p.Surface).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Cursor(mygoui.CursorPointer).
					Label(cancelLabel).
					Children(func() {
						mygoui.Text(c, cancelLabel).FontSize(14).FontWeight(600).TextColor(p.Ink).NoWrap()
					})
				tvFocusStyle(cancelBtn, p, cancelFocused)
				if cancelBtn.Clicked() {
					a.cancelPairingConflict()
				}
			})
		})
}

func (a *App) renderTVPairSuccess(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, t uiStrings) {
	body, customChName := a.pairSuccessSummary(snap, t)
	doneLabel := tvText(snap.Locale, "Go to Messages", "查看消息")

	onDone := func() {
		a.pairSuccessPeer = nil
		a.tv.section = tvSectionMessages
	}
	onAnother := func() {
		a.pairSuccessPeer = nil
		a.clearPairingCode()
		a.startPairingCodeGeneration(false, false)
	}

	mygoui.Column(c.Key("tv-pair-success-root")).
		Fill().
		Padding(tvSafeY, tvSafeX, tvSafeY+tvHintBarH, 28).
		Justify(mygoui.Center).
		Children(func() {
			mygoui.Row(c).
				FillWidth().
				Gap(36).
				AlignItems(mygoui.Center).
				Children(func() {
					// Left: crisp success badge card in place of the consumed QR code.
					mygoui.Column(c.Key("tv-pair-success-badge")).
						Size(224, 224).
						Padding(24).
						Radius(16).
						Background(p.Surface).
						Border(1, p.Border).
						Shadow(0, 12, 32, 0, p.ShadowCard).
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Shrink(0).
						Children(func() {
							mygoui.Row(c).
								Size(88, 88).
								Radius(99).
								Background(p.DirectSoft).
								Justify(mygoui.Center).
								AlignItems(mygoui.Center).
								Children(func() {
									mygoui.Icon(c, iconCheck).Size(44, 44).TextColor(p.DirectText)
								})
						})

					// Right: success title, peer details, and D-pad focusable actions.
					mygoui.Column(c.Key("tv-pair-success-info")).
						Grow(1).
						MinWidth(0).
						Gap(14).
						Children(func() {
							mygoui.Text(c, t.PairSuccessTitle).
								FontSize(tvFontTitle).
								Bold().
								TextColor(p.Ink)

							mygoui.Text(c, body).
								FontSize(tvFontBody).
								TextColor(p.InkSecondary).
								Wrap()

							if customChName != "" {
								mygoui.Row(c).
									Padding(4, 12).
									Gap(6).
									Radius(99).
									Background(p.AccentSoft).
									Border(1, p.AccentBorder).
									AlignItems(mygoui.Center).
									Children(func() {
										mygoui.Icon(c, iconHash).Size(13, 13).TextColor(p.Accent)
										mygoui.Text(c, customChName).
											FontSize(13).
											FontWeight(600).
											TextColor(p.Accent).
											SingleLine()
									})
							}

							mygoui.Row(c).FillWidth().Gap(12).Padding(6, 0, 0, 0).AlignItems(mygoui.Center).Children(func() {
								doneFocused := a.tv.nav.Item(tvGroupContent, "tv-pair-success-done", 0, 0, onDone)
								doneBg := p.AccentSolid
								if doneFocused {
									doneBg = p.AccentHover
								}
								doneBtn := mygoui.ButtonBase(c.Key("tv-pair-success-done-btn")).
									Height(48).
									Padding(0, 22).
									Radius(10).
									Background(doneBg).
									Justify(mygoui.Center).
									AlignItems(mygoui.Center).
									Cursor(mygoui.CursorPointer).
									Label(doneLabel).
									Children(func() {
										mygoui.Text(c, doneLabel).
											FontSize(15).
											FontWeight(600).
											TextColor(p.SelfBubbleInk).
											NoWrap()
									})
								tvFocusStyle(doneBtn, p, doneFocused)
								if doneBtn.Clicked() {
									onDone()
								}

								anotherFocused := a.tv.nav.Item(tvGroupContent, "tv-pair-success-another", 0, 1, onAnother)
								anotherBg := p.SurfaceSubtle
								if anotherFocused {
									anotherBg = p.SurfaceHover
								}
								anotherBtn := mygoui.ButtonBase(c.Key("tv-pair-success-another-btn")).
									Height(48).
									Padding(0, 20).
									Radius(10).
									Background(anotherBg).
									Justify(mygoui.Center).
									AlignItems(mygoui.Center).
									Cursor(mygoui.CursorPointer).
									Label(t.PairSuccessAnother).
									Children(func() {
										mygoui.Text(c, t.PairSuccessAnother).
											FontSize(15).
											FontWeight(600).
											TextColor(p.Ink).
											NoWrap()
									})
								tvFocusStyle(anotherBtn, p, anotherFocused)
								if anotherBtn.Clicked() {
									onAnother()
								}
							})
						})
				})
		})
}

func (a *App) tvPairBack() bool {
	if a.pairSuccessPeer != nil {
		a.pairSuccessPeer = nil
		a.tv.section = tvSectionMessages
		return true
	}
	if a.pairConflict != nil {
		a.cancelPairingConflict()
		return true
	}
	if a.tv.pairInputEditing {
		a.tv.pairInputEditing = false
		a.pairErr = ""
		return true
	}
	return false
}
