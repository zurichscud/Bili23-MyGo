package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
	"bili23-mygo/internal/download"
)

// openParseURL navigates to the Parse & Download flow for an indirect URL open
// (e.g. Completed record, Library card, Account menu, or history re-open).
func (a *App) openParseURL(rawURL string) {
	origin := a.page
	a.closeSubtitleViewer()
	a.page = pageParse
	a.closeParsePreview()
	if origin != pageParse {
		a.parseReturnPage = origin
	}
	a.startParseWithNav(rawURL, 1, nil, "", true)
}

// openDirectParseURL navigates to the Parse & Download flow for a directly pasted
// or typed URL (e.g. clipboard banner).
func (a *App) openDirectParseURL(rawURL string) {
	a.closeSubtitleViewer()
	a.page = pageParse
	a.closeParsePreview()
	a.startParseWithNav(rawURL, 1, nil, "", false)
}

// closeParsePreview exits the dedicated Preview page and returns to the
// Parse & Download main interface, cancelling any in-flight parse or stream preview.
func (a *App) closeParsePreview() {
	a.parseGen++
	a.parsing = false
	a.parseStatusText = ""
	a.parseErr = ""
	a.parseResult = nil
	a.parseNavStack = nil
	a.parseReturnPage = pageParse
	a.parseFilter = ""
	a.parseScroll = ui.ScrollState{}
	a.parseDescExpanded = false
	a.previewCache = map[string]previewCacheEntry{}
	a.clearPreviewState()
	a.closeEpisodePreviewDialog()
}

func uploaderSpaceURL(uid int64) string {
	return fmt.Sprintf("https://space.bilibili.com/%d", uid)
}

func canOpenUploaderSpace(res *bilibili.ParseResult, uid int64) bool {
	if uid <= 0 {
		return false
	}
	if res != nil && res.ParserType == "space" {
		return false
	}
	return true
}

func isSpaceBrowseResult(res *bilibili.ParseResult) bool {
	return res != nil && res.ParserType == "space"
}

func episodeDetailURL(ep *bilibili.Episode) string {
	if ep == nil {
		return ""
	}
	if ep.Attribute.Has(bilibili.AttrCheese) && ep.EPID > 0 {
		return fmt.Sprintf("https://www.bilibili.com/cheese/play/ss%d", ep.EPID)
	}
	if ep.BVID != "" {
		return "https://www.bilibili.com/video/" + ep.BVID
	}
	return strings.TrimSpace(ep.URL)
}

func (a *App) captureParseNavSnapshot() parseNavSnapshot {
	return parseNavSnapshot{
		urlInput:          a.urlInput,
		parseResult:       a.parseResult,
		parseFilter:       a.parseFilter,
		parseScroll:       a.parseScroll,
		parseDescExpanded: a.parseDescExpanded,
		previewEp:         a.previewEp,
		previewPlayInfo:   a.previewPlayInfo,
		previewSel:        a.previewSel,
		previewErr:        a.previewErr,
	}
}

func (a *App) navigateToUploaderSpace(uid int64, uploader string) {
	if uid <= 0 || a.parsing {
		return
	}
	var prev *parseNavSnapshot
	if a.parseResult != nil {
		snap := a.captureParseNavSnapshot()
		prev = &snap
	}
	statusText := "正在进入 UP 主空间…"
	if name := strings.TrimSpace(uploader); name != "" {
		statusText = fmt.Sprintf("正在进入 %s 的空间…", name)
	}
	a.startParseWithNav(uploaderSpaceURL(uid), 1, prev, statusText, true)
}

func (a *App) navigateToEpisodeDetail(ep *bilibili.Episode) {
	if ep == nil || ep.Expired || a.parsing {
		return
	}
	targetURL := episodeDetailURL(ep)
	if targetURL == "" {
		return
	}
	var prev *parseNavSnapshot
	if a.parseResult != nil {
		snap := a.captureParseNavSnapshot()
		prev = &snap
	}
	statusText := "正在进入视频详情…"
	if title := strings.TrimSpace(ep.Title); title != "" {
		runes := []rune(title)
		if len(runes) > 24 {
			title = string(runes[:24]) + "…"
		}
		statusText = fmt.Sprintf("正在打开：%s", title)
	}
	a.startParseWithNav(targetURL, 1, prev, statusText, true)
}

func parseReturnPageLabel(p pageKind) string {
	switch p {
	case pageDownloading:
		return "下载管理"
	case pageCompleted:
		return "已完成"
	case pageLibrary:
		return "我的收藏与追番"
	case pageHistory:
		return "历史与日志"
	case pageSettings:
		return "设置"
	default:
		return ""
	}
}

func (a *App) navigateParseBack() {
	if len(a.parseNavStack) == 0 {
		retPage := a.parseReturnPage
		a.closeParsePreview()
		if retPage != pageParse {
			a.page = retPage
		}
		return
	}
	last := a.parseNavStack[len(a.parseNavStack)-1]
	a.parseNavStack = a.parseNavStack[:len(a.parseNavStack)-1]
	a.parseGen++
	a.parsing = false
	a.parseStatusText = ""
	a.parseErr = ""
	a.urlInput = last.urlInput
	a.parseResult = last.parseResult
	a.parseFilter = last.parseFilter
	a.parseScroll = last.parseScroll
	a.parseDescExpanded = last.parseDescExpanded
	a.previewGen++
	a.previewLoading = false
	a.previewEp = last.previewEp
	a.previewPlayInfo = last.previewPlayInfo
	a.previewSel = last.previewSel
	a.previewErr = last.previewErr
	a.previewCache = map[string]previewCacheEntry{}
	if a.previewEp != nil && a.previewPlayInfo != nil && a.previewSel != nil {
		a.previewCache[previewCacheKey(a.previewEp, a.dlOpts)] = previewCacheEntry{
			playInfo: a.previewPlayInfo,
			sel:      a.previewSel,
		}
	}
	a.closeEpisodePreviewDialog()
	if a.parseResult != nil {
		download.MarkDownloadedEpisodes(a.store, a.parseResult.Episodes, a.cfg.Snapshot().MarkDownloaded)
	}
}

func (a *App) startParse(rawURL string, page int) {
	a.startParseWithNav(rawURL, page, nil, "", true)
}

func (a *App) startDirectParse(rawURL string) {
	a.parseReturnPage = pageParse
	a.startParseWithNav(rawURL, 1, nil, "", false)
}

func (a *App) startParseWithNav(rawURL string, page int, prevSnap *parseNavSnapshot, statusText string, indirect bool) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		a.toast = "请输入 B 站视频 / 番剧 / 课程 / 收藏夹 / 空间链接或 BV 号"
		return
	}
	a.parseGen++
	gen := a.parseGen
	a.urlInput = u
	a.parsing = true
	a.parseStatusText = statusText
	a.parseErr = ""
	if prevSnap == nil {
		a.clearPreviewState()
	}

	parse := a.client.ParseURL
	if a.parseFn != nil {
		parse = a.parseFn
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		res, err := parse(ctx, u, page)
		if err == nil && res != nil {
			download.MarkDownloadedEpisodes(a.store, res.Episodes, a.cfg.Snapshot().MarkDownloaded)
			if a.cfg.Snapshot().SaveParseHistory {
				a.store.AddParseHistoryEntry(res.Title, res.SourceURL, res.Category, indirect)
			}
		}

		a.post(func() {
			if a.parseGen != gen {
				return
			}
			a.parsing = false
			a.parseStatusText = ""
			if err != nil {
				if prevSnap != nil {
					a.urlInput = prevSnap.urlInput
				}
				a.parseErr = err.Error()
				a.appendLog("ERROR", fmt.Sprintf("解析失败 [%s]: %v", u, err))
				return
			}
			a.applyParseResult(res, prevSnap)
		})
	}()
}

func (a *App) applyParseResult(res *bilibili.ParseResult, prevSnap *parseNavSnapshot) {
	if prevSnap != nil && prevSnap.parseResult != nil {
		snap := *prevSnap
		if a.parseResult == snap.parseResult {
			snap.parseFilter = a.parseFilter
			snap.parseScroll = a.parseScroll
			snap.parseDescExpanded = a.parseDescExpanded
			snap.previewEp = a.previewEp
			snap.previewPlayInfo = a.previewPlayInfo
			snap.previewSel = a.previewSel
			snap.previewErr = a.previewErr
		}
		const maxParseNavStack = 16
		if len(a.parseNavStack) >= maxParseNavStack {
			a.parseNavStack = append(a.parseNavStack[1:], snap)
		} else {
			a.parseNavStack = append(a.parseNavStack, snap)
		}
	}
	a.parseDescExpanded = false
	a.previewCache = map[string]previewCacheEntry{}
	a.clearPreviewState()
	a.closeEpisodePreviewDialog()

	a.parseResult = res
	a.parseFilter = res.SearchKeyword
	a.parseScroll = ui.ScrollState{}
	a.appendLog("INFO", fmt.Sprintf("解析成功 [%s] %s (%d 条)", res.Category, res.Title, len(res.Episodes)))

	a.syncPreviewToSelection(nil)
}

func episodePreviewKey(ep *bilibili.Episode) string {
	if ep == nil {
		return ""
	}
	return fmt.Sprintf("%s|%d|%d|%d|%d|%d", ep.BVID, ep.CID, ep.EPID, ep.SID, ep.CourseID, ep.SectionID)
}

func previewCacheKey(ep *bilibili.Episode, opts download.TaskOptions) string {
	return fmt.Sprintf("%s|%d|%d|%d", episodePreviewKey(ep), opts.VideoQualityID, opts.VideoCodecID, opts.AudioQualityID)
}

func hasPreviewableEpisode(res *bilibili.ParseResult) bool {
	if res == nil {
		return false
	}
	for _, ep := range res.Episodes {
		if bilibili.CanPreviewEpisode(ep) {
			return true
		}
	}
	return false
}

func selectionEstimatedSize(sel *bilibili.ResolvedSelection, types download.DownloadType) int64 {
	if sel == nil {
		return 0
	}
	var total int64
	if types.Has(download.TypeVideo) {
		total += sel.EstimatedVideoSize
	}
	if types.Has(download.TypeAudio) {
		total += sel.EstimatedAudioSize
	}
	return total
}

func (a *App) clearPreviewState() {
	a.previewGen++
	a.previewLoading = false
	a.previewErr = ""
	a.previewEp = nil
	a.previewPlayInfo = nil
	a.previewSel = nil
}

