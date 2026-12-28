package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"rsc.io/qr"

	"bili23-mygo/internal/additional"
	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
	"bili23-mygo/internal/download"
	"bili23-mygo/internal/store"
)

func newTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Load(dir)
	cfg.ProxyMode = config.ProxyDisabled
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	client := bilibili.NewClient(cfg)
	a := newApp(cfg, client, st)
	t.Cleanup(func() { a.dm.Shutdown() })
	return a
}

// Navigating between sidebar destinations updates the active page cleanly in both light and dark modes.
func TestSidebarNavigationAndTheme(t *testing.T) {
	a := newTestApp(t)
	tr := ui.NewTester(a.view, 1220, 800)

	if a.page != pageParse {
		t.Fatalf("initial page = %v, want pageParse", a.page)
	}
	if err := tr.Click("下载管理"); err != nil {
		t.Fatalf("click 下载管理: %v", err)
	}
	if a.page != pageDownloading {
		t.Fatalf("page = %v, want pageDownloading", a.page)
	}
	if err := tr.Click("已完成"); err != nil {
		t.Fatalf("click 已完成: %v", err)
	}
	if a.page != pageCompleted {
		t.Fatalf("page = %v, want pageCompleted", a.page)
	}
	if err := tr.Click("历史与日志"); err != nil {
		t.Fatalf("click 历史与日志: %v", err)
	}
	if a.page != pageHistory {
		t.Fatalf("page = %v, want pageHistory", a.page)
	}
	if err := tr.Click("设置"); err != nil {
		t.Fatalf("click 设置: %v", err)
	}
	if a.page != pageSettings {
		t.Fatalf("page = %v, want pageSettings", a.page)
	}
	tr.SetDark(true)
	tr.Frame()
}

// Sidebar drops the legacy speed/FFmpeg telemetry strip and exposes a quick appearance toggle.
func TestSidebarThemeToggle(t *testing.T) {
	a := newTestApp(t)
	tr := ui.NewTester(a.view, 1220, 800)

	if tr.HasText("空闲中") || tr.HasText("FFmpeg") {
		t.Fatalf("expected sidebar telemetry strip removed")
	}
	for _, want := range []string{"light", "dark", "system"} {
		if err := tr.Click("切换外观"); err != nil {
			t.Fatalf("click 切换外观: %v", err)
		}
		if got := a.cfg.Snapshot().Appearance; got != want {
			t.Fatalf("appearance = %q, want %q", got, want)
		}
		tr.Frame()
	}
}

// Sidebar never displays a count badge on 已完成 and only counts actively downloading/queued tasks on 下载管理.
func TestSidebarBadgesOnlyShowDownloadingCount(t *testing.T) {
	got := countDownloadingTasks([]download.Task{
		{ID: "1", Status: download.StatusDownloading},
		{ID: "2", Status: download.StatusQueued},
		{ID: "3", Status: download.StatusMerging},
		{ID: "4", Status: download.StatusPaused},
		{ID: "5", Status: download.StatusFailed},
		{ID: "6", Status: download.StatusFFmpegFailed},
	})
	if got != 3 {
		t.Fatalf("countDownloadingTasks = %d, want 3", got)
	}

	dir := t.TempDir()
	cfg := config.Load(dir)
	cfg.DownloadPath = dir
	cfg.ProxyMode = config.ProxyDisabled
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	_ = st.SaveTasks("tasks.json", []*download.Task{
		{ID: "p1", Title: "已暂停任务", Status: download.StatusPaused, DownloadDir: dir},
		{ID: "f1", Title: "失败任务", Status: download.StatusFailed, DownloadDir: dir},
	})
	_ = st.SaveTasks("completed.json", []*download.Task{
		{ID: "c1", Title: "完成1", Status: download.StatusCompleted, DownloadDir: dir},
		{ID: "c2", Title: "完成2", Status: download.StatusCompleted, DownloadDir: dir},
		{ID: "c3", Title: "完成3", Status: download.StatusCompleted, DownloadDir: dir},
		{ID: "c4", Title: "完成4", Status: download.StatusCompleted, DownloadDir: dir},
		{ID: "c5", Title: "完成5", Status: download.StatusCompleted, DownloadDir: dir},
		{ID: "c6", Title: "完成6", Status: download.StatusCompleted, DownloadDir: dir},
		{ID: "c7", Title: "完成7", Status: download.StatusCompleted, DownloadDir: dir},
	})
	a := newApp(cfg, bilibili.NewClient(cfg), st)
	t.Cleanup(func() { a.dm.Shutdown() })

	tr := ui.NewTester(a.view, 1220, 800)
	for _, txt := range tr.Texts() {
		if txt == "7" || txt == "2" {
			t.Fatalf("unexpected sidebar badge count %q rendered for completed or paused/failed tasks (texts: %v)", txt, tr.Texts())
		}
	}
}

