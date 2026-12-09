package cli

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/finance.js
var readFinance string

const financeTimeout = 120 * time.Second

// 只有这些状态才算「读到了并核验过结构」，其余一律按失败退出。
var financeVerifiedStates = []string{"ok", "no_paid_records", "no_invoices", "partial"}

// getUser 只用于判定登录，字段值一律不进结果；这里再核一次它没有夹带别的键。
var financeLoginCheckKeys = []string{"endpoint", "state", "code", "reason", "status", "msg"}

type financeQuery struct {
	page     int
	pageSize int
	search   string
	from     string
	to       string
}

func (q *financeQuery) bind(cmd *cobra.Command) {
	cmd.Flags().Var(decimalInt{&q.page}, "page", "页码，从 1 开始；分页语义未实测")
	cmd.Flags().Var(decimalInt{&q.pageSize}, "page-size", "每页条数；实测只验证过 5，上限未实测")
	cmd.Flags().StringVar(&q.search, "search", "", "接口的 search 参数；匹配字段未实测，留空即不带筛选")
	cmd.Flags().StringVar(&q.from, "from", "", "起始日期 YYYY-MM-DD，须与 --to 同用；接口的日期格式未实测")
	cmd.Flags().StringVar(&q.to, "to", "", "结束日期 YYYY-MM-DD，须与 --from 同用；接口的日期格式未实测")
	cmd.MarkFlagsRequiredTogether("from", "to")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { return q.validate(cmd) }
}

func (q *financeQuery) validate(cmd *cobra.Command) error {
	if q.page < 1 {
		return errors.New("--page 必须是正整数。")
	}
	if q.pageSize < 1 || q.pageSize > 100 {
		return errors.New("--page-size 必须在 1 到 100 之间。")
	}
	if !cmd.Flags().Changed("from") && !cmd.Flags().Changed("to") {
		return nil
	}
	for _, date := range []struct{ flag, value string }{{"--from", q.from}, {"--to", q.to}} {
		parsed, err := time.Parse(time.DateOnly, date.value)
		if err != nil || parsed.Format(time.DateOnly) != date.value {
			return fmt.Errorf("%s 必须是有效的 YYYY-MM-DD 日期。", date.flag)
		}
	}
	if q.from > q.to {
		return errors.New("--from 必须早于或等于 --to。")
	}
	return nil
}

func (q *financeQuery) fill(input object) {
	input["page"], input["page_size"], input["search"] = q.page, q.pageSize, q.search
	input["from"], input["to"] = q.from, q.to
}

func financeToday() (string, error) {
	loc, err := shanghaiLocation()
	if err != nil {
		return "", err
	}
	return time.Now().In(loc).Format(time.DateOnly), nil
}

func addFinance(root *cobra.Command, commands *registry) {
	group := &cobra.Command{
		Use: "finance", Short: "只读查询财务处缴费平台的应缴、已缴与电子票据",
		Args: cobra.NoArgs, RunE: requireCommand,
	}
	root.AddCommand(group)

	bills := &cobra.Command{Use: "bills", Short: "查询财务处欠费部门汇总、缴费项目与已缴记录（只读）", Args: cobra.NoArgs}
	billQuery := financeQuery{page: 1, pageSize: 5}
	billQuery.bind(bills)
	dueDetail := false
	bills.Flags().BoolVar(&dueDetail, "due-detail", false,
		"额外按 sysId 查询 /query/userfee 应缴明细；该接口尚未实测")
	var billSession sessionFlags
	billSession.bind(bills, "财务处缴费查询")
	commands.add(group, bills, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		today, err := financeToday()
		if err != nil {
			return result{}, err
		}
		input := billSession.input(cmd)
		billQuery.fill(input)
		input["command"], input["due_detail"], input["today"] = "bills", dueDetail, today
		return financeLookup(cmd, input)
	})

	invoices := &cobra.Command{Use: "invoices", Short: "查询财务处电子票据的开票状态与链接（只读，不下载）", Args: cobra.NoArgs}
	invoiceQuery := financeQuery{page: 1, pageSize: 5}
	invoiceQuery.bind(invoices)
	var invoiceSession sessionFlags
	invoiceSession.bind(invoices, "财务处票据查询")
	commands.add(group, invoices, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		today, err := financeToday()
		if err != nil {
			return result{}, err
		}
		input := invoiceSession.input(cmd)
		invoiceQuery.fill(input)
		input["command"], input["due_detail"], input["today"] = "invoices", false, today
		return financeLookup(cmd, input)
	})

	// 综合信息平台的报销、酬金与经费余额：只读，注册在 finance_reimburse.go。
	addFinanceReimburse(group, commands)
}

func financeLookup(cmd *cobra.Command, input object) (result, error) {
	reply, err := callBrowser(cmd.Context(), campusBrowser+readFinance, input, financeTimeout)
	if err != nil {
		return result{}, err
	}
	var newSpace bool
	_ = json.Unmarshal(reply["new_space"], &newSpace)
	delete(reply, "new_space")
	if !slices.Contains(financeVerifiedStates, reply.state()) {
		return reply.result("ok"), nil
	}
	body, err := financeDecode(reply)
	if err != nil {
		return result{}, err
	}
	if err := financeVerified(body); err != nil {
		return result{}, err
	}
	// 只在核验通过且空间是本次新建时收掉；登录待办等状态要把空间留给用户。
	if newSpace {
		finishLookup(cmd.Context(), reply)
	}
	return reply.result("ok"), nil
}

