package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// OWNER: track tv-main.

func (a *App) tvOpenViewer(snap ViewSnapshot, msgID string) {
	items := make([]string, 0)
	targetIdx := 0
	for _, m := range snap.Messages {
		if m.Kind != model.MessageKindFile || m.File == nil {
			continue
		}
		k := ClassifyMedia(m.File.FileName, m.File.MimeType)
		if k != MediaImage && k != MediaAnimated && k != MediaVideo {
			continue
		}
		if m.MsgID == msgID {
			targetIdx = len(items)
		}
		items = append(items, m.MsgID)
	}
	if len(items) == 0 {
		return
	}
	a.tv.viewerMsgs = items
	a.tv.viewerIdx = targetIdx
	a.tv.viewerOpen = true
	a.tv.openedOverlay = true
	a.invalidate()
}

func (a *App) tvCloseViewer(st *tvLocalState) {
	a.tv.viewerOpen = false
	a.tv.openedOverlay = false
	a.tv.viewerMsgs = nil
	a.tv.viewerIdx = 0
	if st != nil {
		st.viewerActionBar = false
		st.viewerSlideshow = false
		st.viewerRotateDeg = 0
		st.viewerInfoOpen = false
	}
}

func (a *App) tvViewerStep(delta int, st *tvLocalState) {
	n := len(a.tv.viewerMsgs)
	if n == 0 {
		return
	}
	next := a.tv.viewerIdx + delta
	if next < 0 {
		next = 0
	}
	if next >= n {
		next = n - 1
	}
	if next != a.tv.viewerIdx {
		a.tv.viewerIdx = next
		if st != nil {
			st.viewerRotateDeg = 0
			st.viewerInfoOpen = false
		}
		a.invalidate()
	}
}

func (a *App) handleTVViewerKeys(c *mygoui.Context, st *tvLocalState) {
	if !st.viewerActionBar {
		if c.Shortcut(0, mygoui.KeyLeft) {
			a.tvViewerStep(-1, st)
		}
		if c.Shortcut(0, mygoui.KeyRight) {
			a.tvViewerStep(1, st)
		}
		if c.Shortcut(0, mygoui.KeyDown) && !c.ShortcutRepeated() {
			st.viewerActionBar = true
			a.invalidate()
		}
		if c.Shortcut(0, mygoui.KeyEnter) && !c.ShortcutRepeated() {
			a.tv.nav.Select()
		}
		return
	}

	if c.Shortcut(0, mygoui.KeyUp) && !c.ShortcutRepeated() {
		st.viewerActionBar = false
		st.viewerInfoOpen = false
		a.invalidate()
		return
	}
	if c.Shortcut(0, mygoui.KeyLeft) {
		a.tv.nav.Move(tvLeft)
	}
	if c.Shortcut(0, mygoui.KeyRight) {
		a.tv.nav.Move(tvRight)
	}
	if c.Shortcut(0, mygoui.KeyEnter) && !c.ShortcutRepeated() {
		a.tv.nav.Select()
	}
}

