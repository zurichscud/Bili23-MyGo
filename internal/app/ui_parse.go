package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
	"bili23-mygo/internal/download"
)

// openParseURL navigates to the Parse & Download flow for a fresh URL,
// clearing any stale preview result before starting the new parse.
func (a *App) openParseURL(rawURL string) {
	a.page = pageParse
	a.closeParsePreview()
	a.startParse(rawURL, 1)
}

// closeParsePreview exits the dedicated Preview page and returns to the
// Parse & Download main interface, cancelling any in-flight parse or stream preview.
func (a *App) closeParsePreview() {
	a.parseGen++
	a.parsing = false
	a.parseErr = ""
	a.parseResult = nil
	a.parseFilter = ""
	a.parseScroll = ui.ScrollState{}
	a.previewGen++
	a.previewLoading = false
	a.previewErr = ""
	a.previewEp = nil
	a.previewPlayInfo = nil
	a.previewSel = nil
}

func (a *App) startParse(rawURL string, page int) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		a.toast = "请输入 B 站视频 / 番剧 / 课程 / 收藏夹 / 空间链接或 BV 号"
		return
	}
	a.parseGen++
	gen := a.parseGen
	a.urlInput = u
	a.parsing = true
	a.parseErr = ""
	a.previewGen++
	a.previewEp = nil
	a.previewPlayInfo = nil
	a.previewSel = nil
	a.previewErr = ""
	a.previewLoading = false

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		res, err := a.client.ParseURL(ctx, u, page)
		if err == nil && res != nil {
			download.MarkDownloadedEpisodes(a.store, res.Episodes, a.cfg.Snapshot().MarkDownloaded)
			if a.cfg.Snapshot().SaveParseHistory {
				a.store.AddParseHistory(res.Title, res.SourceURL, res.Category)
			}
			// Auto-select highlighted episode (or single item) for immediate convenience.
			if len(res.Episodes) == 1 {
				res.Episodes[0].Selected = true
			} else if res.HighlightIdx >= 0 && res.HighlightIdx < len(res.Episodes) {
				res.Episodes[res.HighlightIdx].Selected = true
			}
		}

		a.post(func() {
			if a.parseGen != gen {
				return
			}
			a.parsing = false
			if err != nil {
				a.parseErr = err.Error()
				a.appendLog("ERROR", fmt.Sprintf("解析失败 [%s]: %v", u, err))
				return
			}
			a.parseResult = res
			a.parseFilter = res.SearchKeyword
			a.parseScroll = ui.ScrollState{}
			a.appendLog("INFO", fmt.Sprintf("解析成功 [%s] %s (%d 条)", res.Category, res.Title, len(res.Episodes)))

			// Auto-preview first previewable candidate
			a.startPreviewForResult(res)
		})
	}()
}

func (a *App) startPreviewForResult(res *bilibili.ParseResult) {
	if res == nil || len(res.Episodes) == 0 {
		return
	}
	var candidates []*bilibili.Episode
	if res.HighlightIdx >= 0 && res.HighlightIdx < len(res.Episodes) && bilibili.CanPreviewEpisode(res.Episodes[res.HighlightIdx]) {
		candidates = append(candidates, res.Episodes[res.HighlightIdx])
	}
	for _, ep := range res.Episodes {
		if len(candidates) >= 3 {
			break
		}
		if bilibili.CanPreviewEpisode(ep) && (len(candidates) == 0 || candidates[0] != ep) {
			candidates = append(candidates, ep)
		}
	}
	if len(candidates) == 0 {
		return
	}
	a.previewEpisode(candidates...)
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
		var chosenEp *bilibili.Episode
		var lastErr error
		for _, ep := range candidates {
			pi, err := a.client.FetchPlayInfo(ctx, ep, opts.VideoQualityID)
			if err == nil {
				playInfo = pi
				chosenEp = ep
				break
			}
			lastErr = err
		}
		if playInfo == nil {
			a.post(func() {
				if a.previewGen != gen {
					return
				}
				a.previewLoading = false
				a.previewErr = lastErr.Error()
			})
			return
		}
		sel, selErr := a.client.ResolveSelection(ctx, playInfo, opts.VideoQualityID, opts.VideoCodecID, opts.AudioQualityID, true)
		a.post(func() {
			if a.previewGen != gen {
				return
			}
			a.previewLoading = false
			if selErr != nil {
				a.previewErr = selErr.Error()
				return
			}
			a.previewEp = chosenEp
			a.previewPlayInfo = playInfo
			a.previewSel = sel
		})
	}()
}