func (a *App) closeEpisodePreviewDialog() {
	a.epPreviewDlg.gen++
	a.epPreviewDlg.open = false
	a.epPreviewDlg.loading = false
	a.epPreviewDlg.err = ""
	a.epPreviewDlg.ep = nil
	a.epPreviewDlg.playInfo = nil
	a.epPreviewDlg.sel = nil
}

func (a *App) storePreviewCache(ep *bilibili.Episode, opts download.TaskOptions, pi *bilibili.PlayInfo, sel *bilibili.ResolvedSelection) {
	if ep == nil || sel == nil {
		return
	}
	if a.previewCache == nil {
		a.previewCache = map[string]previewCacheEntry{}
	}
	a.previewCache[previewCacheKey(ep, opts)] = previewCacheEntry{
		playInfo: pi,
		sel:      sel,
	}
}

func (a *App) fetchEpisodePreview(ctx context.Context, ep *bilibili.Episode, opts download.TaskOptions) (*bilibili.PlayInfo, *bilibili.ResolvedSelection, error) {
	if a.previewFn != nil {
		return a.previewFn(ctx, ep, opts)
	}
	pi, err := a.client.FetchPlayInfo(ctx, ep, opts.VideoQualityID)
	if err != nil {
		return nil, nil, err
	}
	sel, err := a.client.ResolveSelection(ctx, pi, opts.VideoQualityID, opts.VideoCodecID, opts.AudioQualityID, true)
	if err != nil {
		return pi, nil, err
	}
	return pi, sel, nil
}

func (a *App) syncPreviewToSelection(preferred *bilibili.Episode) {
	selected := a.selectedEpisodes()
	if len(selected) == 0 {
		a.clearPreviewState()
		return
	}

	var target *bilibili.Episode
	if preferred != nil && preferred.Selected && !preferred.Expired && bilibili.CanPreviewEpisode(preferred) {
		target = preferred
	} else if a.previewEp != nil && a.previewEp.Selected && !a.previewEp.Expired && bilibili.CanPreviewEpisode(a.previewEp) {
		if a.previewLoading || a.previewSel != nil {
			return
		}
		target = a.previewEp
	} else {
		for _, ep := range selected {
			if bilibili.CanPreviewEpisode(ep) {
				target = ep
				break
			}
		}
	}
	if target == nil {
		a.clearPreviewState()
		return
	}

	if entry, ok := a.previewCache[previewCacheKey(target, a.dlOpts)]; ok && entry.sel != nil {
		a.previewGen++
		a.previewLoading = false
		a.previewErr = ""
		a.previewEp = target
		a.previewPlayInfo = entry.playInfo
		a.previewSel = entry.sel
		return
	}
	a.previewEpisode(target)
}

func (a *App) previewEpisode(candidates ...*bilibili.Episode) {
	if len(candidates) == 0 {
		return
	}
	a.previewGen++
	gen := a.previewGen
	a.previewLoading = true
	a.previewErr = ""
	a.previewEp = candidates[0]
	opts := a.dlOpts

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var playInfo *bilibili.PlayInfo
		var sel *bilibili.ResolvedSelection
		var chosenEp *bilibili.Episode
		var lastErr error
		for _, ep := range candidates {
			pi, resolved, err := a.fetchEpisodePreview(ctx, ep, opts)
			if err == nil && resolved != nil {
				playInfo = pi
				sel = resolved
				chosenEp = ep
				break
			}
			if err != nil {
				lastErr = err
			}
		}
		if sel == nil {
			a.post(func() {
				if a.previewGen != gen {
					return
				}
				a.previewLoading = false
				if lastErr != nil {
					a.previewErr = lastErr.Error()
				}
			})
			return
		}
		a.post(func() {
			if a.previewGen != gen {
				return
			}
			a.previewLoading = false
			a.previewErr = ""
			a.previewEp = chosenEp
			a.previewPlayInfo = playInfo
			a.previewSel = sel
			a.storePreviewCache(chosenEp, opts, playInfo, sel)
		})
	}()
}

func (a *App) refreshPreviewSelection() {
	if a.previewEp == nil || len(a.selectedEpisodes()) == 0 {
		return
	}
	ep := a.previewEp
	opts := a.dlOpts
	if entry, ok := a.previewCache[previewCacheKey(ep, opts)]; ok && entry.sel != nil {
		a.previewGen++
		a.previewLoading = false
		a.previewErr = ""
		a.previewPlayInfo = entry.playInfo
		a.previewSel = entry.sel
		return
	}
	if a.previewPlayInfo == nil && a.previewFn == nil {
		a.previewEpisode(ep)
		return
	}
	a.previewGen++
	gen := a.previewGen
	pi := a.previewPlayInfo
	a.previewLoading = true

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var nextPI *bilibili.PlayInfo
		var sel *bilibili.ResolvedSelection
		var err error
		if a.previewFn != nil {
			nextPI, sel, err = a.previewFn(ctx, ep, opts)
		} else {
			sel, err = a.client.ResolveSelection(ctx, pi, opts.VideoQualityID, opts.VideoCodecID, opts.AudioQualityID, true)
			nextPI = pi
		}
		a.post(func() {
			if a.previewGen != gen {
				return
			}
			a.previewLoading = false
			if err != nil {
				a.previewErr = err.Error()
				return
			}
			a.previewErr = ""
			if nextPI != nil {
				a.previewPlayInfo = nextPI
			}
			a.previewSel = sel
			a.storePreviewCache(ep, opts, a.previewPlayInfo, sel)
		})
	}()
}

func (a *App) selectedEpisodes() []*bilibili.Episode {
	if a.parseResult == nil || isSpaceBrowseResult(a.parseResult) {
		return nil
	}
	var out []*bilibili.Episode
	for _, ep := range a.parseResult.Episodes {
		if ep.Selected && !ep.Expired {
			out = append(out, ep)
		}
	}
	return out
}

func (a *App) triggerDownloadSelected() {
	eps := a.selectedEpisodes()
	if len(eps) == 0 {
		a.toast = "请先勾选至少一个待下载的条目"
		return
	}
	if a.dlOpts.Types == 0 {
		a.toast = "请至少勾选一项下载内容"
		return
	}
	snap := a.cfg.Snapshot()
	opts := a.dlOpts
	opts.DownloadPath = snap.DownloadPath

	if !a.client.IsLoggedIn() && snap.WarnWithoutLogin && (opts.Types.Has(download.TypeVideo) || opts.Types.Has(download.TypeAudio)) {
		a.toast = "提示：当前未登录 B 站，画质最高受限于 480P"
	}

	dups := a.dm.CheckDuplicates(eps)
	if dups > 0 {
		switch snap.DuplicateResolution {
		case config.DuplicateSkip:
			a.enqueueAsync(eps, opts, true)
			return
		case config.DuplicateKeep:
			a.enqueueAsync(eps, opts, false)
			return
		default:
			a.dupDialog = dupDialogState{
				open:     true,
				dupCount: dups,
				episodes: eps,
				opts:     opts,
			}
			return
		}
	}
	a.enqueueAsync(eps, opts, false)
}

func (a *App) enqueueAsync(eps []*bilibili.Episode, opts download.TaskOptions, skipDuplicates bool) {
	a.toast = fmt.Sprintf("正在提交 %d 个下载任务…", len(eps))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		res := a.dm.Enqueue(ctx, eps, opts, skipDuplicates)
		a.post(func() {
			if a.parseResult != nil {
				download.MarkDownloadedEpisodes(a.store, a.parseResult.Episodes, a.cfg.Snapshot().MarkDownloaded)
			}
			switch {
			case res.Added > 0 && res.Skipped > 0:
				a.toast = fmt.Sprintf("已添加 %d 个任务，跳过 %d 个重复项", res.Added, res.Skipped)
			case res.Added > 0:
				a.toast = fmt.Sprintf("已添加 %d 个任务到下载队列", res.Added)
			case res.Skipped > 0:
				a.toast = fmt.Sprintf("全部 %d 个条目均已下载过，已跳过", res.Skipped)
			case len(res.Errors) > 0:
				a.toast = "添加任务失败：" + res.Errors[0]
			}
			if res.Added > 0 {
				a.page = pageDownloading
			}
		})
	}()
}

// --- Parse Page UI: Home (URL Input + Parse History) & Dedicated Preview Page ---

const dlDockHeight = 128

func (a *App) parsePageView(c *ui.Context) {
	if a.parseResult == nil {
		a.parseHomeView(c)
		return
	}
	a.parsePreviewView(c)
}

// parseHomeView renders the main Parse & Download screen:
// URL input box, Parse action buttons, and the Parse History list.
func (a *App) parseHomeView(c *ui.Context) {
	p := a.pal

	ui.Box(c.Key("parse-home")).Fill().Children(func() {
		ui.Scroll(c.Key("parse-home-scroll")).Fill().TrackScroll(&a.parseHomeScroll).
			Padding(topEdgeHeight+6, pagePad, 36, pagePad).
			ScrollbarInsets(topEdgeHeight, 0, 0, 0).Gap(26).Children(func() {
			a.parseHomeInputView(c)
			a.parseHomeHistoryView(c)
		})

		// Floating frosted top scroll edge (macOS 26 style)
		scrollTopEdge(c, p, a.parseHomeScroll.Y)
	})
}

func (a *App) parseHomeInputView(c *ui.Context) {
	p := a.pal

	ui.Column(c).Gap(12).Children(func() {
		eyebrow := "BILI23 MYGO · 原生桌面下载器"
		if a.profile != nil {
			eyebrow = fmt.Sprintf("欢迎回来，%s · BILI23 MYGO", a.profile.Nickname)
		}
		pageHeading(c, p, "解析下载", eyebrow)
		ui.Box(c).Height(2)

		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			inp := searchInput(
				c.Key("url-input"), p, &a.urlInput, iconLink,
				"粘贴 B 站视频 / 番剧 / 课程 / 收藏夹 / 空间 / 合集 / 音频链接或 BV / ep / ss 号…",
				"链接输入框", 42, &a.urlBox,
			)
			if inp.Submitted() && !a.parsing {
				a.startDirectParse(a.urlInput)
			}
			parseBtn := actionPill(c.Key("parse-btn"), iconSearch, "解析", p.accent, p.onAccent).
				Height(42).PaddingX(22).Disabled(a.parsing).
				Shadow(0, 4, 14, -4, p.accent.Alpha(0.42))
			if parseBtn.Clicked() {
				a.startDirectParse(a.urlInput)
			}
			batchBtn := subtlePill(c.Key("batch-btn"), p, iconBatch, "批量解析").Height(42).PaddingX(16)
			if batchBtn.Clicked() {
				a.batch.open = true
				a.batch.err = ""
			}
		})

		if a.parsing {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(2, 2).Children(func() {
				ui.Spinner(c).Size(14, 14)
				ui.Text(c, "正在解析链接，完成后将自动进入预览页…").FontSize(12.5).FontWeight(500).TextColor(p.accent)
			})
		}

		if a.parseErr != "" {
			ui.Row(c).Padding(10, 14).Radius(10).Background(p.redSoft).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconWarn).Size(15, 15).TextColor(p.red)
				ui.Text(c, a.parseErr).FontSize(12.5).TextColor(p.red).Grow(1).Selectable()
			})
		}
	})
}

