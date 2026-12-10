package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"
)

const appName = "数智东南"

var errCampusUnsupported = errors.New("实时工作台需要 macOS 上的数智东南客户端。")

type integration struct {
	name     string
	portal   string
	commands []string
	note     string
}

var integrations = []integration{
	{"校园卡", "https://i.seu.edu.cn/", []string{"seu-cli balance card", "seu-cli spending"}, "查询校园卡余额和个人消费明细。"},
	{"校园卡充值", "https://vcard-app.seu.edu.cn/plat/shouyeUser", []string{"seu-cli recharge status", "seu-cli recharge open", "seu-cli recharge alert"}, "检查充值入口、预填充值页和查询低余额状态。"},
	{"网络服务", "https://selfservice.seu.edu.cn/Self/", []string{"seu-cli balance network", "seu-cli network summary", "seu-cli network bills", "seu-cli network topups"}, "查询校园网余额、流量、账单和充值记录。"},
	{"报修咨询服务", repairPortal, []string{"seu-cli repair schema", "seu-cli repair draft", "seu-cli repair open", "seu-cli repair prepare", "seu-cli repair history", "seu-cli repair detail"}, "查询本人报修记录，可准备表单，由本人提交。"},
	{"信息门户应用中心", portalHomeURL, []string{"seu-cli portal apps"}, "查询门户当前可见的一批应用。"},
	{"待办中心", "https://todo.seu.edu.cn/h5/pages/my/TodoList", []string{"seu-cli portal tasks", "seu-cli portal application"}, "查询本人待办和申请列表及可核验的申请进度。"},
	{"课表", portalHomeURL, []string{"seu-cli academic timetable"}, "查询本科或研究生课表。"},
	{"考试信息", portalHomeURL, []string{"seu-cli academic exams"}, "查询本科或研究生考试安排。"},
	{"图书借阅", "https://libopac.seu.edu.cn/opac/search_adv.php", []string{"seu-cli library loans"}, "查询本人当前在借记录。"},
	{"研修间预约", "https://libic.seu.edu.cn/", []string{"seu-cli library rooms"}, "查询区域、房间占用和空闲时段。"},
	{"东大校历", "https://jwc.seu.edu.cn/xl/list.htm", []string{"seu-cli campus calendar"}, "查询教务处公开校历及附件。"},
	{"校园接驳车", "https://yingxin.seu.edu.cn/27756/list.htm", []string{"seu-cli campus shuttle"}, "提供官方公告和实时入口指引。实时班次、预计到站时间在官方入口查看。"},
	{"教室查借", "https://its.seu.edu.cn/its/crb/front/", []string{"seu-cli classrooms"}, "查询校区楼栋和指定日期的教室占用。"},
	{"场馆预约", "https://dndxyyg.seu.edu.cn/yy-sys/pc/home", []string{"seu-cli sports"}, "查询体育场馆、时段和本人预约记录。"},
	{"成绩查询", portalHomeURL, []string{"seu-cli grades"}, "查询本人可见的本科或研究生成绩与学分汇总（支持 --level auto|undergrad|grad）。"},
	{"第二课堂", "https://dekt.seu.edu.cn/zhtw/", []string{"seu-cli activities"}, "查询活动列表、本人活动和学时。"},
	{"学位进度查询", degreeGuideURL, []string{"seu-cli academic degree-progress"}, "提供学位和毕业进度查询入口及硕博学位申请流程。"},
	{"校盲评阅书", blindReviewGuideURL, []string{"seu-cli academic blind-review"}, "提供研究生院发布的查询和领取方式。"},
	{"研究生证明", portalHomeURL, []string{"seu-cli academic certificate-types"}, "查询当前研究生账号在官方页面可选的证明类型。"},
	{"素养讲座", "https://seugs.seu.edu.cn/29941/list.htm", []string{"seu-cli academic lectures"}, "查询教务处和研究生院公开讲座公告，按发布日期筛选。"},
	{"跑操体测", "", []string{"seu-cli academic pe"}, "查询跑操、体测入口及账号可用状态。"},
	{"素质讲座", "", []string{"seu-cli academic suzhi-lectures"}, "查看本科素质讲座入口及公开公告。"},
	{"我的奖勤助贷", "", []string{"seu-cli academic aid"}, "查看本科奖勤助贷入口与查询指引。"},
	{"数智东南消息/日程", "", []string{"seu-cli campus messages", "seu-cli campus schedule"}, "通过客户端可访问性界面查询当前账号可见的消息、通知与日程。"},
	{"生活指南", "", []string{"seu-cli campus guide"}, "检索常用电话、AED 和快递指引，查询 SEU Wiki 条目与热点。"},
	{"学生公寓", "", []string{"seu-cli campus dorm"}, "提供宿舍电费、住宿管理和归寝入口指引。"},
	{"预约系统", "", []string{"seu-cli classrooms find", "seu-cli library rooms"}, "查找空闲教室和研修间，使用对应预约子命令预览操作。"},
	{"今日简报", "", []string{"seu-cli today", "seu-cli today --offline"}, "一站式汇总今日课表、最新通知讲座与数智东南桌面消息。"},
	{"公开通知与讲座", "https://jwc.seu.edu.cn/", []string{"seu-cli notices list", "seu-cli notices fetch", "seu-cli notices sync", "seu-cli notices digest"}, "无需登录抓取、同步与检索全校公开通知与学术讲座。"},
	{"本科评教", evaluationEntry, []string{"seu-cli evaluation"}, "查询本科待评教课程与历史评教记录。"},
	{"财务缴费与票据", "https://caiwuchujf.seu.edu.cn/", []string{"seu-cli finance bills", "seu-cli finance invoices", "seu-cli finance projects", "seu-cli finance reimbursements", "seu-cli finance remuneration"}, "查询财务处应缴欠费、已缴记录、电子票据及综合信息平台项目与报销。"},
	{"本地配置与自动登录", "", []string{"seu-cli config init", "seu-cli config get", "seu-cli config set", "seu-cli auth setup"}, "管理本地默认校区/学段/输出格式偏好，以及安全凭据库自动登录配置。"},
	{"MCP Server", "", []string{"seu-cli mcp"}, "通过标准输入输出向 Agent 提供已启用的工具。"},
}