func (a *App) refreshPreviewSelection() {
	if a.previewPlayInfo == nil {
		return
	}
	a.previewGen++
	gen := a.previewGen
	pi := a.previewPlayInfo
	opts := a.dlOpts
	a.previewLoading = true

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		sel, err := a.client.ResolveSelection(ctx, pi, opts.VideoQualityID, opts.VideoCodecID, opts.AudioQualityID, true)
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
			a.previewSel = sel
		})
	}()
}

func (a *App) selectedEpisodes() []*bilibili.Episode {
	if a.parseResult == nil {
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
				a.startParse(a.urlInput, 1)
			}
			parseBtn := actionPill(c.Key("parse-btn"), iconSearch, "解析", p.accent, p.onAccent).
				Height(42).PaddingX(22).Disabled(a.parsing).
				Shadow(0, 4, 14, -4, p.accent.Alpha(0.42))
			if parseBtn.Clicked() {
				a.startParse(a.urlInput, 1)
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
				ui.Text(c, a.parseErr).FontSize(12.5).TextColor(p.red).Grow(1)
			})
		}
	})
}

func (a *App) parseHomeHistoryView(c *ui.Context) {
	p := a.pal
	all := a.store.ListParseHistory()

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
					a.store.ClearParseHistory()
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
	cover     string
	bvid      string
	uploader  string
	pubDate   string
	multiPart bool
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
		bvidVal, uploaderVal, dateVal       string
		bvidMixed, uploaderMixed, dateMixed bool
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
		if dt := formatDate(ep.DynTime()); dt != "" {
			if dateVal == "" {
				dateVal = dt
			} else if dateVal != dt {
				dateMixed = true
			}
		}
	}
	if !bvidMixed {
		m.bvid = bvidVal
	}
	if !uploaderMixed {
		m.uploader = uploaderVal
	}
	if m.multiPart || !dateMixed {
		m.pubDate = dateVal
	}
	return m
}

// parsePreviewView renders the dedicated Parse Preview page with a top Back button,
// hero summary header, episode list, and floating frosted bottom download dock.
func (a *App) parsePreviewView(c *ui.Context) {
	p := a.pal
	res := a.parseResult
	bottomInset := float32(dlDockHeight + 24)

	ui.Box(c.Key("parse-preview")).Fill().Children(func() {
		ui.Scroll(c.Key("parse-scroll")).Fill().TrackScroll(&a.parseScroll).
			Padding(topEdgeHeight+4, pagePad, bottomInset, pagePad).
			ScrollbarInsets(topEdgeHeight, 0, dlDockHeight, 0).Gap(18).Children(func() {
			// Dedicated preview navigation bar
			ui.Row(c.Key("preview-topbar")).AlignItems(ui.Center).Gap(10).Children(func() {
				backBtn := subtlePill(c.Key("parse-back"), p, iconChevronLeft, "返回").
					Height(32).PaddingX(13).Tooltip("返回解析下载主界面 (⌘[)")
				if backBtn.Clicked() {
					a.closeParsePreview()
				}
				ui.Spacer(c)
				if a.parsing {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).Size(14, 14)
						ui.Text(c, "正在加载…").FontSize(12).FontWeight(500).TextColor(p.accent)
					})
				}
				if res.SourceURL != "" {
					if subtlePill(c.Key("parse-refresh"), p, iconRefresh, "重新解析").Height(30).PaddingX(12).Disabled(a.parsing).Clicked() {
						a.startParse(res.SourceURL, max(1, res.CurrentPage))
					}
					if strings.HasPrefix(res.SourceURL, "http://") || strings.HasPrefix(res.SourceURL, "https://") {
						if iconBtn(c.Key("parse-open-url"), iconExternal, 14, p.muted, "在浏览器中打开原链接").Clicked() {
							_ = mygo.Shell.OpenExternal(res.SourceURL)
						}
					}
				}
			})

			if a.parseErr != "" {
				ui.Row(c).Padding(10, 14).Radius(10).Background(p.redSoft).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconWarn).Size(15, 15).TextColor(p.red)
					ui.Text(c, a.parseErr).FontSize(12.5).TextColor(p.red).Grow(1)
				})
			}

			a.parseResultBodyView(c, res)
		})

		// Floating frosted top scroll edge (macOS 26 style)
		scrollTopEdge(c, p, a.parseScroll.Y)

		// Floating frosted bottom download dock (mirrors MyGo Music playerBar)
		a.downloadOptionsBarView(c)
	})
}

