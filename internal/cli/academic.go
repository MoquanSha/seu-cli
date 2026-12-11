package cli

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/academic.js
var readAcademicScript string

const (
	academicExamsEntry        = "https://ehall.seu.edu.cn/gsapp/sys/wdksapp/*default/index.do"
	academicTimetableEntry    = "https://ehall.seu.edu.cn/gsapp/sys/kbcxappseu/*default/index.do"
	academicExamsCacheTTL     = 6 * time.Hour
	academicTimetableCacheTTL = 24 * time.Hour
)

type academicTerm struct {
	Year   string `json:"year"`
	Season string `json:"season"`
}

type academicExam struct {
	Kind       string `json:"kind"`
	CourseName string `json:"course_name"`
	CourseCode string `json:"course_code,omitempty"`
	Date       string `json:"date,omitempty"`
	Time       string `json:"time,omitempty"`
	Location   string `json:"location,omitempty"`
	Campus     string `json:"campus,omitempty"`
	Seat       string `json:"seat,omitempty"`
}

// The reply is decoded strictly: a field the script was not asked for (a name,
// a student row, a link) makes the whole result unverifiable.
type academicExamsReply struct {
	State string          `json:"state"`
	Entry string          `json:"entry"`
	Scope string          `json:"scope"`
	Term  academicTerm    `json:"term"`
	Empty bool            `json:"empty"`
	Exams []academicExam  `json:"exams"`
	Space json.RawMessage `json:"space"`
}

// One displayed course row: the eleven columns of the measured header, in
// order. Only what the cell shows is carried over; no identifier and no link.
type academicCourse struct {
	YearTerm   string `json:"year_term"`
	CourseCode string `json:"course_code"`
	CourseName string `json:"course_name"`
	ClassName  string `json:"class_name"`
	Campus     string `json:"campus"`
	Department string `json:"department"`
	Mode       string `json:"mode"`
	Teacher    string `json:"teacher"`
	Enrollment string `json:"enrollment"`
	Schedule   string `json:"schedule"`
	Remark     string `json:"remark"`
}

// The timetable reply carries no term: the term is never inferred from the page
// body.
type academicTimetableReply struct {
	State   string           `json:"state"`
	Entry   string           `json:"entry"`
	Scope   string           `json:"scope"`
	Headers []string         `json:"headers"`
	Empty   bool             `json:"empty"`
	Courses []academicCourse `json:"courses"`
	Space   json.RawMessage  `json:"space"`
}

// The measured fixed header of the detail table, in order.
var academicTimetableHeaders = []string{
	"学年学期", "课程代码", "课程名称", "班级名称", "校区", "开课单位",
	"上课方式", "任课教师", "上课人数", "上课时间地点", "备注",
}

