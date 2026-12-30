package app

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"rsc.io/qr"

	"bili23-mygo/internal/bilibili"
)

func (a *App) openLoginDialog() {
	a.login = loginDialogState{
		open: true,
		tab:  0,
		gen:  a.login.gen + 1,
	}
	a.startQRLogin(a.login.gen)
}

func (a *App) startQRLogin(gen int) {
	a.login.qrKey = ""
	a.login.qrCode = nil
	a.login.qrBitmap = nil
	a.login.qrStatus = 0
	a.login.qrErr = ""
	a.login.finished = false

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		sess, err := a.client.GenerateQR(ctx)
		var code *qr.Code
		var bmp *ui.Bitmap
		if err == nil {
			// Level L gives 45x45 modules (larger cells, easier & faster phone scanning).
			code, err = qr.Encode(sess.URL, qr.L)
			if err == nil {
				bmp = makeQRBitmap(code)
			}
		}
		a.post(func() {
			if a.login.gen != gen || !a.login.open {
				return
			}
			if err != nil {
				a.login.qrErr = "获取二维码失败：" + err.Error()
				a.appendLog("ERROR", a.login.qrErr)
				return
			}
			a.login.qrKey = sess.QRCodeKey
			a.login.qrCode = code
			a.login.qrBitmap = bmp
			a.login.qrStatus = bilibili.QRStatusWaiting
			a.appendLog("INFO", "已生成登录二维码，等待扫码")
			a.pollQRLogin(gen, sess.QRCodeKey)
		})
	}()
}

func (a *App) pollQRLogin(gen int, key string) {
	if a.win == nil {
		return
	}
	go func() {
		consecErrs := 0
		lastStatus := bilibili.QRStatusWaiting
		for {
			time.Sleep(1000 * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			status, msg, err := a.client.PollQR(ctx, key)
			cancel()

			var prof *bilibili.UserProfile
			var profErr error
			if err == nil && status == bilibili.QRStatusSuccess {
				for attempt := 0; attempt < 2; attempt++ {
					pctx, pcancel := context.WithTimeout(context.Background(), 10*time.Second)
					prof, profErr = a.client.FetchUserProfile(pctx)
					pcancel()
					if profErr == nil && prof != nil {
						break
					}
					time.Sleep(300 * time.Millisecond)
				}
				if prof == nil {
					uid, _ := strconv.ParseInt(a.cfg.Snapshot().Auth.DedeUserID, 10, 64)
					prof = &bilibili.UserProfile{UID: uid, Nickname: "B站用户"}
				}
			}

			stop := make(chan bool, 1)
			a.post(func() {
				l := &a.login
				if l.gen != gen || !l.open {
					stop <- true
					return
				}
				if err != nil {
					consecErrs++
					a.appendLog("WARN", fmt.Sprintf("扫码状态轮询异常 (%d): %v", consecErrs, err))
					if consecErrs >= 3 || status == bilibili.QRStatusSuccess {
						l.qrErr = "轮询失败：" + err.Error()
						stop <- true
						return
					}
					stop <- false
					return
				}
				consecErrs = 0
				l.qrStatus = status
				if status != lastStatus {
					lastStatus = status
					a.appendLog("INFO", fmt.Sprintf("扫码登录状态变更: code=%d (%s)", status, msg))
				}
				switch status {
				case bilibili.QRStatusSuccess:
					l.finished = true
					a.profile = prof
					a.toast = "登录成功"
					if prof != nil {
						a.toast = "欢迎回来，" + prof.Nickname
						a.appendLog("INFO", fmt.Sprintf("扫码登录成功: %s (UID %d)", prof.Nickname, prof.UID))
					} else if profErr != nil {
						a.appendLog("WARN", fmt.Sprintf("扫码登录已保存凭证，获取用户信息失败: %v", profErr))
					} else {
						a.appendLog("WARN", "扫码登录已保存凭证，但 nav 接口未返回用户信息")
					}
					go func() {
						time.Sleep(900 * time.Millisecond)
						a.post(func() {
							if a.login.gen == gen {
								a.login.open = false
							}
						})
					}()
					stop <- true
				case bilibili.QRStatusExpired:
					stop <- true
				case bilibili.QRStatusWaiting, bilibili.QRStatusScanned:
					stop <- false
				default:
					if msg != "" {
						l.qrErr = msg
					} else {
						l.qrErr = fmt.Sprintf("扫码登录返回未知状态 (%d)", status)
					}
					stop <- true
				}
			})
			if <-stop {
				return
			}
		}
	}()
}

func (a *App) submitCookieLogin() {
	raw := a.login.cookieTxt
	a.login.verifying = true
	a.login.cookieErr = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		prof, err := a.client.LoginWithCookies(ctx, raw)
		a.post(func() {
			a.login.verifying = false
			if err != nil {
				a.login.cookieErr = err.Error()
				return
			}
			a.profile = prof
			a.login.open = false
			a.toast = "Cookie 登录成功，欢迎 " + prof.Nickname
			a.appendLog("INFO", fmt.Sprintf("Cookie 登录成功: %s (UID %d)", prof.Nickname, prof.UID))
		})
	}()
}