type workbenchApp struct {
	Name     string `json:"name"`
	Subtitle string `json:"subtitle"`
}

type workbenchCatalog struct {
	App        string         `json:"app"`
	Apps       []workbenchApp `json:"apps"`
	Version    string         `json:"version"`
	Build      string         `json:"build"`
	Categories []string       `json:"categories"`
	Error      string         `json:"error"`
}

func campusExecutable() (string, error) {
	if runtime.GOOS != "darwin" {
		return "", errCampusUnsupported
	}
	if executable, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(executable); err == nil {
			executable = resolved
		}
		// Prefer the helper installed with this CLI.
		path := filepath.Join(filepath.Dir(executable), "seu-campus")
		if isExecutableFile(path) {
			return path, nil
		}
	}
	if path, err := exec.LookPath("seu-campus"); err == nil {
		return path, nil
	}
	return "", errors.New("没有找到 seu-campus 辅助程序。")
}

func readWorkbench(ctx context.Context) (workbenchCatalog, error) {
	var report workbenchCatalog
	bin, err := campusExecutable()
	if errors.Is(err, errCampusUnsupported) {
		return report, &workbenchUnavailable{reason: "unsupported_platform", message: err.Error()}
	}
	if err != nil {
		return report, &workbenchUnavailable{reason: "helper_not_found", message: err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "catalog")
	cmd.WaitDelay = 2 * time.Second
	output, runErr := cmd.Output()
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return report, &workbenchUnavailable{reason: "helper_timeout", message: "读取数智东南工作台超时（10 秒）。", retryable: true}
	case context.Canceled:
		return report, &workbenchUnavailable{reason: "interrupted", message: "读取数智东南工作台被中断。", retryable: true}
	}
	if err := json.Unmarshal(output, &report); err != nil {
		return report, &workbenchUnavailable{reason: "invalid_helper_output", message: "无法读取数智东南工作台目录。", retryable: true}
	}
	if runErr != nil && report.Error == "" {
		return report, &workbenchUnavailable{reason: "helper_failed", message: "seu-campus 读取工作台失败。", retryable: true}
	}
	return report, nil
}

