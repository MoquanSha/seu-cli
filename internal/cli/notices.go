package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/xiaoan17/seu-cli/internal/notice"
)

// noticeFilter 是通知类命令共用的筛选条件。
type noticeFilter struct {
	sources     []string
	category    string
	keyword     string
	since       string
	days        int
	limit       int
	concurrency int
	sourcesDir  string
	stateDir    string
	stored      bool
}

func (f *noticeFilter) bind(cmd *cobra.Command, dates bool) {
	flags := cmd.Flags()
	flags.StringSliceVar(&f.sources, "source", nil, "只查指定通知源 ID，可重复或用逗号分隔")
	flags.StringVar(&f.category, "category", "", "按分类筛选："+strings.Join(notice.Categories, "、"))
	flags.StringVar(&f.keyword, "keyword", "", "按标题或来源名称包含的关键字筛选")
	flags.StringVar(&f.sourcesDir, "sources-dir", "", "改用该目录下的通知源 JSON，替代内置源")
	if dates {
		flags.StringVar(&f.since, "since", "", "起始日期 YYYY-MM-DD，与 --days 择一")
		flags.IntVar(&f.days, "days", 0, "包含当天及之前 N-1 天，与 --since 择一；0 表示不限日期")
	}
	flags.IntVar(&f.limit, "limit", 0, "最多返回条数；0 表示不限")
	flags.IntVar(&f.concurrency, "concurrency", notice.DefaultConcurrency, "并发抓取的请求数量")
	flags.StringVar(&f.stateDir, "state-dir", "", "通知状态目录，默认 ~/.seu-cli 或 $SEU_CLI_STATE_DIR")
}

func (f *noticeFilter) validate(cmd *cobra.Command) error {
	if f.category != "" && !slices.Contains(notice.Categories, f.category) {
		return fmt.Errorf("--category 必须为 %s 之一。", strings.Join(notice.Categories, "、"))
	}
	if cmd.Flags().Changed("since") {
		if _, err := time.Parse("2006-01-02", f.since); err != nil {
			return errors.New("--since 必须形如 2026-12-01。")
		}
		if cmd.Flags().Changed("days") && f.days > 0 {
			return errors.New("--since 与 --days 只能用一个。")
		}
	}
	if f.days < 0 {
		return errors.New("--days 不能为负数。")
	}
	if f.limit < 0 {
		return errors.New("--limit 不能为负数。")
	}
	if f.concurrency < 1 || f.concurrency > notice.DefaultConcurrency {
		return fmt.Errorf("--concurrency 必须在 1 到 %d 之间。", notice.DefaultConcurrency)
	}
	return nil
}

// window 返回上海时间的起止日期；两者都为空表示不限日期。
func (f *noticeFilter) window(now time.Time) (string, string) {
	today := now.Format("2006-01-02")
	switch {
	case f.since != "":
		return f.since, today
	case f.days > 0:
		return now.AddDate(0, 0, -(f.days - 1)).Format("2006-01-02"), today
	default:
		return "", ""
	}
}

func (f *noticeFilter) windowField(from, to string) any {
	if from == "" && to == "" {
		return nil
	}
	return object{"from": from, "to": to, "timezone": campusTimezone}
}

func (f *noticeFilter) keep(item notice.Item, from, to string) bool {
	if f.category != "" && item.Category != f.category {
		return false
	}
	if f.keyword != "" {
		needle := strings.ToLower(f.keyword)
		if !strings.Contains(strings.ToLower(item.Title), needle) &&
			!strings.Contains(strings.ToLower(item.SourceName), needle) {
			return false
		}
	}
	if from != "" && item.Date < from {
		return false
	}
	if to != "" && item.Date > to {
		return false
	}
	return true
}

func (f *noticeFilter) load() ([]notice.Source, error) {
	all, err := notice.LoadSources(f.sourcesDir)
	if err != nil {
		return nil, err
	}
	return notice.Select(all, f.sources, f.category)
}

func campusNow() time.Time {
	location, err := shanghaiLocation()
	if err != nil {
		return time.Now()
	}
	return time.Now().In(location)
}

