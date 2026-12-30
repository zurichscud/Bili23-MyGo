package app

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bili23-mygo/internal/additional"
	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/download"
)

func normalizeEpisodeURL(raw string) string {
	u := strings.TrimSpace(raw)
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	return u
}

func episodeParseURL(ep *bilibili.Episode) string {
	if ep == nil {
		return ""
	}
	rawURL := normalizeEpisodeURL(ep.URL)
	switch {
	case ep.Attribute.Has(bilibili.AttrBangumi):
		if ep.SeasonID > 0 {
			return fmt.Sprintf("https://www.bilibili.com/bangumi/play/ss%d", ep.SeasonID)
		}
		if ep.EPID > 0 {
			return fmt.Sprintf("https://www.bilibili.com/bangumi/play/ep%d", ep.EPID)
		}
		if ep.MediaID > 0 {
			return fmt.Sprintf("https://www.bilibili.com/bangumi/media/md%d", ep.MediaID)
		}
		return rawURL
	case ep.Attribute.Has(bilibili.AttrCheese):
		if ep.SeasonID > 0 {
			return fmt.Sprintf("https://www.bilibili.com/cheese/play/ss%d", ep.SeasonID)
		}
		if rawURL != "" {
			return rawURL
		}
		if ep.EPID > 0 {
			if ep.Attribute.Has(bilibili.AttrNeedParse) {
				return fmt.Sprintf("https://www.bilibili.com/cheese/play/ss%d", ep.EPID)
			}
			return fmt.Sprintf("https://www.bilibili.com/cheese/play/ep%d", ep.EPID)
		}
		return ""
	case ep.Attribute.Has(bilibili.AttrLesson):
		if rawURL != "" {
			return rawURL
		}
		if ep.CourseID > 0 && ep.LessonID > 0 && ep.ItemID > 0 {
			return fmt.Sprintf("https://mall.bilibili.com/lesson/play?courseId=%d&lessonId=%d&itemId=%d", ep.CourseID, ep.LessonID, ep.ItemID)
		}
		return ""
	case ep.Attribute.Has(bilibili.AttrAudio):
		if ep.SID > 0 {
			return fmt.Sprintf("https://www.bilibili.com/audio/au%d", ep.SID)
		}
		return rawURL
	}
	if bvid := strings.TrimSpace(ep.BVID); bvid != "" {
		return "https://www.bilibili.com/video/" + bvid
	}
	if ep.AID > 0 {
		return "https://www.bilibili.com/video/" + bilibili.AidToBvid(ep.AID)
	}
	return rawURL
}

func taskParseURL(t *download.Task) string {
	if t == nil {
		return ""
	}
	return episodeParseURL(t.Episode)
}

func taskGroupParseURL(g *taskGroup) string {
	if g == nil {
		return ""
	}
	for i := range g.Tasks {
		if u := taskParseURL(&g.Tasks[i]); u != "" {
			return u
		}
	}
	if bvid := strings.TrimSpace(g.BVID); bvid != "" {
		return "https://www.bilibili.com/video/" + bvid
	}
	return ""
}

// taskGroup aggregates download tasks belonging to the same Bilibili video (multi-P).
type taskGroup struct {
	Key      string
	Title    string
	BVID     string
	Uploader string
	Cover    string
	Dir      string
	Tasks    []download.Task
}

func videoGroupKey(t download.Task) string {
	if t.Episode != nil {
		if bvid := strings.TrimSpace(t.Episode.BVID); bvid != "" {
			return "bvid:" + bvid
		}
		if t.Episode.AID > 0 {
			return fmt.Sprintf("aid:%d", t.Episode.AID)
		}
	}
	return "task:" + t.ID
}

func groupTasksByVideo(tasks []download.Task, preservePartOrder bool) []taskGroup {
	if len(tasks) == 0 {
		return nil
	}
	indexByKey := make(map[string]int, len(tasks))
	groups := make([]taskGroup, 0, len(tasks))

	for _, t := range tasks {
		key := videoGroupKey(t)
		idx, ok := indexByKey[key]
		if !ok {
			idx = len(groups)
			indexByKey[key] = idx
			g := taskGroup{
				Key:   key,
				Title: t.Title,
				Dir:   t.TargetDir(),
			}
			if t.Episode != nil {
				g.BVID = t.Episode.BVID
				g.Uploader = t.Episode.Uploader
				g.Cover = t.Episode.Cover
				if strings.TrimSpace(t.Episode.ParentTitle) != "" {
					g.Title = t.Episode.ParentTitle
				} else if strings.TrimSpace(t.Episode.CollectionTitle) != "" {
					g.Title = t.Episode.CollectionTitle
				}
			}
			groups = append(groups, g)
		} else {
			g := &groups[idx]
			if g.Cover == "" && t.Episode != nil && t.Episode.Cover != "" {
				g.Cover = t.Episode.Cover
			}
			if g.Uploader == "" && t.Episode != nil && t.Episode.Uploader != "" {
				g.Uploader = t.Episode.Uploader
			}
			if t.Episode != nil && strings.TrimSpace(t.Episode.ParentTitle) != "" && g.Title == g.Tasks[0].Title {
				g.Title = t.Episode.ParentTitle
			}
		}
		groups[idx].Tasks = append(groups[idx].Tasks, t)
	}

	// Keep parts inside multi-P groups ordered naturally (P1, P2, P3...) when default-sorted.
	if preservePartOrder {
		for i := range groups {
			if len(groups[i].Tasks) <= 1 {
				continue
			}
			sort.SliceStable(groups[i].Tasks, func(a, b int) bool {
				pa := partOrderOf(groups[i].Tasks[a])
				pb := partOrderOf(groups[i].Tasks[b])
				if pa != pb {
					return pa < pb
				}
				return groups[i].Tasks[a].CreatedAt < groups[i].Tasks[b].CreatedAt
			})
		}
	}
	return groups
}