func (a *App) parseHomeHistoryView(c *ui.Context) {
	p := a.pal
	all := a.store.ListDirectParseHistory()

	cats := []string{"全部"}
	seenCat := map[string]bool{}
	for _, h := range all {
		if h.Category != "" && !seenCat[h.Category] {
			seenCat[h.Category] = true
			cats = append(cats, h.Category)
		}
	}
	if a.parseHistCategory != "" && !seenCat[a.parseHistCategory] {
		a.parseHistCategory = ""
	}

	kw := strings.ToLower(strings.TrimSpace(a.parseHistSearch))

	ui.Column(c).Gap(14).Children(func() {
		// Section header row
		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, "解析历史").FontSize(17).FontWeight(700).LetterSpacing(-0.3).TextColor(p.text).SingleLine()
			if len(all) > 0 {
				ui.Textf(c, "共 %d 条", len(all)).FontSize(12).FontFeatures("tnum").TextColor(p.faint).SingleLine()
			}
			ui.Spacer(c)
			if len(all) > 0 {
				ui.Box(c).Width(210).Children(func() {
					searchInput(c.Key("home-hist-search"), p, &a.parseHistSearch, iconSearch, "按标题或链接筛选…", "搜索解析历史", 30, nil)
				})
				if subtlePill(c.Key("home-hist-clear"), p, iconTrash, "清空记录").Height(30).PaddingX(12).Clicked() {
					a.store.ClearDirectParseHistory()
					a.parseHistSearch = ""
					a.parseHistCategory = ""
					a.toast = "已清空解析历史"
				}
			}
		})

		if len(all) == 0 {
			ui.Column(c).Padding(56, 24).Radius(16).Background(p.surface).Border(0.5, p.hairline).Center().Gap(10).Children(func() {
				ui.Box(c).Size(52, 52).Radius(14).Background(p.hover).Center().Children(func() {
					ui.Icon(c, iconHistory).Size(22, 22).TextColor(p.muted)
				})
				ui.Text(c, "暂无解析历史").FontSize(15).FontWeight(600).TextColor(p.text)
				ui.Text(c, "在上方输入框粘贴 B 站链接并点击「解析」，历史记录将自动保存在此处").
					FontSize(12.5).TextColor(p.muted).TextAlign(ui.Center)
				ui.Text(c, "支持投稿视频（单P / 分P / 合集）、番剧、课程、音频、收藏夹与 UP 主空间 · ⌘L 聚焦输入框").
					FontSize(11.5).TextColor(p.faint).TextAlign(ui.Center)
			})
			return
		}

		// Category filter chips when multiple categories exist
		if len(cats) > 2 {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				for _, cat := range cats {
					active := (cat == "全部" && a.parseHistCategory == "") || a.parseHistCategory == cat
					if softChipBtn(c.Key("phcat-"+cat), p, cat, active).Height(26).PaddingX(11).Clicked() {
						if cat == "全部" {
							a.parseHistCategory = ""
						} else {
							a.parseHistCategory = cat
						}
					}
				}
			})
		}

		ui.Column(c).Margin(0, -10).Gap(2).Children(func() {
			shown := 0
			for _, entry := range all {
				if a.parseHistCategory != "" && entry.Category != a.parseHistCategory {
					continue
				}
				if kw != "" && !strings.Contains(strings.ToLower(entry.Title), kw) && !strings.Contains(strings.ToLower(entry.URL), kw) {
					continue
				}
				shown++
				a.parseHistoryRowView(c, "ph-", entry)
			}
			if shown == 0 {
				ui.Column(c).Padding(48, 20).Center().Gap(8).Children(func() {
					ui.Icon(c, iconSearch).Size(26, 26).TextColor(p.faint)
					ui.Text(c, "没有符合当前筛选条件的解析记录").FontSize(13.5).TextColor(p.muted)
				})
			}
		})
	})
}

// isMultiPartResult reports whether res represents a single video split into multiple parts (分P视频),
// where BVID, Uploader, and publish date are identical across all rows.
func isMultiPartResult(res *bilibili.ParseResult) bool {
	if res == nil || len(res.Episodes) == 0 {
		return false
	}
	if res.Category == "分P视频" {
		return true
	}
	if len(res.Episodes) <= 1 {
		return false
	}
	firstBVID := res.Episodes[0].BVID
	for _, ep := range res.Episodes {
		if !ep.Attribute.Has(bilibili.AttrPart) && ep.PartNumber <= 0 {
			return false
		}
		if firstBVID == "" || ep.BVID != firstBVID {
			return false
		}
	}
	return true
}

func episodePartLabel(ep *bilibili.Episode, idx int) string {
	if ep.PartNumber > 0 {
		return fmt.Sprintf("P%d", ep.PartNumber)
	}
	if n := strings.TrimSpace(ep.Number); n != "" {
		if strings.HasPrefix(n, "P") || strings.HasPrefix(n, "p") {
			return strings.ToUpper(n)
		}
		return "P" + n
	}
	return fmt.Sprintf("P%d", idx+1)
}

type parseHeroMeta struct {
	cover       string
	bvid        string
	uploader    string
	uploaderUID int64
	uploaderPic string
	pubDate     string
	description string
	multiPart   bool
}

func cleanVideoDescription(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSpace(s)
	if s == "" || s == "-" {
		return ""
	}
	return s
}

func isLongDescription(desc string) bool {
	return strings.Count(desc, "\n") >= 3 || utf8.RuneCountInString(desc) > 130
}

func collectParseHeroMeta(res *bilibili.ParseResult, previewEp *bilibili.Episode) parseHeroMeta {
	var m parseHeroMeta
	if res == nil {
		return m
	}
	m.multiPart = isMultiPartResult(res)
	if previewEp != nil && previewEp.Cover != "" {
		m.cover = previewEp.Cover
	}

	var (
		bvidVal, uploaderVal, uploaderPicVal, dateVal, descVal string
		uploaderUIDVal                                         int64
		bvidMixed, uploaderMixed, uploaderUIDMixed             bool
		dateMixed, descMixed                                   bool
	)
	for _, ep := range res.Episodes {
		if m.cover == "" && ep.Cover != "" {
			m.cover = ep.Cover
		}
		if ep.BVID != "" {
			if bvidVal == "" {
				bvidVal = ep.BVID
			} else if bvidVal != ep.BVID {
				bvidMixed = true
			}
		}
		if ep.Uploader != "" {
			if uploaderVal == "" {
				uploaderVal = ep.Uploader
			} else if uploaderVal != ep.Uploader {
				uploaderMixed = true
			}
		}
		if ep.UploaderUID > 0 {
			if uploaderUIDVal == 0 {
				uploaderUIDVal = ep.UploaderUID
			} else if uploaderUIDVal != ep.UploaderUID {
				uploaderUIDMixed = true
			}
		}
		if uploaderPicVal == "" && ep.UploaderPic != "" {
			uploaderPicVal = ep.UploaderPic
		}
		if dt := formatDate(ep.DynTime()); dt != "" {
			if dateVal == "" {
				dateVal = dt
			} else if dateVal != dt {
				dateMixed = true
			}
		}
		if desc := cleanVideoDescription(ep.Description); desc != "" {
			if descVal == "" {
				descVal = desc
			} else if descVal != desc {
				descMixed = true
			}
		}
	}
	if !bvidMixed {
		m.bvid = bvidVal
	}
	if !uploaderMixed {
		m.uploader = uploaderVal
		if !uploaderUIDMixed {
			m.uploaderUID = uploaderUIDVal
			m.uploaderPic = uploaderPicVal
		}
	}
	if m.multiPart || !dateMixed {
		m.pubDate = dateVal
	}
	if !descMixed {
		m.description = descVal
	}
	return m
}

func (a *App) downloadDockHeight() float32 {
	if len(a.selectedEpisodes()) > 0 && a.previewSel != nil && a.previewSel.CodecFallback && a.dlOpts.Types.Has(download.TypeVideo) {
		return 154
	}
	return dlDockHeight
}

