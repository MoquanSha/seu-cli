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

//go:embed browser/activities.js
var readActivities string

const activitiesTimeout = 120 * time.Second
const activitiesService = "第二课堂"
const activitiesEntry = "https://dekt.seu.edu.cn/zhtw/"

// 只有这些状态才算「读到了并核验过结构」，其余一律按失败退出。
var activitiesVerifiedStates = []string{"ok", "partial"}

// 这些状态要把任务空间留给用户：登录待办、接管待确认、空间缺失。
var activitiesKeepSpaceStates = []string{
	"login_required", "login_pending", "resume_required", "activities_space_missing",
}

// 只读白名单：脚本里出现的列表接口只能在其中。
var activitiesListEndpoints = []string{
	"/zhtw/zyz/hdzx/ajaxList",
	"/zhtw/zyz/wdhd/ajaxList",
	"/zhtw/zyz/zyzck/ajaxList",
}

// 回执里允许出现的顶层键：多一个键就当无法核验，免得把令牌或个人信息带出来。
var activitiesTopLevelKeys = []string{
	"state", "service", "entry", "ctx", "campus_activities", "lists", "failures",
	"truncated", "amount_unit", "pagination_semantics", "notes", "space",
}

// 我的时长页允许输出的行字段；个人身份与联系方式只列字段名，不输出值。
var activitiesHoursFields = []string{"nj", "xymc", "jdxlmc", "grxjmc", "hds", "fwzsc", "cgs", "jssj"}
var activitiesHoursWithheld = []string{"xh", "xm", "sjh", "dzxx", "yyjnmc", "qtyymc", "qtjnmc"}

// ctx 只回计数：多带任何键都当无法核验（ctx 里含姓名、学号、院系）。
var activitiesCtxKeys = []string{"code", "success", "menu_count"}

var errActivitiesUnverified = errors.New("第二课堂结果无法核验。")

func addActivities(root *cobra.Command, commands *registry) {
	cmd := &cobra.Command{
		Use:   "activities",
		Short: "查询第二课堂活动与学时，以及预演/报名活动",
		Args:  cobra.NoArgs,
	}
	var session sessionFlags
	session.bind(cmd, "第二课堂查询")
	commands.add(root, cmd, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		input := session.input(cmd)
		reply, err := callBrowser(cmd.Context(), campusBrowser+readActivities, input, activitiesTimeout)
		if err != nil {
			return result{}, err
		}
		var newSpace bool
		_ = json.Unmarshal(reply["new_space"], &newSpace)
		delete(reply, "new_space")
		state := reply.state()
		if !slices.Contains(activitiesVerifiedStates, state) {
			// 登录待办等状态要把空间留给用户；其余失败状态收掉本次自己新建的空间。
			if newSpace && !slices.Contains(activitiesKeepSpaceStates, state) {
				finishLookup(cmd.Context(), reply)
			}
			return reply.result("ok"), nil
		}
		if err := activitiesVerified(reply, state); err != nil {
			if newSpace {
				finishLookup(cmd.Context(), reply)
			}
			return result{body: object{
				"state": "activities_unverified", "service": activitiesService,
				"entry": activitiesEntry, "reason": err.Error(),
			}, code: 1}, nil
		}
		if err := sanitizeActivitiesReply(reply); err != nil {
			if newSpace {
				finishLookup(cmd.Context(), reply)
			}
			return result{body: object{
				"state": "activities_unverified", "service": activitiesService,
				"entry": activitiesEntry, "reason": err.Error(),
			}, code: 1}, nil
		}
		if newSpace {
			finishLookup(cmd.Context(), reply)
		}
		return reply.result("ok"), nil
	})
}

