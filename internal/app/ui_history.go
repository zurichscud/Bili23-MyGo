package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bili23-mygo/internal/store"
)

func (a *App) historyPageView(c *ui.Context) {
	p := a.pal

	ui.Box(c).Fill().Children(func() {
		scrollState := &a.histScroll
		if a.histTab == 1 {
			scrollState = &a.logScroll
		}

		ui.Scroll(c.Key("hist-page-scroll")).Fill().TrackScroll(scrollState).
			Padding(topEdgeHeight+8, pagePad, 40, pagePad).ScrollbarInsets(topEdgeHeight, 0, 0, 0).Gap(20).Children(func() {
			// Editorial heading + tab actions
			ui.Row(c).AlignItems(ui.End).Gap(12).Children(func() {
				sub := "HISTORY & LOGS"
				if a.histTab == 0 {
					sub = fmt.Sprintf("PARSE HISTORY · 共 %d 条记录", len(a.store.ListParseHistory()))
				} else {
					a.logsMu.Lock()
					nLogs := len(a.logs)
					a.logsMu.Unlock()
					sub = fmt.Sprintf("RUNTIME LOGS · 共 %d 条日志", nLogs)
				}
				pageHeading(c, p, "历史与日志", sub)
				ui.Spacer(c)
				if a.histTab == 0 {
					if subtlePill(c.Key("hist-clear"), p, iconTrash, "清空解析记录").Height(32).Clicked() {
						a.store.ClearParseHistory()
						a.toast = "已清空解析记录"
					}
				} else {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						if subtlePill(c.Key("log-copy"), p, iconCopy, "复制日志").Height(32).Clicked() {
							a.copyAllLogs()
						}
						if subtlePill(c.Key("log-clear"), p, iconTrash, "清空日志").Height(32).Clicked() {
							a.logsMu.Lock()
							a.logs = nil
							a.logsMu.Unlock()
						}
					})
				}
			})

			// Sliding segmented tab switcher
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				segmentedControl(c.Key("hist-tabs"), p, &a.histTab, "解析记录", "运行日志")
			})

			if a.histTab == 0 {
				a.parseHistoryListView(c)
			} else {
				a.logsListView(c)
			}
		})

		scrollTopEdge(c, p, scrollState.Y)
	})
}

func (a *App) parseHistoryListView(c *ui.Context) {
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
	if a.histCategory != "" && !seenCat[a.histCategory] {
		a.histCategory = ""
	}

	kw := strings.ToLower(strings.TrimSpace(a.histSearch))
	ui.Column(c).Gap(14).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Box(c).Width(240).Children(func() {
				searchInput(c.Key("hist-search"), p, &a.histSearch, iconSearch, "按标题或链接搜索…", "搜索解析记录", 30, nil)
			})
			for _, cat := range cats {
				active := (cat == "全部" && a.histCategory == "") || a.histCategory == cat
				if softChipBtn(c.Key("hcat-"+cat), p, cat, active).Clicked() {
					if cat == "全部" {
						a.histCategory = ""
					} else {
						a.histCategory = cat
					}
				}
			}
		})

		ui.Column(c).Margin(0, -10).Gap(2).Children(func() {
			shown := 0
			for _, entry := range all {
				if a.histCategory != "" && entry.Category != a.histCategory {
					continue
				}
				if kw != "" && !strings.Contains(strings.ToLower(entry.Title), kw) && !strings.Contains(strings.ToLower(entry.URL), kw) {
					continue
				}
				shown++
				a.parseHistoryRowView(c, "h-", entry)
			}
			if shown == 0 {
				ui.Column(c).Padding(72, 20).Center().Gap(10).Children(func() {
					ui.Box(c).Size(64, 64).Radius(18).Background(p.hover).Center().Children(func() {
						ui.Icon(c, iconHistory).Size(26, 26).TextColor(p.muted)
					})
					ui.Text(c, "暂无匹配的解析记录").FontSize(15).FontWeight(600).TextColor(p.muted)
				})
			}
		})
	})
}

