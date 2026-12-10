package cli

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

//go:embed browser/undergrad_academic.js
var readUndergradAcademicScript string

var academicTermPattern = regexp.MustCompile(`^\d{4}-\d{4}-[123]$`)

func bindAcademicLevel(cmd *cobra.Command) *string {
	level := "auto"
	cmd.Flags().StringVar(&level, "level", "auto", "学段：auto、undergrad 或 grad")
	previous := cmd.PreRunE
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if level != "auto" && level != "undergrad" && level != "grad" {
			return errors.New("--level 只能是 auto、undergrad 或 grad")
		}
		if previous != nil {
			return previous(cmd, args)
		}
		return nil
	}
	return &level
}

func validateTermFlag(term string) error {
	if strings.TrimSpace(term) != "" && !academicTermPattern.MatchString(term) {
		return errors.New("--term 格式应为 YYYY-YYYY-1、YYYY-YYYY-2 或 YYYY-YYYY-3（1=暑期短学期，2=秋季，3=春季）")
	}
	return nil
}

func undergradReplySafe(reply browserReply) bool {
	data, err := json.Marshal(reply)
	if err != nil {
		return false
	}
	text := strings.ToLower(string(data))
	for _, token := range []string{"gid_=", "sec_version_", "serviceurl", "service_url", "grantdata", "ticket="} {
		if strings.Contains(text, token) {
			return false
		}
	}
	return true
}

func isUndergradReply(reply browserReply, level string) bool {
	if level == "undergrad" {
		return true
	}
	if level == "grad" {
		return false
	}
	var got string
	if raw, ok := reply["level"]; ok {
		_ = json.Unmarshal(raw, &got)
	}
	return got == "undergrad"
}

type undergradTimetableCourse struct {
	CourseName   string `json:"course_name"`
	CourseCode   string `json:"course_code"`
	Teacher      string `json:"teacher"`
	Location     string `json:"location"`
	Weekday      int    `json:"weekday"`
	StartSection int    `json:"start_section"`
	EndSection   int    `json:"end_section"`
	WeeksText    string `json:"weeks_text"`
	ClassID      string `json:"class_id"`
}

type undergradTimetableReply struct {
	State       string                     `json:"state"`
	Level       string                     `json:"level"`
	Term        string                     `json:"term"`
	CurrentWeek int                        `json:"current_week"`
	QueryWeek   int                        `json:"query_week"`
	Courses     []undergradTimetableCourse `json:"courses"`
	Space       json.RawMessage            `json:"space"`
}

func decodeUndergradTimetable(reply browserReply) (object, error) {
	if !undergradReplySafe(reply) {
		return nil, errors.New("unsafe reply")
	}
	encoded, err := json.Marshal(reply)
	if err != nil {
		return nil, err
	}
	var decoded undergradTimetableReply
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		return nil, err
	}
	if decoded.State != "ok" || decoded.Term == "" || decoded.Courses == nil {
		return nil, errors.New("invalid undergrad timetable")
	}
	report := object{
		"state":        "ok",
		"level":        "undergrad",
		"service":      "本科课表",
		"term":         decoded.Term,
		"current_week": decoded.CurrentWeek,
		"query_week":   decoded.QueryWeek,
		"count":        len(decoded.Courses),
		"empty":        len(decoded.Courses) == 0,
		"courses":      decoded.Courses,
	}
	if raw, ok := reply["space"]; ok {
		report["space"] = raw
	}
	return report, nil
}

type undergradGradeCourse struct {
	Term           string  `json:"term"`
	CourseName     string  `json:"course_name"`
	CourseCode     string  `json:"course_code"`
	Credits        float64 `json:"credits"`
	Score          any     `json:"score"`
	GradeLevel     string  `json:"grade_level"`
	CourseNature   string  `json:"course_nature"`
	CourseCategory string  `json:"course_category"`
	StudyMode      string  `json:"study_mode"`
	Passed         bool    `json:"passed"`
}

