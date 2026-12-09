package notice

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"
	"unicode"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// 采集结果状态。失败必须能被区分：抓不到、页面变了、超时不是一回事。
const (
	StateOK           = "ok"
	StateHTTPError    = "http_error"
	StateNetworkError = "network_error"
	StateTimeout      = "timeout"
	StateParseEmpty   = "parse_empty"
	// StateCampusOnly 表示站点只对校内地址开放：不是页面结构变了，也不是没有通知。
	StateCampusOnly = "campus_only"
	StateBadSource  = "bad_source"
)

const (
	defaultUserAgent   = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36"
	defaultTimeout     = 20 * time.Second
	DefaultConcurrency = 24
	maxBodyBytes       = 5 << 20
	pagePause          = 300 * time.Millisecond
	hostPause          = 100 * time.Millisecond
)

var (
	defaultTransportOnce sync.Once
	defaultTransport     *http.Transport
	shanghaiLocationOnce sync.Once
	shanghaiLocation     *time.Location
)

func noticeTransport() *http.Transport {
	defaultTransportOnce.Do(func() {
		defaultTransport = &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: time.Second,
			DialContext:           (&net.Dialer{Timeout: 4 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:          128, MaxIdleConnsPerHost: 4, IdleConnTimeout: 60 * time.Second,
			TLSClientConfig:       &tls.Config{ClientSessionCache: tls.NewLRUClientSessionCache(128)},
			ResponseHeaderTimeout: 8 * time.Second,
		}
	})
	return defaultTransport
}

// Options 控制一次采集。
type Options struct {
	Sources     []Source
	Concurrency int
	Timeout     time.Duration
	UserAgent   string
	Client      *http.Client
}

// Result 是一个通知源的采集结果。
type Result struct {
	SourceID   string `json:"source"`
	SourceName string `json:"source_name"`
	Category   string `json:"category"`
	State      string `json:"state"`
	Message    string `json:"message,omitempty"`
	Pages      int    `json:"pages"`
	Count      int    `json:"count"`
	Undated    int    `json:"undated_dropped,omitempty"`
	// TitleRejected 是标题长度不合规或形如联系方式而被丢弃的链接数。
	TitleRejected int `json:"title_rejected,omitempty"`
	// FutureDropped 是因日期落在未来而被丢弃的条目数。
	FutureDropped int    `json:"future_dropped,omitempty"`
	Items         []Item `json:"items,omitempty"`
}

// OK 表示该源本次采集成功。
func (r Result) OK() bool { return r.State == StateOK }

// FetchAll 并发采集多个通知源，返回顺序与传入顺序一致。
func FetchAll(ctx context.Context, options Options) []Result {
	sources := options.Sources
	results := make([]Result, len(sources))
	concurrency := options.Concurrency
	if concurrency <= 0 {
		concurrency = DefaultConcurrency
	}
	if concurrency > len(sources) {
		concurrency = len(sources)
	}
	client := options.Client
	if client == nil {
		timeout := options.Timeout
		if timeout <= 0 {
			timeout = defaultTimeout
		}
		client = &http.Client{Timeout: timeout, Transport: noticeTransport()}
	}
	agent := options.UserAgent
	if agent == "" {
		agent = defaultUserAgent
	}
	// A source waiting for its host does not occupy a global network slot.
	scheduler := &requestScheduler{slots: make(chan struct{}, concurrency), hosts: make(map[string]*hostGate)}
	var group sync.WaitGroup
	for index := range sources {
		group.Add(1)
		go func() {
			defer group.Done()
			results[index] = fetchSource(ctx, client, scheduler, agent, sources[index])
		}()
	}
	group.Wait()
	return results
}

type hostGate struct {
	start sync.Mutex
	next  time.Time
	slots chan struct{}
}

type requestScheduler struct {
	mu    sync.Mutex
	hosts map[string]*hostGate
	slots chan struct{}
}

func (s *requestScheduler) acquire(ctx context.Context, hostname string) (func(), error) {
	s.mu.Lock()
	gate := s.hosts[hostname]
	if gate == nil {
		gate = &hostGate{slots: make(chan struct{}, 2)}
		s.hosts[hostname] = gate
	}
	s.mu.Unlock()
	select {
	case gate.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	gate.start.Lock()
	defer gate.start.Unlock()
	if delay := time.Until(gate.next); delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			<-gate.slots
			return nil, ctx.Err()
		}
	}
	select {
	case s.slots <- struct{}{}:
		gate.next = time.Now().Add(hostPause)
		return func() { <-s.slots; <-gate.slots }, nil
	case <-ctx.Done():
		<-gate.slots
		return nil, ctx.Err()
	}
}

