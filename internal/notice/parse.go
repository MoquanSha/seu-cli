package notice

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// ErrNoItems 表示页面里没有提取到任何带日期的条目。调用方必须把它当成失败，
// 而不是「今天没有通知」：页面改版和真的没通知在结果里必须能分开。
var ErrNoItems = errors.New("页面结构无法核验：没有提取到带日期的条目")

var (
	fullDate = regexp.MustCompile(`(20\d{2})\s*[-/.年]\s*(\d{1,2})\s*[-/.月]\s*(\d{1,2})`)
	yearOnly = regexp.MustCompile(`(?:^|[^0-9])(20\d{2})(?:[^0-9]|$)`)
	monthDay = regexp.MustCompile(`(?:^|[^0-9])(0?[1-9]|1[0-2])\s*[-/.]\s*(0?[1-9]|[12]\d|3[01])(?:[^0-9]|$)`)
	urlDate  = regexp.MustCompile(`/(20\d{2})/(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])/`)
	// 默认的文章链接判定：苏迪 CMS 的 /2026/0909/c28877a582638/page.htm、
	// /info/1011/1654.htm 这类详情页；列表页与首页都不匹配。
	articlePath = regexp.MustCompile(`(?i)(/20\d{2}/\d{4}/|/(?:info|content|news|detail|article|show|view)[/_-]?\d+|\d{4,}\.(?:html?|php|jsp|psp)$)`)
	// 同一篇文章常被挂在多个栏目下（c71422a591828 与 c68659a591828 是同一篇），
	// 只按完整链接去重会把它算成两条通知。
	sudyArticle  = regexp.MustCompile(`(?i)/(20\d{2}/\d{4})/c\d+a(\d+)/`)
	scriptWithID = regexp.MustCompile(`(?i)\.(?:php|jsp|asp|aspx)$`)
	idInQuery    = regexp.MustCompile(`(?i)(?:^|&)id=\d+`)
	spaceRuns    = regexp.MustCompile(`\s+`)
	// 一些模板把日期拆成「日」和「年-月」两个相邻元素（10 与 2026-11）。
	dayThenYearMonth = regexp.MustCompile(`(?:^|[^0-9])(0?[1-9]|[12]\d|3[01])\s+(20\d{2})\s*[-/.]\s*(0?[1-9]|1[0-2])(?:[^0-9]|$)`)
	// 页脚联系方式（电话、邮箱）不是通知标题。
	contactTitle = regexp.MustCompile(`(?i)^(?:[\d\-\s()（）+]{7,}|[\w.+-]+@[\w.-]+\.\w+)$`)
	// 锁点里带标题子元素时，优先取子元素文本，避免摘要把标题撑过长度上限。
	// 类名只要含 title/headline 就算（news_title、news_title1、title_1 都覆盖）。
	titleHint = regexp.MustCompile(`(?i)title|headline`)
)

var navTitles = map[string]bool{
	"更多": true, "更多>>": true, "更多>": true, "下一页": true, "上一页": true,
	"首页": true, "返回": true, "返回顶部": true, "English": true, "中文": true,
	"学校主页": true, "网站首页": true, "登录": true, "退出": true,
}

// Stats 是一次提取的完整计数。被丢弃的链接必须可解释，不能悄悄消失。
type Stats struct {
	Items []Item
	// Undated 是有标题但找不到日期的链接数。
	Undated int
	// TitleRejected 是标题长度不合规或形如电话、邮箱而被丢弃的链接数。
	TitleRejected int
}

// Extract 从一个列表页 HTML 中提取通知条目，返回条目与被丢弃的无日期链接数。
func Extract(pageURL string, body []byte, source Source) ([]Item, int, error) {
	stats, err := ExtractDetailed(pageURL, body, source)
	return stats.Items, stats.Undated, err
}

