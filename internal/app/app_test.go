package app

import (
	"context"
	"errors"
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
	fallbackSel := &bilibili.ResolvedSelection{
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
	a.previewSel = fallbackSel

	posted := make(chan func(), 8)
	a.postFn = func(fn func()) {
		posted <- fn
	}
	a.previewFn = func(_ context.Context, ep *bilibili.Episode, opts download.TaskOptions) (*bilibili.PlayInfo, *bilibili.ResolvedSelection, error) {
		return &bilibili.PlayInfo{
			MediaType:          bilibili.MediaDASH,
			AvailableQualities: []int{bilibili.VideoQuality4K},
			AudioOrder:         []int{bilibili.AudioQualityHiRes},
		}, fallbackSel, nil
	}

	tr := ui.NewTester(a.view, 1220, 800)

	if !tr.HasText("✓ 已下载") {
		t.Fatalf("expected downloaded marker badge in parse list")
	}
	if !tr.HasText("请勾选需要下载的视频条目以查看媒体流与预估大小") {
		t.Fatalf("expected empty-selection prompt when no episode is checked, got texts: %v", tr.Texts())
	}
	if tr.HasText("所选 AV1 不可用，将回退至 HEVC") {
		t.Fatalf("expected no stale codec fallback chip when no episode is checked")
	}
	if err := tr.Click("选未下载"); err != nil {
		t.Fatalf("click 选未下载: %v", err)
	}
	timeout := time.After(2 * time.Second)
	for a.previewLoading || a.previewSel == nil {
		select {
		case fn := <-posted:
			fn()
		case <-timeout:
			t.Fatalf("timed out waiting for preview callback")
		}
	}
	tr.Frame()
	if a.parseResult.Episodes[0].Selected || !a.parseResult.Episodes[1].Selected {
		t.Fatalf("expected only undownloaded episode selected: [0]=%v [1]=%v",
			a.parseResult.Episodes[0].Selected, a.parseResult.Episodes[1].Selected)
	}
	if !tr.HasText("所选 AV1 不可用，将回退至 HEVC") {
		t.Fatalf("expected codec fallback warning chip after selecting episode, got texts: %v", tr.Texts())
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

// Completed list hides "查看字幕" buttons and download timestamps; clicking a record
// with subtitles opens the dedicated Subtitle Viewer page with a Back button to return.
func TestSubtitleViewerOpenFilterAndSwitchTracks(t *testing.T) {
	dir := t.TempDir()
	zhSub := filepath.Join(dir, "ep1.字幕.zh-CN.srt")
	enSub := filepath.Join(dir, "ep1.字幕.en-US.lrc")
	_ = os.WriteFile(zhSub, []byte("1\n00:00:01,500 --> 00:00:04,000\n为什么要演奏春日影！\n\n2\n00:00:05,000 --> 00:00:08,000\n这是一辈子的乐队。\n"), 0o644)
	_ = os.WriteFile(enSub, []byte("[00:01.50]Why did you play Haruhikage!\n[00:05.00]A band for a lifetime.\n"), 0o644)

	doneTS := int64(1772841600)
	doneTimeText := formatDateTime(doneTS)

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
			Progress: 100, TotalSize: 80 << 20, CompletedAt: doneTS,
			DownloadDir: dir, BaseName: "ep1", OutputPath: zhSub,
			Options: download.TaskOptions{Types: download.TypeSubtitle},
			DownloadedSubtitles: []additional.SubtitleTrackInfo{
				{File: zhSub, Title: "中文（中国）", Language: "chi", Kind: "subtitle"},
				{File: enSub, Title: "English", Language: "eng", Kind: "subtitle"},
			},
		},
		{
			ID: "grp-1", Title: "P1 序章字幕", Status: download.StatusCompleted,
			Progress: 100, TotalSize: 12 << 10, CompletedAt: doneTS,
			DownloadDir: dir, BaseName: "p1", OutputPath: zhSub,
			Options: download.TaskOptions{Types: download.TypeSubtitle},
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrPart,
				BVID: "BV1SubMultiP", CID: 1, PartNumber: 1, Number: "1",
				Title: "P1 序章字幕", ParentTitle: "分P字幕合集", Uploader: "字幕组",
			},
			DownloadedSubtitles: []additional.SubtitleTrackInfo{
				{File: zhSub, Title: "中文（中国）", Language: "chi", Kind: "subtitle"},
			},
		},
		{
			ID: "grp-2", Title: "P2 终章字幕", Status: download.StatusCompleted,
			Progress: 100, TotalSize: 10 << 10, CompletedAt: doneTS,
			DownloadDir: dir, BaseName: "p2", OutputPath: enSub,
			Options: download.TaskOptions{Types: download.TypeSubtitle},
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrPart,
				BVID: "BV1SubMultiP", CID: 2, PartNumber: 2, Number: "2",
				Title: "P2 终章字幕", ParentTitle: "分P字幕合集", Uploader: "字幕组",
			},
			DownloadedSubtitles: []additional.SubtitleTrackInfo{
				{File: enSub, Title: "English", Language: "eng", Kind: "subtitle"},
			},
		},
	})
	a := newApp(cfg, bilibili.NewClient(cfg), st)
	t.Cleanup(func() { a.dm.Shutdown() })
	a.page = pageCompleted

	tr := ui.NewTester(a.view, 1220, 800)
	for _, txt := range tr.Texts() {
		if strings.Contains(txt, "查看字幕") {
			t.Fatalf("expected no 查看字幕 button in completed list, found %q", txt)
		}
		if strings.Contains(txt, doneTimeText) {
			t.Fatalf("expected no download timestamp %q in completed list, found %q", doneTimeText, txt)
		}
	}

	// Click standalone completed record to enter dedicated Subtitle Viewer page
	if err := tr.Click("春日影 Live 现场"); err != nil {
		t.Fatalf("click completed record 春日影 Live 现场: %v", err)
	}
	if !a.subViewer.open {
		t.Fatalf("expected dedicated subtitle viewer page open")
	}
	if !tr.HasText("为什么要演奏春日影！") || !tr.HasText("这是一辈子的乐队。") {
		t.Fatalf("expected Chinese SRT subtitle cues rendered in timeline mode")
	}
	if tr.HasText("搜索已完成任务…") {
		t.Fatalf("expected completed list replaced by dedicated subtitle viewer page")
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

	// Click Back to return to Completed list
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回 from subtitle viewer page: %v", err)
	}
	if a.subViewer.open {
		t.Fatalf("expected subtitle viewer page closed after clicking 返回")
	}
	if !tr.HasText("分P字幕合集") {
		t.Fatalf("expected completed list visible again after returning")
	}

	// Click multi-P completed sub-row to open its dedicated Subtitle Viewer page
	if err := tr.Click("P2 终章字幕"); err != nil {
		t.Fatalf("click multi-P sub-row P2 终章字幕: %v", err)
	}
	if !a.subViewer.open || !tr.HasText("Why did you play Haruhikage!") {
		t.Fatalf("expected clicking multi-P subtitle row to open dedicated subtitle viewer page")
	}
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回 from multi-P subtitle viewer page: %v", err)
	}
	if a.subViewer.open {
		t.Fatalf("expected subtitle viewer page closed after second 返回")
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
	sampleDesc := "本系列带你从零系统掌握 TypeScript 核心类型系统与工程实践。\n第一部分：基础类型、接口、联合类型与类型收窄\n第二部分：泛型、条件类型与工具类型源码解析\n第三部分：结合 VS Code 与实际项目完成类型体操与重构实战。"
	a.parseResult = &bilibili.ParseResult{
		Title:      "BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片",
		Category:   "分P视频",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/BV1MyGoMultiP",
		Episodes: []*bilibili.Episode{
			{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1MyGoMultiP", CID: 101, PartNumber: 1, Number: "1", Title: "P1 序章：为什么我们要组一辈子乐队", ParentTitle: "BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片", Duration: 1420, Uploader: "邦邦研究院", PubTime: 1772841600, Description: sampleDesc, InDownloadHistory: true, Selected: true},
			{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1MyGoMultiP", CID: 102, PartNumber: 2, Number: "2", Title: "P2 春日影：全剧转折点与镜头调度剖析", ParentTitle: "BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片", Duration: 1685, Uploader: "邦邦研究院", PubTime: 1772841600, Description: sampleDesc, Selected: true},
			{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1MyGoMultiP", CID: 103, PartNumber: 3, Number: "3", Title: "P3 碧天伴走与诗超绊的情感爆发", ParentTitle: "BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片", Duration: 1940, Uploader: "邦邦研究院", PubTime: 1772841600, Description: sampleDesc},
			{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1MyGoMultiP", CID: 104, PartNumber: 4, Number: "4", Title: "P4 迷星叫与终章伏笔回收", ParentTitle: "BanG Dream! It's MyGO!!!!! 全集深度解析与乐理拉片", Duration: 1510, Uploader: "邦邦研究院", PubTime: 1772841600, Description: sampleDesc, Badge: "充电专属"},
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

func TestCollectParseHeroMetaUploaderUID(t *testing.T) {
	// Uniform uploader, UID, and avatar populate all fields.
	uniform := &bilibili.ParseResult{
		Episodes: []*bilibili.Episode{
			{Uploader: "测试UP", UploaderUID: 946974, UploaderPic: "https://i0.hdslb.com/bfs/face/a.jpg"},
			{Uploader: "测试UP", UploaderUID: 946974, UploaderPic: "https://i0.hdslb.com/bfs/face/a.jpg"},
		},
	}
	got := collectParseHeroMeta(uniform, nil)
	if got.uploader != "测试UP" || got.uploaderUID != 946974 || got.uploaderPic != "https://i0.hdslb.com/bfs/face/a.jpg" {
		t.Fatalf("uniform meta = %+v, want uploader=测试UP uid=946974 pic=https://i0.hdslb.com/bfs/face/a.jpg", got)
	}

	// Mixed UIDs with the same uploader name clear UID and avatar.
	mixedUID := &bilibili.ParseResult{
		Episodes: []*bilibili.Episode{
			{Uploader: "同名UP", UploaderUID: 100, UploaderPic: "https://i0.hdslb.com/bfs/face/a.jpg"},
			{Uploader: "同名UP", UploaderUID: 200, UploaderPic: "https://i0.hdslb.com/bfs/face/b.jpg"},
		},
	}
	got = collectParseHeroMeta(mixedUID, nil)
	if got.uploader != "同名UP" || got.uploaderUID != 0 || got.uploaderPic != "" {
		t.Fatalf("mixed UID meta = %+v, want uploader=同名UP uid=0 pic=\"\"", got)
	}

	// Mixed uploader names clear both uploader and UID.
	mixedName := &bilibili.ParseResult{
		Episodes: []*bilibili.Episode{
			{Uploader: "UP甲", UploaderUID: 100, UploaderPic: "https://i0.hdslb.com/bfs/face/a.jpg"},
			{Uploader: "UP乙", UploaderUID: 200, UploaderPic: "https://i0.hdslb.com/bfs/face/b.jpg"},
		},
	}
	got = collectParseHeroMeta(mixedName, nil)
	if got.uploader != "" || got.uploaderUID != 0 || got.uploaderPic != "" {
		t.Fatalf("mixed name meta = %+v, want uploader=\"\" uid=0 pic=\"\"", got)
	}
}

func TestClickUploaderOpensSpaceAndBackRestoresVideo(t *testing.T) {
	a := newTestApp(t)
	videoURL := "https://www.bilibili.com/video/BV1RA2jzMEUy"
	a.urlInput = videoURL
	videoRes := &bilibili.ParseResult{
		Title:      "示例视频标题",
		Category:   "投稿视频",
		ParserType: "video",
		SourceURL:  videoURL,
		Episodes: []*bilibili.Episode{
			{
				Attribute:   bilibili.AttrVideo | bilibili.AttrNormal,
				BVID:        "BV1RA2jzMEUy",
				CID:         1,
				Title:       "示例视频标题",
				Number:      "1",
				Duration:    180,
				Uploader:    "测试UP",
				UploaderUID: 946974,
				Selected:    true,
			},
		},
	}
	a.parseResult = videoRes
	a.previewEp = videoRes.Episodes[0]
	a.previewSel = &bilibili.ResolvedSelection{
		MediaType:       bilibili.MediaDASH,
		ActualQualityID: bilibili.VideoQuality1080P,
	}

	posted := make(chan func(), 8)
	a.postFn = func(fn func()) {
		posted <- fn
	}
	var gotURL string
	var gotPage int
	var parseCalls int
	a.parseFn = func(_ context.Context, rawURL string, page int) (*bilibili.ParseResult, error) {
		parseCalls++
		gotURL = rawURL
		gotPage = page
		return &bilibili.ParseResult{
			Title:       "测试UP",
			Category:    "UP主空间",
			ParserType:  "space",
			SourceURL:   rawURL,
			Pagination:  true,
			CurrentPage: 1,
			TotalPages:  1,
			TotalItems:  1,
			Episodes: []*bilibili.Episode{
				{
					Attribute:   bilibili.AttrVideo | bilibili.AttrSpace | bilibili.AttrNeedParse,
					BVID:        "BV1SpaceItem1",
					Title:       "空间投稿 1",
					Number:      "1",
					Duration:    120,
					Uploader:    "测试UP",
					UploaderUID: 946974,
				},
			},
		}, nil
	}

	drainPosted := func() {
		t.Helper()
		timeout := time.After(2 * time.Second)
		for {
			select {
			case fn := <-posted:
				fn()
				return
			case <-timeout:
				t.Fatalf("timed out waiting for posted parse callback")
			}
		}
	}

	tr := ui.NewTester(a.view, 1220, 800)
	if err := tr.Click("UP: 测试UP"); err != nil {
		t.Fatalf("click hero uploader button: %v", err)
	}
	if !a.parsing {
		t.Fatalf("expected a.parsing == true after clicking uploader")
	}
	if !tr.HasText("正在进入 测试UP 的空间…") {
		t.Fatalf("expected loading status text while entering space, got texts: %v", tr.Texts())
	}

	drainPosted()
	tr.Frame()

	if gotURL != "https://space.bilibili.com/946974" || gotPage != 1 {
		t.Fatalf("parseFn called with (%q, %d), want (\"https://space.bilibili.com/946974\", 1)", gotURL, gotPage)
	}
	if a.parseResult == nil || a.parseResult.ParserType != "space" {
		t.Fatalf("expected parseResult.ParserType == \"space\", got %+v", a.parseResult)
	}
	if len(a.parseNavStack) != 1 {
		t.Fatalf("expected parseNavStack len 1, got %d", len(a.parseNavStack))
	}
	if !tr.HasText("来自：示例视频标题") {
		t.Fatalf("expected back breadcrumb 来自：示例视频标题 on space page, got texts: %v", tr.Texts())
	}
	// On the space page, the uploader name renders as plain text rather than a navigable button.
	if !tr.HasText("UP: 测试UP") {
		t.Fatalf("expected plain uploader text UP: 测试UP on space page, got texts: %v", tr.Texts())
	}
	if _, ok := tr.Find("进入 UP 主空间：测试UP"); ok {
		t.Fatalf("expected row uploader button disabled/absent on space page")
	}
	_ = tr.Click("UP: 测试UP")
	if a.parsing || parseCalls != 1 || len(a.parseNavStack) != 1 {
		t.Fatalf("clicking plain uploader text on space page must not re-navigate: parsing=%v calls=%d stack=%d", a.parsing, parseCalls, len(a.parseNavStack))
	}

	// First 返回 restores original video and preview state.
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回 from space: %v", err)
	}
	if a.parseResult == nil || a.parseResult.SourceURL != videoURL {
		t.Fatalf("expected restored video URL %q, got %+v", videoURL, a.parseResult)
	}
	if a.previewSel == nil {
		t.Fatalf("expected previewSel restored on video page")
	}
	if len(a.parseNavStack) != 0 {
		t.Fatalf("expected parseNavStack empty after returning, got %d", len(a.parseNavStack))
	}

	// Second 返回 returns to parse home.
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回 from video: %v", err)
	}
	if a.parseResult != nil {
		t.Fatalf("expected parseResult nil after second 返回")
	}
	if !tr.HasText("解析历史") {
		t.Fatalf("expected 解析历史 visible on parse home")
	}
	if _, ok := tr.Find("链接输入框"); !ok {
		t.Fatalf("expected 链接输入框 visible on parse home")
	}
}

func TestClickRowUploaderInMixedListOpensSpace(t *testing.T) {
	a := newTestApp(t)
	a.parseResult = &bilibili.ParseResult{
		Title:      "默认收藏夹",
		Category:   "收藏夹",
		ParserType: "favlist",
		SourceURL:  "https://space.bilibili.com/1/favlist?fid=2",
		Episodes: []*bilibili.Episode{
			{
				Attribute:   bilibili.AttrVideo | bilibili.AttrFavlist | bilibili.AttrNeedParse,
				BVID:        "BV1FirstItem1",
				Title:       "收藏视频甲",
				Number:      "1",
				Duration:    100,
				Uploader:    "UP甲",
				UploaderUID: 11111,
			},
			{
				Attribute:   bilibili.AttrVideo | bilibili.AttrFavlist | bilibili.AttrNeedParse,
				BVID:        "BV1SecondItem",
				Title:       "收藏视频乙",
				Number:      "2",
				Duration:    200,
				Uploader:    "UP乙",
				UploaderUID: 22222,
			},
		},
	}

	posted := make(chan func(), 8)
	a.postFn = func(fn func()) {
		posted <- fn
	}
	var gotURL string
	a.parseFn = func(_ context.Context, rawURL string, page int) (*bilibili.ParseResult, error) {
		gotURL = rawURL
		return &bilibili.ParseResult{
			Title:      "UP甲",
			Category:   "UP主空间",
			ParserType: "space",
			SourceURL:  rawURL,
			Episodes: []*bilibili.Episode{
				{
					Attribute:   bilibili.AttrVideo | bilibili.AttrSpace | bilibili.AttrNeedParse,
					BVID:        "BV1SpaceA1111",
					Title:       "UP甲空间视频",
					Number:      "1",
					Duration:    90,
					Uploader:    "UP甲",
					UploaderUID: 11111,
				},
			},
		}, nil
	}

	tr := ui.NewTester(a.view, 1220, 800)
	if err := tr.Click("进入 UP 主空间：UP甲"); err != nil {
		t.Fatalf("click row uploader button: %v", err)
	}
	select {
	case fn := <-posted:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for posted callback")
	}
	tr.Frame()

	if gotURL != "https://space.bilibili.com/11111" {
		t.Fatalf("parseFn got URL %q, want https://space.bilibili.com/11111", gotURL)
	}
	if a.parseResult == nil || a.parseResult.ParserType != "space" || a.parseResult.Title != "UP甲" {
		t.Fatalf("expected navigated to UP甲 space, got %+v", a.parseResult)
	}
}

func TestUploaderSpaceParseFailurePreservesCurrentVideo(t *testing.T) {
	a := newTestApp(t)
	videoURL := "https://www.bilibili.com/video/BV1RA2jzMEUy"
	a.urlInput = videoURL
	videoRes := &bilibili.ParseResult{
		Title:      "原视频",
		Category:   "投稿视频",
		ParserType: "video",
		SourceURL:  videoURL,
		Episodes: []*bilibili.Episode{
			{
				Attribute:   bilibili.AttrVideo | bilibili.AttrNormal,
				BVID:        "BV1RA2jzMEUy",
				CID:         1,
				Title:       "原视频",
				Number:      "1",
				Duration:    150,
				Uploader:    "测试UP",
				UploaderUID: 946974,
				Selected:    true,
			},
		},
	}
	a.parseResult = videoRes
	a.previewEp = videoRes.Episodes[0]
	wantSel := &bilibili.ResolvedSelection{
		MediaType:       bilibili.MediaDASH,
		ActualQualityID: bilibili.VideoQuality1080P,
	}
	a.previewSel = wantSel

	posted := make(chan func(), 8)
	a.postFn = func(fn func()) {
		posted <- fn
	}
	a.parseFn = func(_ context.Context, rawURL string, page int) (*bilibili.ParseResult, error) {
		return nil, errors.New("请求被风控拦截 (-352)")
	}

	tr := ui.NewTester(a.view, 1220, 800)
	if err := tr.Click("UP: 测试UP"); err != nil {
		t.Fatalf("click hero uploader button: %v", err)
	}
	select {
	case fn := <-posted:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for posted callback")
	}
	tr.Frame()

	if a.parseResult != videoRes {
		t.Fatalf("expected original video result preserved on space parse error")
	}
	if a.urlInput != videoURL {
		t.Fatalf("urlInput = %q, want restored %q", a.urlInput, videoURL)
	}
	if a.previewSel != wantSel {
		t.Fatalf("expected previewSel preserved on space parse error")
	}
	if len(a.parseNavStack) != 0 {
		t.Fatalf("expected parseNavStack empty on failed navigation, got %d", len(a.parseNavStack))
	}
	if !tr.HasText("请求被风控拦截 (-352)") {
		t.Fatalf("expected error message displayed, got texts: %v", tr.Texts())
	}
}

func TestOpenParseURLClearsNavStack(t *testing.T) {
	a := newTestApp(t)
	a.parseNavStack = []parseNavSnapshot{
		{urlInput: "https://www.bilibili.com/video/BV1RA2jzMEUy"},
	}
	a.closeParsePreview()
	if len(a.parseNavStack) != 0 {
		t.Fatalf("expected parseNavStack cleared by closeParsePreview, got %d", len(a.parseNavStack))
	}
}

func TestParsePreviewTopbarOmitsRefreshAndExternalOpen(t *testing.T) {
	a := newTestApp(t)
	a.parseResult = &bilibili.ParseResult{
		Title:      "测试视频",
		Category:   "投稿视频",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/BV1RA2jzMEUy",
		Episodes: []*bilibili.Episode{
			{
				Attribute: bilibili.AttrVideo | bilibili.AttrNormal,
				BVID:      "BV1RA2jzMEUy",
				CID:       1,
				Title:     "测试视频",
				Number:    "1",
				Duration:  120,
				Selected:  true,
			},
		},
	}

	tr := ui.NewTester(a.view, 1220, 800)
	if _, ok := tr.Find("重新解析"); ok {
		t.Fatalf("expected 重新解析 button removed from parse preview topbar")
	}
	if _, ok := tr.Find("在浏览器中打开原链接"); ok {
		t.Fatalf("expected 在浏览器中打开原链接 button removed from parse preview topbar")
	}
}

func TestParseHomeHistoryShowsOnlyDirectParses(t *testing.T) {
	a := newTestApp(t)
	posted := make(chan func(), 8)
	a.postFn = func(fn func()) {
		posted <- fn
	}
	drainUntil := func(done func() bool) {
		t.Helper()
		timeout := time.After(2 * time.Second)
		for !done() {
			select {
			case fn := <-posted:
				fn()
			case <-timeout:
				t.Fatalf("timed out waiting for posted callback condition")
			}
		}
	}

	videoURL := "https://www.bilibili.com/video/BV1RA2jzMEUy"
	clipURL := "https://www.bilibili.com/video/BV1ClipPaste1"
	spaceURL := "https://space.bilibili.com/946974"

	a.parseFn = func(_ context.Context, rawURL string, page int) (*bilibili.ParseResult, error) {
		switch rawURL {
		case videoURL:
			return &bilibili.ParseResult{
				Title:      "直接粘贴视频",
				Category:   "投稿视频",
				ParserType: "video",
				SourceURL:  videoURL,
				Episodes: []*bilibili.Episode{
					{
						Attribute:   bilibili.AttrVideo | bilibili.AttrNormal,
						BVID:        "BV1RA2jzMEUy",
						CID:         1,
						Title:       "直接粘贴视频",
						Number:      "1",
						Duration:    120,
						Uploader:    "测试UP",
						UploaderUID: 946974,
					},
				},
			}, nil
		case spaceURL:
			return &bilibili.ParseResult{
				Title:      "间接跳转空间",
				Category:   "UP主空间",
				ParserType: "space",
				SourceURL:  spaceURL,
				Episodes: []*bilibili.Episode{
					{
						Attribute:   bilibili.AttrVideo | bilibili.AttrSpace | bilibili.AttrNeedParse,
						BVID:        "BV1SpaceEp001",
						Title:       "空间视频1",
						Number:      "1",
						Duration:    90,
						Uploader:    "测试UP",
						UploaderUID: 946974,
					},
				},
			}, nil
		case clipURL:
			return &bilibili.ParseResult{
				Title:      "剪贴板链接视频",
				Category:   "投稿视频",
				ParserType: "video",
				SourceURL:  clipURL,
				Episodes: []*bilibili.Episode{
					{
						Attribute: bilibili.AttrVideo | bilibili.AttrNormal,
						BVID:      "BV1ClipPaste1",
						CID:       2,
						Title:     "剪贴板链接视频",
						Number:    "1",
						Duration:  100,
					},
				},
			}, nil
		default:
			t.Errorf("unexpected parse URL: %q", rawURL)
			return nil, context.Canceled
		}
	}

	a.urlInput = videoURL
	tr := ui.NewTester(a.view, 1220, 800)

	// 1. Direct parse via URL input box "解析" button.
	if err := tr.Click("解析"); err != nil {
		t.Fatalf("click 解析: %v", err)
	}
	drainUntil(func() bool { return !a.parsing && a.parseResult != nil && a.parseResult.SourceURL == videoURL })
	tr.Frame()

	// 2. Indirect parse via clicking UP主 space button.
	if err := tr.Click("UP: 测试UP"); err != nil {
		t.Fatalf("click UP: 测试UP: %v", err)
	}
	drainUntil(func() bool { return !a.parsing && a.parseResult != nil && a.parseResult.SourceURL == spaceURL })
	tr.Frame()

	// Verify space URL is stored as indirect and excluded from direct list.
	all := a.store.ListParseHistory()
	foundSpaceIndirect := false
	for _, e := range all {
		if e.URL == spaceURL {
			foundSpaceIndirect = e.Indirect
		}
	}
	if !foundSpaceIndirect {
		t.Fatalf("expected space URL stored as Indirect=true in ListParseHistory, got %+v", all)
	}
	for _, e := range a.store.ListDirectParseHistory() {
		if e.URL == spaceURL {
			t.Fatalf("expected space URL excluded from ListDirectParseHistory, got %+v", a.store.ListDirectParseHistory())
		}
	}

	// 3. Return twice to Parse Home and verify only direct video appears in 解析历史.
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回 (1): %v", err)
	}
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回 (2): %v", err)
	}
	if !tr.HasText("直接粘贴视频") {
		t.Fatalf("expected direct video in Parse Home 解析历史, got texts: %v", tr.Texts())
	}
	if tr.HasText("间接跳转空间") {
		t.Fatalf("expected indirect space hidden from Parse Home 解析历史, got texts: %v", tr.Texts())
	}

	// 4. Direct parse via clipboard banner "立即解析".
	a.clipBannerURL = clipURL
	tr.Frame()
	if err := tr.Click("立即解析"); err != nil {
		t.Fatalf("click 立即解析: %v", err)
	}
	drainUntil(func() bool { return !a.parsing && a.parseResult != nil && a.parseResult.SourceURL == clipURL })
	tr.Frame()
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回 after clipboard parse: %v", err)
	}
	if !tr.HasText("剪贴板链接视频") || !tr.HasText("直接粘贴视频") {
		t.Fatalf("expected both clipboard and typed parses in Parse Home 解析历史, got texts: %v", tr.Texts())
	}
	if tr.HasText("间接跳转空间") {
		t.Fatalf("expected indirect space still hidden from Parse Home 解析历史")
	}
}

func TestSpacePageBrowseOnlyAndClickVideoOpensDetail(t *testing.T) {
	normalEp := &bilibili.Episode{
		Attribute:  bilibili.AttrVideo | bilibili.AttrSpace | bilibili.AttrNeedParse,
		BVID:       "BV1SpaceVid01",
		Title:      "空间视频一",
		Number:     "1",
		Duration:   180,
		Uploader:   "测试UP",
		SpaceOwner: "测试UP",
	}
	cheeseEp := &bilibili.Episode{
		Attribute:  bilibili.AttrCheese | bilibili.AttrSpace | bilibili.AttrNeedParse,
		EPID:       7788,
		Title:      "空间课程二",
		Number:     "2",
		Duration:   600,
		Badge:      "课程",
		Uploader:   "测试UP",
		SpaceOwner: "测试UP",
	}
	if got := episodeDetailURL(normalEp); got != "https://www.bilibili.com/video/BV1SpaceVid01" {
		t.Fatalf("episodeDetailURL(normal) = %q, want https://www.bilibili.com/video/BV1SpaceVid01", got)
	}
	if got := episodeDetailURL(cheeseEp); got != "https://www.bilibili.com/cheese/play/ss7788" {
		t.Fatalf("episodeDetailURL(cheese) = %q, want https://www.bilibili.com/cheese/play/ss7788", got)
	}

	a := newTestApp(t)
	spaceURL := "https://space.bilibili.com/946974"
	videoURL := "https://www.bilibili.com/video/BV1SpaceVid01"
	a.parseResult = &bilibili.ParseResult{
		Title:       "测试UP",
		Category:    "UP主空间",
		ParserType:  "space",
		SourceURL:   spaceURL,
		Pagination:  true,
		CurrentPage: 1,
		TotalPages:  1,
		TotalItems:  2,
		Episodes:    []*bilibili.Episode{normalEp, cheeseEp},
	}

	posted := make(chan func(), 8)
	a.postFn = func(fn func()) {
		posted <- fn
	}
	drainUntil := func(done func() bool) {
		t.Helper()
		timeout := time.After(2 * time.Second)
		for !done() {
			select {
			case fn := <-posted:
				fn()
			case <-timeout:
				t.Fatalf("timed out waiting for posted callback condition")
			}
		}
	}

	var gotURL string
	var gotPage int
	a.parseFn = func(_ context.Context, rawURL string, page int) (*bilibili.ParseResult, error) {
		gotURL = rawURL
		gotPage = page
		return &bilibili.ParseResult{
			Title:      "空间视频一",
			Category:   "投稿视频",
			ParserType: "video",
			SourceURL:  videoURL,
			Episodes: []*bilibili.Episode{
				{
					Attribute:   bilibili.AttrVideo | bilibili.AttrNormal,
					BVID:        "BV1SpaceVid01",
					CID:         100,
					Title:       "空间视频一",
					Number:      "1",
					Duration:    180,
					Uploader:    "测试UP",
					UploaderUID: 946974,
				},
			},
		}, nil
	}

	tr := ui.NewTester(a.view, 1220, 800)

	// Space browse page displays videos without any download or selection UI.
	for _, want := range []string{"空间视频一", "空间课程二"} {
		if !tr.HasText(want) {
			t.Fatalf("expected %q visible on space browse page, got texts: %v", want, tr.Texts())
		}
	}
	for _, forbidden := range []string{"点击任意视频进入详情页下载", "开始下载", "下载内容", "全选", "反选", "选未下载", "清空勾选", "按单视频命名"} {
		if tr.HasText(forbidden) {
			t.Fatalf("expected %q hidden on space browse page, got texts: %v", forbidden, tr.Texts())
		}
	}

	// Clicking a video row opens its detail page with full download controls.
	if err := tr.Click("空间视频一"); err != nil {
		t.Fatalf("click 空间视频一: %v", err)
	}
	drainUntil(func() bool { return !a.parsing && a.parseResult != nil && a.parseResult.SourceURL == videoURL })
	tr.Frame()

	if gotURL != videoURL || gotPage != 1 {
		t.Fatalf("parseFn called with (%q, %d), want (%q, 1)", gotURL, gotPage, videoURL)
	}
	if a.parseResult.ParserType != "video" {
		t.Fatalf("expected ParserType=video, got %q", a.parseResult.ParserType)
	}
	if len(a.parseNavStack) != 1 {
		t.Fatalf("expected parseNavStack len 1, got %d", len(a.parseNavStack))
	}
	if !tr.HasText("来自：测试UP") {
		t.Fatalf("expected breadcrumb 来自：测试UP on video detail page, got texts: %v", tr.Texts())
	}
	for _, want := range []string{"开始下载", "下载内容", "全选"} {
		if !tr.HasText(want) {
			t.Fatalf("expected %q visible on video detail page, got texts: %v", want, tr.Texts())
		}
	}
	for _, e := range a.store.ListDirectParseHistory() {
		if e.URL == videoURL {
			t.Fatalf("expected video opened from space excluded from direct parse history")
		}
	}

	// Clicking 返回 navigates back to the browse-only space page.
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回: %v", err)
	}
	if a.parseResult == nil || a.parseResult.ParserType != "space" {
		t.Fatalf("expected returned to space page, got %+v", a.parseResult)
	}
	if len(a.parseNavStack) != 0 {
		t.Fatalf("expected parseNavStack empty, got %d", len(a.parseNavStack))
	}
	if tr.HasText("开始下载") {
		t.Fatalf("expected 开始下载 hidden after returning to space browse page")
	}
}

func TestTaskParseURL(t *testing.T) {
	tests := []struct {
		name string
		task *download.Task
		want string
	}{
		{
			name: "nil task",
			task: nil,
			want: "",
		},
		{
			name: "nil episode",
			task: &download.Task{ID: "legacy-1", Title: "无元数据"},
			want: "",
		},
		{
			name: "multi-part video strips page query",
			task: &download.Task{
				Episode: &bilibili.Episode{
					Attribute: bilibili.AttrVideo | bilibili.AttrPart,
					BVID:      "BV1RA2jzMEUy",
					URL:       "https://www.bilibili.com/video/BV1RA2jzMEUy?p=2",
				},
			},
			want: "https://www.bilibili.com/video/BV1RA2jzMEUy",
		},
		{
			name: "aid-only video converts to canonical bvid url",
			task: &download.Task{
				Episode: &bilibili.Episode{
					Attribute: bilibili.AttrVideo | bilibili.AttrNormal,
					AID:       170001,
				},
			},
			want: "https://www.bilibili.com/video/" + bilibili.AidToBvid(170001),
		},
		{
			name: "bangumi prefers season url over bvid",
			task: &download.Task{
				Episode: &bilibili.Episode{
					Attribute: bilibili.AttrBangumi,
					BVID:      "BV1BangumiEp1",
					SeasonID:  12345,
					EPID:      67890,
					URL:       "https://www.bilibili.com/bangumi/play/ep67890",
				},
			},
			want: "https://www.bilibili.com/bangumi/play/ss12345",
		},
		{
			name: "bangumi falls back to epid",
			task: &download.Task{
				Episode: &bilibili.Episode{
					Attribute: bilibili.AttrBangumi,
					EPID:      67890,
				},
			},
			want: "https://www.bilibili.com/bangumi/play/ep67890",
		},
		{
			name: "cheese prefers season url",
			task: &download.Task{
				Episode: &bilibili.Episode{
					Attribute: bilibili.AttrCheese,
					SeasonID:  4321,
					EPID:      999,
					URL:       "https://www.bilibili.com/cheese/play/ep999",
				},
			},
			want: "https://www.bilibili.com/cheese/play/ss4321",
		},
		{
			name: "cheese without season uses ep url",
			task: &download.Task{
				Episode: &bilibili.Episode{
					Attribute: bilibili.AttrCheese,
					EPID:      999,
					URL:       "https://www.bilibili.com/cheese/play/ep999",
				},
			},
			want: "https://www.bilibili.com/cheese/play/ep999",
		},
		{
			name: "lesson builds mall play url from ids",
			task: &download.Task{
				Episode: &bilibili.Episode{
					Attribute: bilibili.AttrLesson,
					CourseID:  10,
					LessonID:  20,
					ItemID:    30,
				},
			},
			want: "https://mall.bilibili.com/lesson/play?courseId=10&lessonId=20&itemId=30",
		},
		{
			name: "audio builds au url from sid",
			task: &download.Task{
				Episode: &bilibili.Episode{
					Attribute: bilibili.AttrAudio,
					SID:       5566,
				},
			},
			want: "https://www.bilibili.com/audio/au5566",
		},
		{
			name: "protocol-relative fallback url normalized",
			task: &download.Task{
				Episode: &bilibili.Episode{
					URL: "//www.bilibili.com/video/BV1Fallback01",
				},
			},
			want: "https://www.bilibili.com/video/BV1Fallback01",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskParseURL(tc.task); got != tc.want {
				t.Fatalf("taskParseURL() = %q, want %q", got, tc.want)
			}
		})
	}

	grp := &taskGroup{
		Key:  "bvid:BV1RA2jzMEUy",
		BVID: "BV1RA2jzMEUy",
		Tasks: []download.Task{
			{
				Episode: &bilibili.Episode{
					Attribute: bilibili.AttrVideo | bilibili.AttrPart,
					BVID:      "BV1RA2jzMEUy",
					URL:       "https://www.bilibili.com/video/BV1RA2jzMEUy?p=1",
				},
			},
		},
	}
	if got := taskGroupParseURL(grp); got != "https://www.bilibili.com/video/BV1RA2jzMEUy" {
		t.Fatalf("taskGroupParseURL() = %q, want canonical video URL", got)
	}
}