type undergradGradesReply struct {
	State         string                 `json:"state"`
	Level         string                 `json:"level"`
	Term          string                 `json:"term"`
	Courses       []undergradGradeCourse `json:"courses"`
	CreditSummary map[string]any         `json:"credit_summary"`
	Space         json.RawMessage        `json:"space"`
}

func decodeUndergradGrades(reply browserReply) (object, error) {
	if !undergradReplySafe(reply) {
		return nil, errors.New("unsafe reply")
	}
	encoded, err := json.Marshal(reply)
	if err != nil {
		return nil, err
	}
	var decoded undergradGradesReply
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		return nil, err
	}
	if decoded.State != "ok" || decoded.Courses == nil {
		return nil, errors.New("invalid undergrad grades")
	}
	type termAgg struct {
		count, passed, failed  int
		totalCred, earnedCred  float64
		weightedSum, gradedSum float64
	}
	var totalCredits, earnedCredits, weightedSum, gradedCredits float64
	passedCount := 0
	termMap := map[string]*termAgg{}
	for _, c := range decoded.Courses {
		tKey := strings.TrimSpace(c.Term)
		if tKey == "" {
			tKey = "未知学期"
		}
		agg := termMap[tKey]
		if agg == nil {
			agg = &termAgg{}
			termMap[tKey] = agg
		}
		agg.count++
		if c.Credits > 0 {
			totalCredits += c.Credits
			agg.totalCred += c.Credits
			if c.Passed {
				earnedCredits += c.Credits
				agg.earnedCred += c.Credits
			}
			if numScore, ok := parseNumericScore(c.Score); ok {
				weightedSum += numScore * c.Credits
				gradedCredits += c.Credits
				agg.weightedSum += numScore * c.Credits
				agg.gradedSum += c.Credits
			}
		}
		if c.Passed {
			passedCount++
			agg.passed++
		} else {
			agg.failed++
		}
	}
	round2 := func(v float64) float64 { return math.Round(v*100) / 100 }
	termKeys := make([]string, 0, len(termMap))
	for k := range termMap {
		termKeys = append(termKeys, k)
	}
	sort.Strings(termKeys)
	byTerm := make([]object, 0, len(termKeys))
	for _, k := range termKeys {
		agg := termMap[k]
		entry := object{
			"term":           k,
			"course_count":   agg.count,
			"passed_count":   agg.passed,
			"failed_count":   agg.failed,
			"total_credits":  round2(agg.totalCred),
			"earned_credits": round2(agg.earnedCred),
		}
		if agg.gradedSum > 0 {
			entry["weighted_avg_score"] = round2(agg.weightedSum / agg.gradedSum)
		}
		byTerm = append(byTerm, entry)
	}
	creditSummary := object{
		"total_credits":  round2(totalCredits),
		"earned_credits": round2(earnedCredits),
		"course_count":   len(decoded.Courses),
		"passed_count":   passedCount,
		"failed_count":   len(decoded.Courses) - passedCount,
		"by_term":        byTerm,
	}
	if gradedCredits > 0 {
		creditSummary["weighted_avg_score"] = round2(weightedSum / gradedCredits)
	}
	report := object{
		"state":          "ok",
		"level":          "undergrad",
		"service":        "本科成绩",
		"term":           decoded.Term,
		"courses":        decoded.Courses,
		"credit_summary": creditSummary,
	}
	if raw, ok := reply["space"]; ok {
		report["space"] = raw
	}
	return report, nil
}

type undergradExamItem struct {
	CourseName string  `json:"course_name"`
	CourseCode string  `json:"course_code"`
	ExamName   string  `json:"exam_name"`
	Date       string  `json:"date"`
	Time       string  `json:"time"`
	Location   string  `json:"location"`
	Seat       string  `json:"seat"`
	Teacher    string  `json:"teacher"`
	Credits    float64 `json:"credits"`
}