func (a *App) parseHistoryRowView(c *ui.Context, keyPrefix string, e store.ParseHistoryEntry) {
	p := a.pal
	row := ui.Row(c.Key(keyPrefix+e.ID)).Padding(8, 12).Gap(10).Radius(10).AlignItems(ui.Center)
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.hover
	}
	row.Background(row.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 100 * time.Millisecond}))

	row.Children(func() {
		openBtn := ui.ButtonBase(c.Key("open")).Grow(1).Shrink(1).MinWidth(0).Gap(12).
			AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(e.Title).Disabled(a.parsing)
		openBtn.Children(func() {
			if e.Category != "" {
				ui.Box(c).Width(68).Shrink(0).AlignItems(ui.Start).Children(func() {
					tagChip(c, e.Category, p.accentSoft, p.accent)
				})
			}
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, e.Title).FontSize(13.5).FontWeight(500).TextColor(p.text).SingleLine()
				ui.Text(c, e.URL).FontSize(11.5).TextColor(p.faint).SingleLine()
			})
		})
		if openBtn.Clicked() {
			a.openParseURL(e.URL)
		}

		ui.Text(c, formatDateTime(e.CreatedAt)).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
		if actionPill(c.Key("reparse"), iconSearch, "重新解析", p.accentSoft, p.accent).Height(28).PaddingX(12).Disabled(a.parsing).Clicked() {
			a.openParseURL(e.URL)
		}
		if iconBtn(c.Key("del"), iconTrash, 14, p.red, "删除").Clicked() {
			a.store.DeleteParseHistory(e.ID)
		}
	})
}

func (a *App) logsListView(c *ui.Context) {
	p := a.pal
	a.logsMu.Lock()
	logs := append([]logEntry(nil), a.logs...)
	a.logsMu.Unlock()

	levels := []string{"", "INFO", "WARN", "ERROR"}
	lvIdx := 0
	for i, lv := range levels {
		if lv == a.logLevel {
			lvIdx = i
		}
	}

	ui.Column(c).Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			if segmentedControl(c.Key("log-lv-seg"), p, &lvIdx, "全部", "INFO", "WARN", "ERROR").Changed() {
				a.logLevel = levels[lvIdx]
			}
		})

		ui.Column(c).Radius(12).Background(p.surface).Border(0.5, p.hairline).Dividers(0.5, p.hairline).Selectable().Children(func() {
			shown := 0
			for i := len(logs) - 1; i >= 0; i-- {
				l := logs[i]
				if a.logLevel != "" && l.Level != a.logLevel {
					continue
				}
				shown++
				bg, fg := p.hover, p.muted
				switch l.Level {
				case "WARN":
					bg, fg = p.amberSoft, p.amber
				case "ERROR":
					bg, fg = p.redSoft, p.red
				case "INFO":
					bg, fg = p.blueSoft, p.blue
				}
				ui.Row(c.Key(fmt.Sprintf("lg-%d", i))).Padding(8, 14).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, l.Time).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).SingleLine()
					tagChip(c, l.Level, bg, fg)
					ui.Text(c, l.Msg).FontSize(12.5).TextColor(p.text).Grow(1).Shrink(1).MinWidth(0)
				})
			}
			if shown == 0 {
				ui.Column(c).Padding(48, 20).Center().Children(func() {
					ui.Text(c, "暂无符合级别的运行日志").FontSize(13).TextColor(p.muted)
				})
			}
		})
	})
}

func (a *App) copyAllLogs() {
	a.logsMu.Lock()
	var sb strings.Builder
	for _, l := range a.logs {
		fmt.Fprintf(&sb, "[%s] [%s] %s\n", l.Time, l.Level, l.Msg)
	}
	a.logsMu.Unlock()
	mygo.Clipboard.WriteText(sb.String())
	a.toast = "已复制运行日志到剪贴板"
}
