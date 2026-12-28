package download

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bili23-mygo/internal/additional"
	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
	"bili23-mygo/internal/ffmpeg"
	"bili23-mygo/internal/naming"
	"bili23-mygo/internal/store"
)

const (
	defaultChunkSize int64 = 4 * 1024 * 1024 // 4 MiB chunks
	flushInterval    int64 = 1 * 1024 * 1024 // 1 MiB offset checkpointing
	maxChunkRetries        = 5
	maxChunkRounds         = 20
	readBufSize            = 32 * 1024
)

var md5HexRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// TokenBucket implements a shared thread-safe bandwidth limiter.
type TokenBucket struct {
	mu         sync.Mutex
	rateBps    float64
	tokens     float64
	lastUpdate time.Time
}

func NewTokenBucket() *TokenBucket {
	return &TokenBucket{lastUpdate: time.Now()}
}

func (tb *TokenBucket) SetRate(bytesPerSec float64) {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	tb.rateBps = bytesPerSec
	if tb.tokens > bytesPerSec {
		tb.tokens = bytesPerSec
	}
}

func (tb *TokenBucket) Wait(ctx context.Context, amount int) error {
	tb.mu.Lock()
	rate := tb.rateBps
	if rate <= 0 {
		tb.mu.Unlock()
		return nil
	}
	now := time.Now()
	elapsed := now.Sub(tb.lastUpdate).Seconds()
	if elapsed > 0 {
		tb.tokens = min(rate, tb.tokens+elapsed*rate)
		tb.lastUpdate = now
	}
	tb.tokens -= float64(amount)
	var sleepSec float64
	if tb.tokens < 0 {
		sleepSec = -tb.tokens / rate
	}
	tb.mu.Unlock()

	if sleepSec <= 0 {
		return nil
	}
	timer := time.NewTimer(time.Duration(sleepSec * float64(time.Second)))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Logger callback receives human-readable structured log entries.
type LogFunc func(level, msg string)

// Manager orchestrates task queueing, concurrency, segmented downloading, additional assets, and FFmpeg muxing.
type Manager struct {
	client  *bilibili.Client
	cfg     *config.Config
	store   *store.Store
	limiter *TokenBucket

	onChange   func()
	onComplete func(task Task)
	onLog      LogFunc

	mu         sync.Mutex
	active     []*Task
	completed  []*Task
	shuttingDn bool
	dirty      bool
	stopTick   chan struct{}
}

// NewManager creates and initializes the download manager, restoring persisted tasks.
func NewManager(client *bilibili.Client, cfg *config.Config, st *store.Store, onChange func(), onComplete func(Task), onLog LogFunc) *Manager {
	m := &Manager{
		client:     client,
		cfg:        cfg,
		store:      st,
		limiter:    NewTokenBucket(),
		onChange:   onChange,
		onComplete: onComplete,
		onLog:      onLog,
		stopTick:   make(chan struct{}),
	}
	m.ApplySpeedLimit()
	m.restore()
	go m.backgroundLoop()
	return m
}

func (m *Manager) logf(level, format string, args ...any) {
	if m.onLog != nil {
		m.onLog(level, fmt.Sprintf(format, args...))
	}
}

// ApplySpeedLimit refreshes the token bucket rate from current config.
func (m *Manager) ApplySpeedLimit() {
	snap := m.cfg.Snapshot()
	if snap.SpeedLimitEnabled && snap.SpeedLimitMBps > 0 {
		m.limiter.SetRate(snap.SpeedLimitMBps * 1024 * 1024)
	} else {
		m.limiter.SetRate(0)
	}
}

func (m *Manager) restore() {
	var act, comp []*Task
	_ = m.store.LoadTasks("tasks.json", &act)
	_ = m.store.LoadTasks("completed.json", &comp)

	for _, t := range act {
		if t.Files == nil {
			t.Files = map[string]*FileProgress{}
		}
		switch t.Status {
		case StatusQueued, StatusParsing, StatusDownloading, StatusAdditionalProcessing, StatusFFmpegQueued, StatusMerging, StatusConverting:
			t.Status = StatusPaused
			t.StatusText = "上次未完成，已暂停"
		}
	}
	m.mu.Lock()
	m.active = act
	m.completed = comp
	m.mu.Unlock()
	m.rebuildDedupIndex()
}

func (m *Manager) rebuildDedupIndex() {
	m.mu.Lock()
	records := make([]store.HistoryRecord, 0, len(m.active)+len(m.completed))
	for _, t := range m.active {
		if t.Episode != nil {
			records = append(records, store.HistoryRecord{TaskID: t.ID, HashID: t.HashID, BVID: t.Episode.BVID, CID: t.Episode.CID})
		}
	}
	for _, t := range m.completed {
		if t.Episode != nil {
			records = append(records, store.HistoryRecord{TaskID: t.ID, HashID: t.HashID, BVID: t.Episode.BVID, CID: t.Episode.CID})
		}
	}
	m.mu.Unlock()
	m.store.RebuildDedupIndex(records)
}

func (m *Manager) persistNow() {
	m.mu.Lock()
	act := make([]*Task, len(m.active))
	copy(act, m.active)
	comp := make([]*Task, len(m.completed))
	copy(comp, m.completed)
	m.dirty = false
	m.mu.Unlock()

	_ = m.store.SaveTasks("tasks.json", act)
	_ = m.store.SaveTasks("completed.json", comp)
}

func (m *Manager) markDirtyAndNotify() {
	m.mu.Lock()
	m.dirty = true
	m.mu.Unlock()
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) backgroundLoop() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	persistCounter := 0
	for {
		select {
		case <-m.stopTick:
			return
		case <-ticker.C:
			m.tickRetries()
			persistCounter++
			if persistCounter >= 2 {
				persistCounter = 0
				m.mu.Lock()
				d := m.dirty
				m.mu.Unlock()
				if d {
					m.persistNow()
				}
			}
		}
	}
}

func (m *Manager) tickRetries() {
	triggerSched := false
	changed := false
	m.mu.Lock()
	for _, t := range m.active {
		if t.Status == StatusFailed && t.RetryCountdown > 0 {
			t.RetryCountdown--
			changed = true
			if t.RetryCountdown == 0 {
				t.Status = StatusQueued
				t.StatusText = fmt.Sprintf("自动重试中 (%d/%d)…", t.RetryCount, m.cfg.Snapshot().AutoRetryMaxCount)
				t.ErrorMsg = ""
				triggerSched = true
			} else {
				t.StatusText = fmt.Sprintf("下载失败，%d 秒后自动重试 (%d/%d)", t.RetryCountdown, t.RetryCount, m.cfg.Snapshot().AutoRetryMaxCount)
			}
		}
	}
	m.mu.Unlock()
	if triggerSched {
		m.schedule()
	}
	if changed && m.onChange != nil {
		m.onChange()
	}
}

// Shutdown cancels all running downloads/FFmpeg jobs and flushes persistent state.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	if m.shuttingDn {
		m.mu.Unlock()
		return
	}
	m.shuttingDn = true
	close(m.stopTick)
	for _, t := range m.active {
		t.gen++
		if t.cancel != nil {
			t.cancel()
			t.cancel = nil
		}
		if t.Status.IsActiveDownload() || t.Status.IsActiveMerge() || t.Status == StatusQueued || t.Status == StatusFFmpegQueued {
			t.Status = StatusPaused
			t.StatusText = "已暂停"
		}
		t.SpeedBps = 0
		t.ETASec = 0
	}
	m.mu.Unlock()
	m.persistNow()
}

