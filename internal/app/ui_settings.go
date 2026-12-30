package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
	"bili23-mygo/internal/naming"
)

func (a *App) settingsPageView(c *ui.Context) {
	p := a.pal

	ui.Box(c).Fill().Children(func() {
		ui.Scroll(c.Key("set-scroll")).Fill().TrackScroll(&a.settingsScroll).
			Padding(topEdgeHeight+8, pagePad, 48, pagePad).ScrollbarInsets(topEdgeHeight, 0, 0, 0).Gap(22).Children(func() {
			// Editorial heading
			pageHeading(c, p, "设置", "PREFERENCES · BILI23 MYGO")

			// MyGo Music-style icon pill tab bar
			tabs := []struct {
				icon  *ui.SVG
				label string
			}{
				{iconDownload, "下载与并发"},
				{iconSliders, "音视频与附加"},
				{iconTag, "命名规则"},
				{iconGlobe, "网络与 FFmpeg"},
				{iconSparkles, "外观与行为"},
			}
			ui.Row(c.Key("set-tabs")).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
				for i, tb := range tabs {
					active := a.settingsTab == i
					b := ui.ButtonBase(c.Key("stab-"+tb.label)).Height(32).PaddingX(13).Gap(7).Radius(999).
						AlignItems(ui.Center).FocusRing(false).Label(tb.label)
					bg := ui.Transparent
					iconFg := p.muted
					txtFg := p.muted
					weight := 500
					if active {
						bg = p.press
						iconFg = p.accent
						txtFg = p.text
						weight = 600
					} else if b.Hovered() {
						bg = p.hover
						txtFg = p.text
					}
					if active {
						b.Background(p.press)
					} else {
						b.Background(b.AnimateColor(animKey("bg", p.dark), bg, ui.Animation{Duration: 110 * time.Millisecond}))
					}
					b.Children(func() {
						ui.Icon(c, tb.icon).Size(14, 14).TextColor(iconFg)
						ui.Text(c, tb.label).FontSize(13).FontWeight(weight).TextColor(txtFg).SingleLine()
					})
					if b.Clicked() {
						a.settingsTab = i
					}
				}
			})

			// Comfortable max-width column matching macOS / MyGo Music Settings
			ui.Column(c).MaxWidth(820).Gap(18).Children(func() {
				switch a.settingsTab {
				case 0:
					a.settingsDownloadTab(c)
				case 1:
					a.settingsMediaTab(c)
				case 2:
					a.settingsNamingTab(c)
				case 3:
					a.settingsNetworkTab(c)
				case 4:
					a.settingsAppearanceTab(c)
				}
			})
		})

		scrollTopEdge(c, p, a.settingsScroll.Y)
	})
}

func (a *App) settingGroup(c *ui.Context, title string, rows func()) {
	p := a.pal
	ui.Column(c).Gap(7).Children(func() {
		ui.Text(c, title).FontSize(12).FontWeight(600).LetterSpacing(0.2).TextColor(p.muted).Margin(2, 0, 0, 4)
		ui.Column(c).Radius(13).Background(p.surface).Border(0.5, p.hairline).Dividers(0.5, p.hairline).Children(rows)
	})
}

func (a *App) settingRow(c *ui.Context, label, desc string, control func()) {
	p := a.pal
	ui.Row(c).Padding(13, 18).Gap(16).AlignItems(ui.Center).MinHeight(50).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, label).FontSize(13.5).FontWeight(500).TextColor(p.text)
			if desc != "" {
				ui.Text(c, desc).FontSize(12).TextColor(p.muted).LineHeight(1.4).Selectable()
			}
		})
		control()
	})
}