func (a *App) parseResultBodyView(c *ui.Context, res *bilibili.ParseResult) {
	p := a.pal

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

			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(6).Children(func() {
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
				if hero.uploader != "" {
					meta = append(meta, "UP: "+hero.uploader)
				}
				if res.TotalItems > 0 {
					meta = append(meta, fmt.Sprintf("共 %d 条（本页 %d 条）", res.TotalItems, len(res.Episodes)))
				} else if hero.multiPart {
					meta = append(meta, fmt.Sprintf("共 %d 个分P", len(res.Episodes)))
				} else {
					meta = append(meta, fmt.Sprintf("共 %d 条", len(res.Episodes)))
				}
				selCnt := len(a.selectedEpisodes())
				if selCnt > 0 {
					meta = append(meta, fmt.Sprintf("已选 %d 条", selCnt))
				}
				ui.Text(c, strings.Join(meta, " · ")).FontSize(12.5).FontFeatures("tnum").TextColor(p.muted).SingleLine()
			})
		})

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
			if subtlePill(c.Key("sel-all"), p, nil, "全选").Height(28).PaddingX(12).Clicked() {
				for _, ep := range visible {
					if !ep.Expired {
						ep.Selected = true
					}
				}
			}
			if subtlePill(c.Key("sel-inv"), p, nil, "反选").Height(28).PaddingX(12).Clicked() {
				for _, ep := range visible {
					if !ep.Expired {
						ep.Selected = !ep.Selected
					}
				}
			}
			if subtlePill(c.Key("sel-undl"), p, nil, "选未下载").Height(28).PaddingX(12).Clicked() {
				for _, ep := range visible {
					ep.Selected = !ep.Expired && !ep.InDownloadHistory
				}
			}
			if subtlePill(c.Key("sel-none"), p, nil, "清空勾选").Height(28).PaddingX(12).Clicked() {
				for _, ep := range res.Episodes {
					ep.Selected = false
				}
			}

			ui.Box(c).Margin(0, 4, 0, 6).Children(func() {
				ui.Checkbox(c.Key("single-rule"), &a.dlOpts.AsSingleVideo, "按单视频命名")
			})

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

			// Pagination controls
			if res.Pagination && res.TotalPages > 1 {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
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

		// Borderless MyGo Music trackRow-style Episode List
		ui.Column(c).Margin(0, -10).Gap(2).Children(func() {
			lastGroup := ""
			for idx, ep := range visible {
				if ep.SectionGroup != "" && ep.SectionGroup != lastGroup {
					lastGroup = ep.SectionGroup
					ui.Text(c, ep.SectionGroup).FontSize(12).FontWeight(700).LetterSpacing(0.2).
						TextColor(p.muted).Margin(14, 12, 6, 12)
				}
				a.episodeRowView(c, ep, idx, hero.multiPart)
			}
			if len(visible) == 0 {
				ui.Column(c).Padding(48).Center().Gap(8).Children(func() {
					ui.Icon(c, iconSearch).Size(28, 28).TextColor(p.faint)
					ui.Text(c, "没有符合当前筛选条件的条目").FontSize(13.5).TextColor(p.muted)
				})
			}
		})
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
	isPreviewed := a.previewEp == ep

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

	titleColor := p.text
	if isPreviewed {
		titleColor = p.accent
	}

	row.Children(func() {
		if isPreviewed {
			ui.Box(c).Absolute().Left(0).Top(accentInset).Bottom(accentInset).Width(3).Radius(2).Background(p.accent)
		}
		ui.Checkbox(c.Key("chk"), &ep.Selected, "").Disabled(ep.Expired)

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
						ui.Text(c, ep.Uploader).FontSize(11.5).TextColor(p.muted).SingleLine()
					}
					if dt := ep.DynTime(); dt > 0 {
						ui.Text(c, formatDate(dt)).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
					}
				})
			})
		}

		ui.Text(c, formatDuration(ep.Duration)).FontSize(12).FontFeatures("tnum").
			TextColor(p.faint).Width(48).TextAlign(ui.End).SingleLine()

		if bilibili.CanPreviewEpisode(ep) {
			prevBtn := softChipBtn(c.Key("prev"), p, "预览流", isPreviewed).Height(26).PaddingX(10)
			if prevBtn.Clicked() {
				a.previewEpisode(ep)
			}
		}
	})
}