// Parse results display selection controls, downloaded markers, and codec fallback preview banners.
func TestParseViewSelectionAndFallbackPreview(t *testing.T) {
	a := newTestApp(t)
	a.parseResult = &bilibili.ParseResult{
		Title:      "测试合集",
		Category:   "视频合集",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/BV1xx411c7mD",
		Episodes: []*bilibili.Episode{
			{
				Attribute:         bilibili.AttrVideo | bilibili.AttrCollection,
				BVID:              "BV1xx411c7mD",
				CID:               101,
				Title:             "第一集测试视频",
				Number:            "1",
				Duration:          185,
				InDownloadHistory: true,
			},
			{
				Attribute: bilibili.AttrVideo | bilibili.AttrCollection,
				BVID:      "BV1xx411c7mD",
				CID:       102,
				Title:     "第二集测试视频",
				Number:    "2",
				Duration:  240,
			},
		},
	}
	a.previewSel = &bilibili.ResolvedSelection{
		MediaType:          bilibili.MediaDASH,
		RequestedQualityID: bilibili.VideoQuality4K,
		ActualQualityID:    bilibili.VideoQuality4K,
		RequestedCodecID:   bilibili.VideoCodecAV1,
		ActualCodecID:      bilibili.VideoCodecHEVC,
		CodecFallback:      true,
		ActualAudioID:      bilibili.AudioQualityHiRes,
		Video:              &bilibili.VideoStream{Width: 3840, Height: 2160, FrameRate: "60"},
		Audio:              &bilibili.AudioStream{QualityID: bilibili.AudioQualityHiRes},
		EstimatedVideoSize: 120 << 20,
		EstimatedAudioSize: 25 << 20,
	}

	tr := ui.NewTester(a.view, 1220, 800)

	if !tr.HasText("✓ 已下载") {
		t.Fatalf("expected downloaded marker badge in parse list")
	}
	if !tr.HasText("所选 AV1 不可用，将回退至 HEVC") {
		t.Fatalf("expected codec fallback warning chip")
	}
	if err := tr.Click("选未下载"); err != nil {
		t.Fatalf("click 选未下载: %v", err)
	}
	if a.parseResult.Episodes[0].Selected || !a.parseResult.Episodes[1].Selected {
		t.Fatalf("expected only undownloaded episode selected: [0]=%v [1]=%v",
			a.parseResult.Episodes[0].Selected, a.parseResult.Episodes[1].Selected)
	}
}

// Parse main interface shows URL input, Parse button, and parse history;
// dedicated preview page hides URL input and returns cleanly to main interface on Back.
func TestParseHomeAndDedicatedPreviewBackNavigation(t *testing.T) {
	a := newTestApp(t)
	a.store.AddParseHistory("BanG Dream! It's MyGO!!!!! 全集精讲", "https://www.bilibili.com/video/BV1MyGoMultiP", "分P视频")
	a.store.AddParseHistory("黑神话：钟馗 实机演示", "https://www.bilibili.com/video/BV1sHePzWEbG", "投稿视频")

	tr := ui.NewTester(a.view, 1220, 800)

	// Main interface shows input box, parse button, and parse history
	if !tr.HasText("解析下载") || !tr.HasText("解析历史") || !tr.HasText("BanG Dream! It's MyGO!!!!! 全集精讲") {
		t.Fatalf("expected parse home view to display heading and parse history, got texts: %v", tr.Texts())
	}
	if _, ok := tr.Find("链接输入框"); !ok {
		t.Fatalf("expected URL input field visible on parse home view")
	}
	if _, ok := tr.Find("解析"); !ok {
		t.Fatalf("expected 解析 button visible on parse home view")
	}
	if tr.HasText("返回") {
		t.Fatalf("expected no 返回 button on parse home view")
	}

	// Simulate entering dedicated preview page after parsing
	a.parseResult = &bilibili.ParseResult{
		Title:      "黑神话：钟馗 实机演示",
		Category:   "投稿视频",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/BV1sHePzWEbG",
		Episodes: []*bilibili.Episode{
			{
				Attribute: bilibili.AttrVideo | bilibili.AttrNormal,
				BVID:      "BV1sHePzWEbG",
				CID:       1,
				Title:     "黑神话：钟馗 实机演示",
				Number:    "1",
				Duration:  245,
				Uploader:  "游戏科学",
				PubTime:   1772841600,
				Selected:  true,
			},
		},
	}
	tr.Frame()

	// Dedicated preview page shows Back button and hides URL input & parse history
	if _, ok := tr.Find("返回"); !ok {
		t.Fatalf("expected 返回 button visible on dedicated preview page")
	}
	if _, ok := tr.Find("链接输入框"); ok {
		t.Fatalf("expected URL input hidden on dedicated preview page")
	}
	if tr.HasText("解析历史") {
		t.Fatalf("expected parse history hidden on dedicated preview page")
	}

	// Clicking 返回 returns cleanly to Parse main interface
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回: %v", err)
	}
	if a.parseResult != nil {
		t.Fatalf("expected parseResult cleared after clicking 返回")
	}
	if !tr.HasText("解析历史") || !tr.HasText("BanG Dream! It's MyGO!!!!! 全集精讲") {
		t.Fatalf("expected parse history visible again after returning to parse home")
	}
	if _, ok := tr.Find("链接输入框"); !ok {
		t.Fatalf("expected URL input visible again after returning to parse home")
	}
}