// activitiesVerified 在 Go 侧再核一次结构：接口白名单、行形状、令牌与个人信息都不许出现。
func activitiesVerified(reply browserReply, state string) error {
	encoded, err := json.Marshal(map[string]json.RawMessage(reply))
	if err != nil {
		return errActivitiesUnverified
	}
	// 访问令牌（.me）只许在页面里用，绝不能进结果。
	if strings.Contains(string(encoded), ".me") {
		return fmt.Errorf("%w：结果里出现了访问令牌参数。", errActivitiesUnverified)
	}
	var body map[string]any
	if err := json.Unmarshal(encoded, &body); err != nil {
		return errActivitiesUnverified
	}
	for key := range body {
		if !slices.Contains(activitiesTopLevelKeys, key) {
			return fmt.Errorf("%w：顶层出现了不允许的键 %q。", errActivitiesUnverified, key)
		}
	}
	truncated, ok := body["truncated"].(bool)
	if !ok {
		return fmt.Errorf("%w：truncated 缺失。", errActivitiesUnverified)
	}
	if truncated != (state == "partial") {
		return fmt.Errorf("%w：状态 %s 与 truncated 不一致。", errActivitiesUnverified, state)
	}
	if err := activitiesCtxVerified(body["ctx"]); err != nil {
		return err
	}
	if err := activitiesCampusVerified(body["campus_activities"]); err != nil {
		return err
	}
	lists, ok := body["lists"].([]any)
	if !ok || len(lists) != len(activitiesListEndpoints) {
		return fmt.Errorf("%w：lists 缺失或数量不对。", errActivitiesUnverified)
	}
	seen := map[string]bool{}
	for index, entry := range lists {
		path := fmt.Sprintf("lists[%d]", index)
		node, err := activitiesNode(path, entry)
		if err != nil {
			return err
		}
		endpoint, _ := node["endpoint"].(string)
		if !slices.Contains(activitiesListEndpoints, endpoint) {
			return fmt.Errorf("%w：%s 的接口 %q 不在白名单里。", errActivitiesUnverified, path, endpoint)
		}
		if seen[endpoint] {
			return fmt.Errorf("%w：%s 的接口 %q 重复。", errActivitiesUnverified, path, endpoint)
		}
		seen[endpoint] = true
		rows, err := activitiesRows(path, node)
		if err != nil {
			return err
		}
		for _, field := range []string{"count", "page_index", "page_size", "total_pages"} {
			if _, ok := node[field].(float64); !ok {
				return fmt.Errorf("%w：%s 缺少计数 %s。", errActivitiesUnverified, path, field)
			}
		}
		if err := activitiesFiltersVerified(path, node); err != nil {
			return err
		}
		key, _ := node["key"].(string)
		if key == "my_hours" {
			if err := activitiesHoursVerified(path, node, rows); err != nil {
				return err
			}
			continue
		}
		for rowIndex, row := range rows {
			if _, ok := row.(map[string]any); !ok {
				return fmt.Errorf("%w：%s[%d] 不是对象。", errActivitiesUnverified, path, rowIndex)
			}
		}
	}
	return nil
}

func activitiesCtxVerified(value any) error {
	node, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("%w：ctx 缺失。", errActivitiesUnverified)
	}
	for key := range node {
		if !slices.Contains(activitiesCtxKeys, key) {
			return fmt.Errorf("%w：ctx 带有不允许的键 %q。", errActivitiesUnverified, key)
		}
	}
	if _, ok := node["menu_count"].(float64); !ok {
		return fmt.Errorf("%w：ctx 缺少菜单数量。", errActivitiesUnverified)
	}
	return nil
}

func activitiesCampusVerified(value any) error {
	node, err := activitiesNode("campus_activities", value)
	if err != nil {
		return err
	}
	rows, err := activitiesRows("campus_activities", node)
	if err != nil {
		return err
	}
	if source, _ := node["fields_source"].(string); source != "measured" {
		return fmt.Errorf("%w：校园活动的字段来源未核验。", errActivitiesUnverified)
	}
	for index, row := range rows {
		if _, ok := row.(map[string]any); !ok {
			return fmt.Errorf("%w：campus_activities[%d] 不是对象。", errActivitiesUnverified, index)
		}
	}
	return nil
}

func activitiesNode(path string, value any) (map[string]any, error) {
	node, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w：%s 缺失。", errActivitiesUnverified, path)
	}
	if state, _ := node["state"].(string); state != "ok" {
		return nil, fmt.Errorf("%w：%s 的状态是 %v。", errActivitiesUnverified, path, node["state"])
	}
	return node, nil
}

// activitiesRows 要求 rows 真的是列表，且 empty 与行数一致：空结果必须由服务端自己表明。
func activitiesRows(path string, node map[string]any) ([]any, error) {
	rows, present := node["rows"]
	if !present {
		return nil, fmt.Errorf("%w：%s 缺少 rows。", errActivitiesUnverified, path)
	}
	list, ok := rows.([]any)
	if !ok {
		return nil, fmt.Errorf("%w：%s 的 rows 不是列表。", errActivitiesUnverified, path)
	}
	empty, ok := node["empty"].(bool)
	if !ok {
		return nil, fmt.Errorf("%w：%s 缺少 empty。", errActivitiesUnverified, path)
	}
	if empty != (len(list) == 0) {
		return nil, fmt.Errorf("%w：%s 的 empty 与行数不一致。", errActivitiesUnverified, path)
	}
	return list, nil
}

