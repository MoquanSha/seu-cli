package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const defaultCampusCalendarOrigin = "https://jwc.seu.edu.cn"

// Overridden only by unit tests with httptest.NewServer.
var campusCalendarBaseURL = defaultCampusCalendarOrigin

var calendarYearFindRe = regexp.MustCompile(`(\d{4})-(\d{4})`)
var calendarYearTitleRe = regexp.MustCompile(`^东南大学(\d{4})-(\d{4})学年校历$`)

var campusCalendarTransport = func() *http.Transport {
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr := base.Clone()
		tr.MaxIdleConnsPerHost = 4
		tr.IdleConnTimeout = 60 * time.Second
		return tr
	}
	return &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
}()

func fetchCampusCalendarHTTP(ctx context.Context, wantedYear string) result {
	base, err := url.Parse(strings.TrimSuffix(campusCalendarBaseURL, "/"))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return result{body: object{"state": "origin_unverified"}, code: 1}
	}
	client := &http.Client{
		Timeout:   15 * time.Second,
		Transport: campusCalendarTransport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if !sameOrigin(req.URL, base) {
				return errors.New("foreign redirect origin")
			}
			return nil
		},
	}
	indexURL := base.String() + "/xl/list.htm"
	indexHTML, finalIndex, state := fetchCalendarHTML(ctx, client, indexURL, base)
	if state != "" {
		return result{body: object{"state": state, "source": indexURL}, code: 1}
	}
	if !strings.HasPrefix(finalIndex.Path, "/xl/") {
		return result{body: object{"state": "path_unverified", "source": finalIndex.String()}, code: 1}
	}

	entries := parseCalendarIndexLinks(indexHTML, finalIndex, base)

	// Match campus_info.js: when no specific year is requested, /xl/list.htm itself is
	// already the current academic year page on jwc.seu.edu.cn (1 HTTP GET instead of 2).
	if wantedYear == "" {
		title, attachments := parseCalendarDetailPage(indexHTML, finalIndex, base)
		if m := calendarYearFindRe.FindStringSubmatch(title); m != nil && validAcademicYear(m[0]) == nil && len(attachments) > 0 {
			return result{body: object{
				"state":       "ok",
				"mode":        "http",
				"year":        m[0],
				"title":       title,
				"source":      finalIndex.String(),
				"attachments": attachments,
			}}
		}
		if len(entries) == 0 {
			if m := calendarYearFindRe.FindStringSubmatch(title); m != nil && validAcademicYear(m[0]) == nil {
				return result{body: object{"state": "attachments_missing", "title": title, "year": m[0], "source": finalIndex.String()}, code: 1}
			}
			return result{body: object{"state": "index_unverified", "source": finalIndex.String()}, code: 1}
		}
		return fetchCalendarDetailResult(ctx, client, entries[0], base)
	}

	for i := range entries {
		if entries[i].Year == wantedYear {
			return fetchCalendarDetailResult(ctx, client, entries[i], base)
		}
	}
	// If the index page itself already renders the requested year, serve it directly.
	title, attachments := parseCalendarDetailPage(indexHTML, finalIndex, base)
	if m := calendarYearFindRe.FindStringSubmatch(title); m != nil && m[0] == wantedYear {
		if len(attachments) == 0 {
			return result{body: object{"state": "attachments_missing", "title": title, "year": wantedYear, "source": finalIndex.String()}, code: 1}
		}
		return result{body: object{
			"state":       "ok",
			"mode":        "http",
			"year":        wantedYear,
			"title":       title,
			"source":      finalIndex.String(),
			"attachments": attachments,
		}}
	}
	avail := make([]string, 0, len(entries))
	for _, e := range entries {
		avail = append(avail, e.Year)
	}
	return result{body: object{"state": "year_not_found", "year": wantedYear, "available": avail, "source": finalIndex.String()}, code: 1}
}