// renderTVViewer renders the fullscreen image/video viewer overlay when
// a.tv.viewerOpen.
func (a *App) renderTVViewer(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	if !a.tv.viewerOpen {
		return
	}
	st := tvLocal(c)
	loc := snap.Locale
	t := tr(loc)

	if len(a.tv.viewerMsgs) == 0 {
		a.tvCloseViewer(st)
		return
	}
	if a.tv.viewerIdx < 0 {
		a.tv.viewerIdx = 0
	}
	if a.tv.viewerIdx >= len(a.tv.viewerMsgs) {
		a.tv.viewerIdx = len(a.tv.viewerMsgs) - 1
	}

	targetID := a.tv.viewerMsgs[a.tv.viewerIdx]
	var msg *model.Message
	for i := range snap.Messages {
		if snap.Messages[i].MsgID == targetID && snap.Messages[i].Kind == model.MessageKindFile && snap.Messages[i].File != nil {
			m := snap.Messages[i]
			msg = &m
			break
		}
	}
	if msg == nil {
		a.tvCloseViewer(st)
		return
	}
	fb := msg.File
	kind := ClassifyMedia(fb.FileName, fb.MimeType)
	task, hasTask := snap.Transfers[fb.BlobHash]
	isLocal := fb.LocalPath != "" || (hasTask && task.State == model.TransferDone)

	// Slideshow timer when enabled.
	if st.viewerSlideshow && len(a.tv.viewerMsgs) > 1 {
		now := c.Now()
		if st.viewerSlideshowLast.IsZero() {
			st.viewerSlideshowLast = now
		} else if now.Sub(st.viewerSlideshowLast) >= 3*time.Second {
			st.viewerSlideshowLast = now
			if a.tv.viewerIdx+1 < len(a.tv.viewerMsgs) {
				a.tv.viewerIdx++
			} else {
				a.tv.viewerIdx = 0
			}
			st.viewerRotateDeg = 0
		}
		c.After(time.Second)
	} else {
		st.viewerSlideshowLast = time.Time{}
	}

	sender := strings.TrimSpace(msg.AuthorName)
	if sender == "" {
		if snap.Identity.DeviceID != "" && msg.AuthorDeviceID == snap.Identity.DeviceID {
			sender = t.ThisDevice
		} else {
			sender = shortID(msg.AuthorDeviceID)
		}
	}
	ts := FormatTimestamp(msg.CreatedAt)
	subLine := tvText(loc, "From ", "来自 ") + sender
	if ts != "" {
		subLine += " · " + ts
	}
	indexLine := fmt.Sprintf("%d / %d", a.tv.viewerIdx+1, len(a.tv.viewerMsgs))

	winW, winH := c.Size()
	if winW <= 0 {
		winW = 960
	}
	if winH <= 0 {
		winH = 540
	}

	var (
		imgSrc  mygoui.ImageSource
		player  *mygoui.VideoPlayer
		boxW    float32 = winW
		boxH    float32 = winH
		loading bool
		dimText string
	)

	if isLocal && fb.LocalPath != "" {
		switch kind {
		case MediaAnimated:
			anim := a.media.GetAnimated("tv-lb-"+fb.BlobHash, fb.LocalPath)
			if anim == nil || anim.state == mediaLoading {
				loading = true
			} else if anim.state == mediaReady {
				boxW, boxH = FitMediaBox(anim.width, anim.height, winW, winH, 120, 120)
				player = anim.player
				imgSrc = anim.fallback
				if anim.width > 0 && anim.height > 0 {
					dimText = fmt.Sprintf("%d×%d", int(anim.width), int(anim.height))
				}
			}
		case MediaImage:
			entry := a.media.GetImage(fb.BlobHash, fb.LocalPath, lightboxMaxSide)
			if entry == nil || entry.state == mediaLoading {
				loading = true
			} else if entry.state == mediaReady && entry.src != nil {
				boxW, boxH = FitMediaBox(entry.width, entry.height, winW, winH, 120, 120)
				imgSrc = entry.src
				if entry.origW > 0 && entry.origH > 0 {
					dimText = fmt.Sprintf("%d×%d", entry.origW, entry.origH)
				}
			}
		case MediaVideo:
			poster := a.media.GetVideoPoster(fb.BlobHash, fb.LocalPath)
			if poster != nil && poster.state == mediaReady && poster.src != nil {
				boxW, boxH = FitMediaBox(poster.width, poster.height, winW, winH, 240, 160)
				imgSrc = poster.src
			}
		}
	}

	// Register overlay stage item when the action bar is collapsed so focus stays trapped in tvGroupOverlay.
	if !st.viewerActionBar {
		stageOK := func() {
			switch {
			case kind == MediaVideo && isLocal:
				fbCopy := *fb
				a.openFileDirectly(&fbCopy)
			case !isLocal:
				a.startDownload(fb.BlobHash, fb.FileSize)
			default:
				st.viewerActionBar = true
				a.invalidate()
			}
		}
		a.tv.nav.Item(tvGroupOverlay, "tv-viewer-stage", 0, 0, stageOK)
	}

	mygoui.Overlay(c, func() {
		viewerRoot := mygoui.Box(c.Key("tv-viewer-root")).
			Absolute().
			Top(0).Left(0).Right(0).Bottom(0).
			Background(mygoui.Hex("#000000")).
			Role(mygoui.RoleDialog).
			Label(fb.FileName)

		viewerRoot.Children(func() {
			// Media stage.
			mygoui.Box(c).
				Fill().
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Children(func() {
					switch {
					case !isLocal || fb.LocalPath == "":
						a.renderTVViewerRemoteStage(c, snap, p, fb, kind, hasTask, task)
					case kind == MediaVideo:
						a.renderTVViewerVideoStage(c, loc, p, fb, imgSrc, boxW, boxH)
					case loading:
						mygoui.Text(c, t.LoadingPreview).
							FontSize(tvFontBody).
							TextColor(mygoui.Hex("#CBD5E1"))
					case player != nil:
						el := mygoui.Video(c, player).Size(boxW, boxH).Fit(mygoui.Contain)
						if st.viewerRotateDeg != 0 {
							el.Rotate(float32(st.viewerRotateDeg))
						}
					case imgSrc != nil:
						el := mygoui.Image(c, imgSrc).Size(boxW, boxH).Fit(mygoui.Contain)
						if st.viewerRotateDeg != 0 {
							el.Rotate(float32(st.viewerRotateDeg))
						}
					default:
						mygoui.Column(c).Gap(8).AlignItems(mygoui.Center).Children(func() {
							mygoui.Icon(c, iconImage).Size(36, 36).TextColor(mygoui.Hex("#94A3B8"))
							mygoui.Text(c, fb.FileName).FontSize(tvFontBody).TextColor(mygoui.Hex("#F1F5F9"))
						})
					}
				})

			// Top gradient overlay: title + source device + time + "3 / 12".
			mygoui.Row(c.Key("tv-viewer-top")).
				Absolute().
				Top(0).Left(0).Right(0).
				Padding(20, 36, 30, 36).
				Gap(10).
				AlignItems(mygoui.Center).
				LinearGradient(mygoui.LinearGradient{
					Angle: 180,
					Stops: []mygoui.GradientStop{
						{At: 0.0, Color: mygoui.RGBA(0, 0, 0, 0.72)},
						{At: 1.0, Color: mygoui.RGBA(0, 0, 0, 0.0)},
					},
				}).
				Children(func() {
					mygoui.Text(c, fb.FileName).
						FontSize(16).
						Bold().
						TextColor(mygoui.Hex("#F1F5F9")).
						NoWrap()
					mygoui.Text(c, subLine).
						FontSize(13).
						TextColor(mygoui.Hex("#CBD5E1")).
						NoWrap()
					mygoui.Spacer(c)
					mygoui.Text(c, indexLine).
						FontSize(13).
						FontWeight(600).
						TextColor(mygoui.Hex("#F1F5F9")).
						NoWrap()
				})

			// Left / Right navigation buttons for pointer/touch & visual affordance.
			if len(a.tv.viewerMsgs) > 1 {
				if a.tv.viewerIdx > 0 {
					mygoui.Row(c.Key("tv-viewer-prev")).
						Absolute().
						Left(30).
						Top(winH/2-21).
						Size(42, 42).
						Radius(21).
						Background(mygoui.RGBA(15, 23, 42, 0.58)).
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Cursor(mygoui.CursorPointer).
						Role(mygoui.RoleButton).
						Label(tvText(loc, "Previous", "上一张")).
						OnClick(func() { a.tvViewerStep(-1, st) }).
						Children(func() {
							mygoui.Icon(c, tvIconChevronLeft).Size(20, 20).TextColor(mygoui.Hex("#F1F5F9"))
						})
				}
				if a.tv.viewerIdx+1 < len(a.tv.viewerMsgs) {
					mygoui.Row(c.Key("tv-viewer-next")).
						Absolute().
						Right(30).
						Top(winH/2-21).
						Size(42, 42).
						Radius(21).
						Background(mygoui.RGBA(15, 23, 42, 0.58)).
						Justify(mygoui.Center).
						AlignItems(mygoui.Center).
						Cursor(mygoui.CursorPointer).
						Role(mygoui.RoleButton).
						Label(tvText(loc, "Next", "下一张")).
						OnClick(func() { a.tvViewerStep(1, st) }).
						Children(func() {
							mygoui.Icon(c, tvIconChevronRight).Size(20, 20).TextColor(mygoui.Hex("#F1F5F9"))
						})
				}
			}

			// Optional Info panel above the action bar.
			if st.viewerInfoOpen {
				a.renderTVViewerInfoPanel(c, loc, fb, sender, ts, dimText, isLocal)
			}

			// Bottom Action Bar when revealed via Down.
			if st.viewerActionBar {
				a.renderTVViewerActionBar(c, snap, st, msg, fb, kind, isLocal, hasTask, task)
			}

			// Viewer hint bar.
			var hints []tvHintItem
			if st.viewerActionBar {
				hints = []tvHintItem{
					{"←→", tvText(loc, "Select action", "选择操作")},
					{"↑", tvText(loc, "Hide bar", "收起操作栏")},
					{"OK", tvText(loc, "Run", "执行")},
					{tvText(loc, "Back", "返回"), tvText(loc, "Close", "关闭")},
				}
			} else {
				okHint := tvText(loc, "Toggle bar", "切换操作栏")
				if kind == MediaVideo {
					if isLocal {
						okHint = tvText(loc, "Open in player", "系统播放器打开")
					} else {
						okHint = tvText(loc, "Download", "下载")
					}
				}
				hints = []tvHintItem{
					{"←→", tvText(loc, "Prev / Next", "上一张 / 下一张")},
					{"↓", tvText(loc, "Actions", "显示操作栏")},
					{"OK", okHint},
					{tvText(loc, "Back", "返回"), tvText(loc, "Close", "关闭")},
				}
			}
			renderTVHintRow(c, p, hints, true)
		})
	})
}

