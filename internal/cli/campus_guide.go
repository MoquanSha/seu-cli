package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type guideEntry struct {
	Section string `json:"section"`
	Name    string `json:"name"`
	Phone   string `json:"phone,omitempty"`
	Note    string `json:"note"`
	Source  string `json:"source"`
}

const guideHandbook = "https://bme.seu.edu.cn/_upload/article/files/58/a9/52ba4a9d45e49fac7f8c13e7abea/e232337a-5b6d-41d3-ab7d-15c6139790a3.pdf#page=106"
const guideRepair = "https://zwc.seu.edu.cn/2025/0609/c60883a534703/pagem.htm"
const guideMap = "https://yingxin.seu.edu.cn/27756/list.htm"
const guideExpress = "https://www.seu.edu.cn/english/MailingDeliveryService/list.htm"

var guideDirectory = []guideEntry{
	{"contacts", "网信中心", "025-83790808", "校园网络与信息服务咨询。", "https://nic.seu.edu.cn/"},
	{"contacts", "九龙湖校区保卫处 / 校园110", "025-52090110", "校内报警。", guideHandbook},
	{"contacts", "四牌楼校区保卫处 / 校园110", "025-83790110", "校内报警。", guideHandbook},
	{"contacts", "丁家桥校区保卫处 / 校园110", "025-83272438", "校内报警。", guideHandbook},
	{"contacts", "九龙湖校医院", "025-52090120", "校医院急诊。", guideHandbook},
	{"contacts", "四牌楼校医院", "025-83792293", "校医院急诊。", guideHandbook},
	{"contacts", "九龙湖总务处报修", "025-52090484", "校园公共设施维修。", guideRepair},
	{"contacts", "四牌楼总务处报修", "025-83792848", "校园公共设施维修。", guideRepair},
	{"contacts", "教务处教务科", "025-52090218", "本科教务咨询。", "https://jwc.seu.edu.cn/jwk_21853/list.htm"},
	{"contacts", "九龙湖大学生心理健康教育中心", "025-52090277", "心理咨询预约。", "https://xsc.seu.edu.cn/2019/0529/c23368a275593/pagem.htm"},
	{"aed", "AED 自动体外除颤器", "", "打开云游东南地图，点右侧 AED 标识，再点红色设备图标查看最近设备的具体位置。紧急情况拨打 120，并请身边人取设备。", guideMap},
	{"express", "九龙湖快递点", "", "橘园可查看西门快递中心，桃园、梅园可查看东门快递中心。邮局在桃园食堂南侧，请核对取件通知。", guideExpress},
	{"express", "四牌楼快递点", "", "沙塘园、西区和东区分别设取件点，请核对包裹的到站通知。", guideExpress},
	{"express", "丁家桥快递点", "", "校区东门菜鸟驿站，具体取件点以到站通知为准。", "https://cis.seu.edu.cn/2024/0630/c54391a495978/page.htm"},
	{"express", "班车与校内接驳车", "", "校际班车安排见总务处公告。校内接驳车请从数智东南进入云游东南查看实时位置，也可运行 seu-cli campus shuttle。", "https://zwc.seu.edu.cn/_s77/60882/listm.psp"},
}