// Snapshots returns copies of active and completed task lists safe for UI rendering.
func (m *Manager) Snapshots() (active []Task, completed []Task) {
	m.mu.Lock()
	defer m.mu.Unlock()
	active = make([]Task, len(m.active))
	for i, t := range m.active {
		active[i] = t.CloneSnapshot()
	}
	completed = make([]Task, len(m.completed))
	for i, t := range m.completed {
		completed[i] = t.CloneSnapshot()
	}
	return active, completed
}

// TotalSpeedBps returns the combined current download speed across all downloading tasks.
func (m *Manager) TotalSpeedBps() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var total int64
	for _, t := range m.active {
		if t.Status == StatusDownloading {
			total += t.SpeedBps
		}
	}
	return total
}

// ActiveCount returns the count of non-completed tasks.
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.active)
}

// CheckDuplicates returns how many episodes already exist in download history.
func (m *Manager) CheckDuplicates(episodes []*bilibili.Episode) int {
	cnt := 0
	for _, ep := range episodes {
		if ep.IsIdentifiable() && !ep.Attribute.Has(bilibili.AttrNeedParse) {
			if m.store.HasHashID(ep.CalcHashID("")) {
				cnt++
			}
		} else if ep.Attribute.Has(bilibili.AttrNeedParse) && ep.BVID != "" {
			if m.store.PartCountByBVID(ep.BVID) > 0 {
				cnt++
			}
		}
	}
	return cnt
}

// EnqueueResult reports how many tasks were created vs skipped.
type EnqueueResult struct {
	Added   int
	Skipped int
	Errors  []string
}

// Enqueue creates download tasks for the selected episodes, automatically performing secondary re-parse when needed.
func (m *Manager) Enqueue(ctx context.Context, episodes []*bilibili.Episode, opts TaskOptions, skipDuplicates bool) EnqueueResult {
	snap := m.cfg.Snapshot()
	res := EnqueueResult{}
	if opts.DownloadPath == "" {
		opts.DownloadPath = snap.DownloadPath
	}
	if opts.VideoContainer != "mp4" && opts.VideoContainer != "mkv" {
		opts.VideoContainer = snap.VideoContainer
	}

	batchIdx := 1
	for _, orig := range episodes {
		if ctx.Err() != nil {
			break
		}
		expanded := []*bilibili.Episode{orig}
		if orig.Attribute.Has(bilibili.AttrNeedParse) {
			reparsed, err := m.client.ReparseEpisode(ctx, orig)
			if err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", orig.Title, err))
				m.logf("ERROR", "二次解析失败 [%s]: %v", orig.Title, err)
				continue
			}
			expanded = reparsed
		}

		for _, ep := range expanded {
			epCopy := *ep
			if opts.AsSingleVideo {
				epCopy.Attribute |= bilibili.AttrDownloadAsSingleVideo
			}
			hashID := epCopy.CalcHashID("")
			if skipDuplicates && epCopy.IsIdentifiable() && m.store.HasHashID(hashID) {
				res.Skipped++
				continue
			}

			taskOpts := opts
			// Trim unsupported download types for special media.
			if epCopy.Attribute.Has(bilibili.AttrLesson) {
				taskOpts.Types &^= TypeDanmaku | TypeSubtitle | TypeChapter | TypeCover
			}
			if epCopy.Attribute.Has(bilibili.AttrAudio) {
				taskOpts.Types &^= TypeVideo | TypeDanmaku | TypeSubtitle | TypeChapter
				taskOpts.Types |= TypeAudio
			}

			var numStr string
			switch snap.NumberingType {
			case 0: // batch
				numStr = strconv.Itoa(batchIdx)
				batchIdx++
			case 1: // parse list
				numStr = epCopy.Number
			default: // continuous
				numStr = strconv.Itoa(m.cfg.NextGlobalNumber())
			}

			rule := taskOpts.NamingRule
			if strings.TrimSpace(rule) == "" {
				rule, _ = naming.RuleForAttribute(snap, epCopy.Attribute)
			}
			taskOpts.NamingRule = rule

			now := time.Now().Unix()
			vars := naming.BuildVariables(&epCopy, numStr, now,
				bilibili.VideoQualityShort(taskOpts.VideoQualityID),
				bilibili.AudioQualityShort(taskOpts.AudioQualityID),
				bilibili.VideoCodecShort(taskOpts.VideoCodecID))
			folder, baseName := naming.Render(rule, vars)

			taskID := newTaskID()
			if !epCopy.IsIdentifiable() {
				hashID = epCopy.CalcHashID(taskID)
			}

			task := &Task{
				ID:          taskID,
				HashID:      hashID,
				Title:       epCopy.Title,
				Episode:     &epCopy,
				Options:     taskOpts,
				Number:      numStr,
				DownloadDir: taskOpts.DownloadPath,
				RelFolder:   folder,
				BaseName:    baseName,
				Status:      StatusQueued,
				StatusText:  "排队中",
				CreatedAt:   now,
				Files:       map[string]*FileProgress{},
			}

			m.mu.Lock()
			m.active = append(m.active, task)
			m.mu.Unlock()
			m.store.AddDedupRecord(store.HistoryRecord{
				TaskID: task.ID,
				HashID: task.HashID,
				BVID:   epCopy.BVID,
				CID:    epCopy.CID,
			})
			res.Added++
			m.logf("INFO", "已添加下载任务: %s -> %s", task.Title, filepath.Join(task.TargetDir(), task.BaseName))
		}
	}

	if res.Added > 0 {
		m.persistNow()
		m.schedule()
		if m.onChange != nil {
			m.onChange()
		}
	}
	return res
}

// --- Task Controls ---

func (m *Manager) Pause(id string) {
	m.mu.Lock()
	for _, t := range m.active {
		if t.ID == id {
			t.gen++
			if t.cancel != nil {
				t.cancel()
				t.cancel = nil
			}
			t.RetryCountdown = 0
			t.SpeedBps = 0
			t.ETASec = 0
			if t.Status != StatusCompleted {
				t.Status = StatusPaused
				t.StatusText = "已暂停"
			}
			break
		}
	}
	m.mu.Unlock()
	m.persistNow()
	m.schedule()
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) Resume(id string) {
	m.mu.Lock()
	for _, t := range m.active {
		if t.ID == id && (t.Status == StatusPaused || t.Status == StatusFailed || t.Status == StatusFFmpegFailed) {
			t.RetryCountdown = 0
			t.RetryCount = 0
			t.ErrorMsg = ""
			if t.Status == StatusFFmpegFailed {
				t.Status = StatusFFmpegQueued
				t.StatusText = "等待重新混流"
			} else {
				t.Status = StatusQueued
				t.StatusText = "排队中"
			}
			break
		}
	}
	m.mu.Unlock()
	m.persistNow()
	m.schedule()
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) PauseAll() {
	m.mu.Lock()
	for _, t := range m.active {
		if t.Status == StatusQueued || t.Status.IsActiveDownload() || t.Status == StatusFFmpegQueued || t.Status.IsActiveMerge() || (t.Status == StatusFailed && t.RetryCountdown > 0) {
			t.gen++
			if t.cancel != nil {
				t.cancel()
				t.cancel = nil
			}
			t.RetryCountdown = 0
			t.SpeedBps = 0
			t.ETASec = 0
			t.Status = StatusPaused
			t.StatusText = "已暂停"
		}
	}
	m.mu.Unlock()
	m.persistNow()
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) ResumeAll() {
	m.mu.Lock()
	for _, t := range m.active {
		if t.Status == StatusPaused || t.Status == StatusFailed || t.Status == StatusFFmpegFailed {
			t.RetryCountdown = 0
			t.RetryCount = 0
			t.ErrorMsg = ""
			if t.Status == StatusFFmpegFailed {
				t.Status = StatusFFmpegQueued
				t.StatusText = "等待混流"
			} else {
				t.Status = StatusQueued
				t.StatusText = "排队中"
			}
		}
	}
	m.mu.Unlock()
	m.persistNow()
	m.schedule()
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) RemoveActive(id string, deleteTemp bool) {
	var removed *Task
	m.mu.Lock()
	for i, t := range m.active {
		if t.ID == id {
			t.gen++
			if t.cancel != nil {
				t.cancel()
				t.cancel = nil
			}
			removed = t
			m.active = append(m.active[:i], m.active[i+1:]...)
			break
		}
	}
	m.mu.Unlock()
	if removed != nil {
		m.store.RemoveDedupTask(removed.ID, removed.HashID)
		if deleteTemp {
			go cleanupFiles(removed.TargetDir(), removed.TempFiles)
		}
		m.persistNow()
		m.schedule()
		if m.onChange != nil {
			m.onChange()
		}
	}
}