func (a *App) settingsDownloadTab(c *ui.Context) {
	p := a.pal
	snap := a.cfg.Snapshot()

	a.settingGroup(c, "保存路径与并发", func() {
		a.settingRow(c, "下载保存目录", snap.DownloadPath, func() {
			if subtlePill(c.Key("pick-dir"), p, iconFolder, "选择目录…").Height(30).Clicked() {
				go func() {
					paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
						Parent:            a.win,
						Title:             "选择默认下载目录",
						DefaultPath:       snap.DownloadPath,
						Directory:         true,
						CreateDirectories: true,
					})
					if err == nil && len(paths) > 0 {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.DownloadPath = paths[0] })
						a.post(func() {
							a.dlOpts.DownloadPath = paths[0]
							a.toast = "已更新下载目录"
						})
					}
				}()
			}
		})

		a.settingRow(c, "单任务下载线程数", "每个文件并行拉取的 4MiB 分片线程数（1 ~ 10）", func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if ui.TextInput(c.Key("set-threads"), &a.threadInput).Width(68).Submitted() ||
					subtlePill(c.Key("save-threads"), p, nil, "应用").Height(28).PaddingX(12).Clicked() {
					if v, err := strconv.Atoi(strings.TrimSpace(a.threadInput)); err == nil && v >= 1 && v <= 10 {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.DownloadThread = v })
						a.toast = fmt.Sprintf("线程数已设为 %d", v)
					}
				}
			})
		})

		a.settingRow(c, "同时下载任务数", "最多并发运行的下载任务数（1 ~ 10）", func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if ui.TextInput(c.Key("set-par"), &a.parallelInput).Width(68).Submitted() ||
					subtlePill(c.Key("save-par"), p, nil, "应用").Height(28).PaddingX(12).Clicked() {
					if v, err := strconv.Atoi(strings.TrimSpace(a.parallelInput)); err == nil && v >= 1 && v <= 10 {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.DownloadParallel = v })
						a.toast = fmt.Sprintf("同时下载数已设为 %d", v)
					}
				}
			})
		})

		a.settingRow(c, "同时混流任务数", "建议保持 1，避免多 FFmpeg 进程争抢磁盘 I/O（1 ~ 4）", func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if ui.TextInput(c.Key("set-mpar"), &a.mergeParInput).Width(68).Submitted() ||
					subtlePill(c.Key("save-mpar"), p, nil, "应用").Height(28).PaddingX(12).Clicked() {
					if v, err := strconv.Atoi(strings.TrimSpace(a.mergeParInput)); err == nil && v >= 1 && v <= 4 {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.MergeParallel = v })
						a.toast = fmt.Sprintf("同时混流数已设为 %d", v)
					}
				}
			})
		})
	})

	a.settingGroup(c, "限速、重试与冲突策略", func() {
		limOn := snap.SpeedLimitEnabled
		a.settingRow(c, "全局下载限速", "限制所有下载任务合计最大带宽（MB/s）", func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if ui.Switch(c.Key("sw-lim"), &limOn).Changed() {
					_ = a.cfg.Update(func(cfg *config.Config) { cfg.SpeedLimitEnabled = limOn })
					a.dm.ApplySpeedLimit()
				}
				if ui.TextInput(c.Key("in-lim"), &a.speedLimitInput).Width(68).Disabled(!limOn).Submitted() ||
					subtlePill(c.Key("btn-lim"), p, nil, "生效").Height(28).PaddingX(12).Disabled(!limOn).Clicked() {
					if v, err := strconv.ParseFloat(strings.TrimSpace(a.speedLimitInput), 64); err == nil && v > 0 {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.SpeedLimitMBps = v })
						a.dm.ApplySpeedLimit()
						a.toast = fmt.Sprintf("全局限速已更新为 %.1f MB/s", v)
					}
				}
			})
		})

		retryOn := snap.AutoRetryEnabled
		a.settingRow(c, "网络错误自动重试", "失败后按 30s → 60s → 120s → 240s → 300s 退避自动重试", func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if ui.Switch(c.Key("sw-retry"), &retryOn).Changed() {
					_ = a.cfg.Update(func(cfg *config.Config) { cfg.AutoRetryEnabled = retryOn })
				}
				if ui.TextInput(c.Key("in-retry"), &a.retryCountInput).Width(60).Disabled(!retryOn).Submitted() ||
					subtlePill(c.Key("btn-retry"), p, nil, "应用").Height(28).PaddingX(12).Disabled(!retryOn).Clicked() {
					if v, err := strconv.Atoi(strings.TrimSpace(a.retryCountInput)); err == nil && v >= 1 && v <= 20 {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.AutoRetryMaxCount = v })
						a.toast = fmt.Sprintf("最大重试次数已设为 %d", v)
					}
				}
			})
		})

		prealloc := snap.PreallocateSpace
		a.settingRow(c, "预分配磁盘空间", "开始分段下载前预分配文件大小，减少磁盘碎片", func() {
			if ui.Switch(c.Key("sw-prealloc"), &prealloc).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.PreallocateSpace = prealloc })
			}
		})

		dupOpts := []string{"每次询问", "自动跳过重复项", "仍重新下载"}
		dupMap := []config.DuplicateResolution{config.DuplicateAsk, config.DuplicateSkip, config.DuplicateKeep}
		dupChosen := dupOpts[0]
		for i, m := range dupMap {
			if m == snap.DuplicateResolution {
				dupChosen = dupOpts[i]
			}
		}
		a.settingRow(c, "重复下载处理", "检测到下载历史中已存在的条目时的默认行为", func() {
			if ui.Select(c.Key("sel-dup"), &dupChosen, dupOpts).Width(156).Changed() {
				for i, o := range dupOpts {
					if o == dupChosen {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.DuplicateResolution = dupMap[i] })
					}
				}
			}
		})

		confOpts := []string{"自动重命名 (1)", "覆盖已有文件"}
		confMap := []config.FileConflictResolution{config.ConflictAutoRename, config.ConflictOverwrite}
		confChosen := confOpts[0]
		for i, m := range confMap {
			if m == snap.FileConflictMode {
				confChosen = confOpts[i]
			}
		}
		a.settingRow(c, "同名文件冲突策略", "输出目录下已存在同名文件时如何处理", func() {
			if ui.Select(c.Key("sel-conf"), &confChosen, confOpts).Width(156).Changed() {
				for i, o := range confOpts {
					if o == confChosen {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.FileConflictMode = confMap[i] })
					}
				}
			}
		})
	})
}