// parsePreviewView renders the dedicated Parse Preview page with a top Back button,
// hero summary header, episode list, and floating frosted bottom download dock.
func (a *App) parsePreviewView(c *ui.Context) {
	p := a.pal
	res := a.parseResult
	spaceBrowse := isSpaceBrowseResult(res)
	dockH := a.downloadDockHeight()
	bottomInset := dockH + 24
	scrollBottomInset := dockH
	if spaceBrowse {
		bottomInset = 36
		scrollBottomInset = 0
	}

	backTooltip := "返回解析下载主界面 (⌘[)"
	backContext := ""
	if len(a.parseNavStack) > 0 {
		prev := a.parseNavStack[len(a.parseNavStack)-1]
		if prev.parseResult != nil && prev.parseResult.Title != "" {
			backTooltip = fmt.Sprintf("返回上一页：%s (⌘[)", prev.parseResult.Title)
			backContext = "来自：" + prev.parseResult.Title
		} else {
			backTooltip = "返回上一页 (⌘[)"
		}
	} else if name := parseReturnPageLabel(a.parseReturnPage); name != "" {
		backTooltip = fmt.Sprintf("返回%s (⌘[)", name)
		backContext = "来自：" + name
	}

	ui.Box(c.Key("parse-preview")).Fill().Children(func() {
		ui.Scroll(c.Key("parse-scroll")).Fill().TrackScroll(&a.parseScroll).
			Padding(topEdgeHeight+4, pagePad, bottomInset, pagePad).
			ScrollbarInsets(topEdgeHeight, 0, scrollBottomInset, 0).Gap(18).Children(func() {
			// Dedicated preview navigation bar
			ui.Row(c.Key("preview-topbar")).AlignItems(ui.Center).Gap(10).Children(func() {
				backBtn := subtlePill(c.Key("parse-back"), p, iconChevronLeft, "返回").
					Height(32).PaddingX(13).Tooltip(backTooltip)
				if backBtn.Clicked() {
					a.navigateParseBack()
				}
				if backContext != "" {
					ui.Text(c, backContext).FontSize(12).TextColor(p.faint).
						SingleLine().Shrink(1).MinWidth(0).MaxWidth(360)
				}
				ui.Spacer(c)
				if a.parsing {
					statusMsg := "正在加载…"
					if a.parseStatusText != "" {
						statusMsg = a.parseStatusText
					}
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).Size(14, 14)
						ui.Text(c, statusMsg).FontSize(12).FontWeight(500).TextColor(p.accent)
					})
				}
			})

			if a.parseErr != "" {
				ui.Row(c).Padding(10, 14).Radius(10).Background(p.redSoft).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconWarn).Size(15, 15).TextColor(p.red)
					ui.Text(c, a.parseErr).FontSize(12.5).TextColor(p.red).Grow(1).Selectable()
				})
			}

			a.parseResultBodyView(c, res)
		})

		// Floating frosted top scroll edge (macOS 26 style)
		scrollTopEdge(c, p, a.parseScroll.Y)

		if !spaceBrowse {
			// Floating frosted bottom download dock (mirrors MyGo Music playerBar)
			a.downloadOptionsBarView(c)
		}
	})
}

func (a *App) parseResultBodyView(c *ui.Context, res *bilibili.ParseResult) {
	p := a.pal
	spaceBrowse := isSpaceBrowseResult(res)

	// Filter current page items locally when parseFilter is typed
	kw := strings.ToLower(strings.TrimSpace(a.parseFilter))
	visible := make([]*bilibili.Episode, 0, len(res.Episodes))
	for idx, ep := range res.Episodes {
		if kw != "" && !res.ServerSearch {
			partTag := strings.ToLower(episodePartLabel(ep, idx))
			if !strings.Contains(strings.ToLower(ep.Title), kw) &&
				!strings.Contains(strings.ToLower(ep.BVID), kw) &&
				!strings.Contains(strings.ToLower(ep.Uploader), kw) &&
				!strings.Contains(partTag, kw) {
				continue
			}
		} else if kw != "" && res.ServerSearch && kw != strings.ToLower(res.SearchKeyword) {
			if !strings.Contains(strings.ToLower(ep.Title), kw) &&
				!strings.Contains(strings.ToLower(ep.BVID), kw) {
				continue
			}
		}
		visible = append(visible, ep)
	}

	hero := collectParseHeroMeta(res, a.previewEp)

	ui.Column(c).Gap(16).Children(func() {
		// MyGo Music playlistHeader-inspired Hero Header
		ui.Row(c).Gap(22).AlignItems(ui.End).Padding(2, 0, 6, 0).Children(func() {
			// Rounded 16:10 hero cover with deep ambient drop shadow
			heroBox := ui.Box(c).Size(156, 98).Radius(12).Shrink(0).
				Shadow(0, 14, 34, -8, p.cardShade)
			if hero.cover != "" {
				heroBox.Background(p.hover).Children(func() {
					bmp := a.art.get(hero.cover, 420)
					if bmp != nil {
						ui.Image(c, bmp).Absolute().Fill().Fit(ui.Cover).Radius(12)
					} else {
						ui.Box(c).Absolute().Fill().Center().Children(func() {
							ui.Icon(c, iconFilm).Size(30, 30).TextColor(p.faint)
						})
					}
				})
			} else {
				heroBox.Center().
					LinearGradient(ui.LinearGradient{Angle: 135, Oklab: true, From: p.accent, To: p.accentEnd}).
					Children(func() {
						ui.Icon(c, iconTV).Size(38, 38).TextColor(p.onAccent)
					})
			}

			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(6).Selectable().Children(func() {
				// Eyebrow row: Category + unified BVID / publish date when shared across all items
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, res.Category).FontSize(12).FontWeight(700).TextColor(p.accent).SingleLine()
					if hero.bvid != "" {
						ui.Box(c).Padding(2, 8).Radius(999).Background(p.hover).Children(func() {
							ui.Text(c, hero.bvid).FontSize(11).FontWeight(600).FontFeatures("tnum").TextColor(p.muted).SingleLine()
						})
					}
					if hero.pubDate != "" {
						ui.Text(c, "投稿 "+hero.pubDate).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
					}
				})
				ui.Text(c, res.Title).FontSize(23).FontWeight(800).LetterSpacing(-0.5).
					TextColor(p.text).MaxLines(2).LineHeight(1.22)

				var meta []string
				if res.TotalItems > 0 {
					meta = append(meta, fmt.Sprintf("共 %d 条（本页 %d 条）", res.TotalItems, len(res.Episodes)))
				} else if hero.multiPart {
					meta = append(meta, fmt.Sprintf("共 %d 个分P", len(res.Episodes)))
				} else {
					meta = append(meta, fmt.Sprintf("共 %d 条", len(res.Episodes)))
				}
				if !spaceBrowse {
					selCnt := len(a.selectedEpisodes())
					if selCnt > 0 {
						meta = append(meta, fmt.Sprintf("已选 %d 条", selCnt))
					}
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if hero.uploader != "" {
						if canOpenUploaderSpace(res, hero.uploaderUID) {
							a.heroUploaderButton(c, hero.uploader, hero.uploaderUID, hero.uploaderPic)
						} else {
							ui.Text(c, "UP: "+hero.uploader).FontSize(12.5).TextColor(p.muted).SingleLine()
						}
					}
					if len(meta) > 0 {
						if hero.uploader != "" {
							ui.Text(c, "·").FontSize(12.5).TextColor(p.faint).SingleLine()
						}
						ui.Text(c, strings.Join(meta, " · ")).FontSize(12.5).FontFeatures("tnum").TextColor(p.muted).SingleLine()
					}
				})
			})
		})

		// Hero Video Description (collapsible + selectable + copyable)
		if hero.description != "" {
			a.parseHeroDescriptionView(c, hero.description)
		}

		// Bangumi sibling season switcher
		if len(res.Seasons) > 1 {
			ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "切换季度").FontSize(11.5).FontWeight(500).TextColor(p.faint).Margin(0, 4, 0, 0)
				for i, s := range res.Seasons {
					if softChipBtn(c.Key(fmt.Sprintf("season-%d", i)), p, s.Title, s.Current).Height(26).Clicked() && !s.Current {
						a.startParse(s.URL, 1)
					}
				}
			})
		}

		// Clean inline selection & search toolbar
		ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Padding(6, 0, 8, 0).
			BorderWidth(0, 0, 1, 0).BorderColor(p.hairline).Children(func() {
			if !spaceBrowse {
				if subtlePill(c.Key("sel-all"), p, nil, "全选").Height(28).PaddingX(12).Clicked() {
					for _, ep := range visible {
						if !ep.Expired {
							ep.Selected = true
						}
					}
					a.syncPreviewToSelection(nil)
				}
				if subtlePill(c.Key("sel-inv"), p, nil, "反选").Height(28).PaddingX(12).Clicked() {
					for _, ep := range visible {
						if !ep.Expired {
							ep.Selected = !ep.Selected
						}
					}
					a.syncPreviewToSelection(nil)
				}
				if subtlePill(c.Key("sel-undl"), p, nil, "选未下载").Height(28).PaddingX(12).Clicked() {
					for _, ep := range visible {
						ep.Selected = !ep.Expired && !ep.InDownloadHistory
					}
					a.syncPreviewToSelection(nil)
				}
				if subtlePill(c.Key("sel-none"), p, nil, "清空勾选").Height(28).PaddingX(12).Clicked() {
					for _, ep := range res.Episodes {
						ep.Selected = false
					}
					a.syncPreviewToSelection(nil)
				}

				ui.Box(c).Margin(0, 4, 0, 6).Children(func() {
					ui.Checkbox(c.Key("single-rule"), &a.dlOpts.AsSingleVideo, "按单视频命名")
				})
			}

			ui.Spacer(c)

			// Filter / server search input
			ui.Box(c).Width(210).Children(func() {
				sf := searchInput(c.Key("parse-filter"), p, &a.parseFilter, iconSearch, "筛选当前页 / 关键词…", "筛选", 30, nil)
				if res.ServerSearch && sf.Submitted() {
					nextURL := bilibili.BuildSearchURL(res.SourceURL, res.ParserType, a.parseFilter)
					a.startParse(nextURL, 1)
				}
			})
			if res.ServerSearch {
				if subtlePill(c.Key("srv-search"), p, iconSearch, "全量搜索").Height(30).Clicked() {
					nextURL := bilibili.BuildSearchURL(res.SourceURL, res.ParserType, a.parseFilter)
					a.startParse(nextURL, 1)
				}
			}
		})

		// Borderless MyGo Music trackRow-style Episode List
		ui.Column(c).Margin(0, -10).Gap(2).Children(func() {
			lastGroup := ""
			for idx, ep := range visible {
				if ep.SectionGroup != "" && ep.SectionGroup != lastGroup {
					lastGroup = ep.SectionGroup
					ui.Text(c, ep.SectionGroup).FontSize(12).FontWeight(700).LetterSpacing(0.2).
						TextColor(p.muted).Margin(14, 12, 6, 12)
				}
				if spaceBrowse {
					a.spaceVideoRowView(c, ep, idx)
				} else {
					a.episodeRowView(c, ep, idx, hero.multiPart)
				}
			}
			if len(visible) == 0 {
				ui.Column(c).Padding(48).Center().Gap(8).Children(func() {
					ui.Icon(c, iconSearch).Size(28, 28).TextColor(p.faint)
					ui.Text(c, "没有符合当前筛选条件的条目").FontSize(13.5).TextColor(p.muted)
				})
			}
		})

		// Pagination controls at the bottom of the result list
		if res.Pagination && res.TotalPages > 1 {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Justify(ui.Center).Padding(8, 0, 0, 0).Children(func() {
				if subtlePill(c.Key("pg-prev"), p, nil, "上一页").Height(28).PaddingX(10).Disabled(res.CurrentPage <= 1 || a.parsing).Clicked() {
					a.startParse(res.SourceURL, res.CurrentPage-1)
				}
				ui.Textf(c, "%d / %d", res.CurrentPage, res.TotalPages).
					FontSize(12).FontFeatures("tnum").TextColor(p.muted).PaddingX(4)
				if subtlePill(c.Key("pg-next"), p, nil, "下一页").Height(28).PaddingX(10).Disabled(res.CurrentPage >= res.TotalPages || a.parsing).Clicked() {
					a.startParse(res.SourceURL, res.CurrentPage+1)
				}
			})
		}
	})
}