func (m *Manager) RemoveCompleted(id string, deleteFiles bool) {
	var removed *Task
	m.mu.Lock()
	for i, t := range m.completed {
		if t.ID == id {
			removed = t
			m.completed = append(m.completed[:i], m.completed[i+1:]...)
			break
		}
	}
	m.mu.Unlock()
	if removed != nil {
		m.store.RemoveDedupTask(removed.ID, removed.HashID)
		if deleteFiles {
			files := append([]string(nil), removed.FinalFiles...)
			files = append(files, removed.AdditionalFiles...)
			go func() {
				for _, p := range files {
					_ = os.Remove(p)
				}
			}()
		}
		m.persistNow()
		if m.onChange != nil {
			m.onChange()
		}
	}
}

func (m *Manager) PauseTasks(ids []string) {
	if len(ids) == 0 {
		return
	}
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	changed := false
	m.mu.Lock()
	for _, t := range m.active {
		if !idSet[t.ID] {
			continue
		}
		if t.Status == StatusQueued || t.Status.IsActiveDownload() || t.Status == StatusFFmpegQueued || t.Status.IsActiveMerge() || (t.Status == StatusFailed && t.RetryCountdown > 0) {
			t.gen++
			if t.cancel != nil {
				t.cancel()
				t.cancel = nil
			}
			t.RetryCountdown = 0
			t.SpeedBps = 0
			t.ETASec = 0
			t.Status = StatusPaused
			t.StatusText = "已暂停"
			changed = true
		}
	}
	m.mu.Unlock()
	if changed {
		m.persistNow()
		m.schedule()
		if m.onChange != nil {
			m.onChange()
		}
	}
}

func (m *Manager) ResumeTasks(ids []string) {
	if len(ids) == 0 {
		return
	}
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	changed := false
	m.mu.Lock()
	for _, t := range m.active {
		if !idSet[t.ID] {
			continue
		}
		if t.Status == StatusPaused || t.Status == StatusFailed || t.Status == StatusFFmpegFailed {
			t.RetryCountdown = 0
			t.RetryCount = 0
			t.ErrorMsg = ""
			if t.Status == StatusFFmpegFailed {
				t.Status = StatusFFmpegQueued
				t.StatusText = "等待重新混流"
			} else {
				t.Status = StatusQueued
				t.StatusText = "排队中"
			}
			changed = true
		}
	}
	m.mu.Unlock()
	if changed {
		m.persistNow()
		m.schedule()
		if m.onChange != nil {
			m.onChange()
		}
	}
}

func (m *Manager) RemoveActiveTasks(ids []string, deleteTemp bool) {
	if len(ids) == 0 {
		return
	}
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	var removed []*Task
	m.mu.Lock()
	kept := m.active[:0]
	for _, t := range m.active {
		if idSet[t.ID] {
			t.gen++
			if t.cancel != nil {
				t.cancel()
				t.cancel = nil
			}
			removed = append(removed, t)
		} else {
			kept = append(kept, t)
		}
	}
	m.active = kept
	m.mu.Unlock()
	if len(removed) > 0 {
		for _, r := range removed {
			m.store.RemoveDedupTask(r.ID, r.HashID)
			if deleteTemp {
				go cleanupFiles(r.TargetDir(), r.TempFiles)
			}
		}
		m.persistNow()
		m.schedule()
		if m.onChange != nil {
			m.onChange()
		}
	}
}

func (m *Manager) RemoveCompletedTasks(ids []string, deleteFiles bool) {
	if len(ids) == 0 {
		return
	}
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	var removed []*Task
	m.mu.Lock()
	kept := m.completed[:0]
	for _, t := range m.completed {
		if idSet[t.ID] {
			removed = append(removed, t)
		} else {
			kept = append(kept, t)
		}
	}
	m.completed = kept
	m.mu.Unlock()
	if len(removed) > 0 {
		for _, r := range removed {
			m.store.RemoveDedupTask(r.ID, r.HashID)
			if deleteFiles {
				files := append([]string(nil), r.FinalFiles...)
				files = append(files, r.AdditionalFiles...)
				go func(fs []string) {
					for _, p := range fs {
						_ = os.Remove(p)
					}
				}(files)
			}
		}
		m.persistNow()
		if m.onChange != nil {
			m.onChange()
		}
	}
}

func (m *Manager) ClearCompleted() {
	m.mu.Lock()
	m.completed = nil
	m.mu.Unlock()
	m.rebuildDedupIndex()
	m.persistNow()
	if m.onChange != nil {
		m.onChange()
	}
}

// --- Concurrency Scheduler ---

func (m *Manager) schedule() {
	snap := m.cfg.Snapshot()
	maxDL := max(1, snap.DownloadParallel)
	maxMerge := max(1, snap.MergeParallel)

	var toStartDL []*Task
	var toStartMerge []*Task

	m.mu.Lock()
	if m.shuttingDn {
		m.mu.Unlock()
		return
	}
	activeDL, activeMerge := 0, 0
	for _, t := range m.active {
		if t.Status.IsActiveDownload() {
			activeDL++
		}
		if t.Status.IsActiveMerge() {
			activeMerge++
		}
	}

	for _, t := range m.active {
		if activeDL < maxDL && t.Status == StatusQueued {
			t.gen++
			ctx, cancel := context.WithCancel(context.Background())
			t.cancel = cancel
			t.Status = StatusParsing
			t.StatusText = "正在解析音视频流…"
			activeDL++
			gen := t.gen
			toStartDL = append(toStartDL, t)
			go m.runDownloadTask(ctx, t, gen)
		} else if activeMerge < maxMerge && t.Status == StatusFFmpegQueued {
			t.gen++
			ctx, cancel := context.WithCancel(context.Background())
			t.cancel = cancel
			t.Status = StatusMerging
			t.StatusText = "准备混流…"
			activeMerge++
			gen := t.gen
			toStartMerge = append(toStartMerge, t)
			go m.runMergeTask(ctx, t, gen)
		}
	}
	m.mu.Unlock()

	if (len(toStartDL) > 0 || len(toStartMerge) > 0) && m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) isCurrentGen(t *Task, gen int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return t.gen == gen && !m.shuttingDn
}

// --- Stage 1-3: Parse -> Download -> Additional Assets ---