func (a *App) signOut() {
	a.login.gen++
	a.profile = nil
	a.lib.entries = nil
	a.lib.loadedTab = -1
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = a.client.Logout(ctx)
		a.post(func() {
			a.toast = "已退出 B 站账号"
			a.appendLog("INFO", "已退出当前账号")
		})
	}()
}

func (a *App) accountRowView(c *ui.Context) {
	p := a.pal
	b := ui.ButtonBase(c.Key("account-row")).Height(42).Grow(1).Shrink(1).MinWidth(0).PaddingX(8).Gap(10).Radius(10).
		AlignItems(ui.Center).Justify(ui.Start).FocusRing(false)
	bg := ui.Transparent
	if b.Hovered() || (a.accountOpen && a.profile != nil) {
		bg = p.hover
	}
	b.Background(b.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 110 * time.Millisecond}))

	if a.profile == nil {
		a.accountOpen = false
		b.Label("登录 B 站账号").Children(func() {
			ui.Box(c).Size(28, 28).Radius(14).Background(p.accentSoft).Center().Shrink(0).Children(func() {
				ui.Icon(c, iconUser).Size(14, 14).TextColor(p.accent)
			})
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1).Children(func() {
				ui.Text(c, "登录 B 站账号").FontSize(13).FontWeight(600).TextColor(p.text).SingleLine()
				ui.Text(c, "解锁高清画质与收藏").FontSize(10.5).TextColor(p.muted).SingleLine()
			})
		})
		if b.Clicked() {
			a.openLoginDialog()
		}
		return
	}

	prof := a.profile
	b.Label(prof.Nickname).Children(func() {
		a.thumbBox(c, prof.AvatarURL, 28, 28, 14)
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, prof.Nickname).FontSize(13).FontWeight(600).TextColor(p.text).SingleLine()
			sub := fmt.Sprintf("LV%d", prof.Level)
			if prof.VIPLabel != "" {
				sub += " · " + prof.VIPLabel
			}
			ui.Text(c, sub).FontSize(10.5).FontWeight(500).TextColor(p.accent).SingleLine()
		})
		ui.Icon(c, iconUpDown).Size(13, 13).TextColor(p.faint)
	})
	if b.Clicked() {
		a.accountOpen = !a.accountOpen
	}

	ui.PopoverBase(c.Key("account-pop"), b, &a.accountOpen, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorTopStart, ui.AnchorBottomStart).Margin(0, 0, 6, 0).Padding(5).Gap(1).
			Width(204).Radius(12).Background(p.popoverBg).Border(0.5, p.popoverEdge).
			Shadow(0, 8, 24, -4, ui.RGBA(0, 0, 0, 0.22))

		item := func(icon *ui.SVG, label, shortcut string, danger bool) bool {
			ib := ui.ButtonBase(c.Key("am-"+label)).Height(30).PaddingX(8).Gap(9).Radius(7).
				AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(label)
			if ib.Hovered() {
				ib.Background(p.press)
			}
			iconFg, textFg := p.muted, p.text
			if danger {
				iconFg, textFg = p.red, p.red
			}
			ib.Children(func() {
				ui.Icon(c, icon).Size(14.5, 14.5).TextColor(iconFg)
				ui.Text(c, label).FontSize(13).TextColor(textFg).Grow(1).SingleLine()
				if shortcut != "" {
					ui.Text(c, shortcut).FontSize(11.5).TextColor(p.faint).SingleLine()
				}
			})
			return ib.Clicked()
		}

		if item(iconStar, "我的收藏与追番", "", false) {
			a.accountOpen = false
			a.openLibrary()
		}
		if item(iconUser, "我的空间", "", false) {
			a.accountOpen = false
			a.openParseURL(fmt.Sprintf("https://space.bilibili.com/%d", prof.UID))
		}
		shortcut := "Ctrl+,"
		if runtime.GOOS == "darwin" {
			shortcut = "⌘,"
		}
		if item(iconSettings, "偏好设置…", shortcut, false) {
			a.accountOpen = false
			a.closeSubtitleViewer()
			a.page = pageSettings
		}
		ui.Box(c).Height(0.5).Margin(4, 8).Background(p.popoverEdge)
		if item(iconSignOut, "退出登录", "", true) {
			a.accountOpen = false
			a.signOut()
		}
	})
}