func TestCompletedPageOpenParseAndReturn(t *testing.T) {
	dir := t.TempDir()
	subFile := filepath.Join(dir, "single.字幕.zh-CN.srt")
	_ = os.WriteFile(subFile, []byte("1\n00:00:01,000 --> 00:00:03,000\n单P字幕内容\n"), 0o644)

	cfg := config.Load(dir)
	cfg.DownloadPath = dir
	cfg.ProxyMode = config.ProxyDisabled
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	_ = st.SaveTasks("completed.json", []*download.Task{
		{
			ID: "mp-1", Title: "P1 线性回归", Status: download.StatusCompleted,
			Progress: 100, TotalSize: 40 << 20, DownloadDir: dir, BaseName: "p1",
			Episode: &bilibili.Episode{
				Attribute:   bilibili.AttrVideo | bilibili.AttrPart,
				BVID:        "BV1RA2jzMEUy",
				CID:         101,
				PartNumber:  1,
				Number:      "1",
				Title:       "P1 线性回归",
				ParentTitle: "机器学习零基础入门",
				Uploader:    "沉潜UP",
				UploaderUID: 946974,
				URL:         "https://www.bilibili.com/video/BV1RA2jzMEUy?p=1",
			},
		},
		{
			ID: "mp-2", Title: "P2 神经网络", Status: download.StatusCompleted,
			Progress: 100, TotalSize: 50 << 20, DownloadDir: dir, BaseName: "p2",
			Episode: &bilibili.Episode{
				Attribute:   bilibili.AttrVideo | bilibili.AttrPart,
				BVID:        "BV1RA2jzMEUy",
				CID:         102,
				PartNumber:  2,
				Number:      "2",
				Title:       "P2 神经网络",
				ParentTitle: "机器学习零基础入门",
				Uploader:    "沉潜UP",
				UploaderUID: 946974,
				URL:         "https://www.bilibili.com/video/BV1RA2jzMEUy?p=2",
			},
		},
		{
			ID: "single-1", Title: "单P教程视频", Status: download.StatusCompleted,
			Progress: 100, TotalSize: 30 << 20, DownloadDir: dir, BaseName: "single", OutputPath: subFile,
			Episode: &bilibili.Episode{
				Attribute: bilibili.AttrVideo | bilibili.AttrNormal,
				BVID:      "BV1SingleVid1",
				CID:       201,
				Title:     "单P教程视频",
				Uploader:  "讲师UP",
				URL:       "https://www.bilibili.com/video/BV1SingleVid1",
			},
			DownloadedSubtitles: []additional.SubtitleTrackInfo{
				{File: subFile, Title: "中文（中国）", Language: "chi", Kind: "subtitle"},
			},
		},
		{
			ID: "legacy-1", Title: "无链接旧任务", Status: download.StatusCompleted,
			Progress: 100, TotalSize: 10 << 20, DownloadDir: dir, BaseName: "legacy",
		},
	})

	a := newApp(cfg, bilibili.NewClient(cfg), st)
	t.Cleanup(func() { a.dm.Shutdown() })
	a.page = pageCompleted

	posted := make(chan func(), 16)
	a.postFn = func(fn func()) {
		posted <- fn
	}
	drainUntil := func(done func() bool) {
		t.Helper()
		timeout := time.After(2 * time.Second)
		for !done() {
			select {
			case fn := <-posted:
				fn()
			case <-timeout:
				t.Fatalf("timed out waiting for posted callback condition")
			}
		}
	}

	const (
		multiURL  = "https://www.bilibili.com/video/BV1RA2jzMEUy"
		singleURL = "https://www.bilibili.com/video/BV1SingleVid1"
		spaceURL  = "https://space.bilibili.com/946974"
	)
	var parsedURLs []string
	a.parseFn = func(_ context.Context, rawURL string, page int) (*bilibili.ParseResult, error) {
		parsedURLs = append(parsedURLs, rawURL)
		switch rawURL {
		case multiURL:
			return &bilibili.ParseResult{
				Title:      "机器学习零基础入门",
				Category:   "分P视频",
				ParserType: "video",
				SourceURL:  multiURL,
				Episodes: []*bilibili.Episode{
					{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1RA2jzMEUy", CID: 101, PartNumber: 1, Number: "1", Title: "P1 线性回归", Uploader: "沉潜UP", UploaderUID: 946974, Duration: 300},
					{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1RA2jzMEUy", CID: 102, PartNumber: 2, Number: "2", Title: "P2 神经网络", Uploader: "沉潜UP", UploaderUID: 946974, Duration: 420},
					{Attribute: bilibili.AttrVideo | bilibili.AttrPart, BVID: "BV1RA2jzMEUy", CID: 103, PartNumber: 3, Number: "3", Title: "P3 Transformer 详解", Uploader: "沉潜UP", UploaderUID: 946974, Duration: 540},
				},
			}, nil
		case singleURL:
			return &bilibili.ParseResult{
				Title:      "单P教程视频",
				Category:   "投稿视频",
				ParserType: "video",
				SourceURL:  singleURL,
				Episodes: []*bilibili.Episode{
					{Attribute: bilibili.AttrVideo | bilibili.AttrNormal, BVID: "BV1SingleVid1", CID: 201, Number: "1", Title: "单P教程视频", Uploader: "讲师UP", Duration: 200},
				},
			}, nil
		case spaceURL:
			return &bilibili.ParseResult{
				Title:      "沉潜UP 的投稿空间",
				Category:   "UP主空间",
				ParserType: "space",
				SourceURL:  spaceURL,
				Episodes: []*bilibili.Episode{
					{Attribute: bilibili.AttrVideo | bilibili.AttrSpace | bilibili.AttrNeedParse, BVID: "BV1OtherVid01", Title: "UP 的其他视频", Uploader: "沉潜UP", SpaceOwner: "沉潜UP", Duration: 180},
				},
			}, nil
		default:
			t.Errorf("unexpected parse URL: %q", rawURL)
			return nil, context.Canceled
		}
	}

	tr := ui.NewTester(a.view, 1220, 800)

	// Completed group and standalone task show 进入解析 buttons; legacy task without Episode omits it.
	if _, ok := tr.Find("进入解析：机器学习零基础入门"); !ok {
		t.Fatalf("expected 进入解析 button on completed multi-P group card")
	}
	if _, ok := tr.Find("进入解析：单P教程视频"); !ok {
		t.Fatalf("expected 进入解析 button on completed standalone card")
	}
	if _, ok := tr.Find("进入解析：无链接旧任务"); ok {
		t.Fatalf("expected no 进入解析 button on completed task without Episode metadata")
	}

	// 1. Open parse preview from completed multi-P group card.
	if err := tr.Click("进入解析：机器学习零基础入门"); err != nil {
		t.Fatalf("click 进入解析 on multi-P group: %v", err)
	}
	drainUntil(func() bool { return !a.parsing && a.parseResult != nil && a.parseResult.SourceURL == multiURL })
	tr.Frame()

	if a.page != pageParse {
		t.Fatalf("page = %v, want pageParse", a.page)
	}
	if !tr.HasText("P3 Transformer 详解") {
		t.Fatalf("expected remaining part P3 visible in parse preview, got texts: %v", tr.Texts())
	}
	if !tr.HasText("来自：已完成") {
		t.Fatalf("expected 来自：已完成 breadcrumb on parse preview opened from Completed, got texts: %v", tr.Texts())
	}
	if !tr.HasText("开始下载") {
		t.Fatalf("expected download controls visible in parse preview")
	}
	// Indirect parse from Completed must NOT pollute Parse Home's direct copy-paste history.
	if direct := a.store.ListDirectParseHistory(); len(direct) != 0 {
		t.Fatalf("expected completed->parse excluded from direct parse history, got %+v", direct)
	}

	// 2. Navigate deeper into UP主 space, then click 返回 twice to return to video and then back to Completed.
	if err := tr.Click("UP: 沉潜UP"); err != nil {
		t.Fatalf("click UP: 沉潜UP: %v", err)
	}
	drainUntil(func() bool { return !a.parsing && a.parseResult != nil && a.parseResult.SourceURL == spaceURL })
	tr.Frame()

	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回 from space: %v", err)
	}
	if a.page != pageParse || a.parseResult == nil || a.parseResult.SourceURL != multiURL {
		t.Fatalf("expected first 返回 to restore video preview, got page=%v res=%+v", a.page, a.parseResult)
	}
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回 from video to completed: %v", err)
	}
	if a.page != pageCompleted {
		t.Fatalf("expected second 返回 to return to pageCompleted, got %v", a.page)
	}
	if a.parseResult != nil {
		t.Fatalf("expected parseResult cleared after returning to Completed")
	}

	// 3. Open parse preview from standalone completed card and return to Completed.
	if err := tr.Click("进入解析：单P教程视频"); err != nil {
		t.Fatalf("click 进入解析 on standalone completed card: %v", err)
	}
	drainUntil(func() bool { return !a.parsing && a.parseResult != nil && a.parseResult.SourceURL == singleURL })
	tr.Frame()

	if a.page != pageParse || !tr.HasText("来自：已完成") {
		t.Fatalf("expected standalone parse preview with 来自：已完成 breadcrumb")
	}
	if err := tr.Click("返回"); err != nil {
		t.Fatalf("click 返回 from standalone preview: %v", err)
	}
	if a.page != pageCompleted {
		t.Fatalf("expected 返回 from standalone preview to return to pageCompleted, got %v", a.page)
	}

	// 4. Clicking the standalone completed card title still opens the Subtitle Viewer.
	if err := tr.Click("单P教程视频"); err != nil {
		t.Fatalf("click standalone completed card title for subtitles: %v", err)
	}
	if !a.subViewer.open || !tr.HasText("单P字幕内容") {
		t.Fatalf("expected clicking standalone completed card title to still open subtitle viewer")
	}

	wantParsed := []string{multiURL, spaceURL, singleURL}
	if len(parsedURLs) != len(wantParsed) {
		t.Fatalf("parsedURLs = %v, want %v", parsedURLs, wantParsed)
	}
	for i := range wantParsed {
		if parsedURLs[i] != wantParsed[i] {
			t.Fatalf("parsedURLs[%d] = %q, want %q", i, parsedURLs[i], wantParsed[i])
		}
	}
}