func (m *Manager) runDownloadTask(ctx context.Context, t *Task, gen int64) {
	defer m.schedule()

	needMedia := t.Options.Types.Has(TypeVideo) || t.Options.Types.Has(TypeAudio)
	if needMedia {
		if err, retryable := m.parseAndPrepareStreams(ctx, t, gen); err != nil {
			m.handleTaskFailure(t, gen, err, retryable, false)
			return
		}
		if !m.isCurrentGen(t, gen) {
			return
		}
		if err, retryable := m.downloadAllFiles(ctx, t, gen); err != nil {
			m.handleTaskFailure(t, gen, err, retryable, false)
			return
		}
		if !m.isCurrentGen(t, gen) {
			return
		}
	}

	// Stage: Additional assets (danmaku, subtitles, chapters, cover, metadata)
	if t.Options.Types&(TypeDanmaku|TypeSubtitle|TypeCover|TypeMetadata|TypeChapter) != 0 {
		m.setTaskState(t, gen, StatusAdditionalProcessing, "正在下载附加内容…")
		m.runAdditionalAssets(ctx, t, gen)
		if !m.isCurrentGen(t, gen) {
			return
		}
	}

	// Hand off to FFmpeg / finalize queue
	m.mu.Lock()
	if t.gen == gen && !m.shuttingDn {
		t.SpeedBps = 0
		t.ETASec = 0
		t.Status = StatusFFmpegQueued
		t.StatusText = "等待混流处理…"
		t.cancel = nil
	}
	m.mu.Unlock()
	m.markDirtyAndNotify()
}

func (m *Manager) parseAndPrepareStreams(ctx context.Context, t *Task, gen int64) (error, bool) {
	var playInfo *bilibili.PlayInfo
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err(), false
		}
		pi, err := m.client.FetchPlayInfo(ctx, t.Episode, t.Options.VideoQualityID)
		if err == nil {
			playInfo = pi
			break
		}
		lastErr = err
		var apiErr *bilibili.APIError
		if errors.As(err, &apiErr) && !bilibili.IsRetryableAPICode(apiErr.Code) {
			return err, false
		}
		select {
		case <-ctx.Done():
			return ctx.Err(), false
		case <-time.After(3 * time.Second):
		}
	}
	if playInfo == nil {
		return lastErr, true
	}

	sel, err := m.client.ResolveSelection(ctx, playInfo, t.Options.VideoQualityID, t.Options.VideoCodecID, t.Options.AudioQualityID, false)
	if err != nil {
		return err, false
	}

	// Re-evaluate naming rule with resolved actual quality/codec labels.
	vars := naming.BuildVariables(t.Episode, t.Number, t.CreatedAt,
		bilibili.VideoQualityShort(sel.ActualQualityID),
		bilibili.AudioQualityShort(sel.ActualAudioID),
		bilibili.VideoCodecShort(sel.ActualCodecID))
	folder, baseName := naming.Render(t.Options.NamingRule, vars)

	// Build desired file list and probe CDN URLs.
	type fileSpec struct {
		key      string
		tempName string
		ext      string
		urls     []string
	}
	var specs []fileSpec

	switch sel.MediaType {
	case bilibili.MediaDASH:
		if t.Options.Types.Has(TypeVideo) && sel.Video != nil && len(sel.Video.URLs) > 0 {
			specs = append(specs, fileSpec{
				key:      "video",
				tempName: fmt.Sprintf("video_%s.m4s", t.ID),
				ext:      "m4s",
				urls:     sel.Video.URLs,
			})
		}
		if t.Options.Types.Has(TypeAudio) && sel.Audio != nil && len(sel.Audio.URLs) > 0 {
			aext := sel.Audio.Ext
			if aext == "" {
				aext = "m4a"
			}
			specs = append(specs, fileSpec{
				key:      "audio",
				tempName: fmt.Sprintf("audio_%s.%s", t.ID, aext),
				ext:      aext,
				urls:     sel.Audio.URLs,
			})
		}
	case bilibili.MediaMP4, bilibili.MediaFLV:
		ext := "mp4"
		if sel.MediaType == bilibili.MediaFLV {
			ext = "flv"
		}
		for i, part := range sel.DURLParts {
			specs = append(specs, fileSpec{
				key:      fmt.Sprintf("video_part_%d", i),
				tempName: fmt.Sprintf("video_%s_%d.%s", t.ID, i, ext),
				ext:      ext,
				urls:     part.URLs,
			})
		}
	case bilibili.MediaM4A:
		specs = append(specs, fileSpec{
			key:      "audio",
			tempName: fmt.Sprintf("audio_%s.m4a", t.ID),
			ext:      "m4a",
			urls:     sel.M4AURLs,
		})
	}

	if len(specs) == 0 {
		return errors.New("没有可下载的音视频流"), false
	}

	probed := make([]*bilibili.ProbeResult, len(specs))
	for i, sp := range specs {
		pr, perr := m.client.ProbeDownloadURL(ctx, sp.urls, 1024)
		if perr != nil {
			return fmt.Errorf("探测 %s 下载地址失败: %w", sp.key, perr), true
		}
		probed[i] = pr
	}

	m.mu.Lock()
	if t.gen != gen {
		m.mu.Unlock()
		return context.Canceled, false
	}
	t.RelFolder = folder
	t.BaseName = baseName
	t.MediaType = sel.MediaType
	t.ActualQualityID = sel.ActualQualityID
	t.ActualAudioID = sel.ActualAudioID
	t.ActualCodecID = sel.ActualCodecID
	t.CodecFallback = sel.CodecFallback
	if sel.MediaType == bilibili.MediaMP4 || sel.MediaType == bilibili.MediaFLV {
		t.VideoPartsCount = len(sel.DURLParts)
	}
	if sel.Video != nil {
		t.VideoExt = "m4s"
	} else if len(specs) > 0 && specs[0].key != "audio" {
		t.VideoExt = specs[0].ext
	}
	if sel.Audio != nil {
		t.AudioExt = sel.Audio.Ext
	}

	var totalSize, alreadyDone int64
	queue := make([]string, 0, len(specs))
	tempFiles := make([]string, 0, len(specs))
	for i, sp := range specs {
		pr := probed[i]
		totalSize += pr.Size
		tempFiles = append(tempFiles, sp.tempName)

		existing := t.Files[sp.key]
		if existing != nil && existing.FileSize == pr.Size && existing.ChunkSize > 0 {
			existing.URLs = sp.urls
			existing.ResolvedURL = pr.URL
			existing.TempName = sp.tempName
			if existing.Completed {
				alreadyDone += pr.Size
				continue
			}
			for _, off := range existing.ChunkOffsets {
				alreadyDone += off
			}
			queue = append(queue, sp.key)
			continue
		}

		totalChunks := int((pr.Size + defaultChunkSize - 1) / defaultChunkSize)
		if totalChunks < 1 {
			totalChunks = 1
		}
		t.Files[sp.key] = &FileProgress{
			Key:          sp.key,
			TempName:     sp.tempName,
			Ext:          sp.ext,
			URLs:         sp.urls,
			ResolvedURL:  pr.URL,
			FileSize:     pr.Size,
			ChunkSize:    defaultChunkSize,
			TotalChunks:  totalChunks,
			ChunkOffsets: map[int]int64{},
		}
		queue = append(queue, sp.key)
	}
	t.TotalSize = totalSize
	t.DownloadedSize = alreadyDone
	if totalSize > 0 {
		t.Progress = int(min(99, alreadyDone*100/totalSize))
	}
	t.FileQueue = queue
	t.TempFiles = tempFiles
	t.Status = StatusDownloading
	t.StatusText = "正在下载…"
	m.mu.Unlock()
	m.markDirtyAndNotify()
	return nil, false
}