// classifyWorkbench 把读不到工作台的原因归类：没装/找不到 helper、客户端没开或没权限、超时。
func classifyWorkbench(catalog workbenchCatalog, err error) *workbenchUnavailable {
	if err != nil {
		var unavailable *workbenchUnavailable
		if errors.As(err, &unavailable) {
			return unavailable
		}
		return &workbenchUnavailable{reason: "helper_failed", message: err.Error(), retryable: true}
	}
	message := catalog.Error
	if message == "" {
		message = "数智东南工作台当前不可读。"
	}
	return &workbenchUnavailable{reason: "workbench_unavailable", message: message, retryable: true}
}

func addServices(root *cobra.Command, commands *registry) {
	cmd := &cobra.Command{
		Use: "services [name]", Short: "查看已接入的服务，或用 --live 读取工作台目录",
		Aliases: []string{"list"},
		Args:    cobra.MaximumNArgs(1),
	}
	var live bool
	cmd.Flags().BoolVar(&live, "live", false, "读取数智东南当前的工作台应用列表")
	commands.add(root, cmd, "desktop_session_for_live", "read", func(cmd *cobra.Command, args []string) (result, error) {
		name := ""
		if len(args) == 1 {
			name = args[0]
		}
		return services(cmd.Context(), name, live), nil
	}, positional("name", "按应用名称查看详情", "?", nil))
}

// workbenchUnavailable 区分 --live 读不到工作台的原因，便于判断是否可重试。
type workbenchUnavailable struct {
	reason    string
	message   string
	retryable bool
}

func (e *workbenchUnavailable) Error() string { return e.message }

const (
	workbenchScopeRegistered = "registered_services"
	workbenchScopeVisible    = "visible_workbench"
)

var workbenchRequires = []string{"数智东南客户端", "macOS 辅助功能权限"}

func services(ctx context.Context, name string, live bool) result {
	return servicesWith(ctx, name, live, readWorkbench)
}

func servicesWith(ctx context.Context, name string, live bool, read func(context.Context) (workbenchCatalog, error)) result {
	var catalog workbenchCatalog
	scope := workbenchScopeRegistered
	if live {
		var err error
		catalog, err = read(ctx)
		if err != nil || catalog.Error != "" {
			unavailable := classifyWorkbench(catalog, err)
			return result{body: object{
				"state":     "catalog_unavailable",
				"scope":     workbenchScopeVisible,
				"reason":    unavailable.reason,
				"message":   unavailable.message,
				"requires":  workbenchRequires,
				"fallback":  "seu-cli services",
				"retryable": unavailable.retryable,
			}, code: 1}
		}
		scope = workbenchScopeVisible
	} else {
		catalog.App = appName
		for _, service := range integrations {
			catalog.Apps = append(catalog.Apps, workbenchApp{Name: service.name})
		}
	}
	entries := make([]object, 0, len(catalog.Apps))
	available := 0
	var selected object
	for _, app := range catalog.Apps {
		entry := object{"name": app.Name, "state": "catalogued"}
		if app.Subtitle != "" {
			entry["subtitle"] = app.Subtitle
		}
		for _, service := range integrations {
			if app.Name == service.name {
				entry["state"] = "cli_available"
				entry["portal"] = service.portal
				entry["commands"] = service.commands
				entry["note"] = service.note
				available++
				break
			}
		}
		if selected == nil && name != "" && (name == app.Name || name == app.Subtitle) {
			selected = entry
		}
		entries = append(entries, entry)
	}
	if name != "" && selected == nil {
		return result{body: object{"state": "service_not_found", "name": name, "scope": scope}, code: 1}
	}
	report := object{
		"state": "ok", "app": catalog.App, "scope": scope,
		"count": len(entries), "cli_available": available,
	}
	if live {
		report["version"], report["build"], report["categories"] = catalog.Version, catalog.Build, catalog.Categories
	} else {
		// 静态目录是「已接入 CLI 的服务登记」，不等于工作台当前可见的应用。
		report["note"] = "这是已接入 CLI 的服务登记，不等于数智东南工作台当前可见的应用；后者用 seu-cli services --live 读取。"
	}
	if name == "" {
		report["services"] = entries
	} else {
		report["service"] = selected
	}
	return result{body: report}
}