func partOrderOf(t download.Task) int {
	if t.Episode != nil {
		if t.Episode.PartNumber > 0 {
			return t.Episode.PartNumber
		}
		if t.Episode.EpisodeNumber > 0 {
			return t.Episode.EpisodeNumber
		}
	}
	return 1 << 30
}

func partBadgeLabel(t *download.Task, fallbackIdx int) string {
	if t.Episode != nil && t.Episode.PartNumber > 0 {
		return fmt.Sprintf("P%d", t.Episode.PartNumber)
	}
	if t.Episode != nil && strings.TrimSpace(t.Episode.Number) != "" {
		return "P" + strings.TrimSpace(t.Episode.Number)
	}
	return fmt.Sprintf("P%d", fallbackIdx+1)
}

func isGroupExpanded(state map[string]bool, key string, count int) bool {
	if state != nil {
		if v, ok := state[key]; ok {
			return v
		}
	}
	// Small multi-P videos expand cleanly by default; large ones fold to keep the list compact.
	return count <= 6
}

func (a *App) subtitleTriggerPill(c *ui.Context, key, title string, tracks []additional.SubtitleTrackInfo) {
	if len(tracks) == 0 {
		return
	}
	p := a.pal
	lbl := "查看字幕"
	if len(tracks) > 1 {
		lbl = fmt.Sprintf("查看字幕 (%d)", len(tracks))
	}
	if actionPill(c.Key(key), iconSubtitles, lbl, p.blueSoft, p.blue).Height(28).PaddingX(11).Clicked() {
		a.openSubtitleViewer(title, tracks)
	}
}

func (a *App) downloadingPageView(c *ui.Context) {
	p := a.pal
	active, _ := a.dm.Snapshots()

	// Filter
	kw := strings.ToLower(strings.TrimSpace(a.dlSearch))
	filtered := make([]download.Task, 0, len(active))
	for _, t := range active {
		if kw != "" && !matchesTaskKeyword(t, kw) {
			continue
		}
		switch a.dlStatusFilter {
		case 1: // downloading / merging
			if !t.Status.IsActiveDownload() && !t.Status.IsActiveMerge() {
				continue
			}
		case 2: // queued
			if t.Status != download.StatusQueued && t.Status != download.StatusFFmpegQueued {
				continue
			}
		case 3: // paused
			if t.Status != download.StatusPaused {
				continue
			}
		case 4: // failed
			if t.Status != download.StatusFailed && t.Status != download.StatusFFmpegFailed {
				continue
			}
		}
		filtered = append(filtered, t)
	}

	// Sort
	sort.SliceStable(filtered, func(i, j int) bool {
		switch a.dlSortBy {
		case 1:
			return strings.ToLower(filtered[i].Title) < strings.ToLower(filtered[j].Title)
		case 2:
			return filtered[i].TotalSize > filtered[j].TotalSize
		case 3:
			return filtered[i].Progress > filtered[j].Progress
		default:
			return filtered[i].CreatedAt < filtered[j].CreatedAt
		}
	})

	groups := groupTasksByVideo(filtered, a.dlSortBy == 0)

	ui.Box(c).Fill().Children(func() {
		ui.Scroll(c.Key("dl-scroll")).Fill().TrackScroll(&a.dlScroll).
			Padding(topEdgeHeight+8, pagePad, 40, pagePad).ScrollbarInsets(topEdgeHeight, 0, 0, 0).Gap(20).Children(func() {
			// Editorial header + global controls
			ui.Row(c).AlignItems(ui.End).Gap(12).Children(func() {
				eyebrow := fmt.Sprintf("DOWNLOAD QUEUE · 共 %d 个任务", len(active))
				if len(groups) > 0 && len(groups) < len(filtered) {
					eyebrow = fmt.Sprintf("DOWNLOAD QUEUE · %d 个视频 / 共 %d 个任务", len(groups), len(active))
				}
				if spd := a.dm.TotalSpeedBps(); spd > 0 {
					eyebrow += " · 总速率 " + formatSpeed(spd)
				}
				pageHeading(c, p, "下载管理", eyebrow)
				ui.Spacer(c)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if subtlePill(c.Key("dl-resume-all"), p, iconPlay, "全部开始").Height(32).Disabled(len(active) == 0).Clicked() {
						a.dm.ResumeAll()
					}
					if subtlePill(c.Key("dl-pause-all"), p, iconPause, "全部暂停").Height(32).Disabled(len(active) == 0).Clicked() {
						a.dm.PauseAll()
					}
					if subtlePill(c.Key("dl-open-dir"), p, iconFolder, "打开下载目录").Height(32).Clicked() {
						a.openFolder(a.cfg.Snapshot().DownloadPath)
					}
				})
			})

			// Filter bar: MyGo Music search field + sliding segmented filter + sort
			ui.Row(c).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Box(c).Width(240).Children(func() {
					searchInput(c.Key("dl-search"), p, &a.dlSearch, iconSearch, "按标题 / BV 号 / UP 主搜索…", "搜索任务", 30, nil)
				})
				segmentedControl(c.Key("dl-filter-seg"), p, &a.dlStatusFilter, "全部", "进行中", "排队中", "已暂停", "失败")
				ui.Spacer(c)
				sortLabels := []string{"按创建时间", "按标题", "按文件大小", "按进度"}
				chosen := sortLabels[a.dlSortBy]
				if ui.Select(c.Key("dl-sort"), &chosen, sortLabels).Width(122).Changed() {
					for i, s := range sortLabels {
						if s == chosen {
							a.dlSortBy = i
						}
					}
				}
			})

			if len(groups) == 0 {
				ui.Column(c).Padding(84, 20).Center().Gap(12).Children(func() {
					ui.Box(c).Size(72, 72).Radius(20).Background(p.hover).Center().Margin(0, 0, 4, 0).Children(func() {
						ui.Icon(c, iconDownload).Size(30, 30).TextColor(p.muted)
					})
					if len(active) == 0 {
						ui.Text(c, "暂无进行中的下载任务").FontSize(19).FontWeight(700).LetterSpacing(-0.3).TextColor(p.text)
						ui.Text(c, "前往「解析下载」粘贴任意 B 站链接即可开始极速多线程下载").FontSize(13).TextColor(p.muted)
					} else {
						ui.Text(c, "没有符合当前筛选条件的任务").FontSize(17).FontWeight(600).TextColor(p.text)
					}
				})
				return
			}

			ui.Column(c).Gap(12).Children(func() {
				for i := range groups {
					if len(groups[i].Tasks) == 1 {
						a.activeTaskCardView(c, &groups[i].Tasks[0])
					} else {
						a.activeTaskGroupCardView(c, &groups[i])
					}
				}
			})
		})

		scrollTopEdge(c, p, a.dlScroll.Y)
	})
}

