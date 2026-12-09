package cli

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/academic.js
var readAcademicScript string

const (
	academicExamsEntry     = "https://ehall.seu.edu.cn/gsapp/sys/wdksapp/*default/index.do"
	academicTimetableEntry = "https://ehall.seu.edu.cn/gsapp/sys/kbcxappseu/*default/index.do"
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
		Use: "academic", Short: "查询研究生教务信息、办事入口和公开讲座",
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
	commands.add(group, exams, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		lvl := *examsLevel
		if lvl == "auto" {
			if cached := readCachedStudentLevel(); cached != "" {
				lvl = cached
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
	var term string
	var week int
	var icsPath, termStart string
	timetable.Flags().StringVar(&term, "term", "", "学期，例如 2026-2027-1")
	timetable.Flags().IntVar(&week, "week", 0, "周次，0 表示当前周")
	timetable.Flags().StringVar(&icsPath, "ics", "", "导出 iCalendar 文件，- 表示在 JSON 中返回内容")
	timetable.Flags().StringVar(&termStart, "term-start", "", "学期第一周日期 YYYY-MM-DD")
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
		if cmd.Flags().Changed("ics") {
			if _, err := termStartDate(termStart); err != nil {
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
			if newSpace {
				finishLookup(cmd.Context(), reply)
			}
			if cmd.Flags().Changed("ics") {
				encoded, err := json.Marshal(report)
				if err != nil {
					return result{}, err
				}
				date, _ := termStartDate(termStart)
				ics, count, err := timetableICSString(encoded, date)
				if err != nil {
					return result{}, err
				}
				report["ics_events"] = count
				if icsPath == "-" {
					report["ics"] = ics
				} else if err := writeICS(icsPath, ics, cmd.OutOrStdout()); err != nil {
					return result{}, err
				}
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
		if cmd.Flags().Changed("ics") {
			encoded, err := json.Marshal(report)
			if err != nil {
				return result{}, err
			}
			date, _ := termStartDate(termStart)
			ics, count, err := timetableICSString(encoded, date)
			if err != nil {
				return result{}, err
			}
			report["ics_events"] = count
			if icsPath == "-" {
				report["ics"] = ics
			} else if err := writeICS(icsPath, ics, cmd.OutOrStdout()); err != nil {
				return result{}, err
			}
		}
		return result{body: report}, nil
	})
	addTimetableICS(group, commands)
}
