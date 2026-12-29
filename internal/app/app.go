package app

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"rsc.io/qr"

	"bili23-mygo/internal/additional"
	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
	"bili23-mygo/internal/download"
	"bili23-mygo/internal/ffmpeg"
	"bili23-mygo/internal/store"
)

type pageKind int

const (
	pageParse pageKind = iota
	pageDownloading
	pageCompleted
	pageLibrary
	pageHistory
	pageSettings
)

type logEntry struct {
	Time  string
	Level string
	Msg   string
}

type loginDialogState struct {
	open      bool
	tab       int // 0=QR, 1=Cookie
	gen       int
	qrKey     string
	qrCode    *qr.Code
	qrBitmap  *ui.Bitmap
	qrStatus  int
	qrErr     string
	finished  bool
	cookieTxt string
	cookieErr string
	verifying bool
}

type batchDialogState struct {
	open     bool
	text     string
	parsing  bool
	doneCnt  int
	totalCnt int
	err      string
}

type dupDialogState struct {
	open     bool
	dupCount int
	episodes []*bilibili.Episode
	opts     download.TaskOptions
}

type libraryState struct {
	tab        int // 0=Favorites, 1=Subscriptions, 2=FollowBangumi, 3=FollowCinema
	loading    bool
	err        string
	entries    []bilibili.FavoriteEntry
	loadedTab  int
	loadedUID  int64
}

type cachedSubDiscovery struct {
	sig    string
	tracks []additional.SubtitleTrackInfo
}

type parseNavSnapshot struct {
	urlInput          string
	parseResult       *bilibili.ParseResult
	parseFilter       string
	parseScroll       ui.ScrollState
	parseDescExpanded bool
	previewEp         *bilibili.Episode
	previewPlayInfo   *bilibili.PlayInfo
	previewSel        *bilibili.ResolvedSelection
	previewErr        string
}

type previewCacheEntry struct {
	playInfo *bilibili.PlayInfo
	sel      *bilibili.ResolvedSelection
}

type episodePreviewDialogState struct {
	open     bool
	gen      int
	ep       *bilibili.Episode
	loading  bool
	err      string
	playInfo *bilibili.PlayInfo
	sel      *bilibili.ResolvedSelection
	scroll   ui.ScrollState
}

type subtitleViewerState struct {
	open      bool
	title     string
	tracks    []additional.SubtitleTrackInfo
	activeIdx int
	cues      []additional.SubtitleCue
	rawText   string
	loadErr   string
	search    string
	mode      int // 0=timeline, 1=raw
	scroll    ui.ScrollState
}

// App holds all state for the Bili23 MyGo native desktop client.
// UI-visible fields are read and mutated on the main UI thread (via post).
type App struct {
	win    *mygo.Window
	cfg    *config.Config
	client *bilibili.Client
	store  *store.Store
	dm     *download.Manager
	art    *artCache
	pal    palette

	page pageKind

	// Account & login
	profile     *bilibili.UserProfile
	accountOpen bool
	login       loginDialogState

	// Parse page state
	urlInput          string
	urlBox            ui.Handle
	parseGen          int
	parsing           bool
	parseErr          string
	parseResult       *bilibili.ParseResult
	parseNavStack     []parseNavSnapshot
	parseReturnPage   pageKind
	parseStatusText   string
	parseFn           func(ctx context.Context, rawURL string, page int) (*bilibili.ParseResult, error)
	postFn            func(fn func())
	parseFilter       string
	parseScroll       ui.ScrollState
	parseDescExpanded bool
	parseHomeScroll   ui.ScrollState
	parseHistSearch   string
	parseHistCategory string
	previewLoading    bool
	previewErr        string
	previewEp         *bilibili.Episode
	previewPlayInfo   *bilibili.PlayInfo
	previewSel        *bilibili.ResolvedSelection
	previewGen        int
	previewCache      map[string]previewCacheEntry
	previewFn         func(ctx context.Context, ep *bilibili.Episode, opts download.TaskOptions) (*bilibili.PlayInfo, *bilibili.ResolvedSelection, error)
	epPreviewDlg      episodePreviewDialogState
	dlOpts            download.TaskOptions
	batch             batchDialogState
	dupDialog         dupDialogState

	// Download & Completed pages state
	dlSearch       string
	dlStatusFilter int // 0=all, 1=active, 2=queued, 3=paused, 4=failed
	dlSortBy       int // 0=created, 1=title, 2=size, 3=progress
	dlScroll       ui.ScrollState
	dlGroupOpen    map[string]bool
	compSearch     string
	compScroll     ui.ScrollState
	compGroupOpen  map[string]bool
	subCache       map[string]cachedSubDiscovery
	subViewer      subtitleViewerState

	// Library page
	lib       libraryState
	libScroll ui.ScrollState

	// History & Logs page
	histTab       int // 0=parse history, 1=logs
	histSearch    string
	histCategory  string
	histScroll    ui.ScrollState
	logLevel      string // "", "INFO", "WARN", "ERROR"
	logScroll     ui.ScrollState
	logsMu        sync.Mutex
	logs          []logEntry

	// Settings page state
	settingsTab      int // 0=download, 1=media/additional, 2=naming, 3=network/tools, 4=appearance
	settingsScroll   ui.ScrollState
	namingTypeIdx    int
	namingRuleInput  string
	proxyTesting     bool
	proxyTestResult  string
	ffmpegDetected   string
	ffmpegErr        string
	proxyPortInput   string
	speedLimitInput  string
	threadInput      string
	parallelInput    string
	mergeParInput    string
	retryCountInput  string

	// Clipboard monitor & toast
	clipOff       func()
	clipLastRaw   string
	clipBannerURL string
	toast         string
	quitting      bool
}