type undergradExamsReply struct {
	State string              `json:"state"`
	Level string              `json:"level"`
	Term  string              `json:"term"`
	Exams []undergradExamItem `json:"exams"`
	Space json.RawMessage     `json:"space"`
}

func decodeUndergradExams(reply browserReply) (object, error) {
	if !undergradReplySafe(reply) {
		return nil, errors.New("unsafe reply")
	}
	encoded, err := json.Marshal(reply)
	if err != nil {
		return nil, err
	}
	var decoded undergradExamsReply
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		return nil, err
	}
	if decoded.State != "ok" || decoded.Exams == nil {
		return nil, errors.New("invalid undergrad exams")
	}
	report := object{
		"state":   "ok",
		"level":   "undergrad",
		"service": "本科考试安排",
		"term":    decoded.Term,
		"count":   len(decoded.Exams),
		"empty":   len(decoded.Exams) == 0,
		"exams":   decoded.Exams,
	}
	if raw, ok := reply["space"]; ok {
		report["space"] = raw
	}
	return report, nil
}

func addUndergradServices(group *cobra.Command, commands *registry) {
	services := []struct {
		name, short string
		body        object
	}{
		{
			"pe", "本科跑操体测入口与规则",
			object{
				"state": "ok", "auth": "none", "effect": "read", "scope": "official_entry_guide",
				"entry":    "数智东南 → 跑操体测",
				"guidance": "本科早操和体测要求以数智东南跑操体测模块及学校当学年通知为准，可在模块内查询个人跑操次数、免测/补测申请及体测安排。",
			},
		},
		{
			"suzhi-lectures", "本科素质讲座入口与通知",
			object{
				"state": "ok", "auth": "none", "effect": "read", "scope": "official_entry_guide",
				"entry": "数智东南 → 素质讲座",
				"sources": []object{
					{"name": "东南大学本科生院公开通知", "url": "https://jwc.seu.edu.cn/"},
				},
				"guidance": "本命令指本科素质讲座（区别于研究生素养讲座），讲座预告、报名入口、学分认定与记录查询以数智东南门户模块及本科生院公开通知为准。",
			},
		},
		{
			"aid", "本科奖勤助贷办理说明",
			object{
				"state": "ok", "auth": "none", "effect": "read", "scope": "official_entry_guide",
				"entry": "数智东南 → 我的奖勤助贷",
				"modules": []object{
					{"name": "奖学金", "guidance": "查看评选通知、申报条件、申请入口与审核进度。"},
					{"name": "助学金", "guidance": "查看国家/社会助学金资助项目及受助状态。"},
					{"name": "助学贷款", "guidance": "查询生源地/校园地助学贷款申请、回执录入与确认事项。"},
					{"name": "勤工助学", "guidance": "查看校内勤工助学岗位发布、申请与聘用工时记录。"},
					{"name": "困难补助", "guidance": "查看临时困难补助及专项资助申请与办理进度。"},
					{"name": "学费缓缴", "guidance": "查询绿色通道与学费缓缴申请及审批状态。"},
					{"name": "荣誉称号", "guidance": "查看三好学生、优秀学生干部等荣誉称号评选通知与结果。"},
				},
			},
		},
	}
	for _, item := range services {
		item := item
		command := &cobra.Command{Use: item.name, Short: item.short, Args: cobra.NoArgs}
		commands.add(group, command, "none", "read", func(_ *cobra.Command, _ []string) (result, error) {
			return result{body: item.body}, nil
		})
	}
}

func parseNumericScore(v any) (float64, bool) {
	switch tv := v.(type) {
	case float64:
		if !math.IsNaN(tv) && !math.IsInf(tv, 0) && tv >= 0 && tv <= 100 {
			return tv, true
		}
	case int:
		if tv >= 0 && tv <= 100 {
			return float64(tv), true
		}
	case string:
		s := strings.TrimSpace(tv)
		if s == "" {
			return 0, false
		}
		if n, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 && n <= 100 {
			return n, true
		}
	}
	return 0, false
}