func (a *App) activeTaskGroupCardView(c *ui.Context, g *taskGroup) {
	p := a.pal
	open := isGroupExpanded(a.dlGroupOpen, g.Key, len(g.Tasks))

	// Aggregate group statistics
	var (
		totalDownloaded int64
		totalSize       int64
		totalSpeed      int64
		progSum         float64
		activeDLCnt     int
		mergingCnt      int
		queuedCnt       int
		pausedCnt       int
		failedCnt       int
		canPause        bool
		canResume       bool
		allIDs          = make([]string, len(g.Tasks))
	)
	for i := range g.Tasks {
		t := &g.Tasks[i]
		allIDs[i] = t.ID
		totalDownloaded += t.DownloadedSize
		totalSize += t.TotalSize
		if t.Status == download.StatusDownloading {
			totalSpeed += t.SpeedBps
		}
		if t.TotalSize > 0 {
			progSum += min(1, max(0, float64(t.DownloadedSize)/float64(t.TotalSize)))
		} else {
			progSum += float64(t.Progress) / 100.0
		}
		switch {
		case t.Status.IsActiveDownload():
			activeDLCnt++
			canPause = true
		case t.Status.IsActiveMerge():
			mergingCnt++
			canPause = true
		case t.Status == download.StatusQueued || t.Status == download.StatusFFmpegQueued:
			queuedCnt++
			canPause = true
		case t.Status == download.StatusPaused:
			pausedCnt++
			canResume = true
		case t.Status == download.StatusFailed || t.Status == download.StatusFFmpegFailed:
			failedCnt++
			canResume = true
		}
	}

	avgProg := progSum / float64(len(g.Tasks))
	avgPct := int(avgProg*100 + 0.5)

	stLabel := fmt.Sprintf("排队中 (%d)", queuedCnt)
	stBg, stFg := p.hover, p.muted
	progFrom, progTo := p.accent, p.accentEnd
	switch {
	case activeDLCnt > 0:
		stLabel = fmt.Sprintf("下载中 %d/%d", activeDLCnt, len(g.Tasks))
		stBg, stFg = p.accentSoft, p.accent
	case mergingCnt > 0:
		stLabel = fmt.Sprintf("混流中 %d/%d", mergingCnt, len(g.Tasks))
		stBg, stFg = p.blueSoft, p.blue
		progFrom, progTo = p.blue, p.blue.MixOklab(ui.Hex("#FFFFFF"), 0.2)
	case failedCnt > 0:
		stLabel = fmt.Sprintf("有 %d 项失败", failedCnt)
		stBg, stFg = p.redSoft, p.red
		progFrom, progTo = p.red, p.red
	case pausedCnt == len(g.Tasks):
		stLabel = "全部已暂停"
		stBg, stFg = p.hover, p.muted
		progFrom, progTo = p.muted, p.muted
	}

	ui.Column(c.Key("dlgrp-"+g.Key)).Radius(14).Background(p.surface).Border(0.5, p.hairline).Children(func() {
		// Group header row
		hdr := ui.Row(c.Key("hdr")).Padding(14, 16).Gap(12).AlignItems(ui.Center)
		hdr.Children(func() {
			chevIcon := iconChevronRight
			chevTip := "展开分P列表"
			if open {
				chevIcon = iconChevronDown
				chevTip = "收起分P列表"
			}
			if iconBtn(c.Key("toggle"), chevIcon, 15, p.muted, chevTip).Clicked() {
				if a.dlGroupOpen == nil {
					a.dlGroupOpen = map[string]bool{}
				}
				a.dlGroupOpen[g.Key] = !open
			}

			// Cover with multi-P count overlay badge
			ui.Box(c).Size(100, 62).Shrink(0).Children(func() {
				a.thumbBox(c, g.Cover, 100, 62, 8).Shadow(0, 4, 12, -3, p.cardShade)
				ui.Box(c).Absolute().Right(5).Bottom(5).Padding(1.5, 6).Radius(999).
					Background(ui.RGBA(0, 0, 0, 0.68)).Children(func() {
					ui.Textf(c, "%d P", len(g.Tasks)).FontSize(10).FontWeight(700).FontFeatures("tnum").TextColor(ui.Hex("#FFFFFF"))
				})
			})

			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(6).Selectable().Children(func() {
				// Clickable title area also toggles expand/collapse
				titleBtn := ui.ButtonBase(c.Key("hdr-title")).WidthPercent(100).AlignItems(ui.Center).Justify(ui.Start).
					Gap(8).FocusRing(false).Label(g.Title)
				titleBtn.Children(func() {
					ui.Text(c, g.Title).FontSize(14.5).FontWeight(700).TextColor(p.text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
					tagChip(c, stLabel, stBg, stFg)
				})
				if titleBtn.Clicked() {
					if a.dlGroupOpen == nil {
						a.dlGroupOpen = map[string]bool{}
					}
					a.dlGroupOpen[g.Key] = !open
				}

				// Video meta & state breakdown
				var metaParts []string
				if g.BVID != "" {
					metaParts = append(metaParts, g.BVID)
				}
				if g.Uploader != "" {
					metaParts = append(metaParts, g.Uploader)
				}
				var counts []string
				if activeDLCnt+mergingCnt > 0 {
					counts = append(counts, fmt.Sprintf("进行中 %d", activeDLCnt+mergingCnt))
				}
				if queuedCnt > 0 {
					counts = append(counts, fmt.Sprintf("排队 %d", queuedCnt))
				}
				if pausedCnt > 0 {
					counts = append(counts, fmt.Sprintf("暂停 %d", pausedCnt))
				}
				if failedCnt > 0 {
					counts = append(counts, fmt.Sprintf("失败 %d", failedCnt))
				}
				if len(counts) > 0 {
					metaParts = append(metaParts, strings.Join(counts, " / "))
				}
				if len(metaParts) > 0 {
					ui.Text(c, strings.Join(metaParts, " · ")).FontSize(11.5).FontFeatures("tnum").TextColor(p.muted).SingleLine()
				}

				// Aggregate Oklab progress bar
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					smoothProgress(c.Key("gprog"), p, avgProg, progFrom, progTo, 5)
				})

				// Aggregate telemetry
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Textf(c, "总进度 %d%%", avgPct).FontSize(11.5).FontWeight(600).FontFeatures("tnum").TextColor(p.text)
					if totalSize > 0 {
						ui.Textf(c, "%s / %s", formatBytes(totalDownloaded), formatBytes(totalSize)).
							FontSize(11.5).FontFeatures("tnum").TextColor(p.muted)
					}
					if totalSpeed > 0 {
						ui.Text(c, formatSpeed(totalSpeed)).FontSize(11.5).FontWeight(600).FontFeatures("tnum").TextColor(p.accent)
					}
				})
			})

			// Group-level bulk actions
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				if canPause {
					if iconBtn(c.Key("grp-pause"), iconPause, 15, p.text, "暂停整组").Clicked() {
						a.dm.PauseTasks(allIDs)
					}
				}
				if canResume {
					if iconBtn(c.Key("grp-resume"), iconPlay, 15, p.accent, "继续 / 重试整组").Clicked() {
						a.dm.ResumeTasks(allIDs)
					}
				}
				if iconBtn(c.Key("grp-dir"), iconFolder, 15, p.muted, "打开目标目录").Clicked() {
					a.openFolder(g.Dir)
				}
				if iconBtn(c.Key("grp-del"), iconTrash, 15, p.red, "取消并删除整组").Clicked() {
					a.dm.RemoveActiveTasks(allIDs, true)
				}
			})
		})

		// Expanded nested multi-P sub-rows
		if open {
			ui.Column(c.Key("parts")).BorderWidth(0.5, 0, 0, 0).BorderColor(p.hairline).
				Dividers(0.5, p.hairline).Children(func() {
				for i := range g.Tasks {
					a.activeSubTaskRowView(c, &g.Tasks[i], i)
				}
			})
		}
	})
}