func (a *App) renderTVViewerRemoteStage(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	fb *model.FileBlob,
	kind MediaKind,
	hasTask bool,
	task model.TransferTask,
) {
	loc := snap.Locale
	ic := iconImage
	if kind == MediaVideo {
		ic = iconVideo
	}
	statusTxt := tvText(loc, "Press OK to download", "按 OK 下载")
	if hasTask && (task.State == model.TransferRunning || task.State == model.TransferQueued) {
		statusTxt = fmt.Sprintf("%s %d%%", tvText(loc, "Downloading", "正在下载"), int(task.Progress()*100))
	} else if hasTask && task.State == model.TransferPaused {
		statusTxt = tvText(loc, "Paused · Press OK to resume", "已暂停 · 按 OK 继续")
	} else if hasTask && task.State == model.TransferFailed {
		statusTxt = tvText(loc, "Download failed · Press OK to retry", "下载失败 · 按 OK 重试")
	}

	mygoui.Column(c).Gap(10).AlignItems(mygoui.Center).Children(func() {
		mygoui.Row(c).
			Size(72, 72).
			Radius(16).
			Background(mygoui.RGBA(15, 23, 42, 0.72)).
			Border(1, mygoui.RGBA(148, 163, 184, 0.25)).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Children(func() {
				mygoui.Icon(c, ic).Size(32, 32).TextColor(p.Accent)
			})
		mygoui.Text(c, fb.FileName).FontSize(16).FontWeight(600).TextColor(mygoui.Hex("#F1F5F9"))
		mygoui.Text(c, FormatBytes(fb.FileSize)+" · "+statusTxt).FontSize(13).TextColor(mygoui.Hex("#CBD5E1"))
	})
}

