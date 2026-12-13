package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// TestTVReadmeShots renders the Android TV screenshots used by the README and
// the landing page at 1920x1080 (960x540 dp at density 2), from demo data.
//
//	TAILCHAT_TV_README_SHOTS=docs/screenshots go test ./internal/ui -run TestTVReadmeShots
func TestTVReadmeShots(t *testing.T) {
	dir := os.Getenv("TAILCHAT_TV_README_SHOTS")
	if dir == "" {
		t.Skip("set TAILCHAT_TV_README_SHOTS to write README screenshots")
	}
	if !filepath.IsAbs(dir) {
		// go test runs in the package dir; resolve against the repo root.
		dir = filepath.Join("..", "..", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(tester *mygoui.Tester, name string) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tester.Image()); err != nil {
			t.Fatal(err)
		}
	}

	for _, lang := range []string{model.LanguageChinese, model.LanguageEnglish} {
		suffix := "-zh"
		tvName, note := "客厅电视", "周末去海边拍的，原图都在这里 🌊"
		if lang == model.LanguageEnglish {
			suffix = "-en"
			tvName, note = "Living Room TV", "Weekend beach trip, full-res photos are all here 🌊"
		}
		tmpDir := t.TempDir()
		setLang := func(api *mockAppAPI) {
			api.config.Language = lang
			api.identity.DeviceName = tvName
			api.identity.Platform = "android"
			api.config.DeviceName = tvName
		}

		// Messages: timeline with photos, video, a link, a transfer in progress.
		app, _, tester := newSeededTVTestApp(t, true, func(api *mockAppAPI) {
			setLang(api)
			seedTVRichTimeline(t, api, tmpDir)
			api.mu.Lock()
			api.messages = append(api.messages, model.Message{
				MsgID:          "msg-note",
				ChannelID:      model.DefaultChannelID,
				AuthorDeviceID: "dev-peer-002",
				AuthorName:     "iPhone 17 Pro",
				AuthorSeq:      9,
				Kind:           model.MessageKindText,
				TextBody:       note,
				CreatedAt:      time.Now().UnixMilli() - 30_000,
			})
			api.mu.Unlock()
		})
		tester.SetScale(2)
		time.Sleep(120 * time.Millisecond) // thumbnail decode
		tester.Frame()
		tvPress(tester, mygoui.KeyRight)
		app.tv.nav.Focus(tvGroupContent, "tv-msg-msg-img-2")
		tester.Frame()
		time.Sleep(80 * time.Millisecond)
		tester.Frame()
		save(tester, "tv-messages"+suffix)

		// Pair and Devices pages, rendered through the real TV shell.
		for _, page := range []struct {
			sec  tvSection
			name string
		}{{tvSectionPair, "tv-pair"}, {tvSectionDevices, "tv-devices"}} {
			pageApp, _, pageTester := newSeededTVTestApp(t, true, func(api *mockAppAPI) {
				seedTVDevices(api)
				setLang(api)
			})
			pageTester.SetScale(2)
			pageApp.tv.section = page.sec
			pageTester.Frame()
			tvPress(pageTester, mygoui.KeyRight)
			pageTester.Frame()
			save(pageTester, page.name+suffix)
		}
	}
}