func (a *App) activeSubTaskRowView(c *ui.Context, t *download.Task, idx int) {
	p := a.pal
	subs := a.taskSubtitles(t)
	row := ui.Row(c.Key("subtask-"+t.ID)).Padding(10, 16, 10, 22).Gap(12).AlignItems(ui.Center)
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.hover
	}
	row.Background(row.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 90 * time.Millisecond}))

	row.Children(func() {
		ui.Box(c).Width(42).Padding(2.5, 6).Radius(6).Background(p.hover).Center().Shrink(0).Children(func() {
			ui.Text(c, partBadgeLabel(t, idx)).FontSize(11).FontWeight(700).FontFeatures("tnum").TextColor(p.muted).SingleLine()
		})

		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(5).Selectable().Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Text(c, t.Title).FontSize(13).FontWeight(500).TextColor(p.text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				for _, b := range t.Badges() {
					tagChip(c, b, p.hover, p.muted)
				}
				if t.CodecFallback {
					tagChip(c, "编码已回退", p.amberSoft, p.amber)
				}
				stBg, stFg := statusColors(p, t.Status)
				tagChip(c, t.Status.Label(), stBg, stFg)
			})

			prog := float64(t.Progress) / 100.0
			if t.Status == download.StatusParsing || t.Status == download.StatusAdditionalProcessing {
				prog = -1
			}
			progFrom, progTo := p.accent, p.accentEnd
			if t.Status == download.StatusFailed || t.Status == download.StatusFFmpegFailed {
				progFrom, progTo = p.red, p.red
			} else if t.Status == download.StatusMerging || t.Status == download.StatusConverting {
				progFrom, progTo = p.blue, p.blue.MixOklab(ui.Hex("#FFFFFF"), 0.2)
			} else if t.Status == download.StatusPaused {
				progFrom, progTo = p.muted, p.muted
			}
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Grow(1).MinWidth(0).Children(func() {
					smoothProgress(c.Key("prog"), p, prog, progFrom, progTo, 4)
				})
				ui.Textf(c, "%d%%", t.Progress).FontSize(11).FontWeight(600).FontFeatures("tnum").TextColor(p.text).Width(34).TextAlign(ui.End)
				if t.TotalSize > 0 {
					ui.Textf(c, "%s / %s", formatBytes(t.DownloadedSize), formatBytes(t.TotalSize)).
						FontSize(11).FontFeatures("tnum").TextColor(p.muted).SingleLine()
				}
				if t.Status == download.StatusDownloading && t.SpeedBps > 0 {
					ui.Text(c, formatSpeed(t.SpeedBps)).FontSize(11).FontWeight(600).FontFeatures("tnum").TextColor(p.accent).SingleLine()
					if eta := formatETA(t.ETASec); eta != "" {
						ui.Text(c, eta).FontSize(11).FontFeatures("tnum").TextColor(p.muted).SingleLine()
					}
				} else if t.StatusText != "" && (t.Status == download.StatusFailed || t.Status == download.StatusFFmpegFailed) {
					ui.Text(c, t.StatusText).FontSize(11).TextColor(p.red).SingleLine()
				}
			})
		})

		ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
			if len(subs) > 0 {
				if iconBtn(c.Key("sub"), iconSubtitles, 14, p.blue, "查看字幕").Clicked() {
					a.openSubtitleViewer(t.Title, subs)
				}
			}
			switch t.Status {
			case download.StatusDownloading, download.StatusParsing, download.StatusQueued, download.StatusAdditionalProcessing:
				if iconBtn(c.Key("pause"), iconPause, 14, p.text, "暂停").Clicked() {
					a.dm.Pause(t.ID)
				}
			case download.StatusPaused:
				if iconBtn(c.Key("resume"), iconPlay, 14, p.accent, "继续下载").Clicked() {
					a.dm.Resume(t.ID)
				}
			case download.StatusFailed, download.StatusFFmpegFailed:
				if iconBtn(c.Key("retry"), iconRefresh, 14, p.accent, "立即重试").Clicked() {
					a.dm.Resume(t.ID)
				}
			}
			if iconBtn(c.Key("del"), iconTrash, 14, p.red, "取消并删除临时文件").Clicked() {
				a.dm.RemoveActive(t.ID, true)
			}
		})
	})
}