// Multi-part videos (分P视频) display BVID, uploader, and publish date once in the hero header
// rather than repeating them on every single part row.
func TestParsePreviewMultiPartDeduplicatesRowMeta(t *testing.T) {
	a := newTestApp(t)
	pubTS := int64(1772841600)
	pubDate := formatDate(pubTS)
	a.parseResult = &bilibili.ParseResult{
		Title:      "BanG Dream! It's MyGO!!!!! 全集精讲",
		Category:   "分P视频",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/BV1MyGoMultiP",
		Episodes: []*bilibili.Episode{
			{
				Attribute:   bilibili.AttrVideo | bilibili.AttrPart,
				BVID:        "BV1MyGoMultiP",
				CID:         1001,
				PartNumber:  1,
				Number:      "1",
				Title:       "01 乐队初次排练",
				ParentTitle: "BanG Dream! It's MyGO!!!!! 全集精讲",
				Duration:    1420,
				Uploader:    "邦邦研究院",
				PubTime:     pubTS,
				Selected:    true,
			},
			{
				Attribute:   bilibili.AttrVideo | bilibili.AttrPart,
				BVID:        "BV1MyGoMultiP",
				CID:         1002,
				PartNumber:  2,
				Number:      "2",
				Title:       "02 春日影现场解析",
				ParentTitle: "BanG Dream! It's MyGO!!!!! 全集精讲",
				Duration:    1580,
				Uploader:    "邦邦研究院",
				PubTime:     pubTS,
			},
			{
				Attribute:   bilibili.AttrVideo | bilibili.AttrPart,
				BVID:        "BV1MyGoMultiP",
				CID:         1003,
				PartNumber:  3,
				Number:      "3",
				Title:       "03 诗超绊情感爆发",
				ParentTitle: "BanG Dream! It's MyGO!!!!! 全集精讲",
				Duration:    1650,
				Uploader:    "邦邦研究院",
				PubTime:     pubTS,
			},
		},
	}

	tr := ui.NewTester(a.view, 1220, 800)
	texts := tr.Texts()

	countContains := func(needle string) int {
		n := 0
		for _, s := range texts {
			if strings.Contains(s, needle) {
				n++
			}
		}
		return n
	}

	if got := countContains("BV1MyGoMultiP"); got != 1 {
		t.Fatalf("expected BVID rendered once in hero header for multi-P video, got %d occurrences (texts: %v)", got, texts)
	}
	if got := countContains("邦邦研究院"); got != 1 {
		t.Fatalf("expected uploader rendered once in hero header for multi-P video, got %d occurrences (texts: %v)", got, texts)
	}
	if got := countContains(pubDate); got != 1 {
		t.Fatalf("expected publish date %q rendered once in hero header for multi-P video, got %d occurrences (texts: %v)", pubDate, got, texts)
	}
	for _, want := range []string{"P1", "P2", "P3", "01 乐队初次排练", "02 春日影现场解析", "03 诗超绊情感爆发", "共 3 个分P"} {
		if !tr.HasText(want) {
			t.Fatalf("expected %q visible in multi-P preview", want)
		}
	}

	// Download content options render as native checkboxes and toggle cleanly on click
	if !a.dlOpts.Types.Has(download.TypeVideo) {
		t.Fatalf("expected TypeVideo enabled by default")
	}
	if err := tr.Click("视频"); err != nil {
		t.Fatalf("click 视频 checkbox: %v", err)
	}
	if a.dlOpts.Types.Has(download.TypeVideo) {
		t.Fatalf("expected TypeVideo unchecked after clicking 视频")
	}
	if err := tr.Click("视频"); err != nil {
		t.Fatalf("click 视频 checkbox again: %v", err)
	}
	if !a.dlOpts.Types.Has(download.TypeVideo) {
		t.Fatalf("expected TypeVideo re-checked after clicking 视频 again")
	}
	hadDanmaku := a.dlOpts.Types.Has(download.TypeDanmaku)
	if err := tr.Click("弹幕"); err != nil {
		t.Fatalf("click 弹幕 checkbox: %v", err)
	}
	if a.dlOpts.Types.Has(download.TypeDanmaku) == hadDanmaku {
		t.Fatalf("expected TypeDanmaku toggled after clicking 弹幕")
	}
}