func (a *App) settingsMediaTab(c *ui.Context) {
	snap := a.cfg.Snapshot()

	a.settingGroup(c, "默认音视频与封装", func() {
		vLabels := make([]string, len(bilibili.AllVideoQualities))
		for i, q := range bilibili.AllVideoQualities {
			vLabels[i] = q.Label
		}
		vChosen := bilibili.VideoQualityLabel(snap.DefaultVideoQuality)
		a.settingRow(c, "默认画质", "自动模式按 8K → 杜比视界 → HDR → 4K → 1080P60 → 1080P 优先级选取", func() {
			if ui.Select(c.Key("def-vq"), &vChosen, vLabels).Width(156).Changed() {
				for _, q := range bilibili.AllVideoQualities {
					if q.Label == vChosen {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.DefaultVideoQuality = q.ID })
						a.dlOpts.VideoQualityID = q.ID
					}
				}
			}
		})

		cLabels := make([]string, len(bilibili.AllVideoCodecs))
		for i, o := range bilibili.AllVideoCodecs {
			cLabels[i] = o.Label
		}
		cChosen := bilibili.VideoCodecLabel(snap.DefaultVideoCodec)
		a.settingRow(c, "默认视频编码", "AVC 兼容性最佳，HEVC/AV1 压缩率更高", func() {
			if ui.Select(c.Key("def-vc"), &cChosen, cLabels).Width(156).Changed() {
				for _, o := range bilibili.AllVideoCodecs {
					if o.Label == cChosen {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.DefaultVideoCodec = o.ID })
						a.dlOpts.VideoCodecID = o.ID
					}
				}
			}
		})

		aLabels := make([]string, len(bilibili.AllAudioQualities))
		for i, q := range bilibili.AllAudioQualities {
			aLabels[i] = q.Label
		}
		aChosen := bilibili.AudioQualityLabel(snap.DefaultAudioQuality)
		a.settingRow(c, "默认音质", "Hi-Res (FLAC) 与杜比全景声需要账号大会员权限", func() {
			if ui.Select(c.Key("def-aq"), &aChosen, aLabels).Width(156).Changed() {
				for _, q := range bilibili.AllAudioQualities {
					if q.Label == aChosen {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.DefaultAudioQuality = q.ID })
						a.dlOpts.AudioQualityID = q.ID
					}
				}
			}
		})

		cont := strings.ToUpper(snap.VideoContainer)
		a.settingRow(c, "默认输出封装格式", "MKV 支持直接内嵌 ASS 弹幕与多语言 ASS 字幕轨道", func() {
			if ui.Select(c.Key("def-cont"), &cont, []string{"MP4", "MKV"}).Width(104).Changed() {
				v := strings.ToLower(cont)
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.VideoContainer = v })
				a.dlOpts.VideoContainer = v
			}
		})

		merge := snap.MergeVideoAudio
		a.settingRow(c, "自动合并 DASH 音视频流", "关闭时分别保留独立视频流与音频流文件", func() {
			if ui.Switch(c.Key("sw-merge"), &merge).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.MergeVideoAudio = merge })
				a.dlOpts.MergeVideoAudio = merge
			}
		})

		keepOrig := snap.KeepOriginalFiles
		a.settingRow(c, "混流后保留原始流文件", "保留合并前的独立 m4s 视频流和音频流", func() {
			if ui.Switch(c.Key("sw-keep"), &keepOrig).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.KeepOriginalFiles = keepOrig })
				a.dlOpts.KeepOriginalFiles = keepOrig
			}
		})

		mp3 := snap.M4AToMP3
		a.settingRow(c, "仅下载音频时 M4A 转 MP3", "使用 FFmpeg libmp3lame (VBR q2) 转码输出 .mp3", func() {
			if ui.Switch(c.Key("sw-mp3"), &mp3).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.M4AToMP3 = mp3 })
				a.dlOpts.M4AToMP3 = mp3
			}
		})
	})

	a.settingGroup(c, "弹幕、字幕、封面、章节与元数据", func() {
		dmFmt := strings.ToUpper(snap.DanmakuType)
		a.settingRow(c, "弹幕输出格式", "支持标准 XML、带防重叠排版的 ASS 与原始 JSON", func() {
			if ui.Select(c.Key("dm-fmt"), &dmFmt, []string{"XML", "ASS", "JSON"}).Width(112).Changed() {
				v := strings.ToLower(dmFmt)
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.DanmakuType = v })
				a.dlOpts.DanmakuType = v
			}
		})

		embDM := snap.EmbedDanmaku
		a.settingRow(c, "将 ASS 弹幕内嵌至 MKV", "仅输出封装为 MKV 且弹幕格式为 ASS 时生效", func() {
			if ui.Switch(c.Key("sw-emb-dm"), &embDM).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.EmbedDanmaku = embDM })
				a.dlOpts.EmbedDanmaku = embDM
			}
		})

		subFmt := strings.ToUpper(snap.SubtitleType)
		a.settingRow(c, "字幕输出格式", "支持 SRT、LRC、TXT、ASS 与 JSON", func() {
			if ui.Select(c.Key("sub-fmt"), &subFmt, []string{"SRT", "ASS", "LRC", "TXT", "JSON"}).Width(112).Changed() {
				v := strings.ToLower(subFmt)
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.SubtitleType = v })
				a.dlOpts.SubtitleType = v
			}
		})

		embSub := snap.EmbedSubtitle
		a.settingRow(c, "将 ASS 字幕内嵌至 MKV", "自动标注 ISO 639-2 语言代码并将首条字幕设为默认轨道", func() {
			if ui.Switch(c.Key("sw-emb-sub"), &embSub).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.EmbedSubtitle = embSub })
				a.dlOpts.EmbedSubtitle = embSub
			}
		})

		covFmt := strings.ToUpper(snap.CoverType)
		a.settingRow(c, "封面图片格式", "原图下载格式（JPG / PNG / WEBP / AVIF）", func() {
			if ui.Select(c.Key("cov-fmt"), &covFmt, []string{"JPG", "PNG", "WEBP", "AVIF"}).Width(112).Changed() {
				v := strings.ToLower(covFmt)
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.CoverType = v })
				a.dlOpts.CoverType = v
			}
		})

		attCov := snap.AttachCover
		a.settingRow(c, "将封面嵌入视频文件", "MP4 写入 attached_pic，MKV 写入附件（AVIF 除外）", func() {
			if ui.Switch(c.Key("sw-att-cov"), &attCov).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.AttachCover = attCov })
				a.dlOpts.AttachCover = attCov
			}
		})

		delCov := snap.DeleteCoverAfterAttach
		a.settingRow(c, "嵌入封面后删除原封面图", "减少目录中多余的图片文件", func() {
			if ui.Switch(c.Key("sw-del-cov"), &delCov).Disabled(!attCov).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.DeleteCoverAfterAttach = delCov })
				a.dlOpts.DeleteCoverAfterAttach = delCov
			}
		})

		metaFmt := strings.ToUpper(snap.MetadataType)
		a.settingRow(c, "元数据格式", "NFO 适配 Kodi / Jellyfin / Emby 刮削规范", func() {
			if ui.Select(c.Key("meta-fmt"), &metaFmt, []string{"NFO", "JSON"}).Width(112).Changed() {
				v := strings.ToLower(metaFmt)
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.MetadataType = v })
				a.dlOpts.MetadataType = v
			}
		})
	})
}