func (a *App) activeTaskCardView(c *ui.Context, t *download.Task) {
	p := a.pal
	cover := ""
	if t.Episode != nil {
		cover = t.Episode.Cover
	}
	subs := a.taskSubtitles(t)

	card := ui.Row(c.Key("task-"+t.ID)).Padding(14, 16).Gap(14).Radius(14).AlignItems(ui.Center).
		Border(0.5, p.hairline)
	bg := p.surface
	if card.Hovered() {
		bg = p.surfaceAlt
	}
	card.Background(card.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 110 * time.Millisecond}))

	card.Children(func() {
		a.thumbBox(c, cover, 108, 66, 8).Shadow(0, 4, 12, -3, p.cardShade)

		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(7).Selectable().Children(func() {
			// Title & status pill
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, t.Title).FontSize(14).FontWeight(600).TextColor(p.text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				stBg, stFg := statusColors(p, t.Status)
				tagChip(c, t.Status.Label(), stBg, stFg)
			})

			// Metadata tags
			ui.Row(c).Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
				for _, b := range t.Badges() {
					tagChip(c, b, p.hover, p.muted)
				}
				if t.CodecFallback {
					tagChip(c, "编码已回退", p.amberSoft, p.amber)
				}
			})

			// Custom Oklab gradient progress bar
			prog := float64(t.Progress) / 100.0
			if t.Status == download.StatusParsing || t.Status == download.StatusAdditionalProcessing {
				prog = -1
			}
			progFrom, progTo := p.accent, p.accentEnd
			if t.Status == download.StatusFailed || t.Status == download.StatusFFmpegFailed {
				progFrom, progTo = p.red, p.red
			} else if t.Status == download.StatusMerging || t.Status == download.StatusConverting {
				progFrom, progTo = p.blue, p.blue.MixOklab(ui.Hex("#FFFFFF"), 0.2)
			} else if t.Status == download.StatusPaused {
				progFrom, progTo = p.muted, p.muted
			}
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				smoothProgress(c.Key("prog"), p, prog, progFrom, progTo, 5)
			})

			// Tabular metrics line
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Textf(c, "%d%%", t.Progress).FontSize(11.5).FontWeight(600).FontFeatures("tnum").TextColor(p.text)
				if t.TotalSize > 0 {
					ui.Textf(c, "%s / %s", formatBytes(t.DownloadedSize), formatBytes(t.TotalSize)).
						FontSize(11.5).FontFeatures("tnum").TextColor(p.muted)
				}
				if t.Status == download.StatusDownloading && t.SpeedBps > 0 {
					ui.Text(c, formatSpeed(t.SpeedBps)).FontSize(11.5).FontWeight(600).FontFeatures("tnum").TextColor(p.accent)
					if eta := formatETA(t.ETASec); eta != "" {
						ui.Text(c, eta).FontSize(11.5).FontFeatures("tnum").TextColor(p.muted)
					}
				} else if t.StatusText != "" {
					txtColor := p.muted
					if t.Status == download.StatusFailed || t.Status == download.StatusFFmpegFailed {
						txtColor = p.red
					}
					ui.Text(c, t.StatusText).FontSize(11.5).TextColor(txtColor).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				}
			})
		})

		// Circular MyGo Music-style action buttons + subtitle viewer button
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			a.subtitleTriggerPill(c, "sub", t.Title, subs)
			switch t.Status {
			case download.StatusDownloading, download.StatusParsing, download.StatusQueued, download.StatusAdditionalProcessing:
				if iconBtn(c.Key("pause"), iconPause, 15, p.text, "暂停").Clicked() {
					a.dm.Pause(t.ID)
				}
			case download.StatusPaused:
				if iconBtn(c.Key("resume"), iconPlay, 15, p.accent, "继续下载").Clicked() {
					a.dm.Resume(t.ID)
				}
			case download.StatusFailed, download.StatusFFmpegFailed:
				if iconBtn(c.Key("retry"), iconRefresh, 15, p.accent, "立即重试").Clicked() {
					a.dm.Resume(t.ID)
				}
			}
			if iconBtn(c.Key("dir"), iconFolder, 15, p.muted, "打开目标目录").Clicked() {
				a.openFolder(t.TargetDir())
			}
			if iconBtn(c.Key("del"), iconTrash, 15, p.red, "取消并删除临时文件").Clicked() {
				a.dm.RemoveActive(t.ID, true)
			}
		})
	})
}