func (a *App) renderTVViewerVideoStage(
	c *mygoui.Context,
	loc Locale,
	p *zenPalette,
	fb *model.FileBlob,
	posterSrc mygoui.ImageSource,
	boxW, boxH float32,
) {
	mygoui.Box(c).
		Size(boxW, boxH).
		Justify(mygoui.Center).
		AlignItems(mygoui.Center).
		Children(func() {
			if posterSrc != nil {
				mygoui.Image(c, posterSrc).
					Absolute().
					Top(0).Left(0).
					Size(boxW, boxH).
					Fit(mygoui.Contain)
			}
			mygoui.Column(c).Gap(10).AlignItems(mygoui.Center).Children(func() {
				mygoui.Row(c).
					Size(64, 64).
					Radius(32).
					Background(mygoui.RGBA(15, 23, 42, 0.78)).
					Border(1.5, mygoui.RGBA(241, 245, 249, 0.75)).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Children(func() {
						mygoui.Icon(c, iconPlay).Size(26, 26).TextColor(p.SelfBubbleInk)
					})
				mygoui.Text(c, tvText(loc, "Press OK to open in system player", "按 OK 用系统播放器打开")).
					FontSize(13).
					TextColor(mygoui.Hex("#F1F5F9"))
			})
		})
}

func (a *App) renderTVViewerInfoPanel(
	c *mygoui.Context,
	loc Locale,
	fb *model.FileBlob,
	sender, ts, dimText string,
	isLocal bool,
) {
	status := tvText(loc, "Remote", "未下载")
	if isLocal {
		status = tvText(loc, "Downloaded", "已下载")
	}
	details := fmt.Sprintf("%s · %s", FormatBytes(fb.FileSize), status)
	if dimText != "" {
		details = dimText + " · " + details
	}
	mygoui.Row(c.Key("tv-viewer-info")).
		Absolute().
		Left(0).
		Right(0).
		Bottom(102).
		Justify(mygoui.Center).
		Children(func() {
			mygoui.Column(c).
				Padding(10, 16).
				Gap(4).
				Radius(12).
				Background(mygoui.RGBA(15, 23, 42, 0.88)).
				Border(1, mygoui.RGBA(148, 163, 184, 0.28)).
				Children(func() {
					mygoui.Text(c, fb.FileName).FontSize(tvFontBody).FontWeight(600).TextColor(mygoui.Hex("#F1F5F9"))
					mygoui.Text(c, details).FontSize(tvFontMeta).TextColor(mygoui.Hex("#CBD5E1"))
					if sender != "" || ts != "" {
						mygoui.Text(c, sender+" · "+ts).FontSize(tvFontMeta).TextColor(mygoui.Hex("#94A3B8"))
					}
				})
		})
}