func (m *Manager) downloadAllFiles(ctx context.Context, t *Task, gen int64) (error, bool) {
	targetDir := t.TargetDir()
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("创建下载目录失败: %w", err), false
	}

	snap := m.cfg.Snapshot()
	threads := max(1, min(10, snap.DownloadThread))
	dlClient := m.client.NewDownloadHTTPClient(threads)

	// Start 1-second speed/ETA sampler for this task.
	sampleDone := make(chan struct{})
	go m.sampleTaskSpeed(ctx, t, gen, sampleDone)
	defer close(sampleDone)

	for {
		m.mu.Lock()
		if t.gen != gen || m.shuttingDn {
			m.mu.Unlock()
			return context.Canceled, false
		}
		if len(t.FileQueue) == 0 {
			m.mu.Unlock()
			return nil, false
		}
		fileKey := t.FileQueue[0]
		fp := t.Files[fileKey]
		m.mu.Unlock()

		if fp == nil || fp.Completed {
			m.popFileQueue(t, fileKey)
			continue
		}

		if err, retryable := m.downloadSingleFile(ctx, dlClient, t, fp, targetDir, threads, snap.PreallocateSpace); err != nil {
			return err, retryable
		}

		// Verify ETag MD5 if server supplied a 32-hex MD5 ETag.
		if fp.ETagMD5 != "" && md5HexRe.MatchString(fp.ETagMD5) {
			actual, err := computeFileMD5(ctx, filepath.Join(targetDir, fp.TempName))
			if err != nil {
				return err, false
			}
			if actual != fp.ETagMD5 {
				m.logf("WARN", "文件 MD5 校验不匹配 (%s): 预期 %s 实际 %s", fp.TempName, fp.ETagMD5, actual)
				if u, perr := url.Parse(fp.ResolvedURL); perr == nil {
					m.client.HostHealth().ReportFailure(u.Host)
				}
				m.mu.Lock()
				fp.MD5Failures++
				fp.ChunkOffsets = map[int]int64{}
				fp.ETagMD5 = ""
				fp.Completed = false
				t.DownloadedSize = max(0, t.DownloadedSize-fp.FileSize)
				fails := fp.MD5Failures
				m.mu.Unlock()
				_ = os.Remove(filepath.Join(targetDir, fp.TempName))
				if fails <= 1 {
					return errors.New("文件 MD5 校验失败，将更换节点重试"), true
				}
				return errors.New("文件多次 MD5 校验失败，请稍后重试"), false
			}
		}

		m.mu.Lock()
		fp.Completed = true
		if len(t.FileQueue) > 0 && t.FileQueue[0] == fileKey {
			t.FileQueue = t.FileQueue[1:]
		}
		m.mu.Unlock()
		m.markDirtyAndNotify()
	}
}

func (m *Manager) popFileQueue(t *Task, key string) {
	m.mu.Lock()
	if len(t.FileQueue) > 0 && t.FileQueue[0] == key {
		t.FileQueue = t.FileQueue[1:]
	}
	m.mu.Unlock()
}

func (m *Manager) sampleTaskSpeed(ctx context.Context, t *Task, gen int64, done <-chan struct{}) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	m.mu.Lock()
	lastBytes := t.DownloadedSize
	m.mu.Unlock()
	lastAt := time.Now()
	var smoothed float64

	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			elapsed := now.Sub(lastAt).Seconds()
			if elapsed <= 0 {
				continue
			}
			m.mu.Lock()
			if t.gen != gen {
				m.mu.Unlock()
				return
			}
			cur := t.DownloadedSize
			total := t.TotalSize
			delta := max(int64(0), cur-lastBytes)
			speed := float64(delta) / elapsed
			if smoothed == 0 {
				smoothed = speed
			} else {
				smoothed = 0.3*speed + 0.7*smoothed
			}
			t.SpeedBps = int64(speed)
			if total > 0 {
				t.Progress = int(min(99, cur*100/total))
				rem := total - cur
				if smoothed >= 1 && rem > 0 {
					t.ETASec = int(float64(rem) / smoothed)
				} else {
					t.ETASec = 0
				}
			}
			m.mu.Unlock()

			lastBytes = cur
			lastAt = now
			if m.onChange != nil {
				m.onChange()
			}
		}
	}
}

func (m *Manager) downloadSingleFile(ctx context.Context, hc *http.Client, t *Task, fp *FileProgress, dir string, threads int, preallocate bool) (error, bool) {
	fullPath := filepath.Join(dir, fp.TempName)
	stat, err := os.Stat(fullPath)
	if os.IsNotExist(err) {
		// Reset offsets if temp file was deleted externally.
		m.mu.Lock()
		var lost int64
		for _, off := range fp.ChunkOffsets {
			lost += off
		}
		fp.ChunkOffsets = map[int]int64{}
		t.DownloadedSize = max(0, t.DownloadedSize-lost)
		m.mu.Unlock()

		f, cerr := os.OpenFile(fullPath, os.O_CREATE|os.O_RDWR, 0o644)
		if cerr != nil {
			return fmt.Errorf("创建临时文件失败: %w", cerr), false
		}
		if preallocate && fp.FileSize > 0 {
			if _, serr := f.Seek(fp.FileSize-1, io.SeekStart); serr == nil {
				_, _ = f.Write([]byte{0})
			}
		}
		_ = f.Close()
	} else if err == nil && stat.Size() > fp.FileSize {
		_ = os.Truncate(fullPath, fp.FileSize)
	}

	f, err := os.OpenFile(fullPath, os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("打开临时文件失败: %w", err), false
	}
	defer f.Close()

	// Enqueue incomplete chunk indices.
	chunkCh := make(chan int, fp.TotalChunks)
	for i := 0; i < fp.TotalChunks; i++ {
		cStart := int64(i) * fp.ChunkSize
		cEnd := min(cStart+fp.ChunkSize, fp.FileSize)
		cLen := cEnd - cStart
		m.mu.Lock()
		off := fp.ChunkOffsets[i]
		m.mu.Unlock()
		if off < cLen {
			chunkCh <- i
		}
	}
	close(chunkCh)

	chunkCtx, cancelChunks := context.WithCancel(ctx)
	defer cancelChunks()

	var errMu sync.Mutex
	var firstErr error
	firstRetryable := true

	var wg sync.WaitGroup
	for range threads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range chunkCh {
				if chunkCtx.Err() != nil {
					return
				}
				cerr, retryable := m.downloadChunk(chunkCtx, hc, f, t, fp, idx)
				if cerr != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = cerr
						firstRetryable = retryable
						cancelChunks()
					}
					errMu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr, firstRetryable
	}

	// Verify sum of chunk offsets covers full FileSize.
	m.mu.Lock()
	var totalWritten int64
	for i := 0; i < fp.TotalChunks; i++ {
		cStart := int64(i) * fp.ChunkSize
		cEnd := min(cStart+fp.ChunkSize, fp.FileSize)
		totalWritten += min(fp.ChunkOffsets[i], cEnd-cStart)
	}
	m.mu.Unlock()
	if totalWritten < fp.FileSize {
		return fmt.Errorf("分片写入不完整 (%d / %d)", totalWritten, fp.FileSize), true
	}
	return nil, false
}