func TestParsePreviewNoDefaultSelectionAndDynamicDockUpdate(t *testing.T) {
	a := newTestApp(t)
	a.dlOpts.Types = download.TypeVideo | download.TypeAudio

	const videoURL = "https://www.bilibili.com/video/BV1NoAutoSel"
	ep1 := &bilibili.Episode{
		Attribute:   bilibili.AttrVideo | bilibili.AttrPart,
		BVID:        "BV1NoAutoSel",
		CID:         101,
		PartNumber:  1,
		Number:      "1",
		Title:       "P1 标题",
		ParentTitle: "无默认勾选测试视频",
		Duration:    120,
		Uploader:    "测试UP",
	}
	ep2 := &bilibili.Episode{
		Attribute:   bilibili.AttrVideo | bilibili.AttrPart,
		BVID:        "BV1NoAutoSel",
		CID:         102,
		PartNumber:  2,
		Number:      "2",
		Title:       "P2 标题",
		ParentTitle: "无默认勾选测试视频",
		Duration:    240,
		Uploader:    "测试UP",
	}

	posted := make(chan func(), 16)
	a.postFn = func(fn func()) { posted <- fn }
	drainUntil := func(done func() bool) {
		t.Helper()
		timeout := time.After(2 * time.Second)
		for !done() {
			select {
			case fn := <-posted:
				fn()
			case <-timeout:
				t.Fatalf("timed out waiting for posted callback condition")
			}
		}
	}

	a.parseFn = func(_ context.Context, rawURL string, page int) (*bilibili.ParseResult, error) {
		return &bilibili.ParseResult{
			Title:        "无默认勾选测试视频",
			Category:     "分P视频",
			ParserType:   "video",
			SourceURL:    videoURL,
			HighlightIdx: 1,
			Episodes:     []*bilibili.Episode{ep1, ep2},
		}, nil
	}

	previewCalls := 0
	a.previewFn = func(_ context.Context, ep *bilibili.Episode, opts download.TaskOptions) (*bilibili.PlayInfo, *bilibili.ResolvedSelection, error) {
		previewCalls++
		if ep.CID == 101 {
			vs := &bilibili.VideoStream{QualityID: bilibili.VideoQuality1080P, CodecID: bilibili.VideoCodecAVC, Width: 1920, Height: 1080, FrameRate: "30", Size: 10 << 20}
			as := &bilibili.AudioStream{QualityID: bilibili.AudioQuality192K, Size: 2 << 20}
			return &bilibili.PlayInfo{
				MediaType:          bilibili.MediaDASH,
				AvailableQualities: []int{bilibili.VideoQuality1080P},
				VideoStreams:       map[int]map[int]*bilibili.VideoStream{bilibili.VideoQuality1080P: {bilibili.VideoCodecAVC: vs}},
				AudioStreams:       map[int]*bilibili.AudioStream{bilibili.AudioQuality192K: as},
				AudioOrder:         []int{bilibili.AudioQuality192K},
			}, &bilibili.ResolvedSelection{
				MediaType:          bilibili.MediaDASH,
				ActualQualityID:    bilibili.VideoQuality1080P,
				ActualCodecID:      bilibili.VideoCodecAVC,
				ActualAudioID:      bilibili.AudioQuality192K,
				Video:              vs,
				Audio:              as,
				EstimatedVideoSize: 10 << 20,
				EstimatedAudioSize: 2 << 20,
			}, nil
		}
		vs := &bilibili.VideoStream{QualityID: bilibili.VideoQuality4K, CodecID: bilibili.VideoCodecHEVC, Width: 3840, Height: 2160, FrameRate: "60", Size: 50 << 20}
		as := &bilibili.AudioStream{QualityID: bilibili.AudioQualityHiRes, Size: 5 << 20}
		return &bilibili.PlayInfo{
			MediaType:          bilibili.MediaDASH,
			AvailableQualities: []int{bilibili.VideoQuality4K},
			VideoStreams:       map[int]map[int]*bilibili.VideoStream{bilibili.VideoQuality4K: {bilibili.VideoCodecHEVC: vs}},
			AudioStreams:       map[int]*bilibili.AudioStream{bilibili.AudioQualityHiRes: as},
			AudioOrder:         []int{bilibili.AudioQualityHiRes},
		}, &bilibili.ResolvedSelection{
			MediaType:          bilibili.MediaDASH,
			ActualQualityID:    bilibili.VideoQuality4K,
			ActualCodecID:      bilibili.VideoCodecHEVC,
			ActualAudioID:      bilibili.AudioQualityHiRes,
			Video:              vs,
			Audio:              as,
			EstimatedVideoSize: 50 << 20,
			EstimatedAudioSize: 5 << 20,
		}, nil
	}

	a.urlInput = videoURL
	tr := ui.NewTester(a.view, 1220, 800)
	if err := tr.Click("解析"); err != nil {
		t.Fatalf("click 解析: %v", err)
	}
	drainUntil(func() bool { return !a.parsing && a.parseResult != nil })
	tr.Frame()

	// Entry: nothing checked, no stream preview call, no per-row 预览流 button.
	if ep1.Selected || ep2.Selected {
		t.Fatalf("expected no episode auto-selected on entry, got ep1=%v ep2=%v", ep1.Selected, ep2.Selected)
	}
	if previewCalls != 0 {
		t.Fatalf("expected previewCalls=0 on entry, got %d", previewCalls)
	}
	if tr.HasText("预览流") {
		t.Fatalf("expected per-row 预览流 button removed")
	}
	if !tr.HasText("开始下载 (0)") {
		t.Fatalf("expected 开始下载 (0) on entry, got texts: %v", tr.Texts())
	}
	if !tr.HasText("请勾选需要下载的视频条目以查看媒体流与预估大小") {
		t.Fatalf("expected empty-selection prompt on entry, got texts: %v", tr.Texts())
	}

	// Check P1 -> probes P1 and shows 1080P / 12.00 MB.
	if err := tr.Click("勾选：P1 标题"); err != nil {
		t.Fatalf("click 勾选：P1 标题: %v", err)
	}
	drainUntil(func() bool { return !a.previewLoading && a.previewEp == ep1 && a.previewSel != nil })
	tr.Frame()
	if previewCalls != 1 {
		t.Fatalf("previewCalls = %d, want 1", previewCalls)
	}
	if !tr.HasText("开始下载 (1)") || !tr.HasText("约 12.00 MB") || !hasTextContaining(tr.Texts(), "1080P") {
		t.Fatalf("expected P1 preview info in dock, got texts: %v", tr.Texts())
	}

	// Check P2 -> probes P2 and shows aggregated 67.00 MB for 2 selected items.
	if err := tr.Click("勾选：P2 标题"); err != nil {
		t.Fatalf("click 勾选：P2 标题: %v", err)
	}
	drainUntil(func() bool { return !a.previewLoading && a.previewEp == ep2 && a.previewSel != nil })
	tr.Frame()
	if previewCalls != 2 {
		t.Fatalf("previewCalls = %d, want 2", previewCalls)
	}
	if !tr.HasText("开始下载 (2)") || !tr.HasText("已选 2 项 · 总时长 06:00") || !tr.HasText("合计约 67.00 MB") || !hasTextContaining(tr.Texts(), "4K") {
		t.Fatalf("expected aggregated P1+P2 preview info in dock, got texts: %v", tr.Texts())
	}

	// Uncheck 视频 -> audio only (2MB + 5MB = 7.00 MB).
	if err := tr.Click("视频"); err != nil {
		t.Fatalf("uncheck 视频: %v", err)
	}
	if !tr.HasText("合计约 7.00 MB") || hasTextContaining(tr.Texts(), "视频 4K") {
		t.Fatalf("expected audio-only dock update, got texts: %v", tr.Texts())
	}

	// Uncheck 音频 and check 字幕 -> extra-only message.
	if err := tr.Click("音频"); err != nil {
		t.Fatalf("uncheck 音频: %v", err)
	}
	if err := tr.Click("字幕"); err != nil {
		t.Fatalf("check 字幕: %v", err)
	}
	if !tr.HasText("仅下载附加内容：字幕") {
		t.Fatalf("expected extra-only summary in dock, got texts: %v", tr.Texts())
	}

	// Re-enable 视频 & 音频, uncheck P2 -> cache hit reverts to P1 with no extra preview call.
	if err := tr.Click("视频"); err != nil {
		t.Fatalf("re-check 视频: %v", err)
	}
	if err := tr.Click("音频"); err != nil {
		t.Fatalf("re-check 音频: %v", err)
	}
	if err := tr.Click("勾选：P2 标题"); err != nil {
		t.Fatalf("uncheck P2: %v", err)
	}
	if previewCalls != 2 {
		t.Fatalf("expected cache hit when reverting to P1, got previewCalls=%d", previewCalls)
	}
	if a.previewEp != ep1 || !tr.HasText("开始下载 (1)") || !tr.HasText("约 12.00 MB") || !hasTextContaining(tr.Texts(), "1080P") {
		t.Fatalf("expected dock reverted to P1 info, got texts: %v", tr.Texts())
	}

	// Clear selection -> resets dock cleanly.
	if err := tr.Click("清空勾选"); err != nil {
		t.Fatalf("click 清空勾选: %v", err)
	}
	if !tr.HasText("开始下载 (0)") || !tr.HasText("请勾选需要下载的视频条目以查看媒体流与预估大小") {
		t.Fatalf("expected dock reset after 清空勾选, got texts: %v", tr.Texts())
	}
}

