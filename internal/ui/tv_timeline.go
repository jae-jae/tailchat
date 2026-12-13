package ui

import (
	"context"
	"fmt"
	"math"
	"strings"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// OWNER: track tv-main.

const (
	tvMaxTimelineMsgs = 200
	tvComposerKey     = "tv-composer"
)

// renderTVMessages renders the Messages section (timeline + composer) into
// the content area right of the rail.
func (a *App) renderTVMessages(c *mygoui.Context, snap ViewSnapshot, p *zenPalette) {
	st := tvLocal(c)
	loc := snap.Locale
	t := tr(loc)

	activeCh := snap.ActiveChannel()
	chName := ChannelDisplayName(activeCh, loc)
	activeChID := model.NormalizeChannelID(snap.ActiveChannelID)
	if st.lastChannelID != activeChID {
		st.lastChannelID = activeChID
		st.timelineScroll = mygoui.ScrollState{}
		st.scrolledInit = false
		st.lastTailID = ""
	}

	// Collect non-tombstone messages and cap at newest 200.
	visible := make([]model.Message, 0, min(len(snap.Messages), tvMaxTimelineMsgs))
	totalVisible := 0
	for _, m := range snap.Messages {
		if m.Kind == model.MessageKindTombstone {
			continue
		}
		totalVisible++
	}
	skip := 0
	if totalVisible > tvMaxTimelineMsgs {
		skip = totalVisible - tvMaxTimelineMsgs
	}
	for _, m := range snap.Messages {
		if m.Kind == model.MessageKindTombstone {
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		visible = append(visible, m)
	}

	var tailID string
	tailMine := false
	if len(visible) > 0 {
		tail := visible[len(visible)-1]
		tailID = tail.MsgID
		tailMine = snap.Identity.DeviceID != "" && tail.AuthorDeviceID == snap.Identity.DeviceID
	}
	if tailID != "" {
		nearBottom := st.timelineScroll.MaxY <= 0 || (st.timelineScroll.MaxY-st.timelineScroll.Y) < 160
		// A new message from another device only follows the bottom when the
		// user is already there; one this TV just sent always shows.
		if !st.scrolledInit || (tailID != st.lastTailID && (nearBottom || tailMine)) {
			st.timelineScroll.Y = math.MaxFloat32
			st.scrolledInit = true
		}
		st.lastTailID = tailID
		// While typing, the IME bar shrinks the window; keep the newest
		// message above the composer instead of letting it slide under.
		if a.tv.composerEditing {
			st.timelineScroll.Y = math.MaxFloat32
		}
	}

	// Header: # <channel name> + count + connectivity summary.
	dotColor, _, _, _ := channelStatusColors(p, snap)
	connTxt := snap.ChannelConnectivityTxt
	if connTxt == "" {
		connTxt = snap.ConnectivityTxt
	}
	countTxt := fmt.Sprintf(tvText(loc, "%d messages", "共 %d 条"), totalVisible)
	if totalVisible == 1 && loc != LocaleZH {
		countTxt = "1 message"
	}

	mygoui.Row(c.Key("tv-msg-header")).
		FillWidth().
		Padding(0, 18).
		AlignItems(mygoui.Center).
		Gap(10).
		Margin(0, 0, 10, 0).
		Children(func() {
			mygoui.Text(c, "# "+chName).
				FontSize(tvFontTitle).
				Bold().
				TextColor(p.Ink).
				NoWrap()
			mygoui.Text(c, countTxt).
				FontSize(tvFontMeta).
				TextColor(p.InkSecondary).
				NoWrap()
			mygoui.Spacer(c)
			if connTxt != "" {
				mygoui.Row(c).Gap(6).AlignItems(mygoui.Center).Children(func() {
					mygoui.Box(c).Size(7, 7).Radius(3.5).Background(dotColor).Shrink(0)
					mygoui.Text(c, connTxt).
						FontSize(tvFontMeta).
						TextColor(p.InkSecondary).
						NoWrap()
				})
			}
		})

	// Prefer the newest message when entering content from the rail.
	if tailID != "" {
		a.tv.nav.PreferContent(tvMsgCardKey(tailID))
	} else {
		a.tv.nav.PreferContent(tvComposerKey)
	}

	// Timeline scroll area.
	scroll := mygoui.Scroll(c.Key("tv-timeline-scroll")).
		TrackScroll(&st.timelineScroll).
		Grow(1).
		MinHeight(0).
		FillWidth()

	scroll.Children(func() {
		mygoui.Column(c).
			FillWidth().
			Padding(10, 18, 12, 18).
			Gap(tvRowGap).
			Children(func() {
				if len(visible) == 0 {
					a.renderTVEmptyTimeline(c, snap, p, t)
					return
				}
				for i, msg := range visible {
					a.renderTVMessageRow(c, snap, p, msg, i)
				}
			})
	})

	// Composer pill at the bottom of the content column.
	a.renderTVComposer(c, snap, p, st, chName, len(visible))
}

func tvMsgCardKey(msgID string) string {
	return "tv-msg-" + msgID
}

func (a *App) renderTVEmptyTimeline(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, t uiStrings) {
	activeCh := snap.ActiveChannel()
	title := t.EmptyTitle
	// The desktop copy talks about dropping files and a top-right Pair button,
	// neither of which exists on a TV.
	subtitle := tvText(snap.Locale,
		"Messages and files from your other devices appear here. Open Pair Device in the menu to add a phone or computer.",
		"其他设备发来的消息和文件会显示在这里。在左侧菜单打开“配对新设备”来添加手机或电脑。")
	icon := iconLaptop
	if !activeCh.IsDefault && activeCh.ChannelID != model.DefaultChannelID {
		title = fmt.Sprintf(t.ChannelEmptyTitleF, ChannelDisplayName(activeCh, snap.Locale))
		subtitle = t.ChannelEmptySubtitle
		icon = iconHash
	}
	mygoui.Column(c.Key("tv-empty-timeline")).
		FillWidth().
		Padding(24, 24).
		Gap(8).
		Radius(tvRadius).
		Background(p.Surface).
		Border(1, p.Border).
		AlignItems(mygoui.Center).
		Children(func() {
			mygoui.Icon(c, icon).Size(24, 24).TextColor(p.InkMuted)
			mygoui.Text(c, title).FontSize(tvFontBody).FontWeight(600).TextColor(p.Ink)
			mygoui.Text(c, subtitle).FontSize(tvFontMeta).TextColor(p.InkSecondary)
		})
}

func (a *App) renderTVMessageRow(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, msg model.Message, row int) {
	loc := snap.Locale
	t := tr(loc)

	sender := strings.TrimSpace(msg.AuthorName)
	if snap.Identity.DeviceID != "" && msg.AuthorDeviceID == snap.Identity.DeviceID {
		if sender == "" {
			sender = t.ThisDevice
		}
	} else if sender == "" {
		sender = shortID(msg.AuthorDeviceID)
	}
	ts := FormatTimestamp(msg.CreatedAt)

	cardKey := tvMsgCardKey(msg.MsgID)
	onCardSelect := a.tvCardSelectAction(snap, msg, cardKey)
	focused := a.tv.nav.Item(tvGroupContent, cardKey, row, 0, onCardSelect)

	cardLabel := sender
	if msg.Kind == model.MessageKindText && msg.TextBody != "" {
		cardLabel = msg.TextBody
	} else if msg.File != nil && msg.File.FileName != "" {
		cardLabel = msg.File.FileName
	}

	card := mygoui.Row(c.Key(cardKey)).
		FillWidth().
		Padding(11, 14).
		Gap(12).
		Radius(tvRadius).
		Background(p.Surface).
		AlignItems(mygoui.Center).
		Cursor(mygoui.CursorPointer).
		Role(mygoui.RoleButton).
		Label(cardLabel).
		OnClick(func() {
			a.tv.nav.Focus(tvGroupContent, cardKey)
			if onCardSelect != nil {
				onCardSelect()
			}
		})

	tvFocusStyle(card, p, focused)
	if focused && a.tv.nav.Moved() {
		card.ScrollIntoView()
	}

	card.Children(func() {
		// Left column: sender + timestamp.
		mygoui.Column(c).
			Width(96).
			Shrink(0).
			Gap(2).
			Children(func() {
				mygoui.Text(c, sender).
					FontSize(13.5).
					FontWeight(600).
					TextColor(p.Ink).
					FillWidth().
					SingleLine()
				if ts != "" {
					mygoui.Text(c, ts).
						FontSize(tvFontMeta).
						TextColor(p.InkMuted).
						FillWidth().
						SingleLine()
				}
			})

		// Middle body / media preview + Right action buttons.
		switch msg.Kind {
		case model.MessageKindText:
			mygoui.Text(c, msg.TextBody).
				FontSize(tvFontBody).
				TextColor(p.Ink).
				Grow(1).
				MinWidth(0).
				Wrap()
			body := msg.TextBody
			mygoui.Row(c).Gap(8).AlignItems(mygoui.Center).Shrink(0).Children(func() {
				a.renderTVActionButton(c, p, row, 1, "tv-copy-"+msg.MsgID, iconCopy, tvText(loc, "Copy", "复制"), false, func() {
					a.tvCopyText(body)
				})
				if url := tvExtractSingleURL(body); url != "" {
					a.renderTVActionButton(c, p, row, 2, "tv-open-url-"+msg.MsgID, iconExternalLink, tvText(loc, "Open Link", "打开链接"), false, func() {
						a.triggerOpenExternalURL(url)
					})
				}
			})

		case model.MessageKindFile:
			a.renderTVFileRowContent(c, snap, p, msg, row)
		}
	})
}

func (a *App) tvCardSelectAction(snap ViewSnapshot, msg model.Message, cardKey string) func() {
	switch msg.Kind {
	case model.MessageKindText:
		if msg.TextBody == "" {
			return nil
		}
		body := msg.TextBody
		return func() {
			a.tvCopyText(body)
		}
	case model.MessageKindFile:
		fb := msg.File
		if fb == nil {
			return nil
		}
		task, hasTask := snap.Transfers[fb.BlobHash]
		isLocal := fb.LocalPath != "" || (hasTask && task.State == model.TransferDone)
		kind := ClassifyMedia(fb.FileName, fb.MimeType)
		switch kind {
		case MediaImage, MediaAnimated, MediaVideo:
			msgID := msg.MsgID
			return func() {
				a.tv.nav.Focus(tvGroupContent, cardKey)
				a.tvOpenViewer(snap, msgID)
			}
		case MediaAudio:
			if isLocal && fb.LocalPath != "" {
				msgID := msg.MsgID
				localPath := fb.LocalPath
				return func() {
					a.dispatchAsync(func() {
						if err := a.audio.Toggle(msgID, localPath); err != nil {
							a.state.SetToast(tr(a.state.Locale()).AudioPlayFailPref+err.Error(), true)
						}
					})
				}
			}
			blobHash, fileSize := fb.BlobHash, fb.FileSize
			return func() {
				a.startDownload(blobHash, fileSize)
			}
		default:
			if isLocal {
				fbCopy := *fb
				return func() {
					a.openFileDirectly(&fbCopy)
				}
			}
			blobHash, fileSize := fb.BlobHash, fb.FileSize
			return func() {
				a.startDownload(blobHash, fileSize)
			}
		}
	}
	return nil
}

func (a *App) renderTVFileRowContent(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, msg model.Message, row int) {
	loc := snap.Locale
	t := tr(loc)
	fb := msg.File
	if fb == nil {
		mygoui.Text(c, t.FilePrefix+shortID(msg.BlobHash)).
			FontSize(tvFontBody).
			TextColor(p.InkMuted).
			Grow(1).
			MinWidth(0)
		return
	}

	task, hasTask := snap.Transfers[fb.BlobHash]
	isLocal := fb.LocalPath != "" || (hasTask && task.State == model.TransferDone)
	showProgress := hasTask && (task.State == model.TransferRunning ||
		task.State == model.TransferQueued ||
		task.State == model.TransferPaused ||
		task.State == model.TransferFailed)
	kind := ClassifyMedia(fb.FileName, fb.MimeType)

	// Thumbnail / icon badge on left of media block.
	a.renderTVMediaThumb(c, p, msg, fb, kind, isLocal)

	// Title + metadata + progress bar.
	meta := tvMediaMetaLine(loc, t, fb, kind, isLocal, hasTask, task)
	mygoui.Column(c).
		Grow(1).
		MinWidth(0).
		Gap(4).
		Children(func() {
			mygoui.Text(c, fb.FileName).
				FontSize(tvFontBody).
				FontWeight(600).
				TextColor(p.Ink).
				FillWidth().
				SingleLine()
			mygoui.Text(c, meta).
				FontSize(tvFontMeta).
				TextColor(p.InkSecondary).
				FillWidth().
				SingleLine()

			if showProgress {
				pct := max(float32(0), min(float32(1), float32(task.Progress())))
				barColor := p.Accent
				if task.State == model.TransferPaused {
					barColor = p.InkMuted
				} else if task.State == model.TransferFailed {
					barColor = p.Danger
				}
				mygoui.Row(c).
					Height(5).
					FillWidth().
					MaxWidth(200).
					Radius(99).
					Background(p.ProgressTrack).
					Clip().
					Children(func() {
						mygoui.Box(c).
							Height(5).
							WidthPercent(pct * 100).
							Radius(99).
							Background(barColor)
					})
			} else if kind == MediaAudio && isLocal && fb.LocalPath != "" {
				aud := a.audio.Snapshot(msg.MsgID)
				if aud.Duration > 0 {
					pct := max(float32(0), min(float32(1), float32(aud.Position)/float32(aud.Duration)))
					mygoui.Row(c).
						Height(5).
						FillWidth().
						MaxWidth(200).
						Radius(99).
						Background(p.ProgressTrack).
						Clip().
						Children(func() {
							mygoui.Box(c).
								Height(5).
								WidthPercent(pct * 100).
								Radius(99).
								Background(p.Accent)
						})
				}
			}
		})

	// Action buttons (cols 1..).
	a.renderTVTransferActionButtons(c, snap, p, msg, fb, kind, isLocal, hasTask, task, row)
}

func (a *App) renderTVMediaThumb(c *mygoui.Context, p *zenPalette, msg model.Message, fb *model.FileBlob, kind MediaKind, isLocal bool) {
	switch kind {
	case MediaImage, MediaAnimated:
		const w, h float32 = 84, 68
		var imgSrc mygoui.ImageSource
		var player *mygoui.VideoPlayer
		if isLocal && fb.LocalPath != "" {
			if kind == MediaAnimated {
				if anim := a.media.GetAnimated(fb.BlobHash, fb.LocalPath); anim != nil && anim.state == mediaReady {
					player = anim.player
					imgSrc = anim.fallback
				}
			} else {
				if entry := a.media.GetImage(fb.BlobHash, fb.LocalPath, chatThumbMaxSide); entry != nil && entry.state == mediaReady {
					imgSrc = entry.src
				}
			}
		}
		mygoui.Row(c).
			Size(w, h).
			Radius(8).
			Background(p.SurfaceSubtle).
			Border(1, p.Border).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Clip().
			Children(func() {
				switch {
				case player != nil:
					mygoui.Video(c, player).Size(w, h).Fit(mygoui.Cover)
				case imgSrc != nil:
					mygoui.Image(c, imgSrc).Size(w, h).Fit(mygoui.Cover)
				default:
					mygoui.Icon(c, iconImage).Size(24, 24).TextColor(p.Accent)
				}
			})

	case MediaVideo:
		const w, h float32 = 136, 76
		var posterSrc mygoui.ImageSource
		if isLocal && fb.LocalPath != "" {
			if poster := a.media.GetVideoPoster(fb.BlobHash, fb.LocalPath); poster != nil && poster.state == mediaReady {
				posterSrc = poster.src
			}
		}
		mygoui.Row(c).
			Size(w, h).
			Radius(8).
			Background(mygoui.Hex("#0F172A")).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Clip().
			Children(func() {
				if posterSrc != nil {
					mygoui.Image(c, posterSrc).
						Absolute().
						Top(0).Left(0).
						Size(w, h).
						Fit(mygoui.Cover)
				}
				mygoui.Box(c).
					Absolute().
					Top(0).Left(0).Right(0).Bottom(0).
					Background(mygoui.RGBA(15, 23, 42, 0.28))
				mygoui.Row(c).
					Size(30, 30).
					Radius(15).
					Background(mygoui.RGBA(15, 23, 42, 0.72)).
					Border(1, mygoui.RGBA(255, 255, 255, 0.65)).
					Justify(mygoui.Center).
					AlignItems(mygoui.Center).
					Children(func() {
						mygoui.Icon(c, iconPlay).Size(13, 13).TextColor(p.SelfBubbleInk)
					})
			})

	case MediaAudio:
		aud := a.audio.Snapshot(msg.MsgID)
		ic := iconMusic
		if isLocal && aud.Playing {
			ic = iconPause
		}
		mygoui.Row(c).
			Size(52, 52).
			Radius(10).
			Background(p.AccentSoft).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Children(func() {
				mygoui.Icon(c, ic).Size(22, 22).TextColor(p.Accent)
			})

	default:
		ext, tileBg, tileFg := zenFileTileColors(fb.FileName, p.Dark)
		mygoui.Row(c).
			Size(52, 52).
			Radius(10).
			Background(tileBg).
			Justify(mygoui.Center).
			AlignItems(mygoui.Center).
			Shrink(0).
			Children(func() {
				mygoui.Text(c, ext).
					FontSize(tvFontMeta).
					Bold().
					TextColor(tileFg).
					NoWrap()
			})
	}
}

func tvMediaMetaLine(loc Locale, t uiStrings, fb *model.FileBlob, kind MediaKind, isLocal, hasTask bool, task model.TransferTask) string {
	kindLabel := tvText(loc, "File", "文件")
	switch kind {
	case MediaImage, MediaAnimated:
		kindLabel = tvText(loc, "Image", "图片")
	case MediaVideo:
		kindLabel = tvText(loc, "Video", "视频")
	case MediaAudio:
		kindLabel = tvText(loc, "Audio", "音频")
	}
	sizeStr := FormatBytes(fb.FileSize)
	switch {
	case hasTask && (task.State == model.TransferRunning || task.State == model.TransferQueued):
		return fmt.Sprintf("%s · %s %d%%", kindLabel, tvText(loc, "Receiving", "正在接收"), int(task.Progress()*100))
	case hasTask && task.State == model.TransferPaused:
		return fmt.Sprintf("%s · %s", kindLabel, fmt.Sprintf(t.TransferPausedF, FormatBytes(task.BytesDone), FormatBytes(task.BytesTotal)))
	case hasTask && task.State == model.TransferFailed:
		return fmt.Sprintf("%s · %s", kindLabel, fmt.Sprintf(t.TransferFailedF, sizeStr))
	case isLocal:
		return fmt.Sprintf("%s · %s · %s", kindLabel, sizeStr, tvText(loc, "Downloaded", "已下载"))
	default:
		return fmt.Sprintf("%s · %s", kindLabel, formatSeedersMeta(loc, sizeStr, len(fb.Seeders)))
	}
}

func (a *App) renderTVTransferActionButtons(
	c *mygoui.Context,
	snap ViewSnapshot,
	p *zenPalette,
	msg model.Message,
	fb *model.FileBlob,
	kind MediaKind,
	isLocal, hasTask bool,
	task model.TransferTask,
	row int,
) {
	loc := snap.Locale
	t := tr(loc)
	blobHash := fb.BlobHash
	fileSize := fb.FileSize

	mygoui.Row(c).Gap(8).AlignItems(mygoui.Center).Shrink(0).Children(func() {
		switch {
		case hasTask && (task.State == model.TransferRunning || task.State == model.TransferQueued):
			a.renderTVActionButton(c, p, row, 1, "tv-pause-"+msg.MsgID, iconPause, t.Pause, false, func() {
				a.pauseTransfer(blobHash)
			})
			a.renderTVActionButton(c, p, row, 2, "tv-cancel-"+msg.MsgID, iconX, t.Cancel, false, func() {
				a.cancelTransfer(blobHash)
			})

		case hasTask && task.State == model.TransferPaused:
			a.renderTVActionButton(c, p, row, 1, "tv-resume-"+msg.MsgID, iconPlay, t.Resume, true, func() {
				a.startDownload(blobHash, fileSize)
			})
			a.renderTVActionButton(c, p, row, 2, "tv-cancel-"+msg.MsgID, iconX, t.Cancel, false, func() {
				a.cancelTransfer(blobHash)
			})

		case hasTask && task.State == model.TransferFailed:
			a.renderTVActionButton(c, p, row, 1, "tv-retry-"+msg.MsgID, iconRefreshCw, t.RetryDownload, true, func() {
				a.startDownload(blobHash, fileSize)
			})

		case !isLocal:
			a.renderTVActionButton(c, p, row, 1, "tv-dl-"+msg.MsgID, iconDownload, tvText(loc, "Download", "下载"), true, func() {
				a.startDownload(blobHash, fileSize)
			})

		case kind == MediaVideo:
			fbCopy := *fb
			a.renderTVActionButton(c, p, row, 1, "tv-play-"+msg.MsgID, iconPlay, tvText(loc, "Play", "播放"), true, func() {
				a.openFileDirectly(&fbCopy)
			})

		case kind == MediaImage || kind == MediaAnimated:
			msgID := msg.MsgID
			a.renderTVActionButton(c, p, row, 1, "tv-view-"+msg.MsgID, iconImage, tvText(loc, "View", "查看"), false, func() {
				a.tvOpenViewer(snap, msgID)
			})

		case kind == MediaAudio:
			aud := a.audio.Snapshot(msg.MsgID)
			label := t.PlayAudio
			ic := iconPlay
			if aud.Playing {
				label = t.PauseAudio
				ic = iconPause
			}
			msgID := msg.MsgID
			localPath := fb.LocalPath
			a.renderTVActionButton(c, p, row, 1, "tv-aud-"+msg.MsgID, ic, label, true, func() {
				a.dispatchAsync(func() {
					if err := a.audio.Toggle(msgID, localPath); err != nil {
						a.state.SetToast(tr(a.state.Locale()).AudioPlayFailPref+err.Error(), true)
					}
				})
			})

		case a.canInstallAPK(fb):
			fbCopy := *fb
			a.renderTVActionButton(c, p, row, 1, "tv-install-"+msg.MsgID, iconDownload, tvText(loc, "Install", "安装"), true, func() {
				a.installAPKFile(&fbCopy)
			})

		default:
			fbCopy := *fb
			a.renderTVActionButton(c, p, row, 1, "tv-open-"+msg.MsgID, iconFolderOpen, t.OpenFile, false, func() {
				a.openFileDirectly(&fbCopy)
			})
		}
	})
}

func (a *App) renderTVActionButton(
	c *mygoui.Context,
	p *zenPalette,
	row, col int,
	key string,
	svg *mygoui.SVG,
	label string,
	primary bool,
	action func(),
) {
	focused := a.tv.nav.Item(tvGroupContent, key, row, col, action)

	bg := p.SurfaceSubtle
	fg := p.Ink
	if primary {
		bg = p.AccentSolid
		fg = p.SelfBubbleInk
	}

	btn := mygoui.Row(c.Key(key)).
		Height(32).
		Padding(0, 12).
		Gap(6).
		Radius(8).
		Background(bg).
		Justify(mygoui.Center).
		AlignItems(mygoui.Center).
		Shrink(0).
		Cursor(mygoui.CursorPointer).
		Role(mygoui.RoleButton).
		Label(label).
		OnClick(func() {
			a.tv.nav.Focus(tvGroupContent, key)
			if action != nil {
				action()
			}
		})

	tvFocusStyle(btn, p, focused)
	if focused && a.tv.nav.Moved() {
		btn.ScrollIntoView()
	}

	btn.Children(func() {
		if svg != nil {
			mygoui.Icon(c, svg).Size(14, 14).TextColor(fg)
		}
		mygoui.Text(c, label).
			FontSize(13).
			FontWeight(600).
			TextColor(fg).
			NoWrap()
	})
}

func (a *App) renderTVComposer(c *mygoui.Context, snap ViewSnapshot, p *zenPalette, st *tvLocalState, chName string, row int) {
	loc := snap.Locale
	t := tr(loc)

	enterEdit := func() {
		a.tv.composerEditing = true
		st.composerRef.Focus()
		a.invalidate()
	}
	focused := a.tv.nav.Item(tvGroupContent, tvComposerKey, row, 0, enterEdit)

	placeholder := fmt.Sprintf(
		tvText(loc, "Send message to # %s… (press OK to type)", "发送消息到 # %s…（按 OK 唤起输入法）"),
		chName,
	)

	var pill, in mygoui.Element
	mygoui.Box(c).FillWidth().Padding(6, 18, 0, 18).Children(func() {
		pill = mygoui.Row(c.Key(tvComposerKey)).
			FillWidth().
			Height(42).
			Padding(0, 14).
			Gap(10).
			Radius(21).
			Background(p.Surface).
			AlignItems(mygoui.Center).
			Cursor(mygoui.CursorPointer).
			Role(mygoui.RoleButton).
			Label(placeholder).
			OnClick(func() {
				a.tv.nav.Focus(tvGroupContent, tvComposerKey)
				enterEdit()
			})

		if focused || a.tv.composerEditing {
			tvFocusStyle(pill, p, true)
		} else {
			pill.Border(1, p.BorderStrong)
		}
		if focused && a.tv.nav.Moved() {
			pill.ScrollIntoView()
		}

		pill.Children(func() {
			iconColor := p.InkMuted
			if a.tv.composerEditing {
				iconColor = p.Accent
			}
			mygoui.Icon(c, tvIconKeyboard).Size(16, 16).TextColor(iconColor)

			in = mygoui.TextInputBase(c.Key("tv-composer-input"), &a.tv.composerText).
				Placeholder(placeholder).
				Label(t.ComposerLabel).
				Bind(&st.composerRef).
				FocusBind(&a.tv.composerEditing, true).
				TabStop(false).
				Grow(1).
				MinWidth(0).
				FontSize(tvFontBody).
				TextColor(p.Ink)

			canSend := strings.TrimSpace(a.tv.composerText) != ""
			sendBg := p.SurfaceSubtle
			sendFg := p.InkMuted
			if canSend {
				sendBg = p.AccentSolid
				sendFg = p.SelfBubbleInk
			}
			mygoui.Row(c.Key("tv-composer-send")).
				Size(28, 28).
				Radius(14).
				Background(sendBg).
				Justify(mygoui.Center).
				AlignItems(mygoui.Center).
				Shrink(0).
				Cursor(mygoui.CursorPointer).
				Role(mygoui.RoleButton).
				Label(t.Send).
				OnClick(func() {
					a.tvSubmitComposer()
					a.tv.composerEditing = false
				}).
				Children(func() {
					mygoui.Icon(c, iconArrowUp).Size(14, 14).TextColor(sendFg)
				})
		})
	})

	if in.Submitted() {
		a.tvSubmitComposer()
		a.tv.composerEditing = false
		a.invalidate()
	}
}

func (a *App) tvSubmitComposer() {
	text := strings.TrimSpace(a.tv.composerText)
	if text == "" {
		return
	}
	a.tv.composerText = ""
	a.dispatchAsync(func() {
		_ = a.state.SendText(context.Background(), text)
	})
}

// tvCopyText copies a message's text and confirms it with a toast.
func (a *App) tvCopyText(text string) {
	if a.writeClipboardText == nil {
		return
	}
	loc := a.state.Locale()
	if err := a.writeClipboardText(text, false); err != nil {
		a.state.SetToast(tr(loc).CopyFailedPref+err.Error(), true)
		return
	}
	a.state.SetToast(tvText(loc, "Text copied to clipboard", "文本已复制到剪贴板"), false)
}

func tvExtractSingleURL(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\n\r") {
		return ""
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return trimmed
	}
	return ""
}