func (m *Manager) downloadChunk(ctx context.Context, hc *http.Client, f *os.File, t *Task, fp *FileProgress, chunkIdx int) (error, bool) {
	chunkStart := int64(chunkIdx) * fp.ChunkSize
	chunkEnd := min(chunkStart+fp.ChunkSize, fp.FileSize)
	chunkLen := chunkEnd - chunkStart

	m.mu.Lock()
	written := min(fp.ChunkOffsets[chunkIdx], chunkLen)
	m.mu.Unlock()

	buf := make([]byte, readBufSize)
	attempt := 0
	for round := 0; round < maxChunkRounds && written < chunkLen; round++ {
		if ctx.Err() != nil {
			return ctx.Err(), false
		}
		writtenBefore := written
		rangeStart := chunkStart + written
		rangeEnd := chunkEnd - 1

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fp.ResolvedURL, nil)
		if err != nil {
			return err, false
		}
		ref := bilibili.Referer
		if t.Episode != nil && t.Episode.URL != "" {
			ref = t.Episode.URL
		}
		req.Header.Set("Referer", ref)
		req.Header.Set("User-Agent", m.cfg.Snapshot().UserAgent)
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", rangeStart, rangeEnd))

		resp, err := hc.Do(req)
		if err != nil {
			attempt++
			if attempt > maxChunkRetries {
				return err, true
			}
			if !sleepInterruptible(ctx, backoffSec(attempt)) {
				return ctx.Err(), false
			}
			continue
		}

		if resp.StatusCode != http.StatusPartialContent {
			status := resp.StatusCode
			_ = resp.Body.Close()
			if isPermanentHTTPStatus(status) {
				return fmt.Errorf("服务器返回 HTTP %d（链接可能已过期或无权限）", status), status == http.StatusForbidden
			}
			attempt++
			if attempt > maxChunkRetries {
				return fmt.Errorf("服务器返回非 206 状态码: HTTP %d", status), true
			}
			if !sleepInterruptible(ctx, backoffSec(attempt)) {
				return ctx.Err(), false
			}
			continue
		}

		// Validate Content-Range & ETag
		crStart, crEnd, crTotal, ok := bilibili.ParseContentRange(resp.Header.Get("Content-Range"))
		if !ok || crStart != rangeStart || crEnd < crStart || (crTotal > 0 && fp.FileSize > 0 && crTotal != fp.FileSize) {
			_ = resp.Body.Close()
			if u, perr := url.Parse(fp.ResolvedURL); perr == nil {
				m.client.HostHealth().ReportFailure(u.Host)
			}
			attempt++
			if attempt > maxChunkRetries {
				return errors.New("服务器响应 Content-Range 不匹配"), true
			}
			if !sleepInterruptible(ctx, backoffSec(attempt)) {
				return ctx.Err(), false
			}
			continue
		}

		etag := normalizeETag(resp.Header.Get("ETag"))
		if etag != "" && md5HexRe.MatchString(etag) {
			m.mu.Lock()
			if fp.ETagMD5 == "" {
				fp.ETagMD5 = etag
			} else if fp.ETagMD5 != etag {
				m.mu.Unlock()
				_ = resp.Body.Close()
				if u, perr := url.Parse(fp.ResolvedURL); perr == nil {
					m.client.HostHealth().ReportFailure(u.Host)
				}
				return errors.New("CDN 节点 ETag 不一致，需要重新校验"), true
			}
			m.mu.Unlock()
		}

		var pending int64
		var readErr error
		for written+pending < chunkLen {
			if ctx.Err() != nil {
				readErr = ctx.Err()
				break
			}
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				allowed := chunkLen - (written + pending)
				if int64(n) > allowed {
					n = int(allowed)
				}
				if werr := m.limiter.Wait(ctx, n); werr != nil {
					readErr = werr
					break
				}
				if _, werr := f.WriteAt(buf[:n], chunkStart+written+pending); werr != nil {
					_ = resp.Body.Close()
					return fmt.Errorf("写入磁盘失败: %w", werr), false
				}
				pending += int64(n)
				m.mu.Lock()
				t.DownloadedSize += int64(n)
				m.mu.Unlock()

				if pending >= flushInterval {
					written += pending
					pending = 0
					m.mu.Lock()
					fp.ChunkOffsets[chunkIdx] = written
					m.dirty = true
					m.mu.Unlock()
				}
			}
			if rerr != nil {
				if rerr != io.EOF {
					readErr = rerr
				}
				break
			}
		}
		_ = resp.Body.Close()
		if pending > 0 {
			written += pending
			m.mu.Lock()
			fp.ChunkOffsets[chunkIdx] = written
			m.dirty = true
			m.mu.Unlock()
		}
		if written >= chunkLen {
			return nil, false
		}
		if ctx.Err() != nil {
			return ctx.Err(), false
		}
		// Progress-aware retry: if bytes were written, continue from new offset without consuming retry budget.
		if written > writtenBefore {
			continue
		}
		attempt++
		if attempt > maxChunkRetries {
			if readErr != nil {
				return readErr, true
			}
			return errors.New("分片读取中断且多次重试失败"), true
		}
		if !sleepInterruptible(ctx, backoffSec(attempt)) {
			return ctx.Err(), false
		}
	}
	if written >= chunkLen {
		return nil, false
	}
	return errors.New("分片超过最大重试轮数仍未完成"), true
}

func normalizeETag(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "W/")
	s = strings.Trim(s, `"`)
	return strings.ToLower(s)
}

func isPermanentHTTPStatus(code int) bool {
	switch code {
	case 400, 401, 403, 404, 405, 410, 416:
		return true
	default:
		return false
	}
}

func backoffSec(attempt int) time.Duration {
	sec := 1 << max(0, attempt-1)
	if sec > 8 {
		sec = 8
	}
	return time.Duration(sec) * time.Second
}