// collect 把采集结果按筛选条件收成条目列表，并保留每个源的状态。
func (f *noticeFilter) collect(results []notice.Result, from, to string) ([]notice.Item, []object, []object) {
	items := []notice.Item{}
	sources := []object{}
	failures := []object{}
	for _, result := range results {
		entry := object{
			"source": result.SourceID, "source_name": result.SourceName,
			"category": result.Category, "state": result.State,
			"pages": result.Pages, "count": result.Count,
		}
		if result.Undated > 0 {
			entry["undated_dropped"] = result.Undated
		}
		if result.TitleRejected > 0 {
			entry["title_rejected"] = result.TitleRejected
		}
		if result.FutureDropped > 0 {
			entry["future_dropped"] = result.FutureDropped
		}
		if result.Message != "" {
			entry["message"] = result.Message
		}
		sources = append(sources, entry)
		if !result.OK() {
			failures = append(failures, object{
				"source": result.SourceID, "source_name": result.SourceName,
				"state": result.State, "message": result.Message,
			})
			continue
		}
		for _, item := range result.Items {
			if f.keep(item, from, to) {
				items = append(items, item)
			}
		}
	}
	slices.SortFunc(items, func(a, b notice.Item) int {
		if a.Date != b.Date {
			return strings.Compare(b.Date, a.Date)
		}
		return strings.Compare(a.Title, b.Title)
	})
	// 同一篇文章常被多个栏目同时挂出，输出前跨源合并，来源记在 also_in 里。
	items = notice.Dedupe(items)
	if f.limit > 0 && len(items) > f.limit {
		items = items[:f.limit]
	}
	return items, sources, failures
}

func fetchState(ok, failed int) string {
	switch {
	case failed == 0:
		return "ok"
	case ok > 0:
		return "partial"
	default:
		return "error"
	}
}

func addNotices(root *cobra.Command, commands *registry) {
	group := &cobra.Command{
		Use: "notices", Short: "只读查询全校公开通知、讲座与公告",
		Args: cobra.NoArgs, RunE: requireCommand,
	}
	root.AddCommand(group)

	addNoticeSources(group, commands)
	addNoticeFetch(group, commands)
	addNoticeSync(group, commands)
	addNoticeList(group, commands)
	addNoticeDigest(group, commands)
}

func addNoticeSources(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "sources [keyword]", Short: "列出已登记的公开通知源", Args: cobra.MaximumNArgs(1)}
	var filter noticeFilter
	filter.bind(cmd, false)
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { return filter.validate(cmd) }
	commands.add(group, cmd, "none", "read", func(cmd *cobra.Command, args []string) (result, error) {
		all, err := notice.LoadSources(filter.sourcesDir)
		if err != nil {
			return result{}, err
		}
		keyword := ""
		if len(args) == 1 {
			keyword = strings.ToLower(strings.TrimSpace(args[0]))
		}
		var matched []object
		counts := map[string]int{}
		for _, source := range all {
			counts[source.Category]++
			if filter.category != "" && source.Category != filter.category {
				continue
			}
			if keyword != "" && !sourceMatches(source, keyword) {
				continue
			}
			entry := object{
				"id": source.ID, "name": source.Name, "category": source.Category,
				"url": source.URL, "evidence": source.Evidence,
			}
			if source.Site != "" {
				entry["site"] = source.Site
			}
			if source.Pages > 1 {
				entry["pages"] = source.Pages
			}
			if source.HrefPattern != "" {
				entry["href_pattern"] = source.HrefPattern
			}
			if source.MaxItems > 0 {
				entry["max_items"] = source.MaxItems
			}
			if len(source.AllowHosts) > 0 {
				entry["allow_hosts"] = source.AllowHosts
			}
			if source.Format == "json" {
				entry["format"] = "json"
				entry["items_path"] = source.ItemsPath
			}
			if source.Note != "" {
				entry["note"] = source.Note
			}
			if len(source.Tags) > 0 {
				entry["tags"] = source.Tags
			}
			matched = append(matched, entry)
		}
		return result{body: object{
			"state": "ok", "scope": "notice_sources", "count": len(matched),
			"total": len(all), "sources": matched, "categories": notice.Categories,
		}}, nil
	}, positional("keyword", "按名称、站点、地址或 ID 筛选", "?", nil))
}

func sourceMatches(source notice.Source, keyword string) bool {
	for _, field := range []string{source.ID, source.Name, source.Site, source.URL, source.Category} {
		if strings.Contains(strings.ToLower(field), keyword) {
			return true
		}
	}
	return false
}

