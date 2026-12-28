package download

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"bili23-mygo/internal/bilibili"
	"bili23-mygo/internal/config"
	"bili23-mygo/internal/store"
)

func TestSegmentedRangeDownloadAndETagVerify(t *testing.T) {
	// 5 MiB payload so 4 MiB chunk size splits into 2 concurrent chunks.
	payload := bytes.Repeat([]byte("BILI23MYGO123456"), (5*1024*1024)/16)
	sum := md5.Sum(payload)
	etag := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if !strings.HasPrefix(rng, "bytes=") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		parts := strings.Split(strings.TrimPrefix(rng, "bytes="), "-")
		start, _ := strconv.Atoi(parts[0])
		end, _ := strconv.Atoi(parts[1])
		if end >= len(payload) {
			end = len(payload) - 1
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("ETag", `"`+etag+`"`)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[start : end+1])
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := config.Load(dir)
	cfg.DownloadPath = dir
	cfg.ProxyMode = config.ProxyDisabled
	client := bilibili.NewClient(cfg)
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	mgr := NewManager(client, cfg, st, nil, nil, nil)
	defer mgr.Shutdown()

	fp := &FileProgress{
		Key:          "video",
		TempName:     "video_test.m4s",
		Ext:          "m4s",
		ResolvedURL:  srv.URL,
		FileSize:     int64(len(payload)),
		ChunkSize:    defaultChunkSize,
		TotalChunks:  2,
		ChunkOffsets: map[int]int64{},
	}
	task := &Task{
		ID:      "test1",
		Episode: &bilibili.Episode{URL: "https://www.bilibili.com/video/BV1xx411c7mD"},
		Files:   map[string]*FileProgress{"video": fp},
	}

	if derr, _ := mgr.downloadSingleFile(context.Background(), srv.Client(), task, fp, dir, 4, true); derr != nil {
		t.Fatalf("downloadSingleFile failed: %v", derr)
	}
	gotBytes, err := os.ReadFile(filepath.Join(dir, fp.TempName))
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("downloaded content mismatch (%d vs %d bytes)", len(gotBytes), len(payload))
	}
	if fp.ETagMD5 != etag {
		t.Fatalf("ETag MD5 not captured: got %q want %q", fp.ETagMD5, etag)
	}
}

func TestSafeRenameConflictModes(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "video.mp4")
	_ = os.WriteFile(existing, []byte("old"), 0o644)

	src1 := filepath.Join(dir, "tmp1.mp4")
	_ = os.WriteFile(src1, []byte("new1"), 0o644)
	dst1, err := SafeRename(src1, existing, config.ConflictAutoRename)
	if err != nil || filepath.Base(dst1) != "video (1).mp4" {
		t.Fatalf("auto-rename got (%q, %v), want video (1).mp4", dst1, err)
	}

	src2 := filepath.Join(dir, "tmp2.mp4")
	_ = os.WriteFile(src2, []byte("new2"), 0o644)
	dst2, err := SafeRename(src2, existing, config.ConflictOverwrite)
	if err != nil || dst2 != existing {
		t.Fatalf("overwrite got (%q, %v)", dst2, err)
	}
	b, _ := os.ReadFile(existing)
	if string(b) != "new2" {
		t.Fatalf("overwrite content = %q, want new2", string(b))
	}
}

func TestDiscoverSubtitlesAndGroupBatchControls(t *testing.T) {
	dir := t.TempDir()
	srtFile := filepath.Join(dir, "ep1.字幕.zh-CN.srt")
	lrcFile := filepath.Join(dir, "ep1.字幕.en-US.lrc")
	dmFile := filepath.Join(dir, "ep1.弹幕.ass")
	_ = os.WriteFile(srtFile, []byte("1\n00:00:01,000 --> 00:00:03,000\n你好\n"), 0o644)
	_ = os.WriteFile(lrcFile, []byte("[00:01.00]Hello\n"), 0o644)
	_ = os.WriteFile(dmFile, []byte("[Events]\n"), 0o644)

	task := &Task{
		ID:              "t-sub",
		DownloadDir:     dir,
		BaseName:        "ep1",
		AdditionalFiles: []string{dmFile, srtFile},
	}
	subs := DiscoverSubtitles(task)
	if len(subs) != 2 {
		t.Fatalf("DiscoverSubtitles found %d tracks, want 2 (got %+v)", len(subs), subs)
	}
	for _, s := range subs {
		if strings.Contains(s.File, "弹幕") {
			t.Fatalf("danmaku file should not be treated as subtitle: %+v", s)
		}
	}

	// Verify atomic group batch controls (PauseTasks / RemoveActiveTasks / RemoveCompletedTasks)
	cfg := config.Load(dir)
	cfg.DownloadPath = dir
	cfg.ProxyMode = config.ProxyDisabled
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	_ = st.SaveTasks("tasks.json", []*Task{
		{ID: "p1", Title: "P1", Status: StatusPaused, DownloadDir: dir},
		{ID: "p2", Title: "P2", Status: StatusPaused, DownloadDir: dir},
		{ID: "other", Title: "Other", Status: StatusPaused, DownloadDir: dir},
	})
	_ = st.SaveTasks("completed.json", []*Task{
		{ID: "c1", Title: "C1", Status: StatusCompleted, DownloadDir: dir},
		{ID: "c2", Title: "C2", Status: StatusCompleted, DownloadDir: dir},
		{ID: "c3", Title: "C3", Status: StatusCompleted, DownloadDir: dir},
	})
	mgr := NewManager(bilibili.NewClient(cfg), cfg, st, nil, nil, nil)
	defer mgr.Shutdown()

	mgr.RemoveActiveTasks([]string{"p1", "p2"}, false)
	mgr.RemoveCompletedTasks([]string{"c1", "c2"}, false)
	act, comp := mgr.Snapshots()
	if len(act) != 1 || act[0].ID != "other" {
		t.Fatalf("active after group remove = %+v, want [other]", act)
	}
	if len(comp) != 1 || comp[0].ID != "c3" {
		t.Fatalf("completed after group remove = %+v, want [c3]", comp)
	}
}