func (a *App) loginDialogView(c *ui.Context) {
	p := a.pal
	l := &a.login
	ui.DialogBase(c.Key("login-dlg"), &l.open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.36))
		panel.Width(388).Padding(24).Radius(18).Gap(14).AlignItems(ui.Center).
			Background(p.bg).Border(0.5, p.popoverEdge).
			Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.40))

		ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "登录 B 站账号").FontSize(17).FontWeight(700).LetterSpacing(-0.3).TextColor(p.text)
				ui.Text(c, "支持 4K / 8K / Hi-Res 与个人收藏同步").FontSize(11.5).TextColor(p.muted)
			})
			if iconBtn(c.Key("login-close"), iconClose, 14, p.muted, "关闭").Clicked() {
				l.open = false
			}
		})

		prevTab := l.tab
		segmentedControl(c.Key("login-tabs"), p, &l.tab, "扫码登录", "Cookie 登录")
		if l.tab == 0 && prevTab != 0 && !l.finished {
			l.gen++
			a.startQRLogin(l.gen)
		}

		if l.tab == 0 {
			statusMsg := "请使用哔哩哔哩手机 App 扫一扫登录"
			statusColor := p.muted
			switch {
			case l.finished:
				statusMsg = "登录成功，正在跳转…"
				statusColor = p.green
			case l.qrErr != "":
				statusMsg = l.qrErr
				statusColor = p.red
			case l.qrBitmap == nil && l.qrCode == nil:
				statusMsg = "正在获取二维码…"
				statusColor = p.muted
			case l.qrStatus == bilibili.QRStatusScanned:
				statusMsg = "已扫描二维码，请在手机上点击确认"
				statusColor = p.green
			case l.qrStatus == bilibili.QRStatusExpired:
				statusMsg = "二维码已过期，请点击刷新"
				statusColor = p.amber
			}
			ui.Text(c, statusMsg).FontSize(12.5).FontWeight(500).TextColor(statusColor).TextAlign(ui.Center).Selectable()

			ui.Box(c).Size(224, 224).Radius(16).Background(ui.Hex("#FFFFFF")).
				Border(0.5, ui.RGBA(0, 0, 0, 0.08)).
				Shadow(0, 10, 28, -8, p.cardShade).Center().Children(func() {
				if l.qrBitmap != nil {
					opacity := float32(1)
					if l.qrStatus == bilibili.QRStatusExpired || l.qrStatus == bilibili.QRStatusScanned || l.finished || l.qrErr != "" {
						opacity = 0.14
					}
					ui.Image(c, l.qrBitmap).Absolute().Top(8).Left(8).Right(8).Bottom(8).Fit(ui.Contain).Opacity(opacity)
				} else if l.qrErr == "" {
					ui.Spinner(c).Size(24, 24)
				}
				switch {
				case l.qrStatus == bilibili.QRStatusExpired || l.qrErr != "":
					if actionPill(c.Key("qr-refresh"), iconRefresh, "刷新二维码", p.accent, p.onAccent).Clicked() {
						l.gen++
						a.startQRLogin(l.gen)
					}
				case l.finished:
					ui.Column(c).Center().Gap(6).Children(func() {
						ui.Icon(c, iconCheckCircle).Size(44, 44).TextColor(p.green)
						ui.Text(c, "登录成功").FontSize(13.5).FontWeight(700).TextColor(ui.Hex("#1D1D1F"))
					})
				case l.qrStatus == bilibili.QRStatusScanned:
					ui.Column(c).Center().Gap(6).Children(func() {
						ui.Icon(c, iconCheckCircle).Size(40, 40).TextColor(p.green)
						ui.Text(c, "扫描成功").FontSize(13.5).FontWeight(700).TextColor(ui.Hex("#1D1D1F"))
						ui.Text(c, "请在手机上点击确认").FontSize(11.5).TextColor(ui.Hex("#666668"))
					})
				}
			})

			if l.qrCode != nil && !l.finished && l.qrStatus != bilibili.QRStatusExpired && l.qrErr == "" {
				if subtlePill(c.Key("qr-manual-refresh"), p, iconRefresh, "刷新二维码").Height(30).Clicked() {
					l.gen++
					a.startQRLogin(l.gen)
				}
			}
		} else {
			ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
				ui.Text(c, "粘贴浏览器中复制的 B 站 Cookie 字符串或 JSON（需包含 SESSDATA）：").
					FontSize(12).TextColor(p.muted).LineHeight(1.45)
				ui.TextArea(c.Key("cookie-ta"), &l.cookieTxt).Height(124).
					Placeholder("SESSDATA=...; bili_jct=...; DedeUserID=...")
				if l.cookieErr != "" {
					ui.Text(c, l.cookieErr).FontSize(12).TextColor(p.red).Selectable()
				}
				ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
					if actionPill(c.Key("cookie-submit"), iconCheck, "验证并登录", p.accent, p.onAccent).
						Disabled(l.verifying || l.cookieTxt == "").Clicked() {
						a.submitCookieLogin()
					}
				})
			})
		}
	})
}