func addNoticeFetch(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "fetch", Short: "实时抓取公开通知，不写本地状态", Args: cobra.NoArgs}
	var filter noticeFilter
	filter.bind(cmd, true)
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { return filter.validate(cmd) }
	commands.add(group, cmd, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		sources, err := filter.load()
		if err != nil {
			return result{}, err
		}
		if len(sources) == 0 {
			return result{}, errors.New("没有匹配的通知源。")
		}
		return fetchNotices(cmd, &filter, sources, "live_fetch"), nil
	})
}

func fetchNotices(cmd *cobra.Command, filter *noticeFilter, sources []notice.Source, scope string) result {
	from, to := filter.window(campusNow())
	results := notice.FetchAll(cmd.Context(), notice.Options{
		Sources: sources, Concurrency: filter.concurrency,
	})
	items, report, failures := filter.collect(results, from, to)
	body := object{
		"state": fetchState(len(results)-len(failures), len(failures)), "scope": scope,
		"window": filter.windowField(from, to), "source_count": len(sources),
		"count": len(items), "items": items, "sources": report, "errors": failures,
	}
	if len(items) == 0 {
		return result{body: body, code: 1}
	}
	return result{body: body}
}

func addAcademicLectures(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "lectures", Short: "实时查询教务处和研究生院公开发布的素养讲座公告", Args: cobra.NoArgs}
	filter := noticeFilter{
		sources:  []string{"seugs-humanity-lectures", "jwc-lecture-notices", "jwc-research-lectures"},
		category: "讲座", concurrency: 3,
	}
	cmd.Flags().IntVar(&filter.days, "days", 30, "按公告发布日期筛选最近 N 天，0 表示不限日期")
	cmd.Flags().IntVar(&filter.limit, "limit", 20, "最多返回条数，0 表示不限条数")
	cmd.Flags().StringVar(&filter.keyword, "keyword", "", "按标题或公告来源筛选")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { return filter.validate(cmd) }
	commands.add(group, cmd, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		sources, err := filter.load()
		if err != nil {
			return result{}, err
		}
		return fetchNotices(cmd, &filter, sources, "public_lecture_notices"), nil
	})
}

func addNoticeSync(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "sync", Short: "抓取公开通知并更新本地状态，报告新增条目", Args: cobra.NoArgs}
	var filter noticeFilter
	filter.bind(cmd, true)
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { return filter.validate(cmd) }
	commands.add(group, cmd, "none", "write_local_state", func(cmd *cobra.Command, _ []string) (result, error) {
		sources, err := filter.load()
		if err != nil {
			return result{}, err
		}
		if len(sources) == 0 {
			return result{}, errors.New("没有匹配的通知源。")
		}
		now := campusNow()
		from, to := filter.window(now)
		results := notice.FetchAll(cmd.Context(), notice.Options{
			Sources: sources, Concurrency: filter.concurrency,
		})
		store := notice.Open(filter.stateDir)
		current, err := store.Load()
		if err != nil {
			return result{}, err
		}
		added := current.Merge(results, now)
		if err := store.Save(current); err != nil {
			return result{}, err
		}
		var fresh []notice.Item = []notice.Item{}
		for _, item := range added {
			if filter.keep(item, from, to) {
				fresh = append(fresh, item)
			}
		}
		fresh = notice.Dedupe(fresh)
		items, report, failures := filter.collect(results, from, to)
		ok := 0
		for _, entry := range results {
			if entry.OK() {
				ok++
			}
		}
		body := object{
			"state": fetchState(ok, len(failures)), "scope": "sync",
			"window": filter.windowField(from, to), "source_count": len(sources),
			"count": len(items), "items": items, "sources": report, "errors": failures,
			"new_count": len(fresh), "new_items": fresh,
			"stored_count": len(current.Items), "state_file": store.Path(),
		}
		if len(items) == 0 && len(failures) > 0 {
			return result{body: body, code: 1}, nil
		}
		return result{body: body}, nil
	})
}