func (a *App) parseHeroDescriptionView(c *ui.Context, desc string) {
	p := a.pal
	collapsible := isLongDescription(desc)

	ui.Column(c.Key("hero-desc")).Padding(10, 14).Radius(12).
		Background(p.surface).Border(0.5, p.hairline).Gap(6).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "视频简介").FontSize(11.5).FontWeight(600).TextColor(p.faint).SingleLine()
			ui.Spacer(c)

			copyBtn := ui.ButtonBase(c.Key("desc-copy")).Height(22).PaddingX(8).Gap(4).Radius(999).
				AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label("复制简介")
			copyBg, copyFg := ui.Transparent, p.muted
			if copyBtn.Hovered() {
				copyBg, copyFg = p.hover, p.text
			}
			copyBtn.Background(copyBg).TextColor(copyFg).Children(func() {
				ui.Icon(c, iconCopy).Size(12, 12)
				ui.Text(c, "复制简介").FontSize(11.5).FontWeight(500).SingleLine()
			})
			if copyBtn.Clicked() {
				c.WriteClipboard(desc)
				a.toast = "已复制视频简介"
			}

			if collapsible {
				toggleLabel := "展开全部"
				toggleIcon := iconChevronDown
				if a.parseDescExpanded {
					toggleLabel = "收起简介"
					toggleIcon = iconChevronUp
				}
				toggleBtn := ui.ButtonBase(c.Key("desc-toggle")).Height(22).PaddingX(8).Gap(3).Radius(999).
					AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label(toggleLabel)
				toggleBg := ui.Transparent
				if toggleBtn.Hovered() {
					toggleBg = p.accentSoft
				}
				toggleBtn.Background(toggleBg).TextColor(p.accent).Children(func() {
					ui.Text(c, toggleLabel).FontSize(11.5).FontWeight(600).SingleLine()
					ui.Icon(c, toggleIcon).Size(12, 12)
				})
				if toggleBtn.Clicked() {
					a.parseDescExpanded = !a.parseDescExpanded
				}
			}
		})

		descEl := ui.Text(c.Key("hero-desc-text"), desc).FontSize(12.5).LineHeight(1.55).TextColor(p.muted).Selectable()
		if collapsible && !a.parseDescExpanded {
			descEl.MaxLines(3)
		}
	})
}

// episodeRowView mirrors MyGo Music's borderless trackRow: whisper-clean surface,
// soft hover tint, subtle accent wash + accent title on the actively previewed item,
// tabular numbering & duration, and shadowed cover thumbnails.
// For multi-part videos (multiPart == true), shared metadata (BVID, Uploader, publish date,
// and identical cover thumbnail) is displayed once in the hero header instead of per row.
func (a *App) episodeRowView(c *ui.Context, ep *bilibili.Episode, idx int, multiPart bool) {
	p := a.pal
	key := fmt.Sprintf("ep-%d-%s-%d-%d", idx, ep.BVID, ep.CID, ep.EPID)
	isPreviewed := a.previewEp == ep && ep.Selected

	rowHeight := float32(62)
	accentInset := float32(15)
	if multiPart {
		rowHeight = 48
		accentInset = 11
	}

	row := ui.Row(c.Key(key)).Height(rowHeight).Padding(0, 12).Gap(12).Radius(10).AlignItems(ui.Center)
	if isPreviewed {
		tint := p.accent.Alpha(0.055)
		if p.dark {
			tint = p.accent.Alpha(0.09)
		}
		row.Background(tint)
	} else {
		rowBg := ui.Transparent
		if row.Hovered() {
			rowBg = p.hover
		}
		row.Background(row.AnimateColor(animKey("bg", p.dark), rowBg, ui.Animation{Duration: 100 * time.Millisecond}))
	}
	if ep.Expired {
		row.Opacity(0.45)
	}
	row.ContextMenu(func(m *ui.Menu) {
		if m.Item("预览").Chosen() {
			a.openEpisodePreviewDialog(ep)
		}
		if m.Item("复制名称").Disabled(strings.TrimSpace(ep.Title) == "").Chosen() {
			c.WriteClipboard(ep.Title)
			a.toast = "已复制名称"
		}
	})

	titleColor := p.text
	if isPreviewed {
		titleColor = p.accent
	}

	row.Children(func() {
		if isPreviewed {
			ui.Box(c).Absolute().Left(0).Top(accentInset).Bottom(accentInset).Width(3).Radius(2).Background(p.accent)
		}
		if ui.Checkbox(c.Key("chk"), &ep.Selected, "").Label("勾选：" + ep.Title).Disabled(ep.Expired).Changed() {
			if ep.Selected {
				a.syncPreviewToSelection(ep)
			} else {
				a.syncPreviewToSelection(nil)
			}
		}

		if multiPart {
			partBg, partFg := p.hover, p.muted
			if isPreviewed {
				partBg, partFg = p.accentSoft, p.accent
			}
			ui.Box(c).Width(48).Padding(2.5, 6).Radius(6).Background(partBg).Center().Shrink(0).Children(func() {
				ui.Text(c, episodePartLabel(ep, idx)).FontSize(11.5).FontWeight(700).FontFeatures("tnum").TextColor(partFg).SingleLine()
			})

			ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Text(c, ep.Title).FontSize(13.5).FontWeight(500).TextColor(titleColor).
					SingleLine().Grow(1).Shrink(1).MinWidth(0)
				if ep.InDownloadHistory {
					tagChip(c, "✓ 已下载", p.greenSoft, p.green)
				}
				if ep.Badge != "" {
					tagChip(c, ep.Badge, p.amberSoft, p.amber)
				}
			})
		} else {
			ui.Text(c, ep.Number).FontSize(12.5).FontFeatures("tnum").
				TextColor(p.faint).Width(28).TextAlign(ui.End).SingleLine()

			a.thumbBox(c, ep.Cover, 72, 44, 6).Shadow(0, 2, 7, -1, p.cardShade)

			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
					ui.Text(c, ep.Title).FontSize(13.5).FontWeight(500).TextColor(titleColor).
						SingleLine().Grow(1).Shrink(1).MinWidth(0)
					if ep.InDownloadHistory {
						tagChip(c, "✓ 已下载", p.greenSoft, p.green)
					}
					if ep.Badge != "" {
						tagChip(c, ep.Badge, p.amberSoft, p.amber)
					}
				})
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					if ep.BVID != "" {
						ui.Text(c, ep.BVID).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
					}
					if ep.Uploader != "" {
						if canOpenUploaderSpace(a.parseResult, ep.UploaderUID) {
							a.rowUploaderButton(c, ep)
						} else {
							ui.Text(c, ep.Uploader).FontSize(11.5).TextColor(p.muted).SingleLine()
						}
					}
					if dt := ep.DynTime(); dt > 0 {
						ui.Text(c, formatDate(dt)).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
					}
				})
			})
		}

		ui.Text(c, formatDuration(ep.Duration)).FontSize(12).FontFeatures("tnum").
			TextColor(p.faint).Width(48).TextAlign(ui.End).SingleLine()
	})
}

func (a *App) spaceVideoRowView(c *ui.Context, ep *bilibili.Episode, idx int) {
	p := a.pal
	key := fmt.Sprintf("space-ep-%d-%s-%d-%d", idx, ep.BVID, ep.CID, ep.EPID)
	disabled := ep.Expired || a.parsing
	b := ui.ButtonBase(c.Key(key)).WidthPercent(100).Height(64).Padding(0, 12).Gap(12).Radius(10).
		AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).
		Label(ep.Title).Tooltip("点击进入视频详情页").Disabled(disabled)
	hovered := b.Hovered() && !disabled
	rowBg := ui.Transparent
	titleColor, chevColor := p.text, p.faint
	if hovered {
		rowBg = p.hover
		titleColor = p.accent
		chevColor = p.accent
	}
	b.Background(b.AnimateColor(animKey("bg", p.dark), rowBg, ui.Animation{Duration: 100 * time.Millisecond}))
	if ep.Expired {
		b.Opacity(0.45)
	}
	b.ContextMenu(func(m *ui.Menu) {
		if m.Item("预览").Chosen() {
			a.openEpisodePreviewDialog(ep)
		}
		if m.Item("复制名称").Disabled(strings.TrimSpace(ep.Title) == "").Chosen() {
			c.WriteClipboard(ep.Title)
			a.toast = "已复制名称"
		}
	})
	b.Children(func() {
		ui.Text(c, ep.Number).FontSize(12.5).FontFeatures("tnum").
			TextColor(p.faint).Width(28).TextAlign(ui.End).SingleLine()

		a.thumbBox(c, ep.Cover, 76, 46, 6).Shadow(0, 2, 7, -1, p.cardShade)

		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Text(c, ep.Title).FontSize(13.5).FontWeight(500).TextColor(titleColor).
					SingleLine().Grow(1).Shrink(1).MinWidth(0)
				if ep.InDownloadHistory {
					tagChip(c, "✓ 已下载", p.greenSoft, p.green)
				}
				if ep.Badge != "" {
					tagChip(c, ep.Badge, p.amberSoft, p.amber)
				}
			})
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				if ep.BVID != "" {
					ui.Text(c, ep.BVID).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
				}
				if ep.Uploader != "" && ep.SpaceOwner != "" && ep.Uploader != ep.SpaceOwner {
					ui.Text(c, ep.Uploader).FontSize(11.5).TextColor(p.muted).SingleLine()
				}
				if dt := ep.DynTime(); dt > 0 {
					ui.Text(c, formatDate(dt)).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
				}
			})
		})

		ui.Text(c, formatDuration(ep.Duration)).FontSize(12).FontFeatures("tnum").
			TextColor(p.faint).Width(48).TextAlign(ui.End).SingleLine()
		ui.Icon(c, iconChevronRight).Size(14, 14).TextColor(chevColor)
	})
	if b.Clicked() {
		a.navigateToEpisodeDetail(ep)
	}
}