func TestEpisodeContextMenuCopyAndPreviewDialog(t *testing.T) {
	a := newTestApp(t)
	ep1 := &bilibili.Episode{
		Attribute:   bilibili.AttrVideo | bilibili.AttrPart,
		BVID:        "BV1CtxMenu01",
		CID:         201,
		PartNumber:  1,
		Number:      "1",
		Title:       "P1 线性回归",
		ParentTitle: "机器学习合集",
		Duration:    300,
		Uploader:    "沉潜UP",
	}
	ep2 := &bilibili.Episode{
		Attribute:   bilibili.AttrVideo | bilibili.AttrPart,
		BVID:        "BV1CtxMenu01",
		CID:         202,
		PartNumber:  2,
		Number:      "2",
		Title:       "P2 神经网络",
		ParentTitle: "机器学习合集",
		Duration:    420,
		Uploader:    "沉潜UP",
		URL:         "https://www.bilibili.com/video/BV1CtxMenu01?p=2",
	}
	a.parseResult = &bilibili.ParseResult{
		Title:      "机器学习合集",
		Category:   "分P视频",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/BV1CtxMenu01",
		Episodes:   []*bilibili.Episode{ep1, ep2},
	}

	posted := make(chan func(), 8)
	a.postFn = func(fn func()) { posted <- fn }
	a.previewFn = func(_ context.Context, ep *bilibili.Episode, opts download.TaskOptions) (*bilibili.PlayInfo, *bilibili.ResolvedSelection, error) {
		vs4k := &bilibili.VideoStream{QualityID: bilibili.VideoQuality4K, CodecID: bilibili.VideoCodecHEVC, Width: 3840, Height: 2160, FrameRate: "60", Bandwidth: 8_000_000, Size: 80 << 20}
		vs1080 := &bilibili.VideoStream{QualityID: bilibili.VideoQuality1080P, CodecID: bilibili.VideoCodecAVC, Width: 1920, Height: 1080, FrameRate: "30", Bandwidth: 3_000_000, Size: 30 << 20}
		asHiRes := &bilibili.AudioStream{QualityID: bilibili.AudioQualityHiRes, Codecs: "fLaC", Bandwidth: 900_000, Size: 12 << 20}
		as192 := &bilibili.AudioStream{QualityID: bilibili.AudioQuality192K, Codecs: "mp4a.40.2", Bandwidth: 192_000, Size: 4 << 20}
		return &bilibili.PlayInfo{
			MediaType:          bilibili.MediaDASH,
			AvailableQualities: []int{bilibili.VideoQuality4K, bilibili.VideoQuality1080P},
			VideoStreams: map[int]map[int]*bilibili.VideoStream{
				bilibili.VideoQuality4K:    {bilibili.VideoCodecHEVC: vs4k},
				bilibili.VideoQuality1080P: {bilibili.VideoCodecAVC: vs1080},
			},
			AudioStreams: map[int]*bilibili.AudioStream{
				bilibili.AudioQualityHiRes: asHiRes,
				bilibili.AudioQuality192K:  as192,
			},
			AudioOrder: []int{bilibili.AudioQualityHiRes, bilibili.AudioQuality192K},
		}, &bilibili.ResolvedSelection{
			MediaType:          bilibili.MediaDASH,
			ActualQualityID:    bilibili.VideoQuality4K,
			ActualCodecID:      bilibili.VideoCodecHEVC,
			ActualAudioID:      bilibili.AudioQualityHiRes,
			Video:              vs4k,
			Audio:              asHiRes,
			EstimatedVideoSize: 80 << 20,
			EstimatedAudioSize: 12 << 20,
		}, nil
	}

	tr := ui.NewTester(a.view, 1220, 800)
	if tr.HasText("预览流") {
		t.Fatalf("expected 预览流 button removed")
	}

	// Right-click menu items: 预览, 复制名称.
	if err := tr.RightClick("P2 神经网络"); err != nil {
		t.Fatalf("right-click P2 神经网络: %v", err)
	}
	menu := tr.Menu()
	if len(menu) != 2 || menu[0] != "预览" || menu[1] != "复制名称" {
		t.Fatalf("context menu = %v, want [预览 复制名称]", menu)
	}
	if err := tr.ChooseMenuItem("复制名称"); err != nil {
		t.Fatalf("choose 复制名称: %v", err)
	}
	if got := tr.Clipboard(); got != "P2 神经网络" {
		t.Fatalf("clipboard = %q, want %q", got, "P2 神经网络")
	}

	// Open preview dialog via right-click menu.
	if err := tr.RightClick("P2 神经网络"); err != nil {
		t.Fatalf("right-click P2 神经网络 (2): %v", err)
	}
	if err := tr.ChooseMenuItem("预览"); err != nil {
		t.Fatalf("choose 预览: %v", err)
	}
	timeout := time.After(2 * time.Second)
	for a.epPreviewDlg.loading || a.epPreviewDlg.sel == nil {
		select {
		case fn := <-posted:
			fn()
		case <-timeout:
			t.Fatalf("timed out waiting for episode preview dialog data")
		}
	}
	tr.Frame()

	if !a.epPreviewDlg.open {
		t.Fatalf("expected episode preview dialog open")
	}
	for _, want := range []string{"BV1CtxMenu01", "CID 202", "DASH", "4K 超清", "1080P 高清", "Hi-Res 无损", "192K 高品质", "预估合计：92.00 MB"} {
		if !hasTextContaining(tr.Texts(), want) {
			t.Fatalf("expected %q in preview dialog, got texts: %v", want, tr.Texts())
		}
	}

	if err := tr.Click("关闭"); err != nil {
		t.Fatalf("click 关闭: %v", err)
	}
	if a.epPreviewDlg.open {
		t.Fatalf("expected episode preview dialog closed after clicking 关闭")
	}
}