func fetchCalendarDetailResult(ctx context.Context, client *http.Client, chosen calendarIndexLink, base *url.URL) result {
	pageHTML, finalPage, state := fetchCalendarHTML(ctx, client, chosen.URL, base)
	if state != "" {
		return result{body: object{"state": state, "source": chosen.URL}, code: 1}
	}
	title, attachments := parseCalendarDetailPage(pageHTML, finalPage, base)
	if title == "" {
		title = chosen.Title
	}
	if chosen.Year != "" && !strings.Contains(title, chosen.Year) {
		return result{body: object{"state": "title_unverified", "title": title, "year": chosen.Year, "source": finalPage.String()}, code: 1}
	}
	if len(attachments) == 0 {
		return result{body: object{"state": "attachments_missing", "title": title, "year": chosen.Year, "source": finalPage.String()}, code: 1}
	}
	return result{body: object{
		"state":       "ok",
		"mode":        "http",
		"year":        chosen.Year,
		"title":       title,
		"source":      finalPage.String(),
		"attachments": attachments,
	}}
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func allowedCalendarAttachmentHost(u, base *url.URL) bool {
	if sameOrigin(u, base) {
		return true
	}
	host := strings.ToLower(u.Hostname())
	return host == "seu.edu.cn" || strings.HasSuffix(host, ".seu.edu.cn")
}

func fetchCalendarHTML(ctx context.Context, client *http.Client, target string, base *url.URL) ([]byte, *url.URL, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, nil, "page_unverified"
	}
	req.Header.Set("User-Agent", "seu-cli/"+Version)
	resp, err := client.Do(req)
	if err != nil {
		if strings.Contains(err.Error(), "foreign redirect origin") {
			return nil, nil, "origin_unverified"
		}
		return nil, nil, "page_unverified"
	}
	defer resp.Body.Close()
	if !sameOrigin(resp.Request.URL, base) {
		return nil, nil, "origin_unverified"
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, "page_unverified"
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, nil, "page_unverified"
	}
	return body, resp.Request.URL, ""
}

type calendarIndexLink struct {
	Year  string
	Title string
	URL   string
}

func parseCalendarIndexLinks(body []byte, pageURL, base *url.URL) []calendarIndexLink {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	var out []calendarIndexLink
	seen := map[string]bool{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			href := strings.TrimSpace(htmlAttr(n, "href"))
			title := strings.TrimSpace(htmlAttr(n, "title"))
			if title == "" {
				title = collapseSpace(htmlNodeText(n))
			}
			if href != "" && title != "" {
				var year string
				if m := calendarYearTitleRe.FindStringSubmatch(title); m != nil {
					year = m[1] + "-" + m[2]
				} else if m := calendarYearFindRe.FindStringSubmatch(title); m != nil && strings.Contains(title, "校历") {
					year = m[0]
				}
				if year != "" && validAcademicYear(year) == nil {
					if resolved, err := pageURL.Parse(href); err == nil && sameOrigin(resolved, base) {
						resolved.Fragment = ""
						u := resolved.String()
						if !seen[u] {
							seen[u] = true
							out = append(out, calendarIndexLink{Year: year, Title: title, URL: u})
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

func parseCalendarDetailPage(body []byte, pageURL, base *url.URL) (string, []object) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return "", nil
	}
	var title string
	var attachments []object
	seen := map[string]bool{}
	validExts := map[string]bool{
		".pdf": true, ".png": true, ".jpg": true, ".jpeg": true,
		".doc": true, ".docx": true, ".xls": true, ".xlsx": true,
	}
	calendarKinds := []string{"校历", "节假日", "上课时间"}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "title", "h1", "h2":
				if t := collapseSpace(htmlNodeText(n)); t != "" {
					if title == "" || (calendarYearFindRe.MatchString(t) && !calendarYearFindRe.MatchString(title)) {
						title = t
					}
				}
			case "a":
				href := strings.TrimSpace(htmlAttr(n, "href"))
				if href != "" {
					if resolved, err := pageURL.Parse(href); err == nil && allowedCalendarAttachmentHost(resolved, base) && strings.Contains(strings.ToLower(resolved.Path), "/_upload/") {
						ext := strings.ToLower(path.Ext(resolved.Path))
						if validExts[ext] {
							resolved.Fragment = ""
							u := resolved.String()
							name := strings.TrimSpace(htmlAttr(n, "title"))
							if name == "" {
								name = collapseSpace(htmlNodeText(n))
							}
							kind := ""
							for _, kw := range calendarKinds {
								if strings.Contains(name, kw) {
									kind = kw
									break
								}
							}
							if kind != "" && !seen[u] {
								seen[u] = true
								attachments = append(attachments, object{"name": name, "url": u, "kind": kind})
							}
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return title, attachments
}

func htmlAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func htmlNodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(curr *html.Node) {
		if curr.Type == html.TextNode {
			b.WriteString(curr.Data)
		}
		for c := curr.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
