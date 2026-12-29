package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bili23-mygo/internal/additional"
	"bili23-mygo/internal/download"
)

// taskSubtitles returns existing downloaded subtitle tracks for a task with
// lightweight memoization so 60fps frames avoid repeated filesystem scans.
func (a *App) taskSubtitles(t *download.Task) []additional.SubtitleTrackInfo {
	if t == nil {
		return nil
	}
	sig := fmt.Sprintf("%d|%d|%d|%d|%s|%s",
		t.Status, t.CompletedAt, len(t.DownloadedSubtitles), len(t.AdditionalFiles), t.BaseName, t.OutputPath)
	if a.subCache != nil {
		if entry, ok := a.subCache[t.ID]; ok && entry.sig == sig {
			return entry.tracks
		}
	}
	tracks := download.DiscoverSubtitles(t)
	if a.subCache == nil {
		a.subCache = map[string]cachedSubDiscovery{}
	}
	a.subCache[t.ID] = cachedSubDiscovery{sig: sig, tracks: tracks}
	return tracks
}

func (a *App) openSubtitleViewer(title string, tracks []additional.SubtitleTrackInfo) {
	if len(tracks) == 0 {
		a.toast = "未找到可查看的本地字幕文件"
		return
	}
	a.subViewer = subtitleViewerState{
		open:      true,
		title:     title,
		tracks:    append([]additional.SubtitleTrackInfo(nil), tracks...),
		activeIdx: 0,
		mode:      0,
	}
	a.loadActiveSubtitleTrack()
}

func (a *App) closeSubtitleViewer() {
	a.subViewer.open = false
}

func (a *App) loadActiveSubtitleTrack() {
	sv := &a.subViewer
	sv.cues = nil
	sv.rawText = ""
	sv.loadErr = ""
	sv.scroll = ui.ScrollState{}
	if sv.activeIdx < 0 || sv.activeIdx >= len(sv.tracks) {
		sv.loadErr = "未选择字幕轨道"
		return
	}
	path := sv.tracks[sv.activeIdx].File
	cues, raw, err := additional.ParseSubtitleFile(path)
	if err != nil {
		sv.loadErr = fmt.Sprintf("读取字幕文件失败：%v", err)
		return
	}
	sv.cues = cues
	sv.rawText = raw
}