func (a *App) completedPageView(c *ui.Context) {
	p := a.pal
	_, completed := a.dm.Snapshots()

	kw := strings.ToLower(strings.TrimSpace(a.compSearch))
	filtered := make([]download.Task, 0, len(completed))
	for _, t := range completed {
		if kw != "" && !matchesTaskKeyword(t, kw) {
			continue
		}
		filtered = append(filtered, t)
	}

	groups := groupTasksByVideo(filtered, true)

	ui.Box(c).Fill().Children(func() {
		ui.Scroll(c.Key("comp-scroll")).Fill().TrackScroll(&a.compScroll).
			Padding(topEdgeHeight+8, pagePad, 40, pagePad).ScrollbarInsets(topEdgeHeight, 0, 0, 0).Gap(20).Children(func() {
			ui.Row(c).AlignItems(ui.End).Gap(12).Children(func() {
				eyebrow := fmt.Sprintf("COMPLETED · 共 %d 条记录", len(completed))
				if len(groups) > 0 && len(groups) < len(filtered) {
					eyebrow = fmt.Sprintf("COMPLETED · %d 个视频 / 共 %d 条记录", len(groups), len(completed))
				}
				pageHeading(c, p, "已完成", eyebrow)
				ui.Spacer(c)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Width(220).Children(func() {
						searchInput(c.Key("comp-search"), p, &a.compSearch, iconSearch, "搜索已完成任务…", "搜索已完成", 32, nil)
					})
					if subtlePill(c.Key("comp-open"), p, iconFolder, "打开下载目录").Height(32).Clicked() {
						a.openFolder(a.cfg.Snapshot().DownloadPath)
					}
					if subtlePill(c.Key("comp-clear"), p, iconTrash, "清空记录").Height(32).Disabled(len(completed) == 0).Clicked() {
						a.dm.ClearCompleted()
					}
				})
			})

			if len(groups) == 0 {
				ui.Column(c).Padding(84, 20).Center().Gap(12).Children(func() {
					ui.Box(c).Size(72, 72).Radius(20).Background(p.hover).Center().Margin(0, 0, 4, 0).Children(func() {
						ui.Icon(c, iconCheckCircle).Size(30, 30).TextColor(p.muted)
					})
					ui.Text(c, "暂无已完成的下载记录").FontSize(19).FontWeight(700).LetterSpacing(-0.3).TextColor(p.text)
					ui.Text(c, "下载并混流完成的媒体文件将集中展示在这里，方便一键打开、定位与查看字幕").FontSize(13).TextColor(p.muted)
				})
				return
			}

			ui.Column(c).Gap(8).Children(func() {
				for i := range groups {
					if len(groups[i].Tasks) == 1 {
						a.completedTaskCardView(c, &groups[i].Tasks[0])
					} else {
						a.completedTaskGroupCardView(c, &groups[i])
					}
				}
			})
		})

		scrollTopEdge(c, p, a.compScroll.Y)
	})
}

