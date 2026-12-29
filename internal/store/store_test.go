package store

import (
	"testing"
)

func TestParseHistoryDirectAndIndirect(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	directURL := "https://www.bilibili.com/video/BV1Direct1111"
	indirectURL := "https://space.bilibili.com/946974"

	s.AddParseHistoryEntry("直接解析视频", directURL, "投稿视频", false)
	s.AddParseHistoryEntry("间接空间页面", indirectURL, "UP主空间", true)

	all := s.ListParseHistory()
	if len(all) != 2 {
		t.Fatalf("ListParseHistory len = %d, want 2", len(all))
	}
	direct := s.ListDirectParseHistory()
	if len(direct) != 1 || direct[0].URL != directURL {
		t.Fatalf("ListDirectParseHistory = %+v, want only %s", direct, directURL)
	}

	// Indirectly revisiting an existing direct URL preserves direct status.
	s.AddParseHistoryEntry("直接解析视频（重访）", directURL, "投稿视频", true)
	direct = s.ListDirectParseHistory()
	if len(direct) != 1 || direct[0].URL != directURL || direct[0].Indirect {
		t.Fatalf("expected direct URL preserved after indirect revisit, got %+v", direct)
	}

	// Directly pasting a previously indirect URL upgrades it to direct.
	s.AddParseHistoryEntry("空间页面（直接粘贴）", indirectURL, "UP主空间", false)
	direct = s.ListDirectParseHistory()
	if len(direct) != 2 {
		t.Fatalf("expected upgraded indirect URL in direct list, got %+v", direct)
	}

	// Add a new indirect entry and verify ClearDirectParseHistory preserves it.
	extraIndirect := "https://space.bilibili.com/123456"
	s.AddParseHistoryEntry("其他UP空间", extraIndirect, "UP主空间", true)
	s.ClearDirectParseHistory()
	if got := s.ListDirectParseHistory(); len(got) != 0 {
		t.Fatalf("expected direct history cleared, got %+v", got)
	}
	all = s.ListParseHistory()
	if len(all) != 1 || all[0].URL != extraIndirect || !all[0].Indirect {
		t.Fatalf("expected only indirect entry preserved after ClearDirectParseHistory, got %+v", all)
	}

	// Reload from disk and verify Indirect flag persisted.
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if got := reloaded.ListDirectParseHistory(); len(got) != 0 {
		t.Fatalf("reloaded ListDirectParseHistory = %+v, want empty", got)
	}
	all = reloaded.ListParseHistory()
	if len(all) != 1 || all[0].URL != extraIndirect || !all[0].Indirect {
		t.Fatalf("reloaded ListParseHistory = %+v, want only indirect %s", all, extraIndirect)
	}
}