func decodeAcademicReply(reply browserReply, target any) error {
	encoded, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func validAcademicTerm(term academicTerm) bool {
	return validAcademicYear(term.Year) == nil && strings.TrimSpace(term.Season) != ""
}

func decodeAcademicExams(reply browserReply) (academicExamsReply, error) {
	var decoded academicExamsReply
	unverifiable := errors.New("研究生考试安排结果无法核验。")
	if err := decodeAcademicReply(reply, &decoded); err != nil {
		return decoded, unverifiable
	}
	if decoded.State != "ok" || decoded.Entry != academicExamsEntry || decoded.Scope != "current_term" {
		return decoded, unverifiable
	}
	if !validAcademicTerm(decoded.Term) || decoded.Exams == nil || decoded.Empty != (len(decoded.Exams) == 0) {
		return decoded, unverifiable
	}
	for _, exam := range decoded.Exams {
		if strings.TrimSpace(exam.CourseName) == "" || (exam.Kind != "exam" && exam.Kind != "assessment") {
			return decoded, unverifiable
		}
	}
	return decoded, nil
}

func decodeAcademicTimetable(reply browserReply) (academicTimetableReply, error) {
	var decoded academicTimetableReply
	unverifiable := errors.New("研究生课表结果无法核验。")
	if err := decodeAcademicReply(reply, &decoded); err != nil {
		return decoded, unverifiable
	}
	if decoded.State != "ok" || decoded.Entry != academicTimetableEntry || decoded.Scope != "course_table_headers" {
		return decoded, unverifiable
	}
	if !slices.Equal(decoded.Headers, academicTimetableHeaders) {
		return decoded, unverifiable
	}
	if decoded.Courses == nil || decoded.Empty != (len(decoded.Courses) == 0) {
		return decoded, unverifiable
	}
	for _, course := range decoded.Courses {
		if strings.TrimSpace(course.CourseName) == "" {
			return decoded, unverifiable
		}
	}
	return decoded, nil
}

func addAcademic(root *cobra.Command, commands *registry) {
	group := &cobra.Command{
		Use: "academic", Short: "查询本科与研究生教务信息（课表/考试/跑操/奖助/公开讲座）",
		Args: cobra.NoArgs, RunE: requireCommand,
	}
	root.AddCommand(group)
	addUndergradServices(group, commands)
	addCertificateTypes(group, commands)
	addGraduationGuides(group, commands)
	addAcademicLectures(group, commands)

	exams := &cobra.Command{
		Use:   "exams",
		Short: "只读查询当前学期的考试安排（支持本科与研究生）",
		Args:  cobra.NoArgs,
	}
	var examsSession sessionFlags
	examsSession.bind(exams, "考试安排")
	examsLevel := bindAcademicLevel(exams)
	var examsRefresh bool
	exams.Flags().BoolVar(&examsRefresh, "refresh", false, "跳过本地缓存并强制重新获取最新数据")
	commands.add(group, exams, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		lvl := *examsLevel
		if lvl == "auto" {
			if cached := readCachedStudentLevel(); cached != "" {
				lvl = cached
			}
		}
		initialLvl := lvl
		examsCacheKey := func(resolvedLvl string) string {
			return "exams|" + resolvedLvl
		}
		if !examsRefresh && !cmd.Flags().Changed("space") {
			if cached, ok := readResponseCache(examsCacheKey(lvl), academicExamsCacheTTL, false); ok {
				return result{body: cached}, nil
			}
		}
		input := examsSession.input(cmd)
		input["kind"], input["level"] = "exams", lvl
		script := campusBrowser + readAcademicScript
		if lvl != "grad" {
			script = campusBrowser + readUndergradAcademicScript
		}
		reply, err := callBrowser(cmd.Context(), script, input, 90*time.Second)
		if err != nil {
			return result{}, err
		}
		if lvl == "auto" && reply.state() == "level_mismatch" {
			gradInput := examsSession.input(cmd)
			gradInput["kind"] = "exams"
			if raw, ok := reply["space"]; ok {
				gradInput["space"] = raw
			}
			reply, err = callBrowser(cmd.Context(), campusBrowser+readAcademicScript, gradInput, 90*time.Second)
			if err != nil {
				return result{}, err
			}
			lvl = "grad"
			writeCachedStudentLevel("grad")
		}
		if lvl != "grad" && !undergradReplySafe(reply) {
			return result{body: object{"state": "exams_unverified"}, code: 1}, nil
		}
		var newSpace bool
		_ = json.Unmarshal(reply["new_space"], &newSpace)
		delete(reply, "new_space")
		if reply.state() != "ok" {
			return reply.result("ok"), nil
		}
		if isUndergradReply(reply, lvl) {
			report, err := decodeUndergradExams(reply)
			if err != nil {
				return result{body: object{"state": "exams_unverified"}, code: 1}, nil
			}
			writeCachedStudentLevel("undergrad")
			writeLevelAwareResponseCache(examsCacheKey, initialLvl, "undergrad", report)
			if newSpace {
				finishLookup(cmd.Context(), reply)
			}
			return result{body: report}, nil
		}
		decoded, err := decodeAcademicExams(reply)
		if err != nil {
			return result{}, err
		}
		// 只在成功且空间是本次新建时收掉；登录待办等状态要把空间留给用户。
		if newSpace {
			finishLookup(cmd.Context(), reply)
		}
		report := object{
			"state": "ok", "entry": academicExamsEntry, "scope": decoded.Scope,
			"term": decoded.Term, "empty": decoded.Empty, "exams": decoded.Exams, "count": len(decoded.Exams),
		}
		if raw, present := reply["space"]; present {
			report["space"] = raw
		}
		writeLevelAwareResponseCache(examsCacheKey, initialLvl, "grad", report)
		return result{body: report}, nil
	})

	timetable := &cobra.Command{
		Use:   "timetable",
		Short: "只读查询当前课表中的课程及上课时间地点（支持本科与研究生）",
		Args:  cobra.NoArgs,
	}
	var timetableSession sessionFlags
	timetableSession.bind(timetable, "课表")
	timetableLevel := bindAcademicLevel(timetable)
	var term, dayFilter string
	var week int
	var timetableRefresh bool
	timetable.Flags().StringVar(&term, "term", "", "学期，例如 2025-2026-3（1=暑期短学期，2=秋，3=春）")
	timetable.Flags().IntVar(&week, "week", 0, "周次，0 表示当前周")
	timetable.Flags().StringVar(&dayFilter, "day", "", "按星期筛选（today|tomorrow|1..7|周一..周日）")
	timetable.Flags().BoolVar(&timetableRefresh, "refresh", false, "跳过本地缓存并强制重新获取最新数据")
	previousPreRun := timetable.PreRunE
	timetable.PreRunE = func(cmd *cobra.Command, args []string) error {
		if previousPreRun != nil {
			if err := previousPreRun(cmd, args); err != nil {
				return err
			}
		}
		if week < 0 {
			return errors.New("--week 必须是非负整数")
		}
		if strings.TrimSpace(dayFilter) != "" {
			if _, _, err := resolveDayFilter(dayFilter, shanghaiNow()); err != nil {
				return err
			}
		}
		return validateTermFlag(term)
	}
	commands.add(group, timetable, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		lvl := *timetableLevel
		if lvl == "auto" {
			if cached := readCachedStudentLevel(); cached != "" {
				lvl = cached
			}
		}
		initialLvl := lvl
		timetableCacheKey := func(resolvedLvl string) string {
			return "timetable|" + resolvedLvl + "|" + strings.TrimSpace(term) + "|" + strconv.Itoa(week)
		}
		if !timetableRefresh && !cmd.Flags().Changed("space") {
			if cached, ok := readResponseCache(timetableCacheKey(lvl), academicTimetableCacheTTL, false); ok {
				return result{body: applyTimetableDayFilter(cached, dayFilter, shanghaiNow())}, nil
			}
		}
		input := timetableSession.input(cmd)
		input["kind"], input["level"], input["term"], input["week"] = "timetable", lvl, term, week
		script := campusBrowser + readAcademicScript
		if lvl != "grad" {
			script = campusBrowser + readUndergradAcademicScript
		}
		reply, err := callBrowser(cmd.Context(), script, input, 90*time.Second)
		if err != nil {
			return result{}, err
		}
		if lvl == "auto" && reply.state() == "level_mismatch" {
			gradInput := timetableSession.input(cmd)
			gradInput["kind"] = "timetable"
			if raw, ok := reply["space"]; ok {
				gradInput["space"] = raw
			}
			reply, err = callBrowser(cmd.Context(), campusBrowser+readAcademicScript, gradInput, 90*time.Second)
			if err != nil {
				return result{}, err
			}
			lvl = "grad"
			writeCachedStudentLevel("grad")
		}
		if lvl != "grad" && !undergradReplySafe(reply) {
			return result{body: object{"state": "timetable_unverified"}, code: 1}, nil
		}
		var newSpace bool
		_ = json.Unmarshal(reply["new_space"], &newSpace)
		delete(reply, "new_space")
		if reply.state() != "ok" {
			return reply.result("ok"), nil
		}
		if isUndergradReply(reply, lvl) {
			report, err := decodeUndergradTimetable(reply)
			if err != nil {
				return result{body: object{"state": "timetable_unverified"}, code: 1}, nil
			}
			writeCachedStudentLevel("undergrad")
			if courses, ok := report["courses"].([]undergradTimetableCourse); ok {
				termVal, _ := report["term"].(string)
				curWeek, _ := report["current_week"].(int)
				writeTimetableCache(termVal, curWeek, courses)
			}
			writeLevelAwareResponseCache(timetableCacheKey, initialLvl, "undergrad", report)
			report = applyTimetableDayFilter(report, dayFilter, shanghaiNow())
			if newSpace {
				finishLookup(cmd.Context(), reply)
			}
			return result{body: report}, nil
		}
		decoded, err := decodeAcademicTimetable(reply)
		if err != nil {
			return result{}, err
		}
		if newSpace {
			finishLookup(cmd.Context(), reply)
		}
		report := object{
			"state": "ok", "entry": academicTimetableEntry, "scope": decoded.Scope,
			"headers": decoded.Headers, "empty": decoded.Empty, "courses": decoded.Courses, "count": len(decoded.Courses),
		}
		if raw, present := reply["space"]; present {
			report["space"] = raw
		}
		writeLevelAwareResponseCache(timetableCacheKey, initialLvl, "grad", report)
		return result{body: report}, nil
	})
}