func (a *App) completedTaskGroupCardView(c *ui.Context, g *taskGroup) {
	p := a.pal
	open := isGroupExpanded(a.compGroupOpen, g.Key, len(g.Tasks))

	var totalSize int64
	allIDs := make([]string, len(g.Tasks))
	for i := range g.Tasks {
		t := &g.Tasks[i]
		allIDs[i] = t.ID
		totalSize += t.TotalSize
	}
	ui.Column(c.Key("cgrp-"+g.Key)).Radius(14).Background(p.surface).Border(0.5, p.hairline).Children(func() {
		ui.Row(c.Key("hdr")).Padding(12, 16).Gap(12).AlignItems(ui.Center).Children(func() {
			chevIcon := iconChevronRight
			chevTip := "展开分P列表"
			if open {
				chevIcon = iconChevronDown
				chevTip = "收起分P列表"
			}
			if iconBtn(c.Key("toggle"), chevIcon, 15, p.muted, chevTip).Clicked() {
				if a.compGroupOpen == nil {
					a.compGroupOpen = map[string]bool{}
				}
				a.compGroupOpen[g.Key] = !open
			}

			ui.Box(c).Size(90, 56).Shrink(0).Children(func() {
				a.thumbBox(c, g.Cover, 90, 56, 7).Shadow(0, 3, 9, -2, p.cardShade)
				ui.Box(c).Absolute().Right(4).Bottom(4).Padding(1, 5.5).Radius(999).
					Background(ui.RGBA(0, 0, 0, 0.68)).Children(func() {
					ui.Textf(c, "%d P", len(g.Tasks)).FontSize(10).FontWeight(700).FontFeatures("tnum").TextColor(ui.Hex("#FFFFFF"))
				})
			})

			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(4).Selectable().Children(func() {
				titleBtn := ui.ButtonBase(c.Key("hdr-title")).WidthPercent(100).AlignItems(ui.Center).Justify(ui.Start).
					Gap(8).FocusRing(false).Label(g.Title)
				titleBtn.Children(func() {
					ui.Text(c, g.Title).FontSize(14).FontWeight(700).TextColor(p.text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				})
				if titleBtn.Clicked() {
					if a.compGroupOpen == nil {
						a.compGroupOpen = map[string]bool{}
					}
					a.compGroupOpen[g.Key] = !open
				}

				var meta []string
				if g.BVID != "" {
					meta = append(meta, g.BVID)
				}
				if g.Uploader != "" {
					meta = append(meta, g.Uploader)
				}
				if totalSize > 0 {
					meta = append(meta, "合计 "+formatBytes(totalSize))
				}
				if len(meta) > 0 {
					ui.Text(c, strings.Join(meta, " · ")).FontSize(11.5).FontFeatures("tnum").TextColor(p.muted).SingleLine()
				}
			})

			ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				if parseURL := taskGroupParseURL(g); parseURL != "" {
					if subtlePill(c.Key("grp-parse"), p, iconLink, "进入解析").Height(28).PaddingX(11).
						Margin(0, 4, 0, 0).Label("进入解析："+g.Title).
						Tooltip("进入解析页面，下载其他分P或附加内容").Clicked() {
						a.openParseURL(parseURL)
					}
				}
				if iconBtn(c.Key("grp-dir"), iconFolder, 15, p.muted, "打开目标目录").Clicked() {
					a.openFolder(g.Dir)
				}
				if iconBtn(c.Key("grp-rm"), iconTrash, 15, p.red, "仅移除整组记录").Clicked() {
					a.dm.RemoveCompletedTasks(allIDs, false)
				}
			})
		})

		if open {
			ui.Column(c.Key("parts")).BorderWidth(0.5, 0, 0, 0).BorderColor(p.hairline).
				Dividers(0.5, p.hairline).Children(func() {
				for i := range g.Tasks {
					a.completedSubTaskRowView(c, &g.Tasks[i], i)
				}
			})
		}
	})
}

func (a *App) completedSubTaskRowView(c *ui.Context, t *download.Task, idx int) {
	p := a.pal
	subs := a.taskSubtitles(t)
	hasSubs := len(subs) > 0

	row := ui.Row(c.Key("csub-"+t.ID)).Padding(9, 16, 9, 22).Gap(12).AlignItems(ui.Center)
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.hover
	}
	row.Background(row.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 90 * time.Millisecond}))

	renderMain := func() {
		ui.Box(c).Width(42).Padding(2.5, 6).Radius(6).Background(p.hover).Center().Shrink(0).Children(func() {
			ui.Text(c, partBadgeLabel(t, idx)).FontSize(11).FontWeight(700).FontFeatures("tnum").TextColor(p.muted).SingleLine()
		})

		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, t.Title).FontSize(13).FontWeight(500).TextColor(p.text).SingleLine()
			ui.Row(c).Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
				for _, b := range t.Badges() {
					tagChip(c, b, p.hover, p.muted)
				}
				if t.TotalSize > 0 {
					ui.Text(c, formatBytes(t.TotalSize)).FontSize(11).FontFeatures("tnum").TextColor(p.muted)
				}
				if t.OutputPath != "" {
					ui.Text(c, filepath.Base(t.OutputPath)).FontSize(11).TextColor(p.faint).SingleLine()
				}
			})
		})

		if hasSubs {
			ui.Icon(c, iconChevronRight).Size(14, 14).TextColor(p.faint)
		}
	}

	row.Children(func() {
		if hasSubs {
			openBtn := ui.ButtonBase(c.Key("open-sub")).Grow(1).Shrink(1).MinWidth(0).Gap(12).
				AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).
				Label(t.Title).Tooltip("点击进入字幕查看页面")
			openBtn.Children(renderMain)
			if openBtn.Clicked() {
				a.openSubtitleViewer(t.Title, subs)
			}
		} else {
			ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(12).AlignItems(ui.Center).Children(renderMain)
		}

		ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
			if t.OutputPath != "" {
				if iconBtn(c.Key("play"), iconExternal, 14, p.accent, "打开文件").Clicked() {
					_ = mygo.Shell.OpenPath(t.OutputPath)
				}
				if iconBtn(c.Key("reveal"), iconFolder, 14, p.muted, "在文件管理器中显示").Clicked() {
					mygo.Shell.ShowItemInFolder(t.OutputPath)
				}
			}
			if iconBtn(c.Key("rm"), iconTrash, 14, p.red, "仅移除记录").Clicked() {
				a.dm.RemoveCompleted(t.ID, false)
			}
		})
	})
}

