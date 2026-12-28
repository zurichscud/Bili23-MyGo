# Bili23 MyGo

使用纯 Go 跨平台桌面框架 [**MyGo**](https://github.com/egoist/mygo)（无 CGO、无 WebView，GPU 原生渲染 `github.com/egoist/mygo/ui`）重写的 B 站视频下载工具，完整对标原 Python/PySide6 版 `Bili23-Downloader` 的核心架构与功能，采用独立的应用名称（`Bili23 MyGo`）、图标与配置目录，与原版互不冲突。

## 主要特性

- **纯 Go 原生 UI（Zero CGO / Zero WebView）**：基于 `github.com/egoist/mygo/ui` 构建，支持跟随系统 / 浅色 / 深色主题、macOS 侧边栏毛玻璃（Vibrancy）、窗口位置尺寸持久化、键盘快捷键、系统通知与原生目录选择框。
- **全类型 B 站链接解析**：
  - 投稿视频（单 P / 多 P / 合集 / 互动视频 BFS 分支图 / 自动重定向番剧）
  - 番剧 / 电影 / 纪录片 / 电视剧 / 综艺（`ep` / `ss` / `md`，支持同系列季度切换）
  - 课堂课程（`cheese`）与会员购课程（`mall.bilibili.com/lesson/play`）
  - 音乐单曲与歌单（`au` / `am`）
  - UP 主空间、收藏夹、订阅合集与系列列表、每周必看、稍后再看、观看历史
  - `b23.tv` / `bili2233.cn` 短链与 `festival` 活动页重定向
  - 批量多链接解析、当前页筛选与服务端全量关键词搜索、分页浏览
- **账号与风控签名**：
  - 扫码登录（高清位图二维码绘制、实时轮询与日志追踪）与 Cookie 登录（支持 Header / JSON 自动校验与失败回滚）
  - 完整 WBI 签名（`mixinKeyEncTab`、`img_key`/`sub_key` 惰性拉取）、`buvid3`/`buvid4`、`buvid_fp`（MurmurHash3-128）、`bili_ticket`（HMAC-SHA256）与 `ExClimbWuzhi` 激活
  - 独立配置目录与 `0600` 权限本地凭据持久化（与原版 `Bili23 Downloader` 隔离）
- **画质/编码/音质选择与流预览**：
  - 8K / 杜比视界 / HDR / 4K SDR 增强 / 4K / 1080P60 / 1080P+ / 1080P / 720P / 480P / 360P
  - Hi-Res 无损（FLAC）/ 杜比全景声（EAC3）/ 192K / 132K / 64K
  - AVC / HEVC / AV1 编码优先级与回退醒目提示、老稿件分流按需补取、流大小探测
- **多线程分段下载与 FFmpeg 混流**：
  - 4 MiB 分片并发 Range 下载、严格 HTTP 206 + `Content-Range` + `ETag` MD5 完整性校验
  - 断点续传（分片偏移量持久化，重启恢复）、全局令牌桶限速、三层自动重试与退避倒计时
  - CDN 黑名单过滤、`HostHealth` 节点冷却、Range `0-0` 并发分层探测
  - FFmpeg 自动检测、DASH 音视频混流（MP4 / MKV + `-strict unofficial` + HEVC `hvc1` 标签）、多段 FLV/MP4 拼接、fMP4 音频重封装 / M4A 转 MP3、封面嵌入、章节写入、MKV 内嵌 ASS 弹幕与字幕
- **弹幕、字幕、封面、章节与元数据**：
  - 弹幕 Protobuf `seg.so` 纯 Go 解析，支持导出 `XML` / `JSON` / 防重叠排版 `ASS`
  - 字幕（`/x/player/wbi/v2`）导出 `SRT` / `LRC` / `TXT` / `ASS` / `JSON` 与 ISO 639-2 语言映射
  - 原图封面（`jpg`/`png`/`webp`/`avif`）、视频章节（`;FFMETADATA1`）、Kodi/Jellyfin/Emby 标准 NFO 与 JSON 元数据
- **分类命名引擎与去重**：
  - 支持 38 个模板变量、多级目录 `/`、`<...>` 可选段自动折叠、实时单P/多P/合集多形态预览
  - 下载历史 `hash_id` 与分 P 去重检测，解析列表绿色对勾标记已下载项
  - 剪贴板 B 站链接自动监控提示、解析记录与运行日志查看

## 目录结构

```text
.
├── main.go                     # 程序入口
├── mygo.json                   # MyGo 打包配置
└── internal/
    ├── config/                 # 配置读写、默认值与系统钥匙串存储
    ├── bilibili/               # WBI/指纹、HTTP/代理/CDN探测、登录、全类型解析器与 PlayURL
    ├── naming/                 # 命名模板 AST 解析（含 <...> 可选段）、38 变量与多形态预览
    ├── additional/             # 弹幕 Protobuf 解码与 ASS 排版、字幕、封面、章节与 NFO
    ├── ffmpeg/                 # FFmpeg 发现、混流/转码/内嵌命令构建与实时进度解析
    ├── store/                  # 纯 Go 原子持久化（任务、已完成、去重索引、解析历史）
    ├── download/               # 多线程分段下载器、限速令牌桶、并发调度与重试状态机
    └── app/                    # MyGo 原生 UI 页面、弹窗、图片缓存与无头 UI 测试
```

## 运行与构建

前置要求：Go 1.25+（本机已验证 Go 1.27.3）、系统已安装 `ffmpeg`（或启动后在设置中指定路径）。

```bash
# 直接运行
go run .

# 编译原生可执行文件
go build -o bili23-mygo .

# 打包 macOS .app 与 .dmg（Apple Silicon / Universal）
go run github.com/egoist/mygo/cmd/mygo@v0.11.1 build -platform darwin/arm64
go run github.com/egoist/mygo/cmd/mygo@v0.11.1 build -platform darwin/universal

# 运行全部单元测试与 MyGo 无头 UI 测试
go test ./...
```