// --- My Library (Favorites / Subscriptions / Followed Bangumi) ---

func (a *App) openLibrary() {
	a.closeSubtitleViewer()
	a.page = pageLibrary
	a.loadLibraryTab(false)
}

func (a *App) loadLibraryTab(force bool) {
	if a.profile == nil {
		return
	}
	if !force && a.lib.loadedTab == a.lib.tab && a.lib.loadedUID == a.profile.UID && !a.lib.loading {
		return
	}
	tab := a.lib.tab
	uid := a.profile.UID
	a.lib.loading = true
	a.lib.err = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var entries []bilibili.FavoriteEntry
		var err error
		switch tab {
		case 0:
			entries, err = a.client.FetchUserFavorites(ctx, uid)
		case 1:
			entries, err = a.client.FetchUserSubscriptions(ctx, uid)
		case 2:
			entries, _, err = a.client.FetchUserFollows(ctx, uid, 1, 1)
		case 3:
			entries, _, err = a.client.FetchUserFollows(ctx, uid, 2, 1)
		}
		a.post(func() {
			if a.lib.tab != tab {
				return
			}
			a.lib.loading = false
			if err != nil {
				a.lib.err = err.Error()
				return
			}
			a.lib.entries = entries
			a.lib.loadedTab = tab
			a.lib.loadedUID = uid
		})
	}()
}