func financeDecode(reply browserReply) (map[string]any, error) {
	encoded, err := json.Marshal(map[string]json.RawMessage(reply))
	if err != nil {
		return nil, errors.New("财务处结果无法核验。")
	}
	var body map[string]any
	if err := json.Unmarshal(encoded, &body); err != nil {
		return nil, errors.New("财务处结果无法核验。")
	}
	return body, nil
}

var errFinanceUnverified = errors.New("财务处结果无法核验。")

func financeNode(path string, value any) (map[string]any, error) {
	node, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w：%s 缺失。", errFinanceUnverified, path)
	}
	if state, _ := node["state"].(string); state != "ok" {
		return nil, fmt.Errorf("%w：%s 的状态是 %v。", errFinanceUnverified, path, node["state"])
	}
	return node, nil
}

// financeListNode 要求 rows 真的是数组；空数组必须显式声明 empty，
// 免得把「结构没读对」当成「没有记录」。
func financeListNode(path string, node map[string]any) error {
	rows, present := node["rows"]
	if !present {
		return fmt.Errorf("%w：%s 缺少 rows。", errFinanceUnverified, path)
	}
	list, ok := rows.([]any)
	if !ok {
		return fmt.Errorf("%w：%s 的 rows 不是列表。", errFinanceUnverified, path)
	}
	if len(list) == 0 {
		if empty, _ := node["empty"].(bool); !empty {
			return fmt.Errorf("%w：%s 为空但没有声明 empty。", errFinanceUnverified, path)
		}
	}
	return nil
}

func financeVerified(body map[string]any) error {
	command, _ := body["command"].(string)
	if command != "bills" && command != "invoices" {
		return fmt.Errorf("%w：未知的命令 %v。", errFinanceUnverified, body["command"])
	}
	if err := financeLoginCheckVerified(body["login_check"]); err != nil {
		return err
	}
	if command == "invoices" {
		tickets, err := financeNode("tickets", body["tickets"])
		if err != nil {
			return err
		}
		return financeListNode("tickets", tickets)
	}
	due, err := financeNode("due", body["due"])
	if err != nil {
		return err
	}
	departments, err := financeNode("due.departments", due["departments"])
	if err != nil {
		return err
	}
	if err := financeListNode("due.departments", departments); err != nil {
		return err
	}
	if details, present := due["details"]; present {
		list, ok := details.([]any)
		if !ok {
			return fmt.Errorf("%w：due.details 不是列表。", errFinanceUnverified)
		}
		for index, entry := range list {
			node, err := financeNode(fmt.Sprintf("due.details[%d]", index), entry)
			if err != nil {
				return err
			}
			if err := financeListNode(fmt.Sprintf("due.details[%d]", index), node); err != nil {
				return err
			}
		}
	}
	paid, err := financeNode("paid", body["paid"])
	if err != nil {
		return err
	}
	items, err := financeNode("paid.items", paid["items"])
	if err != nil {
		return err
	}
	if err := financeListNode("paid.items", items); err != nil {
		return err
	}
	records, ok := paid["records"].([]any)
	if !ok {
		return fmt.Errorf("%w：paid.records 不是列表。", errFinanceUnverified)
	}
	for index, entry := range records {
		path := fmt.Sprintf("paid.records[%d]", index)
		node, err := financeNode(path, entry)
		if err != nil {
			return err
		}
		if err := financeListNode(path, node); err != nil {
			return err
		}
		attempts, ok := node["attempts"].([]any)
		if !ok || len(attempts) == 0 {
			return fmt.Errorf("%w：%s 缺少 attempts。", errFinanceUnverified, path)
		}
	}
	// 没有缴费项目时退回到裸参数的 billList 查询，同样必须带着尝试记录。
	if fallback, present := paid["fallback"]; present && fallback != nil {
		node, err := financeNode("paid.fallback", fallback)
		if err != nil {
			return err
		}
		if err := financeListNode("paid.fallback", node); err != nil {
			return err
		}
		attempts, ok := node["attempts"].([]any)
		if !ok || len(attempts) == 0 {
			return fmt.Errorf("%w：paid.fallback 缺少 attempts。", errFinanceUnverified)
		}
	}
	return nil
}

// getUser 的返回值含身份证、护照、手机、邮箱：除了判定登录所需的几个键，
// 任何多余的键都当作无法核验，绝不放行。
func financeLoginCheckVerified(value any) error {
	node, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("%w：login_check 缺失。", errFinanceUnverified)
	}
	if state, _ := node["state"].(string); state != "ok" {
		return fmt.Errorf("%w：login_check 的状态是 %v。", errFinanceUnverified, node["state"])
	}
	for key := range node {
		if !slices.Contains(financeLoginCheckKeys, key) {
			return fmt.Errorf("%w：login_check 带有不允许的键 %q。", errFinanceUnverified, key)
		}
	}
	return nil
}
