package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"bili23-mygo/internal/download"
)

const sidebarWidth = 232

func (a *App) view(c *ui.Context) {
	t := *c.Theme()
	a.pal = paletteFor(&t)
	p := a.pal
	applyAppTheme(&t, p)
	c.SetTheme(&t)

	if c.Vibrancy() {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(p.bg)
	}

	a.registerShortcuts(c)

	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		// Left sidebar (macOS source-list vibrancy surface)
		side := ui.Column(c.Key("sidebar")).Width(sidebarWidth).Shrink(0)
		if !c.Vibrancy() {
			side.Background(p.sidebar)
		}
		side.Children(func() { a.sidebarView(c) })

		// Crisp 1px divider between sidebar and pure content canvas
		ui.Box(c).Width(1).Shrink(0).Background(p.hairline)

		// Right main pane (edge-to-edge pure canvas with floating glass scroll edges)
		ui.Column(c.Key("main-pane")).Grow(1).Shrink(1).MinWidth(0).Background(p.bg).Children(func() {
			a.clipboardBanner(c)
			ui.Box(c.Key("page-host")).Grow(1).MinHeight(0).MinWidth(0).Children(func() {
				if a.subViewer.open {
					a.subtitleViewerPageView(c)
					return
				}
				switch a.page {
				case pageParse:
					a.parsePageView(c)
				case pageDownloading:
					a.downloadingPageView(c)
				case pageCompleted:
					a.completedPageView(c)
				case pageLibrary:
					a.libraryPageView(c)
				case pageHistory:
					a.historyPageView(c)
				case pageSettings:
					a.settingsPageView(c)
				}
			})
		})
	})

	a.loginDialogView(c)
	a.batchDialogView(c)
	a.duplicateDialogView(c)
	a.episodePreviewDialogView(c)

	if a.toast != "" {
		c.Toast(a.toast)
		a.toast = ""
	}
}

func (a *App) registerShortcuts(c *ui.Context) {
	c.OnShortcut(ui.Cmd, ui.Key1, func() { a.closeSubtitleViewer(); a.page = pageParse })
	c.OnShortcut(ui.Cmd, ui.Key2, func() { a.closeSubtitleViewer(); a.page = pageDownloading })
	c.OnShortcut(ui.Cmd, ui.Key3, func() { a.closeSubtitleViewer(); a.page = pageCompleted })
	c.OnShortcut(ui.Cmd, ui.Key4, func() { a.closeSubtitleViewer(); a.openLibrary() })
	c.OnShortcut(ui.Cmd, ui.Key5, func() { a.closeSubtitleViewer(); a.page = pageHistory })
	c.OnShortcut(ui.Cmd, ui.KeyComma, func() { a.closeSubtitleViewer(); a.page = pageSettings })
	c.OnShortcut(ui.Cmd, ui.KeyL, func() {
		a.closeSubtitleViewer()
		a.page = pageParse
		a.closeParsePreview()
		a.parseHomeScroll.ScrollTo(0, 0, ui.Smooth)
		a.urlBox.Focus(c)
	})
	c.OnShortcut(ui.Cmd, ui.KeyBracketLeft, func() {
		if a.subViewer.open {
			a.closeSubtitleViewer()
			return
		}
		if a.page == pageParse && a.parseResult != nil {
			a.navigateParseBack()
		}
	})
	c.OnShortcut(0, ui.KeyBack, func() {
		if a.subViewer.open {
			a.closeSubtitleViewer()
			return
		}
		if a.page == pageParse && a.parseResult != nil {
			a.navigateParseBack()
		}
	})
}

func (a *App) sidebarView(c *ui.Context) {
	p := a.pal
	topPad := float32(16)
	if c.TitleBar().Left > 0 {
		topPad = max(c.TitleBar().Height, 42) + 6
	}

	activeTasks, _ := a.dm.Snapshots()
	downloadingCount := countDownloadingTasks(activeTasks)

	ui.Column(c).Fill().Padding(topPad, 14, 14, 14).Gap(2).DragWindow().Children(func() {
		// Minimal native brand header
		ui.Row(c).Padding(2, 8, 14, 8).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(28, 28).Radius(8).Center().
				LinearGradient(ui.LinearGradient{
					Angle: 135, Oklab: true,
					From: p.accent, To: p.accentEnd,
				}).
				Shadow(0, 3, 10, -2, p.accent.Alpha(0.45)).
				Children(func() {
					ui.Icon(c, iconTV).Size(15, 15).TextColor(p.onAccent)
				})
			ui.Column(c).Gap(1).Children(func() {
				ui.Text(c, "Bili23 MyGo").FontSize(14).FontWeight(700).LetterSpacing(-0.2).TextColor(p.text).SingleLine()
				ui.Text(c, "Bilibili Native").FontSize(10.5).FontWeight(500).TextColor(p.faint).SingleLine()
			})
		})

		// Primary source-list navigation
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			a.sidebarSectionLabel(c, "下载中心")
			a.navRow(c, iconLink, "解析下载", pageParse, 0, false)
			a.navRow(c, iconDownload, "下载管理", pageDownloading, downloadingCount, true)
			a.navRow(c, iconCheckCircle, "已完成", pageCompleted, 0, false)

			a.sidebarSectionLabel(c, "资料库")
			a.navRow(c, iconStar, "我的收藏与追番", pageLibrary, 0, false)
			a.navRow(c, iconHistory, "历史与日志", pageHistory, 0, false)

			ui.Spacer(c)

			a.navRow(c, iconSettings, "设置", pageSettings, 0, false)
		})

		// Account row with quick appearance toggle
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			a.accountRowView(c)
			a.themeToggleView(c)
		})
	})
}