func TestHeroVideoDescriptionFoldExpandAndCopy(t *testing.T) {
	// 1. Short description: shows copy button, omits fold/expand toggle.
	a := newTestApp(t)
	shortDesc := "简短的视频介绍内容。"
	a.parseResult = &bilibili.ParseResult{
		Title:      "短简介视频",
		Category:   "投稿视频",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/BV1ShortDesc",
		Episodes: []*bilibili.Episode{
			{Attribute: bilibili.AttrVideo | bilibili.AttrNormal, BVID: "BV1ShortDesc", CID: 1, Number: "1", Title: "短简介视频", Description: shortDesc},
		},
	}
	tr := ui.NewTester(a.view, 1220, 800)
	if !tr.HasText("视频简介") || !tr.HasText("复制简介") || !tr.HasText(shortDesc) {
		t.Fatalf("expected short description and copy button visible, got texts: %v", tr.Texts())
	}
	if tr.HasText("展开全部") {
		t.Fatalf("expected no 展开全部 button for short description")
	}
	if err := tr.Click("复制简介"); err != nil {
		t.Fatalf("click 复制简介 (short): %v", err)
	}
	if got := tr.Clipboard(); got != shortDesc {
		t.Fatalf("clipboard = %q, want %q", got, shortDesc)
	}

	// 2. Long multi-line description: collapsible toggle & full copy.
	longDesc := "第一行简介说明内容\n第二行简介说明内容\n第三行简介说明内容\n第四行简介说明内容\n第五行简介说明内容"
	a.parseResult = &bilibili.ParseResult{
		Title:      "长简介视频",
		Category:   "投稿视频",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/BV1LongDesc",
		Episodes: []*bilibili.Episode{
			{Attribute: bilibili.AttrVideo | bilibili.AttrNormal, BVID: "BV1LongDesc", CID: 2, Number: "1", Title: "长简介视频", Description: longDesc},
		},
	}
	tr.Frame()
	if !tr.HasText("展开全部") {
		t.Fatalf("expected 展开全部 button for long description, got texts: %v", tr.Texts())
	}
	if err := tr.Click("展开全部"); err != nil {
		t.Fatalf("click 展开全部: %v", err)
	}
	if !a.parseDescExpanded || !tr.HasText("收起简介") {
		t.Fatalf("expected description expanded with 收起简介 toggle")
	}
	if err := tr.Click("收起简介"); err != nil {
		t.Fatalf("click 收起简介: %v", err)
	}
	if a.parseDescExpanded || !tr.HasText("展开全部") {
		t.Fatalf("expected description collapsed with 展开全部 toggle")
	}
	if err := tr.Click("复制简介"); err != nil {
		t.Fatalf("click 复制简介 (long): %v", err)
	}
	if got := tr.Clipboard(); got != longDesc {
		t.Fatalf("clipboard = %q, want %q", got, longDesc)
	}

	// 3. Placeholder "-" description hides the section.
	tr.Advance(5 * time.Second)
	a.parseResult = &bilibili.ParseResult{
		Title:      "无简介视频",
		Category:   "投稿视频",
		ParserType: "video",
		SourceURL:  "https://www.bilibili.com/video/BV1NoDesc",
		Episodes: []*bilibili.Episode{
			{Attribute: bilibili.AttrVideo | bilibili.AttrNormal, BVID: "BV1NoDesc", CID: 3, Number: "1", Title: "无简介视频", Description: "-"},
		},
	}
	tr.Frame()
	if tr.HasText("视频简介") || tr.HasText("复制简介") {
		t.Fatalf("expected 视频简介 hidden for placeholder '-' description, got texts: %v", tr.Texts())
	}
}

func hasTextContaining(texts []string, needle string) bool {
	for _, s := range texts {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}