func (a *App) heroUploaderButton(c *ui.Context, name string, uid int64, avatarURL string) {
	p := a.pal
	b := ui.ButtonBase(c.Key("hero-up-space")).Height(26).Padding(0, 8, 0, 4).Gap(6).Radius(999).
		AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).
		Label("UP: " + name).
		Tooltip(fmt.Sprintf("进入 %s 的 B 站空间 (UID %d)", name, uid)).
		Disabled(a.parsing)
	bg, fg, chevFg := p.hover, p.text, p.faint
	if b.Hovered() && !a.parsing {
		bg, fg, chevFg = p.accentSoft, p.accent, p.accent
	}
	b.Background(b.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 110 * time.Millisecond}))
	sc := float32(1)
	if b.Pressed() && !a.parsing {
		sc = 0.97
	}
	b.AnimatePose(ui.Pose{Scale: sc}, ui.Snappy)
	b.Children(func() {
		avatar := ui.Box(c).Size(18, 18).Radius(9).Background(p.accentSoft).Center().Shrink(0)
		avatar.Children(func() {
			if bmp := a.art.get(avatarURL, 64); bmp != nil {
				ui.Image(c, bmp).Absolute().Fill().Fit(ui.Cover).Radius(9)
			} else {
				ui.Icon(c, iconUser).Size(10.5, 10.5).TextColor(p.accent)
			}
		})
		ui.Text(c, name).FontSize(12).FontWeight(600).TextColor(fg).SingleLine()
		ui.Icon(c, iconChevronRight).Size(11, 11).TextColor(chevFg)
	})
	if b.Clicked() {
		a.navigateToUploaderSpace(uid, name)
	}
}

func (a *App) rowUploaderButton(c *ui.Context, ep *bilibili.Episode) {
	p := a.pal
	b := ui.ButtonBase(c.Key("up-space")).Height(20).Padding(0, 6, 0, 4).Gap(3.5).Radius(999).
		AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).
		Label("进入 UP 主空间：" + ep.Uploader).
		Tooltip(fmt.Sprintf("进入 %s 的 B 站空间 (UID %d)", ep.Uploader, ep.UploaderUID)).
		Disabled(a.parsing)
	bg, fg := ui.Transparent, p.muted
	if b.Hovered() && !a.parsing {
		bg, fg = p.accentSoft, p.accent
	}
	b.Background(b.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 110 * time.Millisecond}))
	b.Children(func() {
		ui.Icon(c, iconUser).Size(10.5, 10.5).TextColor(fg)
		ui.Text(c, ep.Uploader).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
	})
	if b.Clicked() {
		a.navigateToUploaderSpace(ep.UploaderUID, ep.Uploader)
	}
}

// downloadOptionsBarView renders the floating frosted bottom download dock,
// inspired by MyGo Music's floating frosted playerBar.
func (a *App) downloadOptionsBarView(c *ui.Context) {
	p := a.pal
	selected := a.selectedEpisodes()
	selCount := len(selected)
	totalDur := 0
	for _, ep := range selected {
		if ep.Duration > 0 {
			totalDur += ep.Duration
		}
	}

	dockH := a.downloadDockHeight()
	// Frosted macOS 26 scroll edge melting content underneath
	scrollBottomEdge(c, p, dockH, true, true)

	ui.Column(c.Key("dl-bar")).Absolute().Left(0).Right(0).Bottom(0).MinHeight(dockH).
		Padding(12, pagePad, 12, pagePad).Gap(9).Justify(ui.Center).
		BorderWidth(1, 0, 0, 0).BorderColor(p.hairline).Children(func() {
		// Row 1: Selection-aware Stream Preview Readout + Codec Fallback Warning
		ui.Row(c).Gap(9).AlignItems(ui.Center).Wrap().Children(func() {
			if selCount == 0 {
				if hasPreviewableEpisode(a.parseResult) {
					ui.Text(c, "请勾选需要下载的视频条目以查看媒体流与预估大小").FontSize(12).TextColor(p.muted)
				} else {
					ui.Text(c, "请勾选需要下载的条目（列表类内容将在下载时自动二次解析音视频流）").FontSize(12).TextColor(p.muted)
				}
				return
			}

			if selCount > 1 {
				summary := fmt.Sprintf("已选 %d 项", selCount)
				if totalDur > 0 {
					summary += " · 总时长 " + formatDuration(totalDur)
				}
				tagChip(c, summary, p.hover, p.text)
			}

			wantVideo := a.dlOpts.Types.Has(download.TypeVideo)
			wantAudio := a.dlOpts.Types.Has(download.TypeAudio)
			switch {
			case a.dlOpts.Types == 0:
				ui.Icon(c, iconWarn).Size(14, 14).TextColor(p.amber)
				ui.Text(c, "请至少勾选一项下载内容").FontSize(12).TextColor(p.amber)
			case !wantVideo && !wantAudio:
				var extras []string
				if a.dlOpts.Types.Has(download.TypeDanmaku) {
					extras = append(extras, "弹幕")
				}
				if a.dlOpts.Types.Has(download.TypeSubtitle) {
					extras = append(extras, "字幕")
				}
				if a.dlOpts.Types.Has(download.TypeCover) {
					extras = append(extras, "封面")
				}
				if a.dlOpts.Types.Has(download.TypeChapter) {
					extras = append(extras, "章节")
				}
				if a.dlOpts.Types.Has(download.TypeMetadata) {
					extras = append(extras, "NFO")
				}
				ui.Text(c, "仅下载附加内容："+strings.Join(extras, " / ")).FontSize(12).TextColor(p.muted)
			case a.previewLoading:
				ui.Spinner(c).Size(13, 13)
				ui.Text(c, "正在探测媒体流与文件大小…").FontSize(12).TextColor(p.muted)
			case a.previewErr != "":
				ui.Icon(c, iconWarn).Size(14, 14).TextColor(p.amber)
				ui.Text(c, "流预览提示："+a.previewErr).FontSize(12).TextColor(p.amber).Selectable()
			case a.previewSel != nil:
				s := a.previewSel
				tagChip(c, s.MediaType.String(), p.blueSoft, p.blue)
				if wantVideo && s.Video != nil {
					vInfo := fmt.Sprintf("视频 %s · %s", bilibili.VideoQualityShort(s.ActualQualityID), bilibili.VideoCodecShort(s.ActualCodecID))
					if s.Video.Width > 0 && s.Video.Height > 0 {
						vInfo += fmt.Sprintf(" (%dx%d", s.Video.Width, s.Video.Height)
						if s.Video.FrameRate != "" {
							vInfo += " @" + s.Video.FrameRate
						}
						vInfo += ")"
					}
					if s.EstimatedVideoSize > 0 {
						vInfo += " · " + formatBytes(s.EstimatedVideoSize)
					}
					ui.Text(c, vInfo).FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(p.text)
				}
				if wantAudio && s.Audio != nil {
					aInfo := "音频 " + bilibili.AudioQualityShort(s.ActualAudioID)
					if s.EstimatedAudioSize > 0 {
						aInfo += " · " + formatBytes(s.EstimatedAudioSize)
					}
					ui.Text(c, aInfo).FontSize(12).FontFeatures("tnum").TextColor(p.muted)
				}
				singleSize := selectionEstimatedSize(s, a.dlOpts.Types)
				if selCount == 1 && singleSize > 0 {
					ui.Text(c, "约 "+formatBytes(singleSize)).
						FontSize(12).FontWeight(700).FontFeatures("tnum").TextColor(p.accent)
				} else if selCount > 1 {
					allCached := true
					var totalEst int64
					for _, ep := range selected {
						var epSel *bilibili.ResolvedSelection
						if ep == a.previewEp && a.previewSel != nil {
							epSel = a.previewSel
						} else if entry, ok := a.previewCache[previewCacheKey(ep, a.dlOpts)]; ok && entry.sel != nil {
							epSel = entry.sel
						}
						if epSel == nil {
							allCached = false
							break
						}
						totalEst += selectionEstimatedSize(epSel, a.dlOpts.Types)
					}
					if allCached && totalEst > 0 {
						ui.Text(c, "合计约 "+formatBytes(totalEst)).
							FontSize(12).FontWeight(700).FontFeatures("tnum").TextColor(p.accent)
					} else if singleSize > 0 {
						ui.Text(c, "单项约 "+formatBytes(singleSize)).
							FontSize(12).FontWeight(700).FontFeatures("tnum").TextColor(p.accent)
					}
				}
				if wantVideo && s.CodecFallback {
					tagChip(c, fmt.Sprintf("所选 %s 不可用，将回退至 %s",
						bilibili.VideoCodecShort(s.RequestedCodecID), bilibili.VideoCodecShort(s.ActualCodecID)), p.amberSoft, p.amber)
				}
			default:
				ui.Text(c, "列表类内容将在下载时自动二次解析音视频流").FontSize(12).TextColor(p.muted)
			}
		})

		// Row 2: Quality / Codec / Audio / Container selects + Primary Capsule CTA
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			vLabels, vIDs := a.videoQualityChoices()
			vChosen := bilibili.VideoQualityLabel(a.dlOpts.VideoQualityID)
			if !containsString(vLabels, vChosen) && len(vLabels) > 0 {
				vChosen = vLabels[0]
			}
			if ui.Select(c.Key("sel-vq"), &vChosen, vLabels).Width(148).Label("画质").Changed() {
				for i, l := range vLabels {
					if l == vChosen {
						a.dlOpts.VideoQualityID = vIDs[i]
						a.refreshPreviewSelection()
						break
					}
				}
			}

			cLabels := make([]string, len(bilibili.AllVideoCodecs))
			cChosen := bilibili.VideoCodecLabel(a.dlOpts.VideoCodecID)
			for i, o := range bilibili.AllVideoCodecs {
				cLabels[i] = o.Label
			}
			if ui.Select(c.Key("sel-vc"), &cChosen, cLabels).Width(134).Label("编码").Changed() {
				for _, o := range bilibili.AllVideoCodecs {
					if o.Label == cChosen {
						a.dlOpts.VideoCodecID = o.ID
						a.refreshPreviewSelection()
						break
					}
				}
			}

			aLabels, aIDs := a.audioQualityChoices()
			aChosen := bilibili.AudioQualityLabel(a.dlOpts.AudioQualityID)
			if !containsString(aLabels, aChosen) && len(aLabels) > 0 {
				aChosen = aLabels[0]
			}
			if ui.Select(c.Key("sel-aq"), &aChosen, aLabels).Width(142).Label("音质").Changed() {
				for i, l := range aLabels {
					if l == aChosen {
						a.dlOpts.AudioQualityID = aIDs[i]
						a.refreshPreviewSelection()
						break
					}
				}
			}

			contLabel := strings.ToUpper(a.dlOpts.VideoContainer)
			if ui.Select(c.Key("sel-cont"), &contLabel, []string{"MP4", "MKV"}).Width(80).Label("封装").Changed() {
				a.dlOpts.VideoContainer = strings.ToLower(contLabel)
			}

			ui.Spacer(c)

			ctaLabel := fmt.Sprintf("开始下载 (%d)", selCount)
			cta := actionPill(c.Key("start-dl"), iconDownload, ctaLabel, p.accent, p.onAccent).
				Height(36).PaddingX(20).Disabled(selCount == 0)
			if selCount > 0 {
				cta.Shadow(0, 6, 18, -4, p.accent.Alpha(0.45))
			}
			if cta.Clicked() {
				a.triggerDownloadSelected()
			}
		})

		// Row 3: Download content checkboxes
		ui.Row(c).Gap(14).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, "下载内容").FontSize(12).FontWeight(500).TextColor(p.muted).Margin(0, 2, 0, 0)
			a.typeToggleCheckbox(c, "视频", download.TypeVideo)
			a.typeToggleCheckbox(c, "音频", download.TypeAudio)
			a.typeToggleCheckbox(c, "弹幕", download.TypeDanmaku)
			a.typeToggleCheckbox(c, "字幕", download.TypeSubtitle)
			a.typeToggleCheckbox(c, "封面", download.TypeCover)
			a.typeToggleCheckbox(c, "章节", download.TypeChapter)
			a.typeToggleCheckbox(c, "NFO", download.TypeMetadata)
		})
	})
}