// themeToggleView renders a compact appearance toggle beside the account row.
// Clicking cycles system -> light -> dark -> system.
func (a *App) themeToggleView(c *ui.Context) {
	p := a.pal
	appearance := a.cfg.Snapshot().Appearance
	icon := iconMonitor
	label := "外观：跟随系统"
	switch appearance {
	case "light":
		icon = iconSun
		label = "外观：浅色"
	case "dark":
		icon = iconMoon
		label = "外观：深色"
	}
	b := ui.ButtonBase(c.Key("theme-toggle")).Size(34, 34).Center().Radius(999).
		Label("切换外观").Tooltip(label + " · 点击切换").FocusRing(false)
	bg := ui.Transparent
	if b.Hovered() {
		bg = p.hover
	}
	b.Background(b.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 110 * time.Millisecond}))
	b.Children(func() {
		ui.Icon(c, icon).Size(16, 16).TextColor(p.muted)
	})
	if b.Clicked() {
		next := "light"
		switch appearance {
		case "light":
			next = "dark"
		case "dark":
			next = "system"
		}
		a.setAppearance(next)
	}
}

func countDownloadingTasks(tasks []download.Task) int {
	n := 0
	for _, t := range tasks {
		if t.Status.IsActiveDownload() || t.Status.IsActiveMerge() ||
			t.Status == download.StatusQueued || t.Status == download.StatusFFmpegQueued {
			n++
		}
	}
	return n
}

func (a *App) sidebarSectionLabel(c *ui.Context, title string) {
	ui.Text(c, title).FontSize(11).FontWeight(600).LetterSpacing(0.3).
		TextColor(a.pal.faint).Padding(10, 10, 4, 10).SingleLine()
}

func (a *App) navRow(c *ui.Context, icon *ui.SVG, label string, target pageKind, count int, highlightCount bool) {
	p := a.pal
	selected := a.page == target
	b := ui.ButtonBase(c.Key("nav-"+label)).Height(34).PaddingX(10).Gap(10).Radius(8).
		AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(label)
	if selected {
		b.Background(p.press)
	} else {
		bg := ui.Transparent
		if b.Hovered() {
			bg = p.hover
		}
		b.Background(b.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 110 * time.Millisecond}))
	}

	iconColor := p.muted
	weight := 500
	if selected {
		iconColor = p.accent
		weight = 600
	}
	b.Children(func() {
		ui.Icon(c, icon).Size(16.5, 16.5).TextColor(iconColor)
		ui.Text(c, label).FontSize(13.5).FontWeight(weight).TextColor(p.text).Grow(1).SingleLine()
		if count > 0 {
			if highlightCount {
				ui.Box(c).Padding(1.5, 6.5).Radius(999).Background(p.accent).Children(func() {
					ui.Text(c, fmt.Sprintf("%d", count)).FontSize(10.5).FontWeight(700).FontFeatures("tnum").TextColor(p.onAccent)
				})
			} else {
				ui.Text(c, fmt.Sprintf("%d", count)).FontSize(11.5).FontWeight(500).FontFeatures("tnum").TextColor(p.faint)
			}
		}
	})
	if b.Clicked() {
		wasSubViewer := a.subViewer.open
		a.closeSubtitleViewer()
		if target == pageLibrary {
			a.openLibrary()
		} else if target == pageParse && a.page == pageParse && a.parseResult != nil && !wasSubViewer {
			a.closeParsePreview()
		} else {
			a.page = target
		}
	}
}

func (a *App) clipboardBanner(c *ui.Context) {
	if a.clipBannerURL == "" {
		return
	}
	p := a.pal
	ui.Row(c.Key("clip-banner")).Padding(8, 20).Gap(10).AlignItems(ui.Center).
		Background(p.blueSoft).BorderWidth(0, 0, 1, 0).BorderColor(p.hairline).Children(func() {
		ui.Icon(c, iconClipboard).Size(15, 15).TextColor(p.blue)
		ui.Text(c, "检测到剪贴板链接").FontSize(12.5).FontWeight(600).TextColor(p.text).SingleLine()
		ui.Text(c, a.clipBannerURL).FontSize(12.5).TextColor(p.muted).SingleLine().Grow(1).Shrink(1).MinWidth(0)
		if actionPill(c.Key("clip-parse"), iconSearch, "立即解析", p.blue, p.onAccent).Height(26).PaddingX(12).Clicked() {
			u := a.clipBannerURL
			a.clipBannerURL = ""
			a.openDirectParseURL(u)
		}
		if iconBtn(c.Key("clip-close"), iconClose, 13, p.muted, "忽略").Clicked() {
			a.clipBannerURL = ""
		}
	})
}