func addCampusGuide(group *cobra.Command, commands *registry) {
	var section string
	var live bool
	cmd := &cobra.Command{Use: "guide [关键词]", Short: "检索校园生活指南与 SEU Wiki 热点", Args: cobra.MaximumNArgs(1)}
	cmd.Flags().StringVar(&section, "section", "", "选择 contacts、aed、express、wiki 或 hot")
	cmd.Flags().BoolVar(&live, "live", false, "从 SEU Wiki 公开接口搜索")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if cmd.Flags().Changed("section") && !slices.Contains([]string{"contacts", "aed", "express", "wiki", "hot"}, section) {
			return errors.New("--section 必须为 contacts、aed、express、wiki 或 hot")
		}
		return nil
	}
	commands.add(group, cmd, "none", "read", func(cmd *cobra.Command, args []string) (result, error) {
		keyword := strings.TrimSpace(strings.Join(args, " "))
		if section == "wiki" || section == "hot" || live && section == "" {
			wikiSection := section
			if wikiSection == "" {
				wikiSection = "wiki"
			}
			body, err := readGuideWiki(cmd.Context(), wikiSection, keyword)
			return result{body: body}, err
		}
		items := []guideEntry{}
		for _, item := range guideDirectory {
			if section != "" && item.Section != section {
				continue
			}
			if strings.Contains(strings.ToLower(strings.Join([]string{item.Name, item.Phone, item.Note, item.Section}, " ")), strings.ToLower(keyword)) {
				items = append(items, item)
			}
		}
		body := object{"state": "ok", "mode": "directory", "items": items, "count": len(items), "query": keyword}
		if live && keyword != "" {
			wiki, err := readGuideWiki(cmd.Context(), "wiki", keyword)
			if err != nil {
				return result{}, err
			}
			body["wiki"] = wiki
		}
		return result{body: body}, nil
	}, positional("keyword", "检索关键词", "?", ""))
}

func readGuideWiki(ctx context.Context, section, keyword string) (object, error) {
	base := strings.TrimSuffix(strings.TrimSpace(os.Getenv("SEU_CLI_WIKI_BASE")), "/")
	if base == "" {
		base = "https://seu.wiki"
	}
	path := "/api/v1/items"
	if section == "hot" {
		path = "/api/v1/hot-topics"
	}
	endpoint, err := url.Parse(base + path)
	if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, errors.New("SEU_CLI_WIKI_BASE 需要 HTTP(S) 基址")
	}
	if keyword != "" && section == "wiki" {
		q := endpoint.Query()
		q.Set("q", keyword)
		endpoint.RawQuery = q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("SEU Wiki 请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SEU Wiki 返回 HTTP %d", resp.StatusCode)
	}
	const maxBytes = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxBytes {
		return nil, errors.New("SEU Wiki 响应超过 2 MiB")
	}
	var page struct {
		Items []object `json:"items"`
		Page  object   `json:"page"`
	}
	if err := json.Unmarshal(raw, &page); err != nil || page.Items == nil {
		return nil, errors.New("SEU Wiki 响应缺少有效的 items 数组")
	}
	if section == "hot" && keyword != "" {
		page.Items = slices.DeleteFunc(page.Items, func(item object) bool {
			title, _ := item["title"].(string)
			summary, _ := item["summary"].(string)
			return !strings.Contains(strings.ToLower(title+" "+summary), strings.ToLower(keyword))
		})
	}
	body := object{"state": "ok", "mode": "live", "source": endpoint.String(), "query": keyword, "section": section, "count": len(page.Items), "items": page.Items}
	if page.Page != nil {
		body["page"] = page.Page
	}
	return body, nil
}

func addCampusDorm(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "dorm", Short: "查看数智东南学生公寓入口与办理指引", Args: cobra.NoArgs}
	commands.add(group, cmd, "none", "read", func(_ *cobra.Command, _ []string) (result, error) {
		return result{body: object{
			"state": "ok", "mode": "directory", "entry": "数智东南 → 工作台 → 学生公寓", "portal_status": "login_required",
			"note":        "个人住宿信息需在门户登录后查看，页面可见功能取决于账号和楼栋。",
			"electricity": "从学生公寓查看本楼栋的用电查询入口，核对校区、楼栋及房间后，以页面显示的余额和更新时间为准。若无此入口，请向楼栋值班室确认。",
			"housing":     "住宿信息、入住调整和维修办理请查看学生公寓通知，或联系宿舍服务台。",
			"return":      "归寝登记、请假和异常记录按楼栋及学院当日通知办理，有疑问联系楼栋值班室。",
			"help":        []object{{"campus": "九龙湖", "phone": "025-52090478"}, {"campus": "四牌楼、丁家桥", "phone": "025-83792789"}},
			"source":      "https://zwc.seu.edu.cn/2020/0911/c4297a345266/page.htm",
		}}, nil
	})
}