// Run starts the Bili23 MyGo native desktop application.
func Run() error {
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}

	var a *App
	mygo.App.WhenReady(func() {
		dataDir := config.DataDir()
		cfg := config.Load(dataDir)
		cfg.ApplyAppearance()

		st, err := store.Open(dataDir)
		if err != nil {
			panic(err)
		}
		client := bilibili.NewClient(cfg)

		a = newApp(cfg, client, st)
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:                "Bili23 MyGo",
			Width:                1220,
			Height:               800,
			MinWidth:             920,
			MinHeight:            620,
			StateKey:             "main",
			TitleBarStyle:        mygo.TitleBarHidden,
			TitleBarHeight:       44,
			TrafficLightPosition: &mygo.Point{X: 20, Y: 20},
			Vibrancy:             mygo.VibrancySidebar,
			BackgroundColor:      "light-dark(#ffffff, #141416)",
			Content:              ui.View(a.view),
		})
		a.setMenu()
		a.boot()
		a.syncClipboardMonitor()
	})

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		if a != nil {
			a.quitting = true
			if a.clipOff != nil {
				a.clipOff()
			}
			a.dm.Shutdown()
			_ = a.cfg.Save()
		}
	})
	mygo.App.OnActivate(func(bool) {
		if a != nil && a.win != nil {
			a.win.Show()
			a.win.Focus()
		}
	})
	mygo.App.OnSecondInstance(func([]string, string) {
		if a != nil && a.win != nil {
			a.win.Show()
			a.win.Focus()
		}
	})
	return mygo.App.Run()
}

func newApp(cfg *config.Config, client *bilibili.Client, st *store.Store) *App {
	snap := cfg.Snapshot()
	a := &App{
		cfg:             cfg,
		client:          client,
		store:           st,
		page:            pageParse,
		dlOpts:          download.OptionsFromConfig(snap),
		previewCache:    map[string]previewCacheEntry{},
		dlGroupOpen:     map[string]bool{},
		compGroupOpen:   map[string]bool{},
		subCache:        map[string]cachedSubDiscovery{},
		lib:             libraryState{loadedTab: -1},
		proxyPortInput:  fmt.Sprintf("%d", snap.ProxyPort),
		speedLimitInput: fmt.Sprintf("%.1f", snap.SpeedLimitMBps),
		threadInput:     fmt.Sprintf("%d", snap.DownloadThread),
		parallelInput:   fmt.Sprintf("%d", snap.DownloadParallel),
		mergeParInput:   fmt.Sprintf("%d", snap.MergeParallel),
		retryCountInput: fmt.Sprintf("%d", snap.AutoRetryMaxCount),
	}
	a.art = newArtCache(client, a.post)
	a.dm = download.NewManager(
		client,
		cfg,
		st,
		func() { a.post(func() {}) },
		func(task download.Task) { a.onTaskCompleted(task) },
		func(level, msg string) { a.appendLog(level, msg) },
	)
	a.refreshFFmpegStatus()
	a.syncNamingEditorFromConfig()
	return a
}

func (a *App) post(fn func()) {
	if a.postFn != nil {
		a.postFn(fn)
		return
	}
	if a.win == nil {
		return
	}
	a.win.Update(fn)
}

func (a *App) appendLog(level, msg string) {
	entry := logEntry{
		Time:  time.Now().Format("15:04:05"),
		Level: level,
		Msg:   msg,
	}
	a.logsMu.Lock()
	if len(a.logs) >= 500 {
		a.logs = a.logs[1:]
	}
	a.logs = append(a.logs, entry)
	a.logsMu.Unlock()
	a.post(func() {})
}

func (a *App) boot() {
	a.appendLog("INFO", "Bili23 MyGo 启动完成")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		a.client.InitCookies(ctx)
		prof, err := a.client.FetchUserProfile(ctx)
		a.post(func() {
			if err != nil {
				a.appendLog("WARN", fmt.Sprintf("初始化 B 站会话失败: %v", err))
				return
			}
			a.profile = prof
			if prof != nil {
				a.appendLog("INFO", fmt.Sprintf("已恢复登录账号: %s (UID %d)", prof.Nickname, prof.UID))
			} else if a.cfg.Snapshot().Auth.IsLogin {
				a.toast = "账号登录状态已过期，请重新登录"
				a.appendLog("WARN", "账号登录状态已过期")
			}
		})
	}()
}