func (a *App) completedTaskCardView(c *ui.Context, t *download.Task) {
	p := a.pal
	cover := ""
	if t.Episode != nil {
		cover = t.Episode.Cover
	}
	subs := a.taskSubtitles(t)
	hasSubs := len(subs) > 0

	row := ui.Row(c.Key("comp-"+t.ID)).Padding(10, 12).Gap(12).Radius(11).AlignItems(ui.Center)
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.hover
	}
	row.Background(row.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 100 * time.Millisecond}))

	renderMain := func() {
		a.thumbBox(c, cover, 88, 54, 7).Shadow(0, 3, 9, -2, p.cardShade)

		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, t.Title).FontSize(14).FontWeight(600).TextColor(p.text).SingleLine()
			ui.Row(c).Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
				for _, b := range t.Badges() {
					tagChip(c, b, p.hover, p.muted)
				}
				if t.TotalSize > 0 {
					ui.Text(c, formatBytes(t.TotalSize)).FontSize(11.5).FontFeatures("tnum").TextColor(p.muted)
				}
			})
			if t.OutputPath != "" {
				ui.Text(c, filepath.Base(t.OutputPath)).FontSize(11.5).TextColor(p.faint).SingleLine()
			}
		})

		if hasSubs {
			ui.Icon(c, iconChevronRight).Size(15, 15).TextColor(p.faint)
		}
	}

	row.Children(func() {
		if hasSubs {
			openBtn := ui.ButtonBase(c.Key("open-sub")).Grow(1).Shrink(1).MinWidth(0).Gap(14).
				AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).
				Label(t.Title).Tooltip("点击进入字幕查看页面")
			openBtn.Children(renderMain)
			if openBtn.Clicked() {
				a.openSubtitleViewer(t.Title, subs)
			}
		} else {
			ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(14).AlignItems(ui.Center).Children(renderMain)
		}

		ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
			if parseURL := taskParseURL(t); parseURL != "" {
				if subtlePill(c.Key("parse"), p, iconLink, "进入解析").Height(28).PaddingX(11).
					Margin(0, 4, 0, 0).Label("进入解析："+t.Title).
					Tooltip("进入解析页面，下载其他分P或附加内容").Clicked() {
					a.openParseURL(parseURL)
				}
			}
			if t.OutputPath != "" {
				if iconBtn(c.Key("play"), iconExternal, 15, p.accent, "打开文件").Clicked() {
					_ = mygo.Shell.OpenPath(t.OutputPath)
				}
				if iconBtn(c.Key("reveal"), iconFolder, 15, p.muted, "在文件管理器中显示").Clicked() {
					mygo.Shell.ShowItemInFolder(t.OutputPath)
				}
			}
			if iconBtn(c.Key("rm"), iconTrash, 15, p.red, "仅移除记录").Clicked() {
				a.dm.RemoveCompleted(t.ID, false)
			}
		})
	})
}

func matchesTaskKeyword(t download.Task, kw string) bool {
	if strings.Contains(strings.ToLower(t.Title), kw) ||
		strings.Contains(strings.ToLower(t.BaseName), kw) ||
		strings.Contains(strings.ToLower(t.OutputPath), kw) {
		return true
	}
	if t.Episode != nil {
		if strings.Contains(strings.ToLower(t.Episode.BVID), kw) ||
			strings.Contains(strings.ToLower(t.Episode.Uploader), kw) ||
			strings.Contains(strings.ToLower(t.Episode.ParentTitle), kw) ||
			strings.Contains(strings.ToLower(t.Episode.SeasonTitle), kw) ||
			strings.Contains(strings.ToLower(t.Episode.CollectionTitle), kw) {
			return true
		}
	}
	return false
}

func statusColors(p palette, st download.Status) (bg, fg ui.Color) {
	switch st {
	case download.StatusDownloading, download.StatusParsing, download.StatusAdditionalProcessing:
		return p.accentSoft, p.accent
	case download.StatusMerging, download.StatusConverting, download.StatusFFmpegQueued:
		return p.blueSoft, p.blue
	case download.StatusCompleted:
		return p.greenSoft, p.green
	case download.StatusFailed, download.StatusFFmpegFailed:
		return p.redSoft, p.red
	default:
		return p.hover, p.muted
	}
}