// Clicking the batch parse button opens the batch modal and dismisses cleanly on cancel.
func TestBatchDialogOpenAndCancel(t *testing.T) {
	a := newTestApp(t)
	tr := ui.NewTester(a.view, 1220, 800)

	if err := tr.Click("批量解析"); err != nil {
		t.Fatalf("click 批量解析: %v", err)
	}
	if !a.batch.open {
		t.Fatalf("expected batch dialog open")
	}
	if err := tr.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	if a.batch.open {
		t.Fatalf("expected batch dialog closed")
	}
}

// Switching from QR tab to Cookie tab and back bumps generation to restart QR polling,
// and rendered QR bitmaps display both waiting and scanned overlays cleanly.
func TestLoginDialogTabSwitchRestartsQR(t *testing.T) {
	a := newTestApp(t)
	tr := ui.NewTester(a.view, 1220, 800)

	if err := tr.Click("登录 B 站账号"); err != nil {
		t.Fatalf("click login: %v", err)
	}
	if !a.login.open || a.login.tab != 0 {
		t.Fatalf("expected login dialog open on QR tab")
	}
	code, err := qr.Encode("https://passport.bilibili.com/h5-app/passport/login/scan?navhide=1&qrcode_key=testkey123&from=main-fe-header", qr.L)
	if err != nil {
		t.Fatalf("qr.Encode: %v", err)
	}
	a.login.qrCode = code
	a.login.qrBitmap = makeQRBitmap(code)
	a.login.qrStatus = bilibili.QRStatusWaiting
	tr.Frame()
	if !tr.HasText("刷新二维码") {
		t.Fatalf("expected manual refresh button visible while waiting for scan")
	}

	a.login.qrStatus = bilibili.QRStatusScanned
	tr.Frame()
	if !tr.HasText("扫描成功") || !tr.HasText("请在手机上点击确认") {
		t.Fatalf("expected scanned confirmation overlay in QR dialog")
	}

	genBefore := a.login.gen
	if err := tr.Click("Cookie 登录"); err != nil {
		t.Fatalf("click Cookie 登录: %v", err)
	}
	if a.login.tab != 1 {
		t.Fatalf("expected Cookie tab active, got %d", a.login.tab)
	}
	if err := tr.Click("扫码登录"); err != nil {
		t.Fatalf("click 扫码登录: %v", err)
	}
	if a.login.tab != 0 || a.login.gen <= genBefore {
		t.Fatalf("expected switching back to QR tab to bump gen (%d -> %d)", genBefore, a.login.gen)
	}
}

// Multi-P tasks belonging to the same BVID are grouped together under a single
// collapsible video card in Download Manager, while distinct videos remain standalone.
func TestDownloadMultiPVideoGrouping(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Load(dir)
	cfg.DownloadPath = dir
	cfg.ProxyMode = config.ProxyDisabled
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	_ = st.SaveTasks("tasks.json", []*download.Task{
		{
			ID: "mp-1", Title: "01 乐队初次排练", Status: download.StatusPaused,
			Progress: 65, DownloadedSize: 65 << 20, TotalSize: 100 << 20,
			DownloadDir: dir, BaseName: "p1", CreatedAt: 100,
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrPart,
				BVID: "BV1MyGoMultiP", CID: 1001, PartNumber: 1, Number: "1",
				Title: "01 乐队初次排练", ParentTitle: "BanG Dream! It's MyGO!!!!! 全集精讲", Uploader: "邦邦研究院",
			},
		},
		{
			ID: "mp-2", Title: "02 春日影现场解析", Status: download.StatusPaused,
			Progress: 30, DownloadedSize: 30 << 20, TotalSize: 100 << 20,
			DownloadDir: dir, BaseName: "p2", CreatedAt: 101,
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrPart,
				BVID: "BV1MyGoMultiP", CID: 1002, PartNumber: 2, Number: "2",
				Title: "02 春日影现场解析", ParentTitle: "BanG Dream! It's MyGO!!!!! 全集精讲", Uploader: "邦邦研究院",
			},
		},
		{
			ID: "solo-1", Title: "独立单P演示视频", Status: download.StatusPaused,
			Progress: 40, DownloadedSize: 20 << 20, TotalSize: 50 << 20,
			DownloadDir: dir, BaseName: "solo", CreatedAt: 102,
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrNormal,
				BVID: "BV1SoloVideo1", CID: 2001, Number: "1",
				Title: "独立单P演示视频", Uploader: "测试UP",
			},
		},
	})
	a := newApp(cfg, bilibili.NewClient(cfg), st)
	t.Cleanup(func() { a.dm.Shutdown() })
	a.page = pageDownloading

	tr := ui.NewTester(a.view, 1220, 800)
	if !tr.HasText("BanG Dream! It's MyGO!!!!! 全集精讲") {
		t.Fatalf("expected multi-P group header in download manager")
	}
	if !tr.HasText("01 乐队初次排练") || !tr.HasText("02 春日影现场解析") || !tr.HasText("独立单P演示视频") {
		t.Fatalf("expected expanded multi-P sub-rows and standalone task visible")
	}

	// Collapse group by clicking header title
	if err := tr.Click("BanG Dream! It's MyGO!!!!! 全集精讲"); err != nil {
		t.Fatalf("click group header to collapse: %v", err)
	}
	if tr.HasText("01 乐队初次排练") || tr.HasText("02 春日影现场解析") {
		t.Fatalf("expected multi-P sub-rows hidden after collapse")
	}
	// Expand again
	if err := tr.Click("BanG Dream! It's MyGO!!!!! 全集精讲"); err != nil {
		t.Fatalf("click group header to expand: %v", err)
	}
	if !tr.HasText("01 乐队初次排练") {
		t.Fatalf("expected multi-P sub-rows visible after re-expanding")
	}
}