func addNoticeList(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "list", Short: "读取本地已同步的通知，不联网", Args: cobra.NoArgs}
	var filter noticeFilter
	filter.bind(cmd, true)
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { return filter.validate(cmd) }
	commands.add(group, cmd, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		store := notice.Open(filter.stateDir)
		current, err := store.Load()
		if err != nil {
			return result{}, err
		}
		from, to := filter.window(campusNow())
		allowed := map[string]bool{}
		if len(filter.sources) > 0 {
			sources, err := filter.load()
			if err != nil {
				return result{}, err
			}
			for _, source := range sources {
				allowed[source.ID] = true
			}
		}
		var items []notice.Item
		for _, item := range current.Items {
			if len(allowed) > 0 && !allowed[item.Source] {
				continue
			}
			if filter.keep(item, from, to) {
				items = append(items, item)
			}
		}
		items = notice.Dedupe(items)
		if filter.limit > 0 && len(items) > filter.limit {
			items = items[:filter.limit]
		}
		body := object{
			"state": "ok", "scope": "stored", "state_file": store.Path(),
			"updated": current.Updated, "window": filter.windowField(from, to),
			"stored_count": len(current.Items), "count": len(items), "items": items,
		}
		if len(current.Items) == 0 {
			body["note"] = "本地还没有通知，先运行 seu-cli notices sync。"
		}
		return result{body: body}, nil
	})
}

func addNoticeDigest(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "digest", Short: "按分类和来源汇总通知，适合看本周讲座", Args: cobra.NoArgs}
	var filter noticeFilter
	filter.bind(cmd, true)
	cmd.Flags().BoolVar(&filter.stored, "stored", false, "改用本地已同步的通知汇总，不联网")
	filter.days = 7
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { return filter.validate(cmd) }
	commands.add(group, cmd, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		now := campusNow()
		from, to := filter.window(now)
		var items []notice.Item = []notice.Item{}
		var report []object
		var failures []object = []object{}
		state := "ok"
		scope := "live_digest"
		if filter.stored {
			scope = "stored_digest"
			store := notice.Open(filter.stateDir)
			current, err := store.Load()
			if err != nil {
				return result{}, err
			}
			for _, item := range current.Items {
				if filter.keep(item, from, to) {
					items = append(items, item)
				}
			}
			items = notice.Dedupe(items)
		} else {
			sources, err := filter.load()
			if err != nil {
				return result{}, err
			}
			if len(sources) == 0 {
				return result{}, errors.New("没有匹配的通知源。")
			}
			results := notice.FetchAll(cmd.Context(), notice.Options{
				Sources: sources, Concurrency: filter.concurrency,
			})
			items, report, failures = filter.collect(results, from, to)
			ok := 0
			for _, entry := range results {
				if entry.OK() {
					ok++
				}
			}
			state = fetchState(ok, len(failures))
		}
		body := object{
			"state": state, "scope": scope, "window": filter.windowField(from, to),
			"total": len(items), "groups": groupNotices(items), "errors": failures,
		}
		if report != nil {
			body["sources"] = report
		}
		if len(items) == 0 && state == "error" {
			return result{body: body, code: 1}, nil
		}
		return result{body: body}, nil
	})
}

// groupNotices 按分类词表顺序、来源和日期把条目收成摘要。
func groupNotices(items []notice.Item) []object {
	groups := []object{}
	byCategory := map[string][]notice.Item{}
	for _, item := range items {
		byCategory[item.Category] = append(byCategory[item.Category], item)
	}
	for _, category := range notice.Categories {
		entries := byCategory[category]
		if len(entries) == 0 {
			continue
		}
		bySource := map[string][]notice.Item{}
		names := map[string]string{}
		for _, item := range entries {
			bySource[item.Source] = append(bySource[item.Source], item)
			names[item.Source] = item.SourceName
		}
		var sources []object = []object{}
		for id, list := range bySource {
			slices.SortFunc(list, func(a, b notice.Item) int {
				if a.Date != b.Date {
					return strings.Compare(b.Date, a.Date)
				}
				return strings.Compare(a.Title, b.Title)
			})
			sources = append(sources, object{
				"source": id, "source_name": names[id], "count": len(list), "items": list,
			})
		}
		slices.SortFunc(sources, func(a, b object) int {
			return strings.Compare(a["source"].(string), b["source"].(string))
		})
		groups = append(groups, object{
			"category": category, "count": len(entries), "sources": sources,
		})
	}
	return groups
}