func applyTimetableDayFilter(report object, dayFilter string, now time.Time) object {
	if report == nil {
		return nil
	}
	out := make(object, len(report)+1)
	for k, v := range report {
		out[k] = v
	}
	if strings.TrimSpace(dayFilter) == "" {
		switch courses := report["courses"].(type) {
		case []undergradTimetableCourse:
			copied := make([]undergradTimetableCourse, len(courses))
			copy(copied, courses)
			out["courses"] = copied
		case []any:
			copied := make([]any, len(courses))
			copy(copied, courses)
			out["courses"] = copied
		}
		return out
	}
	if out["level"] != "undergrad" {
		return out
	}
	targetWD, wdLabel, err := resolveDayFilter(dayFilter, now)
	if err != nil || targetWD <= 0 {
		return out
	}
	switch courses := report["courses"].(type) {
	case []undergradTimetableCourse:
		filtered := make([]undergradTimetableCourse, 0, len(courses))
		for _, c := range courses {
			if c.Weekday == targetWD {
				filtered = append(filtered, c)
			}
		}
		out["courses"] = filtered
		out["count"] = len(filtered)
		out["empty"] = len(filtered) == 0
		out["day_filter"] = wdLabel
	case []any:
		filtered := make([]any, 0, len(courses))
		for _, raw := range courses {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if courseMapWeekday(m) == targetWD {
				cp := make(map[string]any, len(m))
				for mk, mv := range m {
					cp[mk] = mv
				}
				filtered = append(filtered, cp)
			}
		}
		out["courses"] = filtered
		out["count"] = len(filtered)
		out["empty"] = len(filtered) == 0
		out["day_filter"] = wdLabel
	}
	return out
}