// ExtractDetailed 与 Extract 相同，但额外给出被标题规则丢弃的链接数。
func ExtractDetailed(pageURL string, body []byte, source Source) (Stats, error) {
	base, err := url.Parse(pageURL)
	if err != nil {
		return Stats{}, fmt.Errorf("列表页地址无法解析: %w", err)
	}
	document, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return Stats{}, fmt.Errorf("页面无法解析: %w", err)
	}
	textCache := make(map[*html.Node]string)
	var items []Item
	seen := map[string]bool{}
	undated := 0
	rejected := 0
	walk(document, func(node *html.Node) {
		if node.Type != html.ElementNode || node.Data != "a" {
			return
		}
		href := strings.TrimSpace(attr(node, "href"))
		if href == "" || strings.HasPrefix(href, "#") {
			return
		}
		lower := strings.ToLower(href)
		if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "tel:") {
			return
		}
		target, err := base.Parse(href)
		if err != nil || (target.Scheme != "http" && target.Scheme != "https") {
			return
		}
		target.Fragment = ""
		if !sameCampus(target, base, source) {
			return
		}
		if !isArticle(target, source) {
			return
		}
		key := target.String()
		if key == base.String() || seen[identity(target)] {
			return
		}
		title := cleanTitle(attr(node, "title"))
		if title == "" {
			title = cleanTitle(titleText(node))
		}
		if !acceptableTitle(title) {
			rejected++
			return
		}
		date, origin := dateOf(node, target, textCache)
		if date == "" {
			undated++
			return
		}
		seen[identity(target)] = true
		items = append(items, Item{
			ID:         itemID(source.ID, key),
			Source:     source.ID,
			SourceName: source.Name,
			Category:   source.Category,
			Title:      title,
			URL:        key,
			Date:       date,
			DateSource: origin,
		})
	})
	stats := Stats{Items: items, Undated: undated, TitleRejected: rejected}
	if len(items) == 0 {
		return stats, fmt.Errorf("%w（另有 %d 条链接没有日期，%d 条标题不合规）", ErrNoItems, undated, rejected)
	}
	return stats, nil
}

func identity(target *url.URL) string {
	if match := sudyArticle.FindStringSubmatch(target.Path); match != nil {
		return "sudy:" + strings.ToLower(target.Hostname()) + ":" + match[1] + ":" + match[2]
	}
	return target.String()
}

func sameCampus(target, base *url.URL, source Source) bool {
	host := strings.ToLower(target.Hostname())
	if host == strings.ToLower(base.Hostname()) {
		return true
	}
	if hostAllowed(target, source) {
		return true
	}
	return host == "seu.edu.cn" || strings.HasSuffix(host, ".seu.edu.cn")
}

func isArticle(target *url.URL, source Source) bool {
	if source.href != nil {
		return source.href.MatchString(target.Path) || source.href.MatchString(target.String())
	}
	// 源显式放行的站外域名（学院讲座只发在微信公众号）整站都当详情页。
	if hostAllowed(target, source) {
		return true
	}
	if articlePath.MatchString(target.Path) {
		return true
	}
	// PHP/JSP 站的详情页靠查询参数区分，例如 bencandy.php?fid=662&id=12345；
	// 列表页 list.php?fid=662 没有 id，不会被当成文章。
	return scriptWithID.MatchString(target.Path) && idInQuery.MatchString(target.RawQuery)
}

func hostAllowed(target *url.URL, source Source) bool {
	host := strings.ToLower(target.Hostname())
	for _, allowed := range source.AllowHosts {
		allowed = strings.ToLower(strings.TrimSpace(allowed))
		if allowed != "" && (host == allowed || strings.HasSuffix(host, "."+allowed)) {
			return true
		}
	}
	return false
}