func (a *App) typeToggleCheckbox(c *ui.Context, label string, bit download.DownloadType) {
	on := a.dlOpts.Types.Has(bit)
	checked := on
	ui.Checkbox(c.Key("tog-"+label), &checked, label)
	if checked != on {
		if checked {
			a.dlOpts.Types |= bit
		} else {
			a.dlOpts.Types &^= bit
		}
	}
}

func (a *App) videoQualityChoices() ([]string, []int) {
	if a.previewPlayInfo != nil && len(a.previewPlayInfo.AvailableQualities) > 0 {
		labels := []string{bilibili.VideoQualityLabel(bilibili.VideoQualityAuto)}
		ids := []int{bilibili.VideoQualityAuto}
		for _, qid := range a.previewPlayInfo.AvailableQualities {
			labels = append(labels, bilibili.VideoQualityLabel(qid))
			ids = append(ids, qid)
		}
		return labels, ids
	}
	labels := make([]string, len(bilibili.AllVideoQualities))
	ids := make([]int, len(bilibili.AllVideoQualities))
	for i, q := range bilibili.AllVideoQualities {
		labels[i] = q.Label
		ids[i] = q.ID
	}
	return labels, ids
}

func (a *App) audioQualityChoices() ([]string, []int) {
	if a.previewPlayInfo != nil && len(a.previewPlayInfo.AudioOrder) > 0 {
		labels := []string{bilibili.AudioQualityLabel(bilibili.AudioQualityAuto)}
		ids := []int{bilibili.AudioQualityAuto}
		for _, aid := range a.previewPlayInfo.AudioOrder {
			labels = append(labels, bilibili.AudioQualityLabel(aid))
			ids = append(ids, aid)
		}
		return labels, ids
	}
	labels := make([]string, len(bilibili.AllAudioQualities))
	ids := make([]int, len(bilibili.AllAudioQualities))
	for i, q := range bilibili.AllAudioQualities {
		labels[i] = q.Label
		ids[i] = q.ID
	}
	return labels, ids
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

// --- Batch Parse Dialog ---

func (a *App) batchDialogView(c *ui.Context) {
	p := a.pal
	b := &a.batch
	ui.DialogBase(c.Key("batch-dlg"), &b.open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.36))
		panel.Width(540).Padding(24).Radius(18).Gap(14).Background(p.bg).Border(0.5, p.popoverEdge).
			Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.40))

		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "批量解析链接").FontSize(17).FontWeight(700).LetterSpacing(-0.3).TextColor(p.text)
				ui.Text(c, "每行粘贴一条 B 站视频 / 番剧 / 课程 / 音频链接或 BV / av / ep / ss 号").
					FontSize(12).TextColor(p.muted)
			})
			if iconBtn(c.Key("batch-x"), iconClose, 14, p.muted, "关闭").Disabled(b.parsing).Clicked() {
				b.open = false
			}
		})

		ui.TextArea(c.Key("batch-ta"), &b.text).Height(186).Placeholder("https://www.bilibili.com/video/BV...\nBV1xx411c7mD\nep123456")

		if b.err != "" {
			ui.Text(c, b.err).FontSize(12).TextColor(p.red).Selectable()
		}
		if b.parsing {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).Size(14, 14)
				ui.Textf(c, "正在批量解析 (%d / %d)…", b.doneCnt, b.totalCnt).FontSize(12.5).FontFeatures("tnum").TextColor(p.accent)
			})
		}

		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if subtlePill(c.Key("batch-cancel"), p, nil, "取消").Height(34).Disabled(b.parsing).Clicked() {
				b.open = false
			}
			if actionPill(c.Key("batch-go"), iconBatch, "开始批量解析", p.accent, p.onAccent).
				Disabled(b.parsing || strings.TrimSpace(b.text) == "").Clicked() {
				lines := strings.Split(b.text, "\n")
				b.parsing = true
				b.err = ""
				b.doneCnt = 0
				b.totalCnt = len(lines)
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
					defer cancel()
					res, err := a.client.ParseBatch(ctx, lines, func(done, total int) {
						a.post(func() {
							a.batch.doneCnt = done
							a.batch.totalCnt = total
						})
					})
					if err == nil && res != nil {
						download.MarkDownloadedEpisodes(a.store, res.Episodes, a.cfg.Snapshot().MarkDownloaded)
					}
					a.post(func() {
						a.batch.parsing = false
						if err != nil {
							a.batch.err = err.Error()
							return
						}
						a.batch.open = false
						a.page = pageParse
						a.parseErr = ""
						a.parseNavStack = nil
						a.parseStatusText = ""
						a.parseDescExpanded = false
						a.previewCache = map[string]previewCacheEntry{}
						a.clearPreviewState()
						a.closeEpisodePreviewDialog()
						a.parseResult = res
						a.parseFilter = ""
						a.parseScroll = ui.ScrollState{}
						a.syncPreviewToSelection(nil)
						a.toast = fmt.Sprintf("批量解析完成，共 %d 个条目", len(res.Episodes))
					})
				}()
			}
		})
	})
}

// --- Duplicate Download Confirmation Dialog ---

func (a *App) duplicateDialogView(c *ui.Context) {
	p := a.pal
	d := &a.dupDialog
	ui.DialogBase(c.Key("dup-dlg"), &d.open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.36))
		panel.Width(430).Padding(24).Radius(18).Gap(14).Background(p.bg).Border(0.5, p.popoverEdge).
			Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.40))

		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(36, 36).Radius(10).Background(p.amberSoft).Center().Children(func() {
				ui.Icon(c, iconWarn).Size(18, 18).TextColor(p.amber)
			})
			ui.Text(c, "检测到重复下载项").FontSize(16.5).FontWeight(700).LetterSpacing(-0.2).TextColor(p.text)
		})
		ui.Textf(c, "所选 %d 个条目中有 %d 个已存在于下载队列或下载历史中，希望如何处理？", len(d.episodes), d.dupCount).
			FontSize(13).TextColor(p.muted).LineHeight(1.5)

		ui.Row(c).Gap(8).Justify(ui.End).Margin(4, 0, 0, 0).Children(func() {
			if subtlePill(c.Key("dup-cancel"), p, nil, "取消").Height(34).Clicked() {
				d.open = false
			}
			if subtlePill(c.Key("dup-all"), p, nil, "全部重新下载").Height(34).Clicked() {
				eps, opts := d.episodes, d.opts
				d.open = false
				a.enqueueAsync(eps, opts, false)
			}
			if actionPill(c.Key("dup-skip"), iconCheck, "跳过重复项", p.accent, p.onAccent).Clicked() {
				eps, opts := d.episodes, d.opts
				d.open = false
				a.enqueueAsync(eps, opts, true)
			}
		})
	})
}

// --- Episode Stream Preview Dialog ---

func (a *App) openEpisodePreviewDialog(ep *bilibili.Episode) {
	if ep == nil {
		return
	}
	d := &a.epPreviewDlg
	d.gen++
	gen := d.gen
	d.open = true
	d.ep = ep
	d.err = ""
	d.playInfo = nil
	d.sel = nil
	d.scroll = ui.ScrollState{}

	if !bilibili.CanPreviewEpisode(ep) {
		d.loading = false
		return
	}
	if a.previewEp == ep && a.previewPlayInfo != nil && a.previewSel != nil {
		d.playInfo = a.previewPlayInfo
		d.sel = a.previewSel
		d.loading = false
		return
	}
	opts := a.dlOpts
	if entry, ok := a.previewCache[previewCacheKey(ep, opts)]; ok && entry.sel != nil {
		d.playInfo = entry.playInfo
		d.sel = entry.sel
		d.loading = false
		return
	}

	d.loading = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		pi, sel, err := a.fetchEpisodePreview(ctx, ep, opts)
		a.post(func() {
			if a.epPreviewDlg.gen != gen {
				return
			}
			a.epPreviewDlg.loading = false
			if err != nil {
				a.epPreviewDlg.err = err.Error()
				return
			}
			a.epPreviewDlg.playInfo = pi
			a.epPreviewDlg.sel = sel
			a.storePreviewCache(ep, opts, pi, sel)
		})
	}()
}