// Downloaded subtitles on completed tasks can be opened, searched, track-switched,
// and toggled between Timeline and Raw modes in the built-in Subtitle Viewer.
func TestSubtitleViewerOpenFilterAndSwitchTracks(t *testing.T) {
	dir := t.TempDir()
	zhSub := filepath.Join(dir, "ep1.字幕.zh-CN.srt")
	enSub := filepath.Join(dir, "ep1.字幕.en-US.lrc")
	_ = os.WriteFile(zhSub, []byte("1\n00:00:01,500 --> 00:00:04,000\n为什么要演奏春日影！\n\n2\n00:00:05,000 --> 00:00:08,000\n这是一辈子的乐队。\n"), 0o644)
	_ = os.WriteFile(enSub, []byte("[00:01.50]Why did you play Haruhikage!\n[00:05.00]A band for a lifetime.\n"), 0o644)

	cfg := config.Load(dir)
	cfg.DownloadPath = dir
	cfg.ProxyMode = config.ProxyDisabled
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	_ = st.SaveTasks("completed.json", []*download.Task{
		{
			ID: "done-1", Title: "春日影 Live 现场", Status: download.StatusCompleted,
			Progress: 100, TotalSize: 80 << 20, CompletedAt: 1772841600,
			DownloadDir: dir, BaseName: "ep1", OutputPath: filepath.Join(dir, "ep1.mp4"),
			Options: download.TaskOptions{Types: download.TypeVideo | download.TypeAudio | download.TypeSubtitle, VideoContainer: "mp4"},
			DownloadedSubtitles: []additional.SubtitleTrackInfo{
				{File: zhSub, Title: "中文（中国）", Language: "chi", Kind: "subtitle"},
				{File: enSub, Title: "English", Language: "eng", Kind: "subtitle"},
			},
		},
	})
	a := newApp(cfg, bilibili.NewClient(cfg), st)
	t.Cleanup(func() { a.dm.Shutdown() })
	a.page = pageCompleted

	tr := ui.NewTester(a.view, 1220, 800)
	if err := tr.Click("查看字幕 (2)"); err != nil {
		t.Fatalf("click 查看字幕 (2): %v", err)
	}
	if !a.subViewer.open {
		t.Fatalf("expected subtitle viewer modal open")
	}
	if !tr.HasText("为什么要演奏春日影！") || !tr.HasText("这是一辈子的乐队。") {
		t.Fatalf("expected Chinese SRT subtitle cues rendered in timeline mode")
	}

	// Switch to English track
	if err := tr.Click("English"); err != nil {
		t.Fatalf("switch to English track: %v", err)
	}
	if !tr.HasText("Why did you play Haruhikage!") {
		t.Fatalf("expected English LRC subtitle cues rendered after switching track")
	}

	// Switch to raw mode
	if err := tr.Click("原文"); err != nil {
		t.Fatalf("switch to raw mode: %v", err)
	}
	if !tr.HasText("[00:01.50]Why did you play Haruhikage!") {
		t.Fatalf("expected raw LRC text rendered in raw mode")
	}

	// Close viewer
	if err := tr.Click("关闭"); err != nil {
		t.Fatalf("close subtitle viewer: %v", err)
	}
	if a.subViewer.open {
		t.Fatalf("expected subtitle viewer closed")
	}
}