func (a *App) libraryPageView(c *ui.Context) {
	p := a.pal
	winW, _ := c.Size()
	innerW := winW - sidebarWidth - 2*pagePad

	ui.Box(c).Fill().Children(func() {
		ui.Scroll(c.Key("lib-scroll")).Fill().TrackScroll(&a.libScroll).
			Padding(topEdgeHeight+8, pagePad, 40, pagePad).ScrollbarInsets(topEdgeHeight, 0, 0, 0).Gap(22).Children(func() {
			// Editorial heading + refresh
			ui.Row(c).AlignItems(ui.End).Gap(12).Children(func() {
				sub := "MY LIBRARY"
				if a.profile != nil {
					sub = fmt.Sprintf("MY LIBRARY · %s", a.profile.Nickname)
				}
				pageHeading(c, p, "我的收藏与追番", sub)
				ui.Spacer(c)
				if a.profile != nil {
					if subtlePill(c.Key("lib-refresh"), p, iconRefresh, "刷新").Height(30).Disabled(a.lib.loading).Clicked() {
						a.loadLibraryTab(true)
					}
				}
			})

			// Sliding segmented control
			prev := a.lib.tab
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				segmentedControl(c.Key("lib-tabs"), p, &a.lib.tab, "创建的收藏夹", "订阅与收藏合集", "我的追番", "我的追剧")
			})
			if a.lib.tab != prev {
				a.loadLibraryTab(false)
			}

			if a.profile == nil {
				ui.Column(c).Padding(72, 20).Center().Gap(12).Children(func() {
					ui.Box(c).Size(72, 72).Radius(20).Background(p.hover).Center().Margin(0, 0, 4, 0).Children(func() {
						ui.Icon(c, iconStar).Size(30, 30).TextColor(p.muted)
					})
					ui.Text(c, "登录解锁个人资料库").FontSize(20).FontWeight(700).LetterSpacing(-0.3).TextColor(p.text)
					ui.Text(c, "登录后即可浏览你的收藏夹、订阅合集、追番与追剧，点击封面即可一键解析下载").
						FontSize(13.5).TextColor(p.muted).MaxWidth(420).TextAlign(ui.Center).LineHeight(1.5)
					if actionPill(c.Key("lib-login"), iconUser, "立即登录", p.accent, p.onAccent).
						Height(36).PaddingX(20).Margin(8, 0, 0, 0).
						Shadow(0, 6, 18, -4, p.accent.Alpha(0.45)).Clicked() {
						a.openLoginDialog()
					}
				})
				return
			}

			if a.lib.loading {
				ui.Column(c).Padding(80, 20).Center().Gap(10).Children(func() {
					ui.Spinner(c).Size(24, 24)
					ui.Text(c, "正在加载列表…").FontSize(13).TextColor(p.muted)
				})
				return
			}
			if a.lib.err != "" {
				ui.Column(c).Padding(80, 20).Center().Gap(12).Children(func() {
					ui.Text(c, a.lib.err).FontSize(13.5).TextColor(p.red).Selectable()
					if subtlePill(c.Key("lib-retry"), p, iconRefresh, "重试").Clicked() {
						a.loadLibraryTab(true)
					}
				})
				return
			}
			if len(a.lib.entries) == 0 {
				ui.Column(c).Padding(80, 20).Center().Gap(8).Children(func() {
					ui.Icon(c, iconStar).Size(32, 32).TextColor(p.faint)
					ui.Text(c, "当前分类暂无条目").FontSize(14).TextColor(p.muted)
				})
				return
			}

			// MyGo Music-style responsive Cover Card Grid
			portrait := a.lib.tab >= 2 // FollowBangumi / FollowCinema use poster covers
			minCardW := float32(196)
			aspect := float32(16.0 / 10.0)
			if portrait {
				minCardW = 152
				aspect = 3.0 / 4.0
			}
			cols := max(2, int((innerW+20)/(minCardW+20)))
			ui.Grid(c.Key("lib-grid")).Columns(cols).GapX(20).GapY(26).Children(func() {
				for i, entry := range a.lib.entries {
					a.libraryCoverCard(c, entry, i, aspect)
				}
			})
		})

		scrollTopEdge(c, p, a.libScroll.Y)
	})
}