func activitiesFiltersVerified(path string, node map[string]any) error {
	keys, ok := node["query_keys"].([]any)
	if !ok {
		return fmt.Errorf("%w：%s 缺少 query_keys。", errActivitiesUnverified, path)
	}
	for _, key := range keys {
		if _, ok := key.(string); !ok {
			return fmt.Errorf("%w：%s 的 query_keys 不是字符串。", errActivitiesUnverified, path)
		}
	}
	filters, ok := node["filters"].(map[string]any)
	if !ok {
		return fmt.Errorf("%w：%s 缺少 filters。", errActivitiesUnverified, path)
	}
	for key, value := range filters {
		if key == ".me" {
			return fmt.Errorf("%w：%s 的 filters 带了访问令牌参数。", errActivitiesUnverified, path)
		}
		text, ok := value.(string)
		if !ok {
			return fmt.Errorf("%w：%s 的 filters 值不是字符串。", errActivitiesUnverified, path)
		}
		if len(text) >= 24 && !strings.ContainsAny(text, ",:/") {
			return fmt.Errorf("%w：%s 的 filters 值像令牌。", errActivitiesUnverified, path)
		}
	}
	return nil
}

// activitiesHoursVerified 要求我的时长页只输出学时与记录相关字段，且被扣下的字段一个都不出现。
func activitiesHoursVerified(path string, node map[string]any, rows []any) error {
	withheld, ok := node["withheld_fields"].([]any)
	if !ok || len(withheld) != len(activitiesHoursWithheld) {
		return fmt.Errorf("%w：%s 缺少扣下的字段清单。", errActivitiesUnverified, path)
	}
	for _, name := range activitiesHoursWithheld {
		found := false
		for _, entry := range withheld {
			if entry == name {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%w：%s 的扣下字段清单缺 %q。", errActivitiesUnverified, path, name)
		}
	}
	for index, row := range rows {
		entry, ok := row.(map[string]any)
		if !ok {
			return fmt.Errorf("%w：%s[%d] 不是对象。", errActivitiesUnverified, path, index)
		}
		for key := range entry {
			if slices.Contains(activitiesHoursWithheld, key) {
				return fmt.Errorf("%w：%s[%d] 出现了被扣下的字段 %q。", errActivitiesUnverified, path, index, key)
			}
			if !slices.Contains(activitiesHoursFields, key) {
				return fmt.Errorf("%w：%s[%d] 出现了未声明的字段 %q。", errActivitiesUnverified, path, index, key)
			}
		}
	}
	return nil
}

// activitiesSensitiveRowKeys are stripped on the Go side from my_activities / activity_center rows
// so student ID, name, student profile objects, phone, email, and ID number never leak in JSON output.
var activitiesSensitiveRowKeys = []string{
	"xh", "xm", "xsjbxx", "sjh", "dzxx", "sfzh", "phone", "mobile", "email", "idcard", "sfz",
}

func sanitizeActivitiesReply(reply browserReply) error {
	rawLists, ok := reply["lists"]
	if !ok {
		return nil
	}
	var lists []map[string]any
	if err := json.Unmarshal(rawLists, &lists); err != nil {
		return fmt.Errorf("%w：lists 脱敏解码失败。", errActivitiesUnverified)
	}
	for _, node := range lists {
		rows, ok := node["rows"].([]any)
		if !ok {
			continue
		}
		for _, item := range rows {
			sanitizeSensitiveMap(item)
		}
	}
	encoded, err := json.Marshal(lists)
	if err != nil {
		return fmt.Errorf("%w：lists 脱敏编码失败。", errActivitiesUnverified)
	}
	reply["lists"] = encoded
	return nil
}

func sanitizeSensitiveMap(v any) {
	switch tv := v.(type) {
	case map[string]any:
		for key, child := range tv {
			if slices.Contains(activitiesSensitiveRowKeys, strings.ToLower(key)) {
				delete(tv, key)
				continue
			}
			sanitizeSensitiveMap(child)
		}
	case []any:
		for _, child := range tv {
			sanitizeSensitiveMap(child)
		}
	}
}