// downloadOptionsBarView renders the floating frosted bottom download dock,
// inspired by MyGo Music's floating frosted playerBar.
func (a *App) downloadOptionsBarView(c *ui.Context) {
	p := a.pal
	selCount := len(a.selectedEpisodes())

	// Frosted macOS 26 scroll edge melting content underneath
	scrollBottomEdge(c, p, dlDockHeight, true, true)

	ui.Column(c.Key("dl-bar")).Absolute().Left(0).Right(0).Bottom(0).Height(dlDockHeight).
		Padding(12, pagePad, 12, pagePad).Gap(9).Justify(ui.Center).
		BorderWidth(1, 0, 0, 0).BorderColor(p.hairline).Children(func() {
		// Row 1: Stream Preview Readout + Codec Fallback Warning
		ui.Row(c).Gap(9).AlignItems(ui.Center).Wrap().Children(func() {
			if a.previewLoading {
				ui.Spinner(c).Size(13, 13)
				ui.Text(c, "正在探测媒体流与文件大小…").FontSize(12).TextColor(p.muted)
			} else if a.previewErr != "" {
				ui.Icon(c, iconWarn).Size(14, 14).TextColor(p.amber)
				ui.Text(c, "流预览提示："+a.previewErr).FontSize(12).TextColor(p.amber)
			} else if a.previewSel != nil {
				s := a.previewSel
				tagChip(c, s.MediaType.String(), p.blueSoft, p.blue)
				if s.Video != nil {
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
				if s.Audio != nil {
					aInfo := "音频 " + bilibili.AudioQualityShort(s.ActualAudioID)
					if s.EstimatedAudioSize > 0 {
						aInfo += " · " + formatBytes(s.EstimatedAudioSize)
					}
					ui.Text(c, aInfo).FontSize(12).FontFeatures("tnum").TextColor(p.muted)
				}
				if s.EstimatedVideoSize+s.EstimatedAudioSize > 0 {
					ui.Text(c, "约 "+formatBytes(s.EstimatedVideoSize+s.EstimatedAudioSize)).
						FontSize(12).FontWeight(700).FontFeatures("tnum").TextColor(p.accent)
				}
				if s.CodecFallback {
					tagChip(c, fmt.Sprintf("所选 %s 不可用，将回退至 %s",
						bilibili.VideoCodecShort(s.RequestedCodecID), bilibili.VideoCodecShort(s.ActualCodecID)), p.amberSoft, p.amber)
				}
			} else {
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
			ui.Text(c, b.err).FontSize(12).TextColor(p.red)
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
						for _, ep := range res.Episodes {
							ep.Selected = !ep.Expired
						}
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
						a.parseResult = res
						a.parseFilter = ""
						a.parseScroll = ui.ScrollState{}
						a.startPreviewForResult(res)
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