func acceptableTitle(title string) bool {
	if utf8.RuneCountInString(title) < 4 || utf8.RuneCountInString(title) > 200 {
		return false
	}
	if navTitles[title] || contactTitle.MatchString(title) {
		return false
	}
	digits := 0
	for _, r := range title {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits < utf8.RuneCountInString(title)
}

func cleanTitle(raw string) string {
	return strings.TrimSpace(spaceRuns.ReplaceAllString(raw, " "))
}

// dateOf 先在锚点自身及其近层容器里找页面文字日期，再退回链接路径里的日期。
// 容器一旦太大就停止向上找，避免把整张列表的日期安到第一条上。
func dateOf(anchor *html.Node, target *url.URL, cache map[*html.Node]string) (string, string) {
	for node, depth := anchor, 0; node != nil && depth <= 4; node, depth = node.Parent, depth+1 {
		if node.Type != html.ElementNode && node.Type != html.DocumentNode {
			continue
		}
		content, ok := cache[node]
		if !ok {
			content = text(node)
			cache[node] = content
		}
		if len(content) > 1200 {
			break
		}
		if date := dateInText(content); date != "" {
			return date, "text"
		}
	}
	if match := urlDate.FindStringSubmatch(target.Path); match != nil {
		return match[1] + "-" + match[2] + "-" + match[3], "url"
	}
	return "", ""
}

func dateInText(content string) string {
	full := fullDate.FindStringSubmatchIndex(content)
	split := dayThenYearMonth.FindStringSubmatchIndex(content)
	// 两种写法都存在时取文档顺序里靠前的那个：日期块通常排在摘要之前。
	if split != nil && (full == nil || split[0] < full[0]) {
		return normalized(content[split[4]:split[5]], content[split[6]:split[7]], content[split[2]:split[3]])
	}
	if full != nil {
		return normalized(content[full[2]:full[3]], content[full[4]:full[5]], content[full[6]:full[7]])
	}
	// 有些站点把年月日拆成两块（例如 05-09 与 2026）。
	year := yearOnly.FindStringSubmatch(content)
	day := monthDay.FindStringSubmatch(content)
	if year != nil && day != nil {
		return normalized(year[1], day[1], day[2])
	}
	return ""
}

// titleText 优先取锁点里的标题子元素；没有标题子元素时退回整个锁点文本。
// 外层标题容器常把标题和摘要包在一起，所以按文档顺序取第一个长度合适的候选。
func titleText(anchor *html.Node) string {
	var candidates []string
	collectTitles(anchor, &candidates)
	for _, candidate := range candidates {
		if size := utf8.RuneCountInString(candidate); size >= 4 && size <= 200 {
			return candidate
		}
	}
	if len(candidates) > 0 {
		shortest := candidates[0]
		for _, candidate := range candidates[1:] {
			if utf8.RuneCountInString(candidate) < utf8.RuneCountInString(shortest) {
				shortest = candidate
			}
		}
		return shortest
	}
	return text(anchor)
}

func collectTitles(current *html.Node, out *[]string) {
	for child := current.FirstChild; child != nil; child = child.NextSibling {
		if child.Type != html.ElementNode {
			continue
		}
		if isTitleElement(child) {
			if candidate := cleanTitle(text(child)); candidate != "" {
				*out = append(*out, candidate)
			}
		}
		collectTitles(child, out)
	}
}

func isTitleElement(element *html.Node) bool {
	switch element.Data {
	case "h1", "h2", "h3", "h4":
		return true
	}
	return titleHint.MatchString(attr(element, "class"))
}

func normalized(year, month, day string) string {
	y, yearErr := strconv.Atoi(year)
	m, monthErr := strconv.Atoi(month)
	d, dayErr := strconv.Atoi(day)
	if yearErr != nil || monthErr != nil || dayErr != nil {
		return ""
	}
	if m < 1 || m > 12 || d < 1 || d > 31 {
		return ""
	}
	// 日历上不存在的日期（2 月 31 日）不能当成发布日期。
	parsed := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if parsed.Year() != y || int(parsed.Month()) != m || parsed.Day() != d {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", y, m, d)
}

func walk(node *html.Node, visit func(*html.Node)) {
	visit(node)
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		walk(child, visit)
	}
}

func attr(node *html.Node, name string) string {
	for _, attribute := range node.Attr {
		if attribute.Key == name {
			return attribute.Val
		}
	}
	return ""
}

func text(node *html.Node) string {
	var builder strings.Builder
	var collect func(*html.Node)
	collect = func(current *html.Node) {
		if current.Type == html.TextNode {
			builder.WriteString(current.Data)
			builder.WriteString(" ")
			return
		}
		if current.Type == html.ElementNode && (current.Data == "script" || current.Data == "style") {
			return
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			collect(child)
		}
	}
	collect(node)
	return builder.String()
}