func courseMapWeekday(m map[string]any) int {
	switch v := m["weekday"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	default:
		return 0
	}
}

func resolveDayFilter(raw string, now time.Time) (int, string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, "", nil
	}
	names := []string{"", "周一", "周二", "周三", "周四", "周五", "周六", "周日"}
	goWeekday := func(t time.Time) int {
		w := int(t.Weekday())
		if w == 0 {
			return 7
		}
		return w
	}
	switch s {
	case "today", "今天", "今日":
		w := goWeekday(now)
		return w, names[w], nil
	case "tomorrow", "明天", "明日":
		w := goWeekday(now.AddDate(0, 0, 1))
		return w, names[w], nil
	case "1", "周一", "星期一", "mon", "monday":
		return 1, "周一", nil
	case "2", "周二", "星期二", "tue", "tuesday":
		return 2, "周二", nil
	case "3", "周三", "星期三", "wed", "wednesday":
		return 3, "周三", nil
	case "4", "周四", "星期四", "thu", "thursday":
		return 4, "周四", nil
	case "5", "周五", "星期五", "fri", "friday":
		return 5, "周五", nil
	case "6", "周六", "星期六", "sat", "saturday":
		return 6, "周六", nil
	case "7", "周日", "周天", "星期日", "星期天", "sun", "sunday":
		return 7, "周日", nil
	default:
		return 0, "", errors.New("--day 只能是 today、tomorrow、1..7 或 周一..周日")
	}
}