func fetchSource(ctx context.Context, client *http.Client, scheduler *requestScheduler, agent string, source Source) Result {
	result := Result{SourceID: source.ID, SourceName: source.Name, Category: source.Category}
	pages, err := pageURLs(source)
	if err != nil {
		result.State = StateBadSource
		result.Message = err.Error()
		return result
	}
	result.Pages = len(pages)
	var items []Item
	seen := map[string]bool{}
	undated := 0
	rejected := 0
	future := 0
	today := campusToday()
	var failure *Result
	for index, page := range pages {
		if index > 0 {
			select {
			case <-time.After(pagePause):
			case <-ctx.Done():
			}
		}
		if ctx.Err() != nil {
			if failure == nil {
				failed := result
				failed.State, failed.Message = StateTimeout, "采集已取消。"
				failure = &failed
			}
			break
		}
		body, contentType, err := request(ctx, client, scheduler, agent, page, source)
		if err != nil {
			if failure == nil {
				failed := result
				failed.State, failed.Message = classify(err)
				failure = &failed
			}
			continue
		}
		decoded := decode(body, contentType, source.Encoding)
		var stats Stats
		if source.Format == "json" {
			stats, err = extractJSON(page, decoded, source)
		} else {
			stats, err = ExtractDetailed(page, decoded, source)
		}
		found, dropped := stats.Items, stats.Undated
		undated += dropped
		rejected += stats.TitleRejected
		// 「仅限校内」只在抽不到任何条目时才算数：正常列表页里某条通知或页脚碰巧带这句话时，
		// 条目必须照常返回（先抽取、后判定，短列表页不会被整页丢掉）。
		if len(found) == 0 && campusOnly(decoded) {
			if failure == nil {
				failed := result
				failed.State, failed.Message = StateCampusOnly, campusOnlyMessage
				failure = &failed
			}
			continue
		}
		if err != nil {
			if failure == nil {
				failed := result
				failed.State, failed.Message = StateParseEmpty, err.Error()
				failure = &failed
			}
			continue
		}
		for _, item := range found {
			if seen[item.URL] {
				continue
			}
			seen[item.URL] = true
			// 通知不可能发布在未来：文字日期落在未来说明取到了标题或摘要里的年份。
			// 这时改用链接路径里的日期，路径里也没有就丢掉。
			if item.Date > today {
				if fallback := urlDateOf(item.URL); fallback != "" && fallback <= today {
					item.Date, item.DateSource = fallback, "url"
				} else {
					future++
					continue
				}
			}
			items = append(items, item)
		}
	}
	result.Undated = undated
	result.TitleRejected = rejected
	result.FutureDropped = future
	if len(items) == 0 {
		if failure != nil {
			result.State, result.Message = failure.State, failure.Message
			return result
		}
		result.State = StateParseEmpty
		result.Message = fmt.Sprintf("%s（另有 %d 条链接没有日期，%d 条标题不合规）", ErrNoItems.Error(), undated, rejected)
		return result
	}
	slices.SortFunc(items, func(a, b Item) int {
		if a.Date != b.Date {
			return strings.Compare(b.Date, a.Date)
		}
		return strings.Compare(a.Title, b.Title)
	})
	if source.MaxItems > 0 && len(items) > source.MaxItems {
		items = items[:source.MaxItems]
	}
	result.State = StateOK
	result.Count = len(items)
	result.Items = items
	return result
}

// 站群系统对校外地址返回一张提示页（HTTP 200，没有任何条目）。
// 调用方只在抽不到条目时才问这句话，所以不靠页面长度区分：套了完整模板的提示页同样认得出来。
var campusOnlyMarks = []string{"并非校内地址", "仅允许校内地址访问"}

const campusOnlyMessage = "该栏目仅允许校内地址访问：连上校园网或 VPN 后重试。"

func campusOnly(page []byte) bool {
	text := string(page)
	for _, mark := range campusOnlyMarks {
		if strings.Contains(text, mark) {
			return true
		}
	}
	return false
}

var pageTitle = regexp.MustCompile(`(?is)<title[^>]*>\s*(.*?)\s*</title>`)

