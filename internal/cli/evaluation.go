package cli

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/evaluation.js
var readEvaluation string

const evaluationTimeout = 180 * time.Second
const evaluationService = "本科评教"
const evaluationEntry = "https://pjxt.seu.edu.cn/pjfwapp/sys/wspjyyapp/*default/index.do"

// 门户签发的授权地址与它的查询参数值绝不进回执：出现这些痕迹一律按无法核验处理。
var evaluationTicketMarkers = []string{"gid_=", "sec_version_", "serviceurl", "service_url", "grantdata", "grant_data"}

// 只有这些状态才算「读到了并核验过结构」，其余一律按失败退出。
var evaluationVerifiedStates = []string{"ok", "partial"}

// 这些状态要把任务空间留给用户：登录待办、接管待确认、空间缺失。
var evaluationKeepSpaceStates = []string{
	"login_required", "login_pending", "resume_required", "evaluation_space_missing",
}

// 只读白名单：脚本里出现的接口只能在其中。
var evaluationEndpoints = []string{
	"/pjfwapp/sys/wspjyyapp/modules/xspj/cxxtcs.do",
	"/pjfwapp/sys/wspjyyapp/modules/xspj/cxdqfwqsj.do",
	"/pjfwapp/sys/wspjyyapp/modules/xspj/xnxqzd.do",
	"/pjfwapp/sys/wspjyyapp/modules/xspj/cxxspjwcqk.do",
	"/pjfwapp/sys/wspjyyapp/modules/xspj/cxxslsjlsl.do",
	"/pjfwapp/sys/wspjyyapp/modules/xspj/cxwckfksl.do",
	"/pjfwapp/sys/wspjyyapp/modules/xspj/cxdwpj.do",
}

// 回执里允许出现的顶层键：多一个键就当无法核验。
var evaluationTopLevelKeys = []string{
	"state", "service", "entry", "app", "module", "term", "server_time", "terms", "counts",
	"pending", "history", "failures", "truncated", "pagination_semantics", "notes", "space",
}

// 各组允许的字段来源：字段名取自应用自己的模块脚本，尚未在会话里实测。
var evaluationFieldSources = []string{"app_code_unverified", "unverified"}

var errEvaluationUnverified = errors.New("本科评教结果无法核验。")

func addEvaluation(root *cobra.Command, commands *registry) {
	cmd := &cobra.Command{
		Use:   "evaluation",
		Short: "查询待评教与历史评教记录（只读）",
		Args:  cobra.NoArgs,
	}
	var session sessionFlags
	session.bind(cmd, "本科评教查询")
	commands.add(root, cmd, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		input := session.input(cmd)
		reply, err := callBrowser(cmd.Context(), campusBrowser+readEvaluation, input, evaluationTimeout)
		if err != nil {
			return result{}, err
		}
		var newSpace bool
		_ = json.Unmarshal(reply["new_space"], &newSpace)
		delete(reply, "new_space")
		// 票据保护优先于一切：回执里带授权地址或其参数时，不分状态一律按无法核验处理。
		if !evaluationTicketFree(reply) {
			if newSpace {
				finishLookup(cmd.Context(), reply)
			}
			return result{body: object{
				"state": "evaluation_unverified", "service": evaluationService,
				"entry": evaluationEntry, "reason": "回执里出现了门户授权地址或其参数。",
			}, code: 1}, nil
		}
		state := reply.state()
		if !slices.Contains(evaluationVerifiedStates, state) {
			// 登录待办等状态要把空间留给用户；其余失败状态收掉本次自己新建的空间。
			if newSpace && !slices.Contains(evaluationKeepSpaceStates, state) {
				finishLookup(cmd.Context(), reply)
			}
			if _, hasHint := reply["hint"]; !hasHint {
				hint := ""
				switch state {
				case "grant_ambiguous":
					hint = "当前账号在评教系统存在多条身份授权组（如本研一体化与本科生身份组），CLI 无法自动代选角色；请先在浏览器打开评教页手动选定身份组后重试。"
				case "login_required", "login_pending":
					hint = "请先运行 seu-cli login 完成校园统一认证登录。"
				default:
					hint = "本科评教页面暂未就绪（" + state + "）；可先运行 seu-cli session 检查会话，或在浏览器打开 " + evaluationEntry + " 确认。"
				}
				if raw, err := json.Marshal(hint); err == nil {
					reply["hint"] = raw
				}
			}
			return reply.result("ok"), nil
		}
		if err := evaluationVerified(reply, state); err != nil {
			if newSpace {
				finishLookup(cmd.Context(), reply)
			}
			return result{body: object{
				"state": "evaluation_unverified", "service": evaluationService,
				"entry": evaluationEntry, "reason": err.Error(),
			}, code: 1}, nil
		}
		if newSpace {
			finishLookup(cmd.Context(), reply)
		}
		return reply.result("ok"), nil
	})
}

