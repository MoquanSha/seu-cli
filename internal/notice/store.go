package notice

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	stateVersion   = 1
	stateFileName  = "notices.json"
	retentionDays  = 400
	maxStoredItems = 5000
)

type sourceState struct {
	LastSync string `json:"last_sync"`
	State    string `json:"state"`
	Message  string `json:"message,omitempty"`
	Count    int    `json:"count"`
}

type state struct {
	Version int                    `json:"version"`
	Updated string                 `json:"updated"`
	Sources map[string]sourceState `json:"sources"`
	Items   []Item                 `json:"items"`
}

// Store 是本地通知状态：哪些条目见过、每个源上次采集结果如何。
type Store struct {
	dir string
}

// StateDir 返回状态目录。SEU_CLI_STATE_DIR 可覆盖，便于测试与多配置并存。
func StateDir() string {
	if dir := strings.TrimSpace(os.Getenv("SEU_CLI_STATE_DIR")); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "seu-cli")
	}
	return filepath.Join(home, ".seu-cli")
}

// Open 打开状态目录；目录不存在时在首次保存时创建。
func Open(dir string) *Store {
	if strings.TrimSpace(dir) == "" {
		dir = StateDir()
	}
	return &Store{dir: dir}
}

// Path 返回状态文件路径。
func (s *Store) Path() string { return filepath.Join(s.dir, stateFileName) }

// Load 读取状态；文件不存在视为空状态。
func (s *Store) Load() (*state, error) {
	raw, err := os.ReadFile(s.Path())
	if err != nil {
		if os.IsNotExist(err) {
			return &state{Version: stateVersion, Sources: map[string]sourceState{}}, nil
		}
		return nil, fmt.Errorf("读取通知状态: %w", err)
	}
	var loaded state
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return nil, fmt.Errorf("解析通知状态 %s: %w", s.Path(), err)
	}
	if loaded.Sources == nil {
		loaded.Sources = map[string]sourceState{}
	}
	loaded.Version = stateVersion
	return &loaded, nil
}

// Save 原子写入状态文件。通知里可能有学号、金额等个人信息，目录与文件都只给本人可读。
func (s *Store) Save(current *state) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("创建状态目录: %w", err)
	}
	current.Version = stateVersion
	current.Updated = time.Now().Format(time.RFC3339)
	encoded, err := json.Marshal(current)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(s.dir, stateFileName+".*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时通知状态: %w", err)
	}
	temporary := file.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(temporary)
		}
	}()
	if _, err := file.Write(append(encoded, '\n')); err != nil {
		_ = file.Close()
		return fmt.Errorf("写入通知状态: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("关闭通知状态: %w", err)
	}
	if err := os.Rename(temporary, s.Path()); err != nil {
		return fmt.Errorf("替换通知状态: %w", err)
	}
	cleanup = false
	return nil
}

// Merge 把一次采集并入状态，返回本次新增的条目。
func (st *state) Merge(results []Result, now time.Time) []Item {
	if st.Sources == nil {
		st.Sources = map[string]sourceState{}
	}
	index := map[string]int{}
	for position, item := range st.Items {
		index[item.ID] = position
	}
	var added []Item
	stamp := now.Format(time.RFC3339)
	for _, result := range results {
		st.Sources[result.SourceID] = sourceState{
			LastSync: stamp, State: result.State, Message: result.Message, Count: result.Count,
		}
		for _, item := range result.Items {
			if position, known := index[item.ID]; known {
				st.Items[position].Title = item.Title
				st.Items[position].Date = item.Date
				st.Items[position].DateSource = item.DateSource
				continue
			}
			item.FirstSeen = stamp
			index[item.ID] = len(st.Items)
			st.Items = append(st.Items, item)
			added = append(added, item)
		}
	}
	st.prune(now)
	slices.SortFunc(added, func(a, b Item) int {
		if a.Date != b.Date {
			return strings.Compare(b.Date, a.Date)
		}
		return strings.Compare(a.Title, b.Title)
	})
	return added
}

// prune 丢掉过旧条目并限制总量，避免状态文件无限增长。
func (st *state) prune(now time.Time) {
	cutoff := now.AddDate(0, 0, -retentionDays).Format("2006-01-02")
	kept := st.Items[:0]
	for _, item := range st.Items {
		firstSeen := ""
		if len(item.FirstSeen) >= 10 {
			firstSeen = item.FirstSeen[:10]
		}
		if item.Date != "" && item.Date < cutoff && firstSeen != "" && firstSeen < cutoff {
			continue
		}
		kept = append(kept, item)
	}
	st.Items = kept
	slices.SortFunc(st.Items, func(a, b Item) int {
		if a.Date != b.Date {
			return strings.Compare(b.Date, a.Date)
		}
		return strings.Compare(a.Title, b.Title)
	})
	if len(st.Items) > maxStoredItems {
		st.Items = st.Items[:maxStoredItems]
	}
}