func sleepInterruptible(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func computeFileMD5(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	buf := make([]byte, 4*1024*1024)
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, err := f.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// --- Stage 4: Additional Assets ---

func (m *Manager) runAdditionalAssets(ctx context.Context, t *Task, gen int64) {
	snap := m.cfg.Snapshot()
	dir := t.TargetDir()
	base := t.BaseName
	ep := t.Episode
	opts := t.Options

	var extraFiles []string
	var subTracks []additional.SubtitleTrackInfo
	var downloadedSubs []additional.SubtitleTrackInfo
	var coverFile, chapterFile string

	// 1. Danmaku
	if opts.Types.Has(TypeDanmaku) && ep.CID > 0 {
		elems, err := additional.FetchDanmaku(ctx, m.client, ep.CID, ep.Duration)
		if err != nil {
			m.logf("WARN", "弹幕获取失败 [%s]: %v", t.Title, err)
		} else if len(elems) > 0 {
			if p, serr := additional.SaveDanmaku(dir, base, ep.CID, elems, opts.DanmakuType, opts.DanmakuSuffixMode, opts.CustomDanmakuSuffix, snap.DanmakuStyle); serr == nil && p != "" {
				extraFiles = append(extraFiles, p)
				if opts.EmbedDanmaku && strings.EqualFold(opts.DanmakuType, "ass") {
					subTracks = append(subTracks, additional.SubtitleTrackInfo{
						File:     p,
						Title:    "弹幕",
						Language: "chi",
						Kind:     "danmaku",
					})
				}
			}
		}
	}

	// 2. Shared PlayerV2 (Subtitles + Chapters) — soft fail on anti-bot
	var pv2 *additional.PlayerV2Data
	if (opts.Types.Has(TypeSubtitle) || opts.Types.Has(TypeChapter)) && ep.CID > 0 {
		data, err := additional.FetchPlayerV2(ctx, m.client, ep)
		if err != nil {
			m.logf("WARN", "字幕/章节接口请求失败 [%s]（已跳过）: %v", t.Title, err)
		} else {
			pv2 = data
		}
	}

	if opts.Types.Has(TypeSubtitle) && pv2 != nil {
		tracks, err := additional.DownloadSubtitles(ctx, m.client, dir, base, pv2, opts.SubtitleType, opts.SubtitleFilterEnabled, opts.SubtitleLanguages, snap.SubtitleStyle)
		if err != nil {
			m.logf("WARN", "字幕下载失败 [%s]: %v", t.Title, err)
		} else {
			for _, tr := range tracks {
				extraFiles = append(extraFiles, tr.File)
				downloadedSubs = append(downloadedSubs, tr)
				if opts.EmbedSubtitle && strings.EqualFold(opts.SubtitleType, "ass") {
					subTracks = append(subTracks, tr)
				}
			}
		}
	}

	if opts.Types.Has(TypeChapter) && pv2 != nil && (opts.MergeVideoAudio || t.VideoPartsCount > 0) {
		if p, err := additional.WriteChaptersMetadata(dir, t.ID, pv2.ViewPoints, ep.Duration); err == nil && p != "" {
			chapterFile = p
		}
	}

	// 3. Cover
	if opts.Types.Has(TypeCover) && ep.Cover != "" {
		if p, err := additional.DownloadCover(ctx, m.client, dir, base, ep.Cover, opts.CoverType); err != nil {
			m.logf("WARN", "封面下载失败 [%s]: %v", t.Title, err)
		} else if p != "" {
			coverFile = p
			extraFiles = append(extraFiles, p)
		}
	}

	// 4. Metadata (NFO / JSON)
	if opts.Types.Has(TypeMetadata) {
		if files, err := additional.WriteMetadata(ctx, m.client, dir, base, ep, opts.MetadataType); err != nil {
			m.logf("WARN", "元数据写入失败 [%s]: %v", t.Title, err)
		} else {
			extraFiles = append(extraFiles, files...)
		}
	}

	m.mu.Lock()
	if t.gen == gen {
		t.AdditionalFiles = extraFiles
		t.SubtitleTracks = subTracks
		t.DownloadedSubtitles = downloadedSubs
		t.CoverFile = coverFile
		t.ChapterFile = chapterFile
	}
	m.mu.Unlock()
}

// --- Stage 5: FFmpeg Muxing & Finalize ---

func (m *Manager) runMergeTask(ctx context.Context, t *Task, gen int64) {
	defer m.schedule()

	snap := m.cfg.Snapshot()
	dir := t.TargetDir()
	base := t.BaseName
	opts := t.Options
	needVideo := opts.Types.Has(TypeVideo)
	needAudio := opts.Types.Has(TypeAudio)

	// Additional-only task (no media streams)
	if !needVideo && !needAudio {
		out := dir
		if len(t.AdditionalFiles) > 0 {
			out = t.AdditionalFiles[0]
		}
		m.completeTask(t, gen, out, nil)
		return
	}

	ffBin, ffErr := ffmpeg.FindExecutable(snap.FFmpegPath)

	progressCB := func(pct int) {
		m.mu.Lock()
		if t.gen == gen {
			t.Progress = pct
		}
		m.mu.Unlock()
		if m.onChange != nil {
			m.onChange()
		}
	}

	var finalFiles []string
	var mainOutput string

	switch {
	// Audio-only (or M4A)
	case !needVideo && needAudio:
		audioTemp := filepath.Join(dir, t.Files["audio"].TempName)
		aext := t.Files["audio"].Ext
		if aext == "" {
			aext = "m4a"
		}
		if opts.M4AToMP3 && aext == "m4a" {
			if ffErr != nil {
				m.handleTaskFailure(t, gen, ffErr, false, true)
				return
			}
			m.setTaskState(t, gen, StatusConverting, "正在转换为 MP3…")
			tmpOut := filepath.Join(dir, fmt.Sprintf("output_%s.mp3", t.ID))
			if err := ffmpeg.Run(ctx, ffBin, dir, ffmpeg.BuildM4AToMP3Args(audioTemp, tmpOut), float64(t.Episode.Duration), progressCB); err != nil {
				m.handleTaskFailure(t, gen, err, false, true)
				return
			}
			dst, err := SafeRename(tmpOut, filepath.Join(dir, base+".mp3"), snap.FileConflictMode)
			if err != nil {
				m.handleTaskFailure(t, gen, err, false, true)
				return
			}
			_ = os.Remove(audioTemp)
			mainOutput = dst
			finalFiles = append(finalFiles, dst)
		} else if t.MediaType == bilibili.MediaDASH && ffErr == nil {
			m.setTaskState(t, gen, StatusConverting, "正在封装音频…")
			tmpOut := filepath.Join(dir, fmt.Sprintf("remux_%s.%s", t.ID, aext))
			if err := ffmpeg.Run(ctx, ffBin, dir, ffmpeg.BuildRemuxAudioArgs(audioTemp, tmpOut, aext), float64(t.Episode.Duration), progressCB); err != nil {
				m.handleTaskFailure(t, gen, err, false, true)
				return
			}
			dst, err := SafeRename(tmpOut, filepath.Join(dir, base+"."+aext), snap.FileConflictMode)
			if err != nil {
				m.handleTaskFailure(t, gen, err, false, true)
				return
			}
			_ = os.Remove(audioTemp)
			mainOutput = dst
			finalFiles = append(finalFiles, dst)
		} else {
			dst, err := SafeRename(audioTemp, filepath.Join(dir, base+"."+aext), snap.FileConflictMode)
			if err != nil {
				m.handleTaskFailure(t, gen, err, false, true)
				return
			}
			mainOutput = dst
			finalFiles = append(finalFiles, dst)
		}

	// Video-only (no audio)
	case needVideo && !needAudio && t.MediaType == bilibili.MediaDASH:
		vTemp := filepath.Join(dir, t.Files["video"].TempName)
		dst, err := SafeRename(vTemp, filepath.Join(dir, base+".mp4"), snap.FileConflictMode)
		if err != nil {
			m.handleTaskFailure(t, gen, err, false, true)
			return
		}
		mainOutput = dst
		finalFiles = append(finalFiles, dst)

	// DASH video + audio (keep separate without merge)
	case t.MediaType == bilibili.MediaDASH && !opts.MergeVideoAudio:
		if vfp := t.Files["video"]; vfp != nil {
			dst, err := SafeRename(filepath.Join(dir, vfp.TempName), filepath.Join(dir, base+".mp4"), snap.FileConflictMode)
			if err == nil {
				mainOutput = dst
				finalFiles = append(finalFiles, dst)
			}
		}
		if afp := t.Files["audio"]; afp != nil {
			src := filepath.Join(dir, afp.TempName)
			aext := afp.Ext
			if ffErr == nil {
				tmpOut := filepath.Join(dir, fmt.Sprintf("remux_%s.%s", t.ID, aext))
				if ffmpeg.Run(ctx, ffBin, dir, ffmpeg.BuildRemuxAudioArgs(src, tmpOut, aext), float64(t.Episode.Duration), progressCB) == nil {
					_ = os.Remove(src)
					src = tmpOut
				}
			}
			if dst, err := SafeRename(src, filepath.Join(dir, base+"."+aext), snap.FileConflictMode); err == nil {
				if mainOutput == "" {
					mainOutput = dst
				}
				finalFiles = append(finalFiles, dst)
			}
		}

	// DASH merge OR FLV/MP4 concat/remux
	default:
		if ffErr != nil {
			m.handleTaskFailure(t, gen, ffErr, false, true)
			return
		}
		m.setTaskState(t, gen, StatusMerging, "正在使用 FFmpeg 混流封装…")
		ext := opts.VideoContainer
		if ext != "mkv" {
			ext = "mp4"
		}
		tmpOut := filepath.Join(dir, fmt.Sprintf("output_%s.%s", t.ID, ext))

		coverPath := ""
		if opts.AttachCover && t.CoverFile != "" && !strings.EqualFold(opts.CoverType, "avif") {
			coverPath = t.CoverFile
		}

		mergeOpts := ffmpeg.MergeOptions{
			WorkDir:      dir,
			OutputFile:   tmpOut,
			VideoCodecID: t.ActualCodecID,
			CoverFile:    coverPath,
			ChapterFile:  t.ChapterFile,
			Subtitles:    t.SubtitleTracks,
			DurationSec:  float64(t.Episode.Duration),
		}
		if t.MediaType == bilibili.MediaDASH {
			mergeOpts.VideoInput = filepath.Join(dir, t.Files["video"].TempName)
			if afp := t.Files["audio"]; afp != nil {
				mergeOpts.AudioInput = filepath.Join(dir, afp.TempName)
			}
		} else {
			for i := 0; i < t.VideoPartsCount; i++ {
				if fp := t.Files[fmt.Sprintf("video_part_%d", i)]; fp != nil {
					mergeOpts.ConcatList = append(mergeOpts.ConcatList, filepath.Join(dir, fp.TempName))
				}
			}
			if len(mergeOpts.ConcatList) == 1 {
				mergeOpts.VideoInput = mergeOpts.ConcatList[0]
				mergeOpts.ConcatList = nil
			}
		}

		args, concatListFile, err := ffmpeg.BuildMergeArgs(mergeOpts)
		if err != nil {
			m.handleTaskFailure(t, gen, err, false, true)
			return
		}
		if concatListFile != "" {
			defer os.Remove(concatListFile)
		}

		if err := ffmpeg.Run(ctx, ffBin, dir, args, float64(t.Episode.Duration), progressCB); err != nil {
			_ = os.Remove(tmpOut)
			m.handleTaskFailure(t, gen, err, false, true)
			return
		}

		dst, err := SafeRename(tmpOut, filepath.Join(dir, base+"."+ext), snap.FileConflictMode)
		if err != nil {
			m.handleTaskFailure(t, gen, err, false, true)
			return
		}
		mainOutput = dst
		finalFiles = append(finalFiles, dst)

		// Post-merge cleanup
		if opts.KeepOriginalFiles && t.MediaType == bilibili.MediaDASH {
			if vfp := t.Files["video"]; vfp != nil {
				if vd, err := SafeRename(filepath.Join(dir, vfp.TempName), filepath.Join(dir, base+"_video.m4s"), snap.FileConflictMode); err == nil {
					finalFiles = append(finalFiles, vd)
				}
			}
			if afp := t.Files["audio"]; afp != nil {
				if ad, err := SafeRename(filepath.Join(dir, afp.TempName), filepath.Join(dir, base+"_audio."+afp.Ext), snap.FileConflictMode); err == nil {
					finalFiles = append(finalFiles, ad)
				}
			}
		} else {
			cleanupFiles(dir, t.TempFiles)
		}

		if t.ChapterFile != "" {
			_ = os.Remove(t.ChapterFile)
		}
		if coverPath != "" && opts.DeleteCoverAfterAttach {
			_ = os.Remove(coverPath)
			t.AdditionalFiles = slices.DeleteFunc(t.AdditionalFiles, func(p string) bool { return p == coverPath })
		}
		if ext == "mkv" {
			for _, tr := range t.SubtitleTracks {
				if (tr.Kind == "danmaku" && opts.DeleteDanmakuAfter) || (tr.Kind == "subtitle" && opts.DeleteSubtitleAfter) {
					_ = os.Remove(tr.File)
					t.AdditionalFiles = slices.DeleteFunc(t.AdditionalFiles, func(p string) bool { return p == tr.File })
					if tr.Kind == "subtitle" {
						t.DownloadedSubtitles = slices.DeleteFunc(t.DownloadedSubtitles, func(s additional.SubtitleTrackInfo) bool { return s.File == tr.File })
					}
				}
			}
		}
	}

	m.completeTask(t, gen, mainOutput, finalFiles)
}

func (m *Manager) completeTask(t *Task, gen int64, mainOutput string, finalFiles []string) {
	var snapshot Task
	m.mu.Lock()
	if t.gen != gen || m.shuttingDn {
		m.mu.Unlock()
		return
	}
	t.Status = StatusCompleted
	t.StatusText = "下载完成"
	t.Progress = 100
	t.SpeedBps = 0
	t.ETASec = 0
	t.CompletedAt = time.Now().Unix()
	t.OutputPath = mainOutput
	t.FinalFiles = finalFiles
	t.TempFiles = nil
	t.cancel = nil

	for i, cur := range m.active {
		if cur.ID == t.ID {
			m.active = append(m.active[:i], m.active[i+1:]...)
			break
		}
	}
	// Prepend to completed list (newest first)
	m.completed = append([]*Task{t}, m.completed...)
	snapshot = t.CloneSnapshot()
	m.mu.Unlock()

	m.logf("INFO", "任务完成: %s -> %s", snapshot.Title, snapshot.OutputPath)
	m.persistNow()
	if m.onChange != nil {
		m.onChange()
	}
	if m.onComplete != nil {
		m.onComplete(snapshot)
	}
}

func (m *Manager) setTaskState(t *Task, gen int64, status Status, text string) {
	m.mu.Lock()
	if t.gen == gen && !m.shuttingDn {
		t.Status = status
		t.StatusText = text
	}
	m.mu.Unlock()
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) handleTaskFailure(t *Task, gen int64, err error, retryable bool, isFFmpeg bool) {
	if errors.Is(err, context.Canceled) {
		return
	}
	snap := m.cfg.Snapshot()

	m.mu.Lock()
	if t.gen != gen || m.shuttingDn {
		m.mu.Unlock()
		return
	}
	t.SpeedBps = 0
	t.ETASec = 0
	t.cancel = nil
	t.ErrorMsg = err.Error()

	if isFFmpeg {
		t.Status = StatusFFmpegFailed
		t.StatusText = "混流失败: " + err.Error()
		m.mu.Unlock()
		m.logf("ERROR", "任务混流失败 [%s]: %v", t.Title, err)
		m.persistNow()
		if m.onChange != nil {
			m.onChange()
		}
		return
	}

	t.Status = StatusFailed
	if retryable && snap.AutoRetryEnabled {
		if t.DownloadedSize != t.RetryBaseline {
			t.RetryCount = 0
			t.RetryBaseline = t.DownloadedSize
		}
		if t.RetryCount < snap.AutoRetryMaxCount {
			t.RetryCount++
			delay := min(30*(1<<(t.RetryCount-1)), 300)
			t.RetryCountdown = delay
			t.StatusText = fmt.Sprintf("下载失败，%d 秒后自动重试 (%d/%d)", delay, t.RetryCount, snap.AutoRetryMaxCount)
			m.mu.Unlock()
			m.logf("WARN", "任务失败将自动重试 [%s] (%d/%d): %v", t.Title, t.RetryCount, snap.AutoRetryMaxCount, err)
			m.persistNow()
			if m.onChange != nil {
				m.onChange()
			}
			return
		}
	}
	t.StatusText = "下载失败: " + err.Error()
	m.mu.Unlock()
	m.logf("ERROR", "任务失败 [%s]: %v", t.Title, err)
	m.persistNow()
	if m.onChange != nil {
		m.onChange()
	}
}

func cleanupFiles(dir string, relNames []string) {
	for _, name := range relNames {
		if name != "" {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

func newTaskID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