func (a *App) settingsNamingTab(c *ui.Context) {
	p := a.pal
	snap := a.cfg.Snapshot()
	rules := snap.NamingRules
	if len(rules) == 0 {
		return
	}
	if a.namingTypeIdx < 0 || a.namingTypeIdx >= len(rules) {
		a.namingTypeIdx = 0
	}
	curRule := rules[a.namingTypeIdx]

	a.settingGroup(c, "分类与命名规则引擎（支持 <可选段> 自动折叠与多级目录 /）", func() {
		typeNames := make([]string, len(rules))
		for i, r := range rules {
			typeNames[i] = naming.ConventionTypeName(r.Type)
		}
		chosen := typeNames[a.namingTypeIdx]
		a.settingRow(c, "内容类型", "可为投稿视频、番剧、课程、收藏夹、空间等分别定制命名模板", func() {
			if ui.Select(c.Key("name-type"), &chosen, typeNames).Width(188).Changed() {
				for i, n := range typeNames {
					if n == chosen {
						a.namingTypeIdx = i
						a.namingRuleInput = rules[i].Rule
						break
					}
				}
			}
		})

		ui.Column(c).Padding(16, 18).Gap(12).Children(func() {
			ui.Text(c, "模板表达式（/ 分隔子目录，<...> 内变量为空或 0 时自动隐藏整段）").FontSize(12).TextColor(p.muted)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c.Key("name-rule-in"), &a.namingRuleInput).Grow(1).Height(36)
				if actionPill(c.Key("name-save"), iconCheck, "保存规则", p.accent, p.onAccent).
					Height(36).PaddingX(16).Shadow(0, 4, 12, -3, p.accent.Alpha(0.4)).Clicked() {
					if _, err := naming.PreviewRule(a.namingRuleInput, curRule.Type); err != nil {
						a.toast = "规则语法有误：" + err.Error()
					} else {
						idx := a.namingTypeIdx
						val := a.namingRuleInput
						_ = a.cfg.Update(func(cfg *config.Config) {
							if idx < len(cfg.NamingRules) {
								cfg.NamingRules[idx].Rule = val
							}
						})
						a.toast = "已保存命名规则"
					}
				}
				if subtlePill(c.Key("name-reset"), p, iconRefresh, "恢复默认").Height(36).Clicked() {
					defs := config.DefaultNamingRules()
					for _, d := range defs {
						if d.Type == curRule.Type {
							a.namingRuleInput = d.Rule
							idx := a.namingTypeIdx
							_ = a.cfg.Update(func(cfg *config.Config) {
								if idx < len(cfg.NamingRules) {
									cfg.NamingRules[idx].Rule = d.Rule
								}
							})
							a.toast = "已恢复默认命名规则"
							break
						}
					}
				}
			})

			// Quick insert variable capsule chips
			ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "插入变量").FontSize(11.5).FontWeight(500).TextColor(p.faint).Margin(0, 4, 0, 0)
				quickVars := []string{
					"{leaf_title}", "{parent_title}", "<P{p:02d}->", "{uploader}", "{bvid}",
					"{pub_time:%Y-%m-%d}", "{video_quality}", "{video_codec}", "{season_title}",
					"{episode_title}", "{collection_title}", "{favorites_name}", "{space_owner}", "{number:03d}",
				}
				for _, tok := range quickVars {
					t := tok
					if softChipBtn(c.Key("ins-"+t), p, t, false).Height(25).PaddingX(9).Clicked() {
						a.namingRuleInput += t
					}
				}
			})

			// Live multi-shape path preview
			samples, err := naming.PreviewRule(a.namingRuleInput, curRule.Type)
			ui.Column(c).Padding(12, 14).Radius(11).Background(p.bg).Border(0.5, p.hairline).Gap(7).Selectable().Children(func() {
				if err != nil {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, iconWarn).Size(14, 14).TextColor(p.red)
						ui.Text(c, "语法错误："+err.Error()).FontSize(12).TextColor(p.red)
					})
				} else {
					ui.Text(c, "实时路径预览").FontSize(11).FontWeight(600).LetterSpacing(0.3).TextColor(p.faint)
					for _, sp := range samples {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							tagChip(c, sp.Shape, p.blueSoft, p.blue)
							ui.Text(c, sp.Result+".mp4").FontSize(12.5).FontFeatures("tnum").TextColor(p.text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
						})
					}
				}
			})
		})
	})
}