func sortedCodecIDs(m map[int]*bilibili.VideoStream, declared []int) []int {
	seen := map[int]bool{}
	var ids []int
	for cid := range m {
		if !seen[cid] {
			seen[cid] = true
			ids = append(ids, cid)
		}
	}
	for _, cid := range declared {
		if !seen[cid] {
			seen[cid] = true
			ids = append(ids, cid)
		}
	}
	order := func(cid int) int {
		switch cid {
		case bilibili.VideoCodecAVC:
			return 0
		case bilibili.VideoCodecHEVC:
			return 1
		case bilibili.VideoCodecAV1:
			return 2
		default:
			return 3
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		oi, oj := order(ids[i]), order(ids[j])
		if oi != oj {
			return oi < oj
		}
		return ids[i] < ids[j]
	})
	return ids
}

func (a *App) episodePreviewDialogView(c *ui.Context) {
	p := a.pal
	d := &a.epPreviewDlg
	ui.DialogBase(c.Key("ep-preview-dlg"), &d.open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.36))
		panel.Width(580).Padding(24).Radius(18).Gap(14).Background(p.bg).Border(0.5, p.popoverEdge).
			Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.40))

		if d.ep == nil {
			return
		}
		ep := d.ep

		// Header: cover + selectable title + episode meta + close button
		ui.Row(c).Gap(14).AlignItems(ui.Start).Children(func() {
			if ep.Cover != "" {
				a.thumbBox(c, ep.Cover, 84, 52, 8).Shadow(0, 4, 12, -3, p.cardShade)
			}
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(5).Selectable().Children(func() {
				ui.Text(c, ep.Title).FontSize(16).FontWeight(700).LetterSpacing(-0.2).
					TextColor(p.text).LineHeight(1.3).Selectable()
				ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					if ep.PartNumber > 0 {
						tagChip(c, fmt.Sprintf("P%d", ep.PartNumber), p.hover, p.muted)
					} else if strings.TrimSpace(ep.Number) != "" {
						tagChip(c, "#"+strings.TrimSpace(ep.Number), p.hover, p.muted)
					}
					if ep.InDownloadHistory {
						tagChip(c, "✓ 已下载", p.greenSoft, p.green)
					}
					if ep.Badge != "" {
						tagChip(c, ep.Badge, p.amberSoft, p.amber)
					}
					if ep.BVID != "" {
						ui.Text(c, ep.BVID).FontSize(11.5).FontFeatures("tnum").TextColor(p.muted).SingleLine()
					}
					if ep.CID > 0 {
						ui.Textf(c, "CID %d", ep.CID).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
					}
					if ep.Duration > 0 {
						ui.Text(c, formatDuration(ep.Duration)).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
					}
					if ep.Uploader != "" {
						ui.Text(c, ep.Uploader).FontSize(11.5).TextColor(p.muted).SingleLine()
					}
					if dt := ep.DynTime(); dt > 0 {
						ui.Text(c, formatDate(dt)).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
					}
				})
			})
			if iconBtn(c.Key("ep-prev-x"), iconClose, 14, p.muted, "关闭").Clicked() {
				d.open = false
			}
		})

		// Scrollable details body
		ui.Scroll(c.Key("ep-prev-scroll")).TrackScroll(&d.scroll).MaxHeight(380).Gap(12).Children(func() {
			// Current selection stream summary card
			ui.Column(c).Padding(12, 14).Radius(12).Background(p.surface).Border(0.5, p.hairline).Gap(8).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "当前匹配流").FontSize(12).FontWeight(700).TextColor(p.text).SingleLine()
					if d.sel != nil {
						tagChip(c, d.sel.MediaType.String(), p.blueSoft, p.blue)
					}
					if d.playInfo != nil && d.playInfo.IsDRM {
						tagChip(c, "DRM 加密", p.redSoft, p.red)
					}
					if d.sel != nil && d.sel.CodecFallback {
						tagChip(c, fmt.Sprintf("所选 %s 不可用，回退至 %s",
							bilibili.VideoCodecShort(d.sel.RequestedCodecID), bilibili.VideoCodecShort(d.sel.ActualCodecID)), p.amberSoft, p.amber)
					}
				})

				switch {
				case !bilibili.CanPreviewEpisode(ep):
					msg := "列表类内容将在下载时自动二次解析音视频流"
					if ep.Expired {
						msg = "该条目已失效，无法获取媒体流信息"
					}
					ui.Text(c, msg).FontSize(12.5).TextColor(p.muted)
				case d.loading:
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).Size(14, 14)
						ui.Text(c, "正在探测媒体流与可用画质…").FontSize(12.5).TextColor(p.muted)
					})
				case d.err != "":
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, iconWarn).Size(14, 14).TextColor(p.amber)
						ui.Text(c, d.err).FontSize(12.5).TextColor(p.amber).Grow(1).Shrink(1).MinWidth(0).Selectable()
						if subtlePill(c.Key("ep-prev-retry"), p, iconRefresh, "重试").Height(26).PaddingX(10).Clicked() {
							a.openEpisodePreviewDialog(ep)
						}
					})
				case d.sel != nil:
					s := d.sel
					if s.Video != nil {
						var parts []string
						parts = append(parts, bilibili.VideoQualityLabel(s.ActualQualityID), bilibili.VideoCodecShort(s.ActualCodecID))
						if s.Video.Width > 0 && s.Video.Height > 0 {
							resText := fmt.Sprintf("%dx%d", s.Video.Width, s.Video.Height)
							if s.Video.FrameRate != "" {
								resText += " @" + s.Video.FrameRate
							}
							parts = append(parts, resText)
						}
						if br := formatBitrate(s.Video.Bandwidth); br != "" {
							parts = append(parts, br)
						}
						if s.EstimatedVideoSize > 0 {
							parts = append(parts, formatBytes(s.EstimatedVideoSize))
						}
						ui.Text(c, "视频："+strings.Join(parts, " · ")).FontSize(12.5).FontFeatures("tnum").TextColor(p.text).Selectable()
					}
					if s.Audio != nil {
						var parts []string
						parts = append(parts, bilibili.AudioQualityLabel(s.ActualAudioID))
						if s.Audio.Codecs != "" {
							parts = append(parts, s.Audio.Codecs)
						}
						if br := formatBitrate(s.Audio.Bandwidth); br != "" {
							parts = append(parts, br)
						}
						if s.EstimatedAudioSize > 0 {
							parts = append(parts, formatBytes(s.EstimatedAudioSize))
						}
						ui.Text(c, "音频："+strings.Join(parts, " · ")).FontSize(12.5).FontFeatures("tnum").TextColor(p.muted).Selectable()
					}
					if total := s.EstimatedVideoSize + s.EstimatedAudioSize; total > 0 {
						ui.Text(c, "预估合计："+formatBytes(total)).FontSize(12.5).FontWeight(700).FontFeatures("tnum").TextColor(p.accent).Selectable()
					}
				}
			})

			// Available video qualities & codecs table
			if d.playInfo != nil && len(d.playInfo.AvailableQualities) > 0 {
				ui.Column(c).Padding(12, 14).Radius(12).Background(p.surface).Border(0.5, p.hairline).Gap(8).Children(func() {
					ui.Text(c, "可用画质与编码").FontSize(12).FontWeight(700).TextColor(p.text)
					ui.Column(c).Gap(6).Children(func() {
						for _, qid := range d.playInfo.AvailableQualities {
							vsMap := d.playInfo.VideoStreams[qid]
							var declared []int
							if d.playInfo.DeclaredCodecs != nil {
								declared = d.playInfo.DeclaredCodecs[qid]
							}
							codecIDs := sortedCodecIDs(vsMap, declared)
							ui.Row(c).Gap(10).AlignItems(ui.Start).Children(func() {
								ui.Text(c, bilibili.VideoQualityLabel(qid)).FontSize(12).FontWeight(600).
									TextColor(p.text).Width(104).Shrink(0).SingleLine()
								ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
									if len(codecIDs) == 0 {
										ui.Text(c, "可用").FontSize(11.5).TextColor(p.faint)
										return
									}
									for _, cid := range codecIDs {
										label := bilibili.VideoCodecShort(cid)
										if vs := vsMap[cid]; vs != nil {
											var meta []string
											if vs.Width > 0 && vs.Height > 0 {
												r := fmt.Sprintf("%dx%d", vs.Width, vs.Height)
												if vs.FrameRate != "" {
													r += "@" + vs.FrameRate
												}
												meta = append(meta, r)
											}
											if br := formatBitrate(vs.Bandwidth); br != "" {
												meta = append(meta, br)
											}
											if vs.Size > 0 {
												meta = append(meta, formatBytes(vs.Size))
											}
											if len(meta) > 0 {
												label += " · " + strings.Join(meta, " ")
											}
										}
										tagChip(c, label, p.hover, p.muted)
									}
								})
							})
						}
					})
				})
			}

			// Available audio streams
			if d.playInfo != nil && len(d.playInfo.AudioOrder) > 0 {
				ui.Column(c).Padding(12, 14).Radius(12).Background(p.surface).Border(0.5, p.hairline).Gap(8).Children(func() {
					ui.Text(c, "可用音质").FontSize(12).FontWeight(700).TextColor(p.text)
					ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
						for _, aid := range d.playInfo.AudioOrder {
							label := bilibili.AudioQualityLabel(aid)
							if as := d.playInfo.AudioStreams[aid]; as != nil {
								var meta []string
								if br := formatBitrate(as.Bandwidth); br != "" {
									meta = append(meta, br)
								}
								if as.Size > 0 {
									meta = append(meta, formatBytes(as.Size))
								}
								if len(meta) > 0 {
									label += " · " + strings.Join(meta, " ")
								}
							}
							tagChip(c, label, p.hover, p.muted)
						}
					})
				})
			}

			// Source link
			if strings.TrimSpace(ep.URL) != "" {
				ui.Column(c).Gap(4).PaddingX(2).Children(func() {
					ui.Text(c, "来源链接").FontSize(11.5).FontWeight(600).TextColor(p.faint)
					ui.Text(c, ep.URL).FontSize(12).TextColor(p.muted).Selectable()
				})
			}
		})

		// Footer
		ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(2, 0, 0, 0).Children(func() {
			if subtlePill(c.Key("ep-prev-copy"), p, iconCopy, "复制名称").Height(34).Disabled(strings.TrimSpace(ep.Title) == "").Clicked() {
				c.WriteClipboard(ep.Title)
				a.toast = "已复制名称"
			}
			ui.Spacer(c)
			if subtlePill(c.Key("ep-prev-close"), p, nil, "关闭").Height(34).Clicked() {
				d.open = false
			}
		})
	})
}
