// Package notice 抓取并归一化东南大学公开通知、讲座与公告信息。
//
// 这一层只读公开网页，不使用校园登录会话：通知的可用性不能依赖本人会话，
// 也不能因为高频轮询去碰门户风控。读取失败一律显式报状态，不返回空列表。
package notice

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

//go:embed sources/*.json
var embeddedSources embed.FS

var (
	defaultSourcesOnce sync.Once
	defaultSources     []Source
	defaultSourcesErr  error
)

// Categories 是通知分类词表。新增分类必须同时改这里，避免各批次各写各的。
var Categories = []string{
	"讲座", "教务", "研究生", "学生", "就业", "图书",
	"后勤", "保卫", "财务", "国际", "学院", "学校", "其他",
}

const (
	// EvidenceRead 表示该源已经用本 CLI 实测抓到过条目。
	EvidenceRead = "cli_read"
	// EvidenceSeen 表示只确认入口存在，尚未实测抓取。
	EvidenceSeen = "entry_seen"
)

// Source 是一个公开通知列表页。
type Source struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Site     string `json:"site,omitempty"`
	URL      string `json:"url"`
	// Pages 与 PageTemplate 用于翻页。PageTemplate 必须含 {n}，n 从 2 开始。
	Pages        int    `json:"pages,omitempty"`
	PageTemplate string `json:"page_template,omitempty"`
	// HrefPattern 覆盖默认的文章链接判定，只保留匹配的链接。
	HrefPattern string `json:"href_pattern,omitempty"`
	// MaxItems 限制单个源最多保留的条目数（按日期从新到旧），用于单页条目过多的归档型栏目。
	MaxItems int `json:"max_items,omitempty"`
	// AllowHosts 放行 seu.edu.cn 之外的详情域名，例如学院讲座只发在微信公众号时。
	AllowHosts []string `json:"allow_hosts,omitempty"`
	// 以下字段只用于 JSON 接口型通知源（format 为 json）。
	Format      string            `json:"format,omitempty"`
	ItemsPath   string            `json:"items_path,omitempty"`
	TitleField  string            `json:"title_field,omitempty"`
	DateField   string            `json:"date_field,omitempty"`
	URLField    string            `json:"url_field,omitempty"`
	URLTemplate string            `json:"url_template,omitempty"`
	IDField     string            `json:"id_field,omitempty"`
	Method      string            `json:"method,omitempty"`
	Form        map[string]string `json:"form,omitempty"`
	Encoding    string            `json:"encoding,omitempty"`
	Evidence    string            `json:"evidence"`
	Note        string            `json:"note,omitempty"`
	Tags        []string          `json:"tags,omitempty"`

	href *regexp.Regexp
}

type sourceFile struct {
	Batch   string   `json:"batch"`
	Sources []Source `json:"sources"`
}

