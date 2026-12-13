package ui

import (
	"context"
	"runtime"
	"strings"

	"tailchat/internal/model"
)

// apkInstallGOOS is a seam: only Android gets the system package installer.
var apkInstallGOOS = runtime.GOOS

const apkMimeType = "application/vnd.android.package-archive"

func isAPKFile(fb *model.FileBlob) bool {
	if fb == nil {
		return false
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(fb.FileName)), ".apk") ||
		strings.EqualFold(strings.TrimSpace(fb.MimeType), apkMimeType)
}

// canInstallAPK reports whether opening fb should launch the installer.
func (a *App) canInstallAPK(fb *model.FileBlob) bool {
	return a.installAPK != nil && isAPKFile(fb)
}

// findFileBlob returns the file of a message in the current view.
func (a *App) findFileBlob(blobHash string) *model.FileBlob {
	for _, m := range a.state.Snapshot().Messages {
		if m.File != nil && m.File.BlobHash == blobHash {
			fb := *m.File
			return &fb
		}
	}
	return nil
}

// markAPKAutoInstall remembers that the user chose to download an APK, so the
// installer opens by itself once the download is done. UI goroutine only.
func (a *App) markAPKAutoInstall(blobHash string) {
	if a.installAPK == nil || blobHash == "" {
		return
	}
	if !isAPKFile(a.findFileBlob(blobHash)) {
		return
	}
	if a.pendingAPKInstalls == nil {
		a.pendingAPKInstalls = make(map[string]bool)
	}
	a.pendingAPKInstalls[blobHash] = true
}

// launchCompletedAPKInstalls opens the installer once for each pending APK
// whose download has finished. Called every frame on the UI goroutine.
func (a *App) launchCompletedAPKInstalls(snap ViewSnapshot) {
	if len(a.pendingAPKInstalls) == 0 {
		return
	}
	for hash := range a.pendingAPKInstalls {
		task, ok := snap.Transfers[hash]
		if !ok || task.State != model.TransferDone {
			continue
		}
		delete(a.pendingAPKInstalls, hash)
		a.installAPKFile(&model.FileBlob{BlobHash: hash})
	}
}

// installAPKFile resolves the APK on disk and hands it to the installer.
func (a *App) installAPKFile(fb *model.FileBlob) {
	if a.installAPK == nil || fb == nil {
		return
	}
	fbCopy := *fb
	install := a.installAPK
	a.dispatchAsync(func() {
		loc := a.state.Locale()
		t := tr(loc)
		path, err := a.resolveFilePath(&fbCopy)
		if err != nil {
			a.state.SetToast(t.OpenFileFailedPref+err.Error(), true)
			return
		}
		needsPermission, err := install(context.Background(), path)
		if err != nil {
			a.state.SetToast(t.OpenFileFailedPref+err.Error(), true)
			return
		}
		if needsPermission {
			a.state.SetToast(tvText(loc,
				"Allow TailChat to install unknown apps, then come back and press Install again",
				"请允许 TailChat 安装未知应用，返回后再按一次「安装」"), false)
		}
	})
}