func (a *App) settingsNetworkTab(c *ui.Context) {
	p := a.pal
	snap := a.cfg.Snapshot()

	a.settingGroup(c, "网络代理", func() {
		modes := []config.ProxyMode{config.ProxyDisabled, config.ProxySystem, config.ProxyManual}
		modeIdx := 1
		for i, m := range modes {
			if m == snap.ProxyMode {
				modeIdx = i
			}
		}
		a.settingRow(c, "代理模式", "系统代理将自动跟随 macOS / Windows / 环境变量代理配置", func() {
			if segmentedControl(c.Key("proxy-mode"), p, &modeIdx, "不使用代理", "系统代理", "手动设置").Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.ProxyMode = modes[modeIdx] })
				a.client.RebuildHTTPClients()
				a.toast = "已切换代理模式"
			}
		})

		if snap.ProxyMode == config.ProxyManual {
			host := snap.ProxyServer
			user := snap.ProxyUsername
			pass := snap.ProxyPassword
			a.settingRow(c, "代理服务器与端口", "例如 127.0.0.1 与 7890", func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					if ui.TextInput(c.Key("px-host"), &host).Placeholder("127.0.0.1").Width(150).Changed() {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.ProxyServer = host })
						a.client.RebuildHTTPClients()
					}
					if ui.TextInput(c.Key("px-port"), &a.proxyPortInput).Placeholder("7890").Width(72).Changed() {
						if port, err := strconv.Atoi(strings.TrimSpace(a.proxyPortInput)); err == nil {
							_ = a.cfg.Update(func(cfg *config.Config) { cfg.ProxyPort = port })
							a.client.RebuildHTTPClients()
						}
					}
				})
			})
			a.settingRow(c, "代理认证（可选）", "代理需要用户名密码时填写", func() {
				ui.Row(c).Gap(6).Children(func() {
					if ui.TextInput(c.Key("px-user"), &user).Placeholder("用户名").Width(110).Changed() {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.ProxyUsername = user })
						a.client.RebuildHTTPClients()
					}
					if ui.TextInput(c.Key("px-pass"), &pass).Placeholder("密码").Password().Width(110).Changed() {
						_ = a.cfg.Update(func(cfg *config.Config) { cfg.ProxyPassword = pass })
						a.client.RebuildHTTPClients()
					}
				})
			})
		}

		a.settingRow(c, "连通性与出口地区测试", a.proxyTestResult, func() {
			if actionPill(c.Key("px-test"), iconGlobe, "测试连接", p.blueSoft, p.blue).Height(32).Disabled(a.proxyTesting).Clicked() {
				a.proxyTesting = true
				a.proxyTestResult = "正在测试 B 站接口连接…"
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					z, err := a.client.TestConnection(ctx)
					a.post(func() {
						a.proxyTesting = false
						if err != nil {
							a.proxyTestResult = "连接失败：" + err.Error()
							return
						}
						a.proxyTestResult = fmt.Sprintf("连接正常 · IP: %s (%s %s %s · %s)", z.Addr, z.Country, z.Province, z.City, z.ISP)
					})
				}()
			}
		})
	})

	a.settingGroup(c, "CDN 与 User-Agent", func() {
		prefCDN := snap.PreferCustomCDN
		a.settingRow(c, "优先使用自定义 CDN 节点", "默认先探测 B 站原签链接，失败时再回退至内置国内/海外 UPOS 节点列表", func() {
			if ui.Switch(c.Key("sw-cdn"), &prefCDN).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.PreferCustomCDN = prefCDN })
			}
		})

		ua := snap.UserAgent
		a.settingRow(c, "自定义 User-Agent", "用于所有 B 站 API 与媒体下载请求", func() {
			if ui.TextInput(c.Key("set-ua"), &ua).Width(300).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.UserAgent = ua })
			}
		})
	})

	a.settingGroup(c, "FFmpeg 路径", func() {
		ffDesc := "已检测到：" + a.ffmpegDetected
		if a.ffmpegDetected == "" {
			ffDesc = a.ffmpegErr
		}
		a.settingRow(c, "FFmpeg 可执行文件", ffDesc, func() {
			ui.Row(c).Gap(6).Children(func() {
				if subtlePill(c.Key("ff-pick"), p, iconFolder, "浏览…").Height(30).Clicked() {
					go func() {
						paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
							Parent: a.win,
							Title:  "选择 FFmpeg 可执行文件",
						})
						if err == nil && len(paths) > 0 {
							_ = a.cfg.Update(func(cfg *config.Config) { cfg.FFmpegPath = paths[0] })
							a.post(func() {
								a.refreshFFmpegStatus()
								a.toast = "已更新 FFmpeg 路径"
							})
						}
					}()
				}
				if subtlePill(c.Key("ff-auto"), p, iconRefresh, "自动检测").Height(30).Clicked() {
					_ = a.cfg.Update(func(cfg *config.Config) { cfg.FFmpegPath = "" })
					a.refreshFFmpegStatus()
				}
			})
		})
	})
}