func (a *App) onTaskCompleted(task download.Task) {
	if a.cfg.Snapshot().ShowNotification && mygo.NotificationsSupported() {
		n := mygo.NewNotification(mygo.NotificationOptions{
			Title: "下载完成",
			Body:  task.Title,
		})
		_ = n.Show()
	}
	a.post(func() {
		a.toast = "下载完成：" + task.Title
		delete(a.subCache, task.ID)
		if a.parseResult != nil {
			download.MarkDownloadedEpisodes(a.store, a.parseResult.Episodes, a.cfg.Snapshot().MarkDownloaded)
		}
	})
}

func (a *App) setAppearance(appearance string) {
	_ = a.cfg.Update(func(cfg *config.Config) { cfg.Appearance = appearance })
	// Headless UI tests have no running native app loop; the config value is enough there.
	if a.win != nil {
		a.cfg.ApplyAppearance()
	}
}

func (a *App) refreshFFmpegStatus() {
	bin, err := ffmpeg.FindExecutable(a.cfg.Snapshot().FFmpegPath)
	if err != nil {
		a.ffmpegDetected = ""
		a.ffmpegErr = err.Error()
	} else {
		a.ffmpegDetected = bin
		a.ffmpegErr = ""
	}
}

func (a *App) syncClipboardMonitor() {
	if a.clipOff != nil {
		a.clipOff()
		a.clipOff = nil
	}
	if !a.cfg.Snapshot().MonitorClipboard {
		a.clipBannerURL = ""
		return
	}
	check := func() {
		txt := mygo.Clipboard.ReadText()
		if txt == "" || txt == a.clipLastRaw {
			return
		}
		a.clipLastRaw = txt
		if u := bilibili.ExtractClipboardURL(txt); u != "" {
			a.post(func() {
				if u != a.urlInput {
					a.clipBannerURL = u
				}
			})
		}
	}
	// Check pre-existing clipboard content at startup (matches Bili23 behavior)
	go check()
	a.clipOff = mygo.Clipboard.OnChanged(func() {
		go check()
	})
}

func (a *App) setMenu() {
	run := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			fn()
			if a.win != nil {
				a.win.Invalidate()
			}
		}
	}
	name := "Bili23 MyGo"
	appMenu := []*mygo.MenuItem{
		{Role: mygo.RoleAbout, Label: "关于 " + name},
		mygo.Separator(),
		{Label: "偏好设置…", Accelerator: "CmdOrCtrl+,", Click: run(func() { a.closeSubtitleViewer(); a.page = pageSettings })},
		mygo.Separator(),
	}
	if runtime.GOOS == "darwin" {
		appMenu = append(appMenu,
			&mygo.MenuItem{Role: mygo.RoleHide, Label: "隐藏 " + name},
			&mygo.MenuItem{Role: mygo.RoleHideOthers, Label: "隐藏其他"},
			&mygo.MenuItem{Role: mygo.RoleUnhide, Label: "全部显示"},
			mygo.Separator(),
		)
	}
	appMenu = append(appMenu, &mygo.MenuItem{Role: mygo.RoleQuit, Label: "退出 " + name})

	mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Label: name, Submenu: appMenu},
		{Label: "编辑", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleUndo, Label: "撤销"},
			{Role: mygo.RoleRedo, Label: "重做"},
			mygo.Separator(),
			{Role: mygo.RoleCut, Label: "剪切"},
			{Role: mygo.RoleCopy, Label: "复制"},
			{Role: mygo.RolePaste, Label: "粘贴"},
			{Role: mygo.RoleSelectAll, Label: "全选"},
		}},
		{Label: "操作", Submenu: []*mygo.MenuItem{
			{Label: "批量解析链接…", Accelerator: "CmdOrCtrl+B", Click: run(func() { a.closeSubtitleViewer(); a.page = pageParse; a.batch.open = true })},
			{Label: "全部开始下载", Click: run(func() { a.dm.ResumeAll() })},
			{Label: "全部暂停下载", Click: run(func() { a.dm.PauseAll() })},
			mygo.Separator(),
			{Label: "打开下载目录", Click: run(func() { _ = mygo.Shell.OpenPath(a.cfg.Snapshot().DownloadPath) })},
		}},
		{Label: "窗口", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleMinimize, Label: "最小化"},
			{Role: mygo.RoleZoom, Label: "缩放"},
			{Role: mygo.RoleClose, Label: "关闭"},
		}},
	}))
}

func (a *App) syncNamingEditorFromConfig() {
	rules := a.cfg.Snapshot().NamingRules
	if len(rules) == 0 {
		return
	}
	if a.namingTypeIdx < 0 || a.namingTypeIdx >= len(rules) {
		a.namingTypeIdx = 0
	}
	a.namingRuleInput = rules[a.namingTypeIdx].Rule
}

func (a *App) notifyError(msg string) {
	a.toast = msg
	a.appendLog("ERROR", msg)
}

func (a *App) openFolder(p string) {
	if strings.TrimSpace(p) == "" {
		return
	}
	_ = mygo.Shell.OpenPath(p)
}