// errorPageTitle 取出错误页的标题（例如「升级维护中」），让 HTTP 状态码之外多一点线索。
// 标题是远端文本：按源配置解码，去掉控制字符（ANSI 转义之类），再截到 40 个字。
func errorPageTitle(body []byte, contentType, forced string) string {
	match := pageTitle.FindSubmatch(decode(body, contentType, forced))
	if match == nil {
		return ""
	}
	title := strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, string(match[1]))), " ")
	if runes := []rune(title); len(runes) > 40 {
		title = string(runes[:40])
	}
	return title
}

func urlDateOf(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if match := urlDate.FindStringSubmatch(parsed.Path); match != nil {
		return match[1] + "-" + match[2] + "-" + match[3]
	}
	return ""
}

// campusToday 返回上海时间的今天，通知日期一律按上海时间比较。
func campusToday() string {
	shanghaiLocationOnce.Do(func() { shanghaiLocation, _ = time.LoadLocation("Asia/Shanghai") })
	if shanghaiLocation == nil {
		return time.Now().Format("2006-01-02")
	}
	return time.Now().In(shanghaiLocation).Format("2006-01-02")
}

func pageURLs(source Source) ([]string, error) {
	pages := []string{source.URL}
	if source.Pages <= 1 {
		return pages, nil
	}
	for number := 2; number <= source.Pages; number++ {
		page := strings.ReplaceAll(source.PageTemplate, "{n}", strconv.Itoa(number))
		parsed, err := url.Parse(page)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, fmt.Errorf("第 %d 页地址无效: %s", number, page)
		}
		pages = append(pages, page)
	}
	return pages, nil
}

// request 按源的配置发 GET 或带表单的 POST，JSON 接口型源需要 POST。
func request(ctx context.Context, client *http.Client, scheduler *requestScheduler, agent, page string, source Source) ([]byte, string, error) {
	method := http.MethodGet
	var payload io.Reader
	if source.Method == "POST" {
		method = http.MethodPost
		form := url.Values{}
		for key, value := range source.Form {
			form.Set(key, value)
		}
		payload = strings.NewReader(form.Encode())
	}
	request, err := http.NewRequestWithContext(ctx, method, page, payload)
	if err != nil {
		return nil, "", err
	}
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.Header.Set("X-Requested-With", "XMLHttpRequest")
	}
	request.Header.Set("User-Agent", agent)
	request.Header.Set("Accept", "text/html,application/xhtml+xml")
	request.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	release, err := scheduler.acquire(ctx, strings.ToLower(request.URL.Hostname()))
	if err != nil {
		return nil, "", err
	}
	defer release()
	response, err := client.Do(request)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		head, _ := io.ReadAll(io.LimitReader(response.Body, 8<<10))
		if title := errorPageTitle(head, response.Header.Get("Content-Type"), source.Encoding); title != "" {
			return nil, "", fmt.Errorf("HTTP %d（%s）", response.StatusCode, title)
		}
		return nil, "", fmt.Errorf("HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBodyBytes))
	if err != nil {
		return nil, "", err
	}
	return body, response.Header.Get("Content-Type"), nil
}

func classify(err error) (string, string) {
	message := err.Error()
	// 先看状态码：错误页标题是远端文本，可能恰好含超时关键字，不能让它把 http_error 翻成 timeout。
	if strings.HasPrefix(message, "HTTP ") {
		return StateHTTPError, message
	}
	if strings.Contains(message, "context deadline exceeded") || strings.Contains(message, "Client.Timeout") {
		return StateTimeout, "请求超时"
	}
	return StateNetworkError, message
}

var metaCharset = regexp.MustCompile(`(?i)<meta[^>]+charset=["']?([a-z0-9_-]+)`)

// decode 按响应头、页面 meta 或源配置还原字符集。老站点仍有 GBK 页面。
func decode(body []byte, contentType, forced string) []byte {
	charset := strings.ToLower(strings.TrimSpace(forced))
	if charset == "" {
		if index := strings.Index(strings.ToLower(contentType), "charset="); index >= 0 {
			charset = strings.Trim(strings.ToLower(contentType[index+len("charset="):]), " \"';")
		}
	}
	if charset == "" {
		head := body
		if len(head) > 2048 {
			head = head[:2048]
		}
		if match := metaCharset.FindSubmatch(head); match != nil {
			charset = strings.ToLower(string(match[1]))
		}
	}
	switch charset {
	case "gbk", "gb2312", "gb18030", "cp936":
		decoded, _, err := transform.Bytes(simplifiedchinese.GBK.NewDecoder(), body)
		if err == nil {
			return decoded
		}
	}
	return body
}