// Optional visual snapshot test: writes PNG frames when BILI23_SHOTS directory is set.
func TestRenderScreenshots(t *testing.T) {
	outDir := os.Getenv("BILI23_SHOTS")
	if outDir == "" {
		t.Skip("set BILI23_SHOTS to render UI verification PNGs")
	}
	_ = os.MkdirAll(outDir, 0o755)

	a := newTestApp(t)
	a.urlInput = "https://www.bilibili.com/video/BV1sHePzWEbG"
	a.parseResult = &bilibili.ParseResult{
		Title:      "黑神话：钟馗 实机演示合集",
		Category:   "视频合集",
		ParserType: "video",
		SourceURL:  a.urlInput,
		Episodes: []*bilibili.Episode{
			{Attribute: bilibili.AttrVideo | bilibili.AttrCollection, BVID: "BV1sHePzWEbG", CID: 1, Title: "01 先导预告片（4K HDR）", Number: "1", Duration: 245, Uploader: "游戏科学", PubTime: 1772841600, InDownloadHistory: true, Selected: true},
			{Attribute: bilibili.AttrVideo | bilibili.AttrCollection, BVID: "BV1kQpXzY9mN", CID: 2, Title: "02 实机演示与幕后访谈", Number: "2", Duration: 780, Uploader: "游戏科学", PubTime: 1773446400, Badge: "充电专属", Selected: true},
		},
	}
	a.previewEp = a.parseResult.Episodes[0]
	a.previewSel = &bilibili.ResolvedSelection{
		MediaType:          bilibili.MediaDASH,
		RequestedQualityID: bilibili.VideoQuality4K,
		ActualQualityID:    bilibili.VideoQuality4K,
		RequestedCodecID:   bilibili.VideoCodecAV1,
		ActualCodecID:      bilibili.VideoCodecHEVC,
		CodecFallback:      true,
		ActualAudioID:      bilibili.AudioQualityHiRes,
		Video:              &bilibili.VideoStream{Width: 3840, Height: 2160, FrameRate: "60"},
		Audio:              &bilibili.AudioStream{QualityID: bilibili.AudioQualityHiRes},
		EstimatedVideoSize: 186 << 20,
		EstimatedAudioSize: 32 << 20,
	}

	save := func(tr *ui.Tester, name string) {
		tr.Frame()
		tr.Advance(400 * time.Millisecond)
		tr.Frame()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, tr.Image()); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	tr := ui.NewTester(a.view, 1220, 800)
	save(tr, "parse_light.png")

	tr.SetDark(true)
	save(tr, "parse_dark.png")

	// Dedicated preview for multi-part (分P) video
	savedRes := a.parseResult
	a.parseResult = &bilibili.ParseResult{
		Title:      "BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片",
		Category:   "分P视频",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/BV1MyGoMultiP",
		Episodes: []*bilibili.Episode{
			{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1MyGoMultiP", CID: 101, PartNumber: 1, Number: "1", Title: "P1 序章：为什么我们要组一辈子乐队", ParentTitle: "BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片", Duration: 1420, Uploader: "邦邦研究院", PubTime: 1772841600, InDownloadHistory: true, Selected: true},
			{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1MyGoMultiP", CID: 102, PartNumber: 2, Number: "2", Title: "P2 春日影：全剧转折点与镜头调度剖析", ParentTitle: "BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片", Duration: 1685, Uploader: "邦邦研究院", PubTime: 1772841600, Selected: true},
			{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1MyGoMultiP", CID: 103, PartNumber: 3, Number: "3", Title: "P3 碧天伴走与诗超绊的情感爆发", ParentTitle: "BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片", Duration: 1940, Uploader: "邦邦研究院", PubTime: 1772841600},
			{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1MyGoMultiP", CID: 104, PartNumber: 4, Number: "4", Title: "P4 迷星叫与终章伏笔回收", ParentTitle: "BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片", Duration: 1510, Uploader: "邦邦研究院", PubTime: 1772841600, Badge: "充电专属"},
		},
	}
	a.previewEp = a.parseResult.Episodes[0]
	tr.SetDark(false)
	save(tr, "parse_multip_light.png")
	tr.SetDark(true)
	save(tr, "parse_multip_dark.png")

	// Main parse screen with parse history
	a.store.AddParseHistory("黑神话：钟馗 实机演示合集", "https://www.bilibili.com/video/BV1sHePzWEbG", "视频合集")
	a.store.AddParseHistory("BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片", "https://www.bilibili.com/video/BV1MyGoMultiP", "分P视频")
	a.store.AddParseHistory("葬送的芙莉莲 第一季", "https://www.bilibili.com/bangumi/play/ss45705", "番剧")
	a.parseResult = nil
	a.urlInput = ""
	tr.SetDark(false)
	save(tr, "welcome_light.png")
	tr.SetDark(true)
	save(tr, "welcome_dark.png")
	a.parseResult = savedRes

	// Library cover grid with signed-in mock entries
	a.profile = &bilibili.UserProfile{UID: 10086, Nickname: "MyGo 爱好者", Level: 6, VIPLabel: "年度大会员"}
	a.lib = libraryState{
		tab:       0,
		loadedTab: 0,
		loadedUID: 10086,
		entries: []bilibili.FavoriteEntry{
			{Title: "默认收藏夹", Meta: "128 个视频", URL: "https://space.bilibili.com/10086/favlist"},
			{Title: "BanG Dream! It's MyGO!!!!! 精选", Meta: "42 个视频", Progress: "最近更新", URL: "https://space.bilibili.com/10086/favlist"},
			{Title: "4K HDR 演示片单", Meta: "19 个视频", URL: "https://space.bilibili.com/10086/favlist"},
			{Title: "独立游戏开发纪录片", Meta: "26 个视频", URL: "https://space.bilibili.com/10086/favlist"},
			{Title: "古典与原声音乐 Live", Meta: "63 个视频", URL: "https://space.bilibili.com/10086/favlist"},
		},
	}
	a.page = pageLibrary
	tr.SetDark(false)
	save(tr, "library_light.png")
	tr.SetDark(true)
	save(tr, "library_dark.png")

	a.page = pageSettings
	a.settingsTab = 2 // Naming rules tab
	save(tr, "settings_naming_dark.png")
	tr.SetDark(false)
	a.settingsTab = 4 // Appearance tab
	save(tr, "settings_appearance_light.png")

	a.page = pageDownloading
	a.dm.Enqueue(t.Context(), nil, download.TaskOptions{}, false)
	tr.SetDark(false)
	save(tr, "downloading_light.png")

	// QR Login dialog screenshot with pixel-perfect bitmap
	a.profile = nil
	qrCode, err := qr.Encode("https://passport.bilibili.com/h5-app/passport/login/scan?navhide=1&qrcode_key=verify_scan_key_123456&from=main-fe-header", qr.L)
	if err != nil {
		t.Fatalf("qr.Encode: %v", err)
	}
	a.login = loginDialogState{
		open:     true,
		tab:      0,
		gen:      1,
		qrCode:   qrCode,
		qrBitmap: makeQRBitmap(qrCode),
		qrStatus: bilibili.QRStatusWaiting,
	}
	save(tr, "login_qr_light.png")
	tr.SetDark(true)
	save(tr, "login_qr_dark.png")

	// Multi-P grouped downloads + completed + Subtitle Viewer visual verification
	a.login.open = false
	shotDir := t.TempDir()
	zhSub := filepath.Join(shotDir, "ep1.字幕.zh-CN.srt")
	enSub := filepath.Join(shotDir, "ep1.字幕.en-US.lrc")
	_ = os.WriteFile(zhSub, []byte("1\n00:00:01,500 --> 00:00:04,200\n欢迎收看《黑神话：钟馗》全流程解析第一期。\n\n2\n00:00:05,000 --> 00:00:09,500\n本期将深入剖析 4K HDR 画面表现与战斗机制细节。\n\n3\n00:00:10,200 --> 00:00:14,800\n如果觉得本期视频有帮助，欢迎一键三连支持 UP 主！\n\n4\n00:01:02,000 --> 00:01:07,500\n接下来我们进入第一章核心 Boss 战实机演示。\n"), 0o644)
	_ = os.WriteFile(enSub, []byte("[00:01.50]Welcome to Black Myth: Zhong Kui Part 1.\n[00:05.00]Today we explore 4K HDR visuals and combat mechanics.\n"), 0o644)

	cfg2 := config.Load(shotDir)
	cfg2.DownloadPath = shotDir
	cfg2.ProxyMode = config.ProxyDisabled
	st2, _ := store.Open(shotDir)
	_ = st2.SaveTasks("tasks.json", []*download.Task{
		{
			ID: "g1", Title: "P1 序章与世界观介绍（4K HDR）", Status: download.StatusPaused,
			Progress: 74, DownloadedSize: 148 << 20, TotalSize: 200 << 20,
			DownloadDir: shotDir, BaseName: "ep1", CreatedAt: 100,
			Options: download.TaskOptions{Types: download.TypeVideo | download.TypeAudio | download.TypeSubtitle, VideoQualityID: bilibili.VideoQuality4K, VideoCodecID: bilibili.VideoCodecHEVC, VideoContainer: "mp4"},
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrPart,
				BVID: "BV1sHePzWEbG", CID: 1, PartNumber: 1, Number: "1",
				Title: "P1 序章与世界观介绍（4K HDR）", ParentTitle: "黑神话：钟馗 实机演示全集", Uploader: "游戏科学",
			},
			DownloadedSubtitles: []additional.SubtitleTrackInfo{
				{File: zhSub, Title: "中文（中国）", Language: "chi", Kind: "subtitle"},
			},
		},
		{
			ID: "g2", Title: "P2 实机战斗与系统深度解析", Status: download.StatusPaused,
			Progress: 38, DownloadedSize: 95 << 20, TotalSize: 250 << 20,
			DownloadDir: shotDir, BaseName: "ep2", CreatedAt: 101,
			Options: download.TaskOptions{Types: download.TypeVideo | download.TypeAudio, VideoQualityID: bilibili.VideoQuality4K, VideoCodecID: bilibili.VideoCodecHEVC, VideoContainer: "mp4"},
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrPart,
				BVID: "BV1sHePzWEbG", CID: 2, PartNumber: 2, Number: "2",
				Title: "P2 实机战斗与系统深度解析", ParentTitle: "黑神话：钟馗 实机演示全集", Uploader: "游戏科学",
			},
		},
		{
			ID: "g3", Title: "P3 幕后开发访谈花絮", Status: download.StatusFailed,
			StatusText: "网络超时，等待重试", Progress: 12, DownloadedSize: 18 << 20, TotalSize: 150 << 20,
			DownloadDir: shotDir, BaseName: "ep3", CreatedAt: 102,
			Options: download.TaskOptions{Types: download.TypeVideo | download.TypeAudio, VideoQualityID: bilibili.VideoQuality1080P60, VideoContainer: "mp4"},
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrPart,
				BVID: "BV1sHePzWEbG", CID: 3, PartNumber: 3, Number: "3",
				Title: "P3 幕后开发访谈花絮", ParentTitle: "黑神话：钟馗 实机演示全集", Uploader: "游戏科学",
			},
		},
		{
			ID: "solo", Title: "MyGo Music 原生桌面渲染技术分享", Status: download.StatusPaused,
			Progress: 52, DownloadedSize: 42 << 20, TotalSize: 80 << 20,
			DownloadDir: shotDir, BaseName: "solo", CreatedAt: 103,
			Options: download.TaskOptions{Types: download.TypeVideo | download.TypeAudio, VideoQualityID: bilibili.VideoQuality1080P, VideoContainer: "mp4"},
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrNormal,
				BVID: "BV1MyGoRender", CID: 99, Number: "1",
				Title: "MyGo Music 原生桌面渲染技术分享", Uploader: "极客电台",
			},
		},
	})
	_ = st2.SaveTasks("completed.json", []*download.Task{
		{
			ID: "cd1", Title: "P1 序章与世界观介绍", Status: download.StatusCompleted,
			Progress: 100, TotalSize: 200 << 20, CompletedAt: 1772841600,
			DownloadDir: shotDir, BaseName: "ep1", OutputPath: filepath.Join(shotDir, "P1 序章与世界观介绍.mp4"),
			Options: download.TaskOptions{Types: download.TypeVideo | download.TypeAudio | download.TypeSubtitle, VideoQualityID: bilibili.VideoQuality4K, VideoContainer: "mp4"},
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrPart,
				BVID: "BV1sHePzWEbG", CID: 1, PartNumber: 1, Number: "1",
				Title: "P1 序章与世界观介绍", ParentTitle: "黑神话：钟馗 实机演示全集", Uploader: "游戏科学",
			},
			DownloadedSubtitles: []additional.SubtitleTrackInfo{
				{File: zhSub, Title: "中文（中国）", Language: "chi", Kind: "subtitle"},
				{File: enSub, Title: "English", Language: "eng", Kind: "subtitle"},
			},
		},
		{
			ID: "cd2", Title: "P2 实机战斗与系统深度解析", Status: download.StatusCompleted,
			Progress: 100, TotalSize: 250 << 20, CompletedAt: 1772845200,
			DownloadDir: shotDir, BaseName: "ep2", OutputPath: filepath.Join(shotDir, "P2 实机战斗与系统深度解析.mp4"),
			Options: download.TaskOptions{Types: download.TypeVideo | download.TypeAudio, VideoQualityID: bilibili.VideoQuality4K, VideoContainer: "mp4"},
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrPart,
				BVID: "BV1sHePzWEbG", CID: 2, PartNumber: 2, Number: "2",
				Title: "P2 实机战斗与系统深度解析", ParentTitle: "黑神话：钟馗 实机演示全集", Uploader: "游戏科学",
			},
		},
	})
	a2 := newApp(cfg2, bilibili.NewClient(cfg2), st2)
	t.Cleanup(func() { a2.dm.Shutdown() })
	a2.page = pageDownloading

	tr2 := ui.NewTester(a2.view, 1220, 800)
	save(tr2, "downloading_grouped_light.png")
	tr2.SetDark(true)
	save(tr2, "downloading_grouped_dark.png")

	a2.page = pageCompleted
	tr2.SetDark(false)
	save(tr2, "completed_grouped_light.png")

	a2.openSubtitleViewer("黑神话：钟馗 实机演示全集 · P1 序章", []additional.SubtitleTrackInfo{
		{File: zhSub, Title: "中文（中国）", Language: "chi", Kind: "subtitle"},
		{File: enSub, Title: "English", Language: "eng", Kind: "subtitle"},
	})
	save(tr2, "subtitle_viewer_light.png")
	tr2.SetDark(true)
	save(tr2, "subtitle_viewer_dark.png")
}