func (a *App) renderTVViewerActionBar(
	c *mygoui.Context,
	snap ViewSnapshot,
	st *tvLocalState,
	msg *model.Message,
	fb *model.FileBlob,
	kind MediaKind,
	isLocal, hasTask bool,
	task model.TransferTask,
) {
	loc := snap.Locale

	type viewerAction struct {
		key   string
		icon  *mygoui.SVG
		label string
		fn    func()
	}

	var actions []viewerAction
	if kind == MediaVideo {
		if isLocal {
			fbCopy := *fb
			actions = append(actions, viewerAction{
				key:   "tv-va-player",
				icon:  iconPlay,
				label: tvText(loc, "Open in Player", "用系统播放器打开"),
				fn:    func() { a.openFileDirectly(&fbCopy) },
			})
		} else {
			blobHash, fileSize := fb.BlobHash, fb.FileSize
			label := tvText(loc, "Download", "下载")
			if hasTask && task.State == model.TransferPaused {
				label = tr(loc).Resume
			} else if hasTask && task.State == model.TransferFailed {
				label = tr(loc).RetryDownload
			}
			actions = append(actions, viewerAction{
				key:   "tv-va-dl",
				icon:  iconDownload,
				label: label,
				fn:    func() { a.startDownload(blobHash, fileSize) },
			})
		}
	} else if !isLocal {
		blobHash, fileSize := fb.BlobHash, fb.FileSize
		actions = append(actions, viewerAction{
			key:   "tv-va-dl",
			icon:  iconDownload,
			label: tvText(loc, "Download", "下载"),
			fn:    func() { a.startDownload(blobHash, fileSize) },
		})
	}

	slideLabel := tvText(loc, "Slideshow", "幻灯片")
	if st.viewerSlideshow {
		slideLabel = tvText(loc, "Stop Slideshow", "停止幻灯片")
	}
	actions = append(actions, viewerAction{
		key:   "tv-va-slideshow",
		icon:  iconPlay,
		label: slideLabel,
		fn: func() {
			st.viewerSlideshow = !st.viewerSlideshow
			a.invalidate()
		},
	})

	if kind == MediaImage || kind == MediaAnimated {
		actions = append(actions, viewerAction{
			key:   "tv-va-rotate",
			icon:  tvIconRotateCw,
			label: tvText(loc, "Rotate", "旋转"),
			fn: func() {
				st.viewerRotateDeg = (st.viewerRotateDeg + 90) % 360
				a.invalidate()
			},
		})
	}

	actions = append(actions, viewerAction{
		key:   "tv-va-info",
		icon:  iconInfo,
		label: tvText(loc, "Details", "详情"),
		fn: func() {
			st.viewerInfoOpen = !st.viewerInfoOpen
			a.invalidate()
		},
	})

	msgID := msg.MsgID
	actions = append(actions, viewerAction{
		key:   "tv-va-delete",
		icon:  iconTrash,
		label: tr(loc).Delete,
		fn: func() {
			a.dispatchAsync(func() {
				_ = a.state.DeleteMessage(context.Background(), msgID)
			})
			a.tvCloseViewer(st)
		},
	})

	mygoui.Row(c.Key("tv-viewer-bar-wrap")).
		Absolute().
		Left(0).
		Right(0).
		Bottom(44).
		Justify(mygoui.Center).
		Children(func() {
			mygoui.Row(c.Key("tv-viewer-bar")).
				Padding(7, 10).
				Gap(8).
				Radius(14).
				Background(mygoui.RGBA(15, 23, 42, 0.78)).
				Border(1, mygoui.RGBA(148, 163, 184, 0.28)).
				AlignItems(mygoui.Center).
				Children(func() {
					for col, act := range actions {
						fn := act.fn
						focused := a.tv.nav.Item(tvGroupOverlay, act.key, 1, col, fn)

						bg := mygoui.RGBA(0, 0, 0, 0)
						fg := mygoui.Hex("#F1F5F9")
						if focused {
							bg = mygoui.Hex("#F1F5F9")
							fg = mygoui.Hex("#0B1120")
						}

						btn := mygoui.Row(c.Key(act.key)).
							Height(34).
							Padding(0, 14).
							Gap(6).
							Radius(9).
							Background(bg).
							AlignItems(mygoui.Center).
							Cursor(mygoui.CursorPointer).
							Role(mygoui.RoleButton).
							Label(act.label).
							OnClick(func() {
								a.tv.nav.Focus(tvGroupOverlay, act.key)
								if fn != nil {
									fn()
								}
							})
						if focused {
							btn.Scale(1.06, 1.06)
						}
						btn.Children(func() {
							mygoui.Icon(c, act.icon).Size(14, 14).TextColor(fg)
							mygoui.Text(c, act.label).FontSize(13).FontWeight(600).TextColor(fg).NoWrap()
						})
					}
				})
		})
}