// libraryCoverCard renders a MyGo Music-inspired cover card: rounded artwork
// with ambient shadow that lifts smoothly on hover and reveals a floating
// circular accent parse button in the bottom-right corner.
func (a *App) libraryCoverCard(c *ui.Context, e bilibili.FavoriteEntry, idx int, aspect float32) {
	p := a.pal
	card := ui.ButtonBase(c.Key(fmt.Sprintf("lib-%d", idx))).
		WidthPercent(100).AlignItems(ui.Stretch).Justify(ui.Start).FocusRing(false).Label(e.Title)
	hovered := card.Hovered()

	card.Children(func() {
		ui.Column(c).WidthPercent(100).Gap(9).AlignItems(ui.Stretch).Children(func() {
			art := ui.Box(c).WidthPercent(100).AspectRatio(aspect).Radius(11).Background(p.surface)
			if hovered {
				art.AnimatePose(ui.Pose{Y: -3}, ui.Snappy).
					Shadow(0, 14, 30, -8, p.cardShade)
			} else {
				art.AnimatePose(ui.Pose{Y: 0}, ui.Snappy).
					Shadow(0, 3, 10, -2, p.cardShade)
			}
			art.Children(func() {
				if e.Cover != "" {
					bmp := a.art.get(e.Cover, 420)
					if bmp != nil {
						ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Radius(11)
					} else {
						ui.Box(c).Absolute().Fill().Center().Children(func() {
							ui.Icon(c, iconFilm).Size(28, 28).TextColor(p.faint)
						})
					}
				} else {
					ui.Box(c).Absolute().Fill().Radius(11).Center().Border(0.5, p.hairline).
						LinearGradient(ui.LinearGradient{Angle: 140, Oklab: true, From: p.surface, To: p.surfaceAlt}).
						Children(func() {
							ui.Box(c).Size(44, 44).Radius(12).Background(p.accentSoft).Center().Children(func() {
								ui.Icon(c, iconStar).Size(20, 20).TextColor(p.accent)
							})
						})
				}

				// Hover-revealed circular accent action button (mirrors MyGo Music coverPlayButton)
				badgeOp := float32(0)
				badgePose := ui.Pose{Scale: 0.8, Y: 5}
				if hovered {
					badgeOp = 1
					badgePose = ui.Pose{Scale: 1, Y: 0}
				}
				fab := ui.Box(c).Absolute().Bottom(10).Right(10).Size(36, 36).Radius(999).Center().
					Background(p.accent).TextColor(p.onAccent).
					Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.30)).PassThrough()
				fab.Opacity(fab.AnimateTo("op", badgeOp, ui.Snappy)).AnimatePose(badgePose, ui.Snappy).
					Children(func() {
						ui.Icon(c, iconDownload).Size(15, 15)
					})
			})

			ui.Column(c).Gap(3).PaddingX(2).Children(func() {
				ui.Text(c, e.Title).FontSize(13.5).FontWeight(600).TextColor(p.text).MaxLines(2).LineHeight(1.32)
				if e.Meta != "" {
					ui.Text(c, e.Meta).FontSize(11.5).TextColor(p.muted).SingleLine()
				}
				if e.Progress != "" {
					ui.Text(c, e.Progress).FontSize(11.5).FontWeight(500).TextColor(p.accent).SingleLine()
				}
			})
		})
	})

	if card.Clicked() {
		a.openParseURL(e.URL)
	}
}