// Item 是一条归一化后的通知。
type Item struct {
	ID         string `json:"id"`
	Source     string `json:"source"`
	SourceName string `json:"source_name"`
	Category   string `json:"category"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Date       string `json:"date"`
	// DateSource 说明日期来自页面文字（text）还是链接路径（url）。
	DateSource string `json:"date_source"`
	FirstSeen  string `json:"first_seen,omitempty"`
	// AlsoIn 列出同一篇文章同时出现的其他通知源，用于跨源去重后的溯源。
	AlsoIn []string `json:"also_in,omitempty"`
}

// Dedupe 跨源合并同一篇文章：同一篇文章常被多个栏目同时挂出，
// 保留先出现的一条，把其余来源记在 AlsoIn 里。
func Dedupe(items []Item) []Item {
	kept := make([]Item, 0, len(items))
	index := map[string]int{}
	for _, item := range items {
		key := identityOf(item.URL)
		if position, seen := index[key]; seen {
			if kept[position].Source != item.Source && !slices.Contains(kept[position].AlsoIn, item.Source) {
				kept[position].AlsoIn = append(kept[position].AlsoIn, item.Source)
			}
			continue
		}
		index[key] = len(kept)
		kept = append(kept, item)
	}
	return kept
}

func identityOf(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return identity(parsed)
}

func itemID(source, url string) string {
	sum := sha256.Sum256([]byte(source + "\n" + url))
	return hex.EncodeToString(sum[:8])
}

// LoadSources 读取通知源。dir 为空时使用包内嵌的 sources/*.json，
// 否则只读取该目录下的 *.json，便于本机扩展而不必重新编译。
func LoadSources(dir string) ([]Source, error) {
	if dir == "" {
		defaultSourcesOnce.Do(func() {
			defaultSources, defaultSourcesErr = loadSources("")
		})
		return cloneSources(defaultSources), defaultSourcesErr
	}
	return loadSources(dir)
}

func loadSources(dir string) ([]Source, error) {
	var files [][]byte
	var names []string
	if dir == "" {
		entries, err := fs.ReadDir(embeddedSources, "sources")
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			raw, err := embeddedSources.ReadFile("sources/" + entry.Name())
			if err != nil {
				return nil, err
			}
			names = append(names, entry.Name())
			files = append(files, raw)
		}
	} else {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("读取通知源目录: %w", err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				return nil, err
			}
			names = append(names, entry.Name())
			files = append(files, raw)
		}
	}
	if len(files) == 0 {
		return nil, errors.New("没有找到任何通知源文件。")
	}
	var sources []Source
	seen := map[string]string{}
	for index, raw := range files {
		var file sourceFile
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&file); err != nil {
			return nil, fmt.Errorf("解析通知源 %s: %w", names[index], err)
		}
		for _, source := range file.Sources {
			if err := source.validate(); err != nil {
				return nil, fmt.Errorf("通知源 %s（%s）: %w", names[index], source.ID, err)
			}
			if previous, duplicate := seen[source.ID]; duplicate {
				return nil, fmt.Errorf("通知源 ID 重复: %s（%s 与 %s）", source.ID, previous, names[index])
			}
			seen[source.ID] = names[index]
			sources = append(sources, source)
		}
	}
	slices.SortFunc(sources, func(a, b Source) int {
		if a.Category != b.Category {
			return strings.Compare(a.Category, b.Category)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return sources, nil
}

func cloneSources(sources []Source) []Source {
	cloned := make([]Source, len(sources))
	copy(cloned, sources)
	for index := range cloned {
		cloned[index].AllowHosts = slices.Clone(sources[index].AllowHosts)
		cloned[index].Tags = slices.Clone(sources[index].Tags)
		if sources[index].Form != nil {
			cloned[index].Form = make(map[string]string, len(sources[index].Form))
			for key, value := range sources[index].Form {
				cloned[index].Form[key] = value
			}
		}
	}
	return cloned
}

var idPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// validateJSON 校核 JSON 接口型源的必填项，避免写错字段后静默抓不到。
func (s *Source) validateJSON() error {
	switch s.Format {
	case "", "html", "json":
	default:
		return fmt.Errorf("format 只能是 html 或 json: %q", s.Format)
	}
	if s.Method != "" && s.Method != "GET" && s.Method != "POST" {
		return fmt.Errorf("method 只能是 GET 或 POST: %q", s.Method)
	}
	if s.Format != "json" {
		if s.ItemsPath != "" || s.TitleField != "" || s.DateField != "" || s.URLField != "" ||
			s.URLTemplate != "" || s.IDField != "" || len(s.Form) > 0 {
			return errors.New("items_path 等接口字段只能在 format 为 json 时使用。")
		}
		return nil
	}
	if s.ItemsPath == "" || s.TitleField == "" || s.DateField == "" {
		return errors.New("format 为 json 时必须给出 items_path、title_field 和 date_field。")
	}
	if s.URLField == "" && s.URLTemplate == "" {
		return errors.New("format 为 json 时必须给出 url_field 或 url_template。")
	}
	if s.URLTemplate != "" {
		if !strings.Contains(s.URLTemplate, "{id}") {
			return errors.New("url_template 必须包含 {id}。")
		}
		if s.IDField == "" {
			return errors.New("使用 url_template 时必须给出 id_field。")
		}
	}
	if s.Pages > 1 {
		return errors.New("JSON 接口源不支持 pages 翻页，请在 form 里表达分页参数。")
	}
	if s.HrefPattern != "" {
		return errors.New("JSON 接口源不支持 href_pattern。")
	}
	return nil
}

func (s *Source) validate() error {
	s.ID = strings.TrimSpace(s.ID)
	s.Name = strings.TrimSpace(s.Name)
	s.Category = strings.TrimSpace(s.Category)
	s.URL = strings.TrimSpace(s.URL)
	if s.ID == "" || !idPattern.MatchString(s.ID) {
		return errors.New("id 必须是小写字母、数字和连字符。")
	}
	if s.Name == "" {
		return errors.New("name 不能为空。")
	}
	if !slices.Contains(Categories, s.Category) {
		return fmt.Errorf("category 必须是 %s 之一。", strings.Join(Categories, "、"))
	}
	if !strings.HasPrefix(s.URL, "http://") && !strings.HasPrefix(s.URL, "https://") {
		return errors.New("url 必须是 http 或 https 链接。")
	}
	switch s.Evidence {
	case EvidenceRead, EvidenceSeen:
	default:
		return fmt.Errorf("evidence 必须是 %s 或 %s。", EvidenceRead, EvidenceSeen)
	}
	if s.Pages < 0 || s.Pages > 20 {
		return errors.New("pages 必须在 0 到 20 之间。")
	}
	if s.MaxItems < 0 || s.MaxItems > 500 {
		return errors.New("max_items 必须在 0 到 500 之间。")
	}
	for _, host := range s.AllowHosts {
		host = strings.TrimSpace(host)
		if host == "" || strings.ContainsAny(host, "/:") {
			return fmt.Errorf("allow_hosts 只能写域名: %q", host)
		}
	}
	if err := s.validateJSON(); err != nil {
		return err
	}
	if s.Pages > 1 && !strings.Contains(s.PageTemplate, "{n}") {
		return errors.New("pages 大于 1 时 page_template 必须包含 {n}。")
	}
	if s.HrefPattern != "" {
		compiled, err := regexp.Compile(s.HrefPattern)
		if err != nil {
			return fmt.Errorf("href_pattern 无法编译: %w", err)
		}
		s.href = compiled
	}
	return nil
}

// Select 按 ID 与分类筛选通知源。
func Select(sources []Source, ids []string, category string) ([]Source, error) {
	if len(ids) == 0 && category == "" {
		return sources, nil
	}
	known := map[string]Source{}
	for _, source := range sources {
		known[source.ID] = source
	}
	var selected []Source
	for _, id := range ids {
		source, ok := known[id]
		if !ok {
			return nil, fmt.Errorf("未知通知源: %s", id)
		}
		if category != "" && source.Category != category {
			continue
		}
		selected = append(selected, source)
	}
	if len(ids) == 0 {
		for _, source := range sources {
			if source.Category == category {
				selected = append(selected, source)
			}
		}
	}
	return selected, nil
}
