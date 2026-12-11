package cli

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/grades.js
var readGradesScript string

const (
	gradesService  = "研究生成绩"
	gradesScope    = "self_account_grade_tables"
	gradesEntry    = "https://ehall.seu.edu.cn/gsapp/sys/wdcjappseu/*default/index.do"
	gradesCacheTTL = 6 * time.Hour
)

// 四组成绩表的输出顺序；表头是实测的固定列，顺序不可变。
var gradesGroupOrder = []string{"degree_courses", "non_degree_courses", "compulsory", "undergraduate"}

var gradesColumns = map[string][]string{
	"degree_courses":     {"课程", "课程学分", "成绩", "规格化成绩", "选修学期", "成绩属性"},
	"non_degree_courses": {"课程", "课程学分", "成绩", "规格化成绩", "选修学期", "成绩属性"},
	"compulsory":         {"必修环节", "学分", "成绩"},
	"undergraduate":      {"课程名称", "课程学分", "选修学期", "成绩", "成绩属性"},
}

// 汇总项按页面原值输出，不换算；只接受页面上的纯数字形状。
var gradesSummaryPattern = regexp.MustCompile(`^\d+(?:\.\d+)?$`)

type gradesGroup struct {
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

type gradesReply struct {
	State   string                 `json:"state"`
	Entry   string                 `json:"entry"`
	Groups  map[string]gradesGroup `json:"groups"`
	Summary map[string]string      `json:"summary"`
	Notes   []string               `json:"notes"`
	Space   json.RawMessage        `json:"space"`
}

// decodeGrades 严格解码：多出任何没被要求的字段，整条结果就算无法核验。
func decodeGrades(reply browserReply) (gradesReply, error) {
	var decoded gradesReply
	unverifiable := errors.New("研究生成绩结果无法核验。")
	encoded, err := json.Marshal(reply)
	if err != nil {
		return decoded, unverifiable
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return decoded, unverifiable
	}
	if decoded.State != "ok" || decoded.Entry != gradesEntry {
		return decoded, unverifiable
	}
	if len(decoded.Groups) != len(gradesGroupOrder) || decoded.Summary == nil || decoded.Notes == nil {
		return decoded, unverifiable
	}
	for _, key := range gradesGroupOrder {
		group, present := decoded.Groups[key]
		if !present || group.Rows == nil || !slices.Equal(group.Columns, gradesColumns[key]) {
			return decoded, unverifiable
		}
		for _, row := range group.Rows {
			if len(row) != len(group.Columns) {
				return decoded, unverifiable
			}
		}
	}
	for _, value := range decoded.Summary {
		if !gradesSummaryPattern.MatchString(value) {
			return decoded, unverifiable
		}
	}
	return decoded, nil
}

func unverifiedGrades(reason string) result {
	return result{
		body: object{
			"state": "unverified", "service": gradesService,
			"scope": gradesScope, "entry": gradesEntry, "reason": reason,
		},
		code: 1,
	}
}

// addGrades 注册「研究生成绩（ehall 我的成绩应用）」的只读查询命令。
func addGrades(root *cobra.Command, commands *registry) {
	cmd := &cobra.Command{
		Use:   "grades",
		Short: "查询本科与研究生成绩及学分汇总（支持 --level auto|undergrad|grad）",
		Args:  cobra.NoArgs,
	}
	var session sessionFlags
	session.bind(cmd, "研究生成绩")
	level := bindAcademicLevel(cmd)
	var term string
	var refresh bool
	cmd.Flags().StringVar(&term, "term", "", "按学期筛选本科成绩，例如 2025-2026-3（1=暑期短学期，2=秋，3=春）")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "跳过本地缓存并强制重新获取最新数据")
	previousPreRun := cmd.PreRunE
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if previousPreRun != nil {
			if err := previousPreRun(cmd, args); err != nil {
				return err
			}
		}
		return validateTermFlag(term)
	}
	commands.add(root, cmd, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		lvl := *level
		if lvl == "auto" {
			if cached := readCachedStudentLevel(); cached != "" {
				lvl = cached
			}
		}
		initialLvl := lvl
		gradesCacheKey := func(resolvedLvl string) string {
			return "grades|" + resolvedLvl + "|" + strings.TrimSpace(term)
		}
		if !refresh && !cmd.Flags().Changed("space") {
			if cached, ok := readResponseCache(gradesCacheKey(lvl), gradesCacheTTL, false); ok {
				return result{body: cached}, nil
			}
		}
		input := session.input(cmd)
		input["level"], input["term"], input["kind"] = lvl, term, "grades"
		script := campusBrowser + readGradesScript
		if lvl != "grad" {
			script = campusBrowser + readUndergradAcademicScript
		}
		reply, err := callBrowser(cmd.Context(), script, input, 90*time.Second)
		if err != nil {
			return result{}, err
		}
		if lvl == "auto" && reply.state() == "level_mismatch" {
			gradInput := session.input(cmd)
			if raw, ok := reply["space"]; ok {
				gradInput["space"] = raw
			}
			reply, err = callBrowser(cmd.Context(), campusBrowser+readGradesScript, gradInput, 90*time.Second)
			if err != nil {
				return result{}, err
			}
			lvl = "grad"
			writeCachedStudentLevel("grad")
		}
		if lvl != "grad" && !undergradReplySafe(reply) {
			return result{body: object{"state": "grades_unverified"}, code: 1}, nil
		}
		var newSpace bool
		_ = json.Unmarshal(reply["new_space"], &newSpace)
		delete(reply, "new_space")
		if reply.state() != "ok" {
			// 登录、标签页、表结构等状态原样回传；待登录的空间必须留给用户。
			return reply.result("ok"), nil
		}
		if isUndergradReply(reply, lvl) {
			report, err := decodeUndergradGrades(reply)
			if err != nil {
				return result{body: object{"state": "grades_unverified"}, code: 1}, nil
			}
			writeCachedStudentLevel("undergrad")
			writeLevelAwareResponseCache(gradesCacheKey, initialLvl, "undergrad", report)
			if newSpace {
				finishLookup(cmd.Context(), reply)
			}
			return result{body: report}, nil
		}
		decoded, err := decodeGrades(reply)
		if err != nil {
			return unverifiedGrades(err.Error()), nil
		}
		// 只在成功且空间是本次新建时收掉。
		if newSpace {
			finishLookup(cmd.Context(), reply)
		}
		report := object{
			"state": "ok", "service": gradesService, "scope": gradesScope,
			"entry": gradesEntry, "summary": decoded.Summary, "notes": decoded.Notes,
		}
		total := 0
		for _, key := range gradesGroupOrder {
			group := decoded.Groups[key]
			report[key] = object{"columns": group.Columns, "rows": group.Rows}
			total += len(group.Rows)
		}
		if total == 0 {
			// 四张表都核验通过却一行都没有：如实报没有记录，不当成成功。
			report["state"] = "no_records"
			if raw, present := reply["space"]; present {
				report["space"] = raw
			}
			return result{body: report, code: 1}, nil
		}
		if raw, present := reply["space"]; present {
			report["space"] = raw
		}
		writeLevelAwareResponseCache(gradesCacheKey, initialLvl, "grad", report)
		return result{body: report}, nil
	})
}