// evaluationTicketFree 扫一遍回执原文：授权地址及其参数名一旦出现就当泄漏。
func evaluationTicketFree(reply browserReply) bool {
	encoded, err := json.Marshal(map[string]json.RawMessage(reply))
	if err != nil {
		return false
	}
	lower := strings.ToLower(string(encoded))
	for _, marker := range evaluationTicketMarkers {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	return true
}

// evaluationVerified 在 Go 侧再核一次结构：接口白名单、行形状、字段来源与截断标记都要自洽。
func evaluationVerified(reply browserReply, state string) error {
	encoded, err := json.Marshal(map[string]json.RawMessage(reply))
	if err != nil {
		return errEvaluationUnverified
	}
	var body map[string]any
	if err := json.Unmarshal(encoded, &body); err != nil {
		return errEvaluationUnverified
	}
	for key := range body {
		if !slices.Contains(evaluationTopLevelKeys, key) {
			return fmt.Errorf("%w：顶层出现了不允许的键 %q。", errEvaluationUnverified, key)
		}
	}
	truncated, ok := body["truncated"].(bool)
	if !ok {
		return fmt.Errorf("%w：truncated 缺失。", errEvaluationUnverified)
	}
	if truncated != (state == "partial") {
		return fmt.Errorf("%w：状态 %s 与 truncated 不一致。", errEvaluationUnverified, state)
	}
	if err := evaluationTermVerified(body["term"]); err != nil {
		return err
	}
	counts, ok := body["counts"].(map[string]any)
	if !ok {
		return fmt.Errorf("%w：counts 缺失。", errEvaluationUnverified)
	}
	groups := []struct {
		path string
		node any
	}{
		{"server_time", body["server_time"]},
		{"terms", body["terms"]},
		{"counts.pending", counts["pending"]},
		{"counts.history", counts["history"]},
		{"counts.unread_feedback", counts["unread_feedback"]},
		{"pending", body["pending"]},
		{"history", body["history"]},
	}
	sawTruncated := false
	for _, entry := range groups {
		node, err := evaluationNode(entry.path, entry.node)
		if err != nil {
			return err
		}
		endpoint, _ := node["endpoint"].(string)
		if !slices.Contains(evaluationEndpoints, endpoint) {
			return fmt.Errorf("%w：%s 的接口 %q 不在白名单里。", errEvaluationUnverified, entry.path, endpoint)
		}
		rows, err := evaluationRows(entry.path, node)
		if err != nil {
			return err
		}
		source, _ := node["fields_source"].(string)
		if !slices.Contains(evaluationFieldSources, source) {
			return fmt.Errorf("%w：%s 的字段来源未核验。", errEvaluationUnverified, entry.path)
		}
		if entry.path == "pending" || entry.path == "history" {
			if total, ok := node["total_size"].(float64); ok && int(total) > len(rows) {
				sawTruncated = true
			}
		}
	}
	if sawTruncated != truncated {
		return fmt.Errorf("%w：truncated 与列表总数不一致。", errEvaluationUnverified)
	}
	return nil
}

func evaluationTermVerified(value any) error {
	node, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("%w：term 缺失。", errEvaluationUnverified)
	}
	code, ok := node["code"].(string)
	if !ok || code == "" {
		return fmt.Errorf("%w：term 缺少学年学期代码。", errEvaluationUnverified)
	}
	source, _ := node["source"].(string)
	if !slices.Contains(evaluationEndpoints, source) {
		return fmt.Errorf("%w：term 的来源接口 %q 不在白名单里。", errEvaluationUnverified, source)
	}
	return nil
}

func evaluationNode(path string, value any) (map[string]any, error) {
	node, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w：%s 缺失。", errEvaluationUnverified, path)
	}
	if state, _ := node["state"].(string); state != "ok" {
		return nil, fmt.Errorf("%w：%s 的状态是 %v。", errEvaluationUnverified, path, node["state"])
	}
	return node, nil
}

// evaluationRows 要求 rows 真的是列表，且 empty 与行数一致：空结果必须由服务端自己表明。
func evaluationRows(path string, node map[string]any) ([]any, error) {
	rows, present := node["rows"]
	if !present {
		return nil, fmt.Errorf("%w：%s 缺少 rows。", errEvaluationUnverified, path)
	}
	list, ok := rows.([]any)
	if !ok {
		return nil, fmt.Errorf("%w：%s 的 rows 不是列表。", errEvaluationUnverified, path)
	}
	empty, ok := node["empty"].(bool)
	if !ok {
		return nil, fmt.Errorf("%w：%s 缺少 empty。", errEvaluationUnverified, path)
	}
	if empty != (len(list) == 0) {
		return nil, fmt.Errorf("%w：%s 的 empty 与行数不一致。", errEvaluationUnverified, path)
	}
	for index, row := range list {
		if _, ok := row.(map[string]any); !ok {
			return nil, fmt.Errorf("%w：%s[%d] 不是对象。", errEvaluationUnverified, path, index)
		}
	}
	return list, nil
}