func (a *App) settingsAppearanceTab(c *ui.Context) {
	p := a.pal
	snap := a.cfg.Snapshot()

	a.settingGroup(c, "外观与主题", func() {
		modes := []string{"system", "light", "dark"}
		idx := 0
		for i, m := range modes {
			if m == snap.Appearance {
				idx = i
			}
		}
		a.settingRow(c, "应用外观", "支持跟随系统自动切换浅色 / 深色主题", func() {
			if segmentedControl(c.Key("app-theme"), p, &idx, "跟随系统", "浅色", "深色").Changed() {
				a.setAppearance(modes[idx])
			}
		})
	})

	a.settingGroup(c, "交互行为", func() {
		clip := snap.MonitorClipboard
		a.settingRow(c, "剪贴板链接监控", "自动识别复制到剪贴板中的 B 站链接并弹出快捷解析提示", func() {
			if ui.Switch(c.Key("sw-clip"), &clip).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.MonitorClipboard = clip })
				a.syncClipboardMonitor()
			}
		})

		notif := snap.ShowNotification
		a.settingRow(c, "下载完成桌面通知", "任务完成并封装结束后推送系统通知", func() {
			if ui.Switch(c.Key("sw-notif"), &notif).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.ShowNotification = notif })
			}
		})

		markDL := snap.MarkDownloaded
		a.settingRow(c, "解析列表标记已下载条目", "在解析结果中以绿色对勾标出曾经下载过的视频", func() {
			if ui.Switch(c.Key("sw-mark"), &markDL).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.MarkDownloaded = markDL })
			}
		})

		saveHist := snap.SaveParseHistory
		a.settingRow(c, "保存解析历史记录", "最多保留最近 100 条解析链接，方便快速重新解析", func() {
			if ui.Switch(c.Key("sw-hist"), &saveHist).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.SaveParseHistory = saveHist })
			}
		})

		warnGuest := snap.WarnWithoutLogin
		a.settingRow(c, "未登录下载清晰度提示", "未登录状态下开始下载时提示画质受限于 480P", func() {
			if ui.Switch(c.Key("sw-guest"), &warnGuest).Changed() {
				_ = a.cfg.Update(func(cfg *config.Config) { cfg.WarnWithoutLogin = warnGuest })
			}
		})
	})
}