// subtitleViewerPageView renders the dedicated full-canvas Subtitle Viewer page
// with a top Back button, track switcher, search/mode toolbar, and scrollable cue/raw view.
func (a *App) subtitleViewerPageView(c *ui.Context) {
	p := a.pal
	sv := &a.subViewer

	var curTrack additional.SubtitleTrackInfo
	if sv.activeIdx >= 0 && sv.activeIdx < len(sv.tracks) {
		curTrack = sv.tracks[sv.activeIdx]
	}

	// Filter cues according to search keyword
	kw := strings.ToLower(strings.TrimSpace(sv.search))
	filtered := sv.cues
	if kw != "" {
		filtered = make([]additional.SubtitleCue, 0, len(sv.cues))
		for _, cue := range sv.cues {
			if strings.Contains(strings.ToLower(cue.Content), kw) {
				filtered = append(filtered, cue)
			}
		}
	}

	ui.Box(c.Key("sub-viewer-page")).Fill().Children(func() {
		// Top window drag region matching hidden macOS titlebar height
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(topEdgeHeight).DragWindow()

		ui.Column(c).Fill().Padding(topEdgeHeight+4, pagePad, 24, pagePad).Gap(16).Children(func() {
			// Top navigation bar: Back button + quick file & copy actions
			ui.Row(c.Key("sub-topbar")).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
				if subtlePill(c.Key("sub-back"), p, iconChevronLeft, "返回").
					Height(32).PaddingX(13).Tooltip("返回列表 (⌘[)").Clicked() {
					a.closeSubtitleViewer()
				}
				ui.Spacer(c)
				if curTrack.File != "" {
					if subtlePill(c.Key("sub-open-ext"), p, iconExternal, "外部打开").Height(30).Clicked() {
						_ = mygo.Shell.OpenPath(curTrack.File)
					}
					if subtlePill(c.Key("sub-reveal"), p, iconFolder, "显示文件").Height(30).Clicked() {
						mygo.Shell.ShowItemInFolder(curTrack.File)
					}
				}
				if subtlePill(c.Key("sub-copy-raw"), p, iconCopy, "复制原文").Height(30).Disabled(sv.rawText == "").Clicked() {
					mygo.Clipboard.WriteText(sv.rawText)
					a.toast = "已复制字幕原文"
				}
				if actionPill(c.Key("sub-copy-plain"), iconCopy, "复制纯文本", p.accent, p.onAccent).
					Height(30).PaddingX(14).Disabled(len(sv.cues) == 0).Clicked() {
					mygo.Clipboard.WriteText(additional.FormatSubtitlePlainText(filtered))
					if kw != "" {
						a.toast = fmt.Sprintf("已复制匹配的 %d 条字幕纯文本", len(filtered))
					} else {
						a.toast = fmt.Sprintf("已复制全部 %d 条字幕纯文本", len(filtered))
					}
				}
			})

			// Title & subtitle file header
			ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Box(c).Size(40, 40).Radius(11).Background(p.accentSoft).Center().Shrink(0).Children(func() {
					ui.Icon(c, iconSubtitles).Size(20, 20).TextColor(p.accent)
				})
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
					title := sv.title
					if title == "" {
						title = "字幕查看"
					}
					ui.Text(c, title).FontSize(20).FontWeight(700).LetterSpacing(-0.4).TextColor(p.text).SingleLine()
					if curTrack.File != "" {
						ui.Text(c, filepath.Base(curTrack.File)).FontSize(12).TextColor(p.muted).SingleLine()
					}
				})
			})

			// Multi-track switcher pills
			if len(sv.tracks) > 1 {
				ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "字幕轨").FontSize(12).FontWeight(500).TextColor(p.faint).Margin(0, 4, 0, 0)
					for i, tr := range sv.tracks {
						lbl := tr.Title
						if lbl == "" {
							lbl = filepath.Base(tr.File)
						}
						if softChipBtn(c.Key(fmt.Sprintf("sub-tr-%d", i)), p, lbl, sv.activeIdx == i).Height(28).Clicked() {
							if sv.activeIdx != i {
								sv.activeIdx = i
								a.loadActiveSubtitleTrack()
							}
						}
					}
				})
			}

			// Toolbar: search + cue count + Timeline/Raw segmented switcher
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Grow(1).MinWidth(0).Children(func() {
					searchInput(c.Key("sub-search"), p, &sv.search, iconSearch, "搜索字幕关键词…", "搜索字幕", 32, nil)
				})
				if kw != "" {
					tagChip(c, fmt.Sprintf("匹配 %d / %d 条", len(filtered), len(sv.cues)), p.accentSoft, p.accent)
				} else if len(sv.cues) > 0 {
					tagChip(c, fmt.Sprintf("共 %d 条字幕", len(sv.cues)), p.hover, p.muted)
				}
				segmentedControl(c.Key("sub-mode"), p, &sv.mode, "时间轴", "原文")
			})

			// Scrollable subtitle body filling remaining page height
			ui.Column(c).Grow(1).MinHeight(0).Radius(14).Background(p.surface).Border(0.5, p.hairline).Children(func() {
				if sv.loadErr != "" {
					ui.Column(c).Fill().Center().Gap(10).Padding(24).Children(func() {
						ui.Icon(c, iconWarn).Size(28, 28).TextColor(p.amber)
						ui.Text(c, sv.loadErr).FontSize(13).TextColor(p.red).TextAlign(ui.Center)
					})
					return
				}

				if sv.mode == 0 {
					// Timeline structured cue list
					if len(filtered) == 0 {
						ui.Column(c).Fill().Center().Gap(8).Padding(24).Children(func() {
							ui.Icon(c, iconSubtitles).Size(28, 28).TextColor(p.faint)
							msg := "当前字幕文件暂无可解析条目"
							if kw != "" {
								msg = "未找到包含该关键词的字幕"
							}
							ui.Text(c, msg).FontSize(13).TextColor(p.muted)
						})
						return
					}
					ui.Scroll(c.Key("sub-cues-scroll")).Fill().TrackScroll(&sv.scroll).Padding(10).Gap(2).Children(func() {
						for i, cue := range filtered {
							cueItem := cue
							row := ui.ButtonBase(c.Key(fmt.Sprintf("cue-%d", i))).
								Padding(8, 12).Gap(14).Radius(8).AlignItems(ui.Start).Justify(ui.Start).
								FocusRing(false).Label(cueItem.Content)
							bg := ui.Transparent
							if row.Hovered() {
								bg = p.hover
							}
							row.Background(row.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 90 * time.Millisecond}))
							row.Children(func() {
								ts := additional.FormatCueTimestamp(cueItem.From)
								if ts != "" {
									ui.Box(c).Width(66).Padding(2, 6).Radius(6).Background(p.hover).Center().Shrink(0).Children(func() {
										ui.Text(c, ts).FontSize(11).FontWeight(600).FontFeatures("tnum").TextColor(p.accent).SingleLine()
									})
								} else {
									ui.Textf(c, "%d", i+1).FontSize(11).FontFeatures("tnum").
										TextColor(p.faint).Width(34).TextAlign(ui.End).Padding(2, 0, 0, 0).SingleLine()
								}
								ui.Text(c, cueItem.Content).FontSize(13.5).TextColor(p.text).LineHeight(1.5).
									Grow(1).Shrink(1).MinWidth(0)
							})
							if row.Clicked() {
								mygo.Clipboard.WriteText(cueItem.Content)
								a.toast = "已复制该条字幕"
							}
						}
					})
				} else {
					// Raw file text view
					ui.Scroll(c.Key("sub-raw-scroll")).Fill().TrackScroll(&sv.scroll).Padding(16, 18).Children(func() {
						raw := sv.rawText
						if kw != "" {
							var matched []string
							for _, ln := range strings.Split(raw, "\n") {
								if strings.Contains(strings.ToLower(ln), kw) {
									matched = append(matched, ln)
								}
							}
							raw = strings.Join(matched, "\n")
							if raw == "" {
								raw = "（未找到匹配行）"
							}
						}
						ui.Text(c, raw).FontSize(12.5).FontFeatures("tnum").TextColor(p.text).LineHeight(1.55)
					})
				}
			})
		})
	})
}
