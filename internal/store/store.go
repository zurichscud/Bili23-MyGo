package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// ParseHistoryEntry records a previously parsed Bilibili link.
type ParseHistoryEntry struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	Category  string `json:"category"`
	CreatedAt int64  `json:"createdAt"`
	Indirect  bool   `json:"indirect,omitempty"`
}

// HistoryRecord tracks a completed or active task's dedup metadata.
type HistoryRecord struct {
	TaskID string `json:"taskId"`
	HashID string `json:"hashId"`
	BVID   string `json:"bvid"`
	CID    int64  `json:"cid"`
}

// Store persists active tasks, completed tasks, and parse history atomically as JSON files (zero CGO).
type Store struct {
	mu  sync.RWMutex
	dir string

	parseHistory []ParseHistoryEntry
	hashIndex    map[string]map[string]bool // hashID -> set of taskIDs
	bvidParts    map[string]map[int64]bool  // bvid -> set of CIDs
}

const maxParseHistory = 100

// Open initializes a Store rooted at dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{
		dir:       dir,
		hashIndex: map[string]map[string]bool{},
		bvidParts: map[string]map[int64]bool{},
	}
	s.loadParseHistory()
	return s, nil
}

func (s *Store) writeAtomic(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(s.dir, name)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) readJSON(name string, out any) error {
	b, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// SaveTasks persists active or completed task slices atomically.
func (s *Store) SaveTasks(filename string, tasks any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeAtomic(filename, tasks)
}

// LoadTasks reads persisted task slices from filename.
func (s *Store) LoadTasks(filename string, out any) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	err := s.readJSON(filename, out)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// RebuildDedupIndex indexes all active and completed tasks for O(1) duplicate download checks.
func (s *Store) RebuildDedupIndex(records []HistoryRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hashIndex = map[string]map[string]bool{}
	s.bvidParts = map[string]map[int64]bool{}
	for _, r := range records {
		s.addRecordLocked(r)
	}
}

// AddDedupRecord registers a single task into the dedup index.
func (s *Store) AddDedupRecord(r HistoryRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addRecordLocked(r)
}

func (s *Store) addRecordLocked(r HistoryRecord) {
	if r.HashID != "" {
		if s.hashIndex[r.HashID] == nil {
			s.hashIndex[r.HashID] = map[string]bool{}
		}
		s.hashIndex[r.HashID][r.TaskID] = true
	}
	if r.BVID != "" {
		if s.bvidParts[r.BVID] == nil {
			s.bvidParts[r.BVID] = map[int64]bool{}
		}
		s.bvidParts[r.BVID][r.CID] = true
	}
}

// RemoveDedupTask removes a task from the hash index.
func (s *Store) RemoveDedupTask(taskID, hashID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if set, ok := s.hashIndex[hashID]; ok {
		delete(set, taskID)
		if len(set) == 0 {
			delete(s.hashIndex, hashID)
		}
	}
}

// HasHashID reports whether hashID exists in either active or completed downloads.
func (s *Store) HasHashID(hashID string) bool {
	if hashID == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.hashIndex[hashID]) > 0
}

// PartCountByBVID returns how many distinct parts/CIDs of bvid exist in download history.
func (s *Store) PartCountByBVID(bvid string) int {
	if bvid == "" {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.bvidParts[bvid])
}

// --- Parse History ---

func (s *Store) loadParseHistory() {
	var list []ParseHistoryEntry
	if err := s.readJSON("parse_history.json", &list); err == nil {
		s.parseHistory = list
	}
}

// AddParseHistory upserts a URL into parse history as a direct entry, keeping newest first.
func (s *Store) AddParseHistory(title, rawURL, category string) {
	s.AddParseHistoryEntry(title, rawURL, category, false)
}

// AddParseHistoryEntry upserts a URL into parse history, keeping direct and indirect entries
// independently capped at 100 and preserving direct status when an existing direct URL is revisited indirectly.
func (s *Store) AddParseHistoryEntry(title, rawURL, category string, indirect bool) {
	if rawURL == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	effectiveIndirect := indirect
	if effectiveIndirect {
		for _, e := range s.parseHistory {
			if e.URL == rawURL && !e.Indirect {
				effectiveIndirect = false
				break
			}
		}
	}
	filtered := make([]ParseHistoryEntry, 0, len(s.parseHistory)+1)
	filtered = append(filtered, ParseHistoryEntry{
		ID:        time.Now().Format("20060102150405.000000000"),
		Title:     title,
		URL:       rawURL,
		Category:  category,
		CreatedAt: time.Now().Unix(),
		Indirect:  effectiveIndirect,
	})
	directCount, indirectCount := 0, 0
	if effectiveIndirect {
		indirectCount = 1
	} else {
		directCount = 1
	}
	for _, e := range s.parseHistory {
		if e.URL == rawURL {
			continue
		}
		if e.Indirect {
			if indirectCount >= maxParseHistory {
				continue
			}
			indirectCount++
		} else {
			if directCount >= maxParseHistory {
				continue
			}
			directCount++
		}
		filtered = append(filtered, e)
	}
	s.parseHistory = filtered
	_ = s.writeAtomic("parse_history.json", s.parseHistory)
}

// ListParseHistory returns a snapshot of all parse history sorted newest first.
func (s *Store) ListParseHistory() []ParseHistoryEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := append([]ParseHistoryEntry(nil), s.parseHistory...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// ListDirectParseHistory returns only directly pasted/typed parse history entries sorted newest first.
func (s *Store) ListDirectParseHistory() []ParseHistoryEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ParseHistoryEntry, 0, len(s.parseHistory))
	for _, e := range s.parseHistory {
		if !e.Indirect {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// ClearDirectParseHistory removes only direct parse history entries, preserving indirect ones.
func (s *Store) ClearDirectParseHistory() {
	s.mu.Lock()
	defer s.mu.Unlock()
	var kept []ParseHistoryEntry
	for _, e := range s.parseHistory {
		if e.Indirect {
			kept = append(kept, e)
		}
	}
	s.parseHistory = kept
	_ = s.writeAtomic("parse_history.json", s.parseHistory)
}

// DeleteParseHistory removes a single history entry by ID.
func (s *Store) DeleteParseHistory(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.parseHistory[:0]
	for _, e := range s.parseHistory {
		if e.ID != id {
			out = append(out, e)
		}
	}
	s.parseHistory = out
	_ = s.writeAtomic("parse_history.json", s.parseHistory)
}

// ClearParseHistory removes all parse history entries.
func (s *Store) ClearParseHistory() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.parseHistory = nil
	_ = s.writeAtomic("parse_history.json", s.parseHistory)
}
