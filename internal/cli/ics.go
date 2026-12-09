package cli

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var sectionTimes = [13][2]string{
	{"08:00", "08:45"}, {"08:50", "09:35"}, {"09:50", "10:35"}, {"10:40", "11:25"}, {"11:30", "12:15"},
	{"14:00", "14:45"}, {"14:50", "15:35"}, {"15:50", "16:35"}, {"16:40", "17:25"}, {"17:30", "18:15"},
	{"18:30", "19:15"}, {"19:20", "20:05"}, {"20:10", "20:55"},
}

var weekRangeRE = regexp.MustCompile(`(\d+)\s*(?:-|—|~|至)\s*(\d+)`)
var weekNumberRE = regexp.MustCompile(`\d+`)
var scheduleRE = regexp.MustCompile(`(?:周|星期)([一二三四五六日天1-7])[^\d]{0,8}(?:第)?(\d+)(?:\s*[-—~至]\s*(\d+))?\s*节`)

func parseWeeks(raw string) ([]int, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, " ", ""))
	if raw == "" {
		return nil, errors.New("课程缺少周次")
	}
	odd, even := strings.Contains(raw, "(单)"), strings.Contains(raw, "(双)")
	if odd && even {
		return nil, errors.New("周次不能同时指定单双周")
	}
	raw = strings.ReplaceAll(strings.ReplaceAll(raw, "(单)", ""), "(双)", "")
	raw = strings.TrimSuffix(raw, "周")
	raw = strings.TrimPrefix(raw, "第")
	weeks := map[int]bool{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimPrefix(part, "第")
		if part == "" {
			continue
		}
		if m := weekRangeRE.FindStringSubmatch(part); m != nil {
			lo, _ := strconv.Atoi(m[1])
			hi, _ := strconv.Atoi(m[2])
			if lo < 1 || hi > 30 || hi < lo {
				return nil, fmt.Errorf("无效周次范围 %q", part)
			}
			for n := lo; n <= hi; n++ {
				if (!odd || n%2 == 1) && (!even || n%2 == 0) {
					weeks[n] = true
				}
			}
			continue
		}
		nums := weekNumberRE.FindAllString(part, -1)
		if len(nums) == 0 {
			return nil, fmt.Errorf("无法解析周次 %q", part)
		}
		for _, text := range nums {
			n, _ := strconv.Atoi(text)
			if n < 1 || n > 30 {
				return nil, fmt.Errorf("无效周次 %d", n)
			}
			if (!odd || n%2 == 1) && (!even || n%2 == 0) {
				weeks[n] = true
			}
		}
	}
	if len(weeks) == 0 {
		return nil, errors.New("周次解析结果为空")
	}
	out := make([]int, 0, len(weeks))
	for n := range weeks {
		out = append(out, n)
	}
	sort.Ints(out)
	return out, nil
}

type icsCourse struct {
	name, teacher, location, weeks string
	weekday, start, end            int
}
type icsEvent struct{ UID, Start, End, Summary, Location, Description string }

func weekdayNumber(v string) int {
	if n, err := strconv.Atoi(v); err == nil {
		if n == 7 {
			return 0
		}
		return n
	}
	return strings.Index("一二三四五六日", v) + 1
}

func courseFromMap(row map[string]any) (icsCourse, error) {
	get := func(names ...string) string {
		for _, name := range names {
			if v, ok := row[name].(string); ok && v != "" {
				return v
			}
		}
		return ""
	}
	intField := func(name string) int {
		switch v := row[name].(type) {
		case float64:
			return int(v)
		case string:
			n, _ := strconv.Atoi(v)
			return n
		}
		return 0
	}
	c := icsCourse{name: get("course_name", "name"), teacher: get("teacher"), location: get("location", "campus"), weeks: get("weeks_text", "weeks")}
	c.weekday, c.start, c.end = intField("weekday"), intField("start_section"), intField("end_section")
	if c.weekday == 0 || c.start == 0 {
		text := get("schedule", "time")
		m := scheduleRE.FindStringSubmatch(text)
		if m == nil {
			return c, fmt.Errorf("无法解析课程时间 %q", text)
		}
		c.weekday = weekdayNumber(m[1])
		c.start, _ = strconv.Atoi(m[2])
		c.end = c.start
		if m[3] != "" {
			c.end, _ = strconv.Atoi(m[3])
		}
		if c.weeks == "" {
			position := strings.Index(text, m[0])
			before, after := text[:position], text[position+len(m[0]):]
			weekText := regexp.MustCompile(`(?:第)?\d+(?:\s*[-—~至,，]\s*\d+)*(?:周)?(?:\((?:单|双)\))?`)
			if match := weekText.FindString(before); match != "" {
				c.weeks = match
			}
			if c.weeks == "" {
				if match := weekText.FindString(after); match != "" {
					c.weeks = match
				}
			}
		}
	}
	if c.end == 0 {
		c.end = c.start
	}
	if c.name == "" || c.weekday < 1 || c.weekday > 7 || c.start < 1 || c.end > 13 || c.end < c.start {
		return c, errors.New("课表课程字段无效")
	}
	return c, nil
}

func timetableCourses(data []byte) ([]icsCourse, error) {
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("课表 JSON 无效: %w", err)
	}
	rows, ok := root["courses"].([]any)
	if !ok {
		return nil, errors.New("课表 JSON 缺少 courses 数组")
	}
	out := make([]icsCourse, 0, len(rows))
	for i, item := range rows {
		row, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("courses[%d] 不是对象", i)
		}
		c, err := courseFromMap(row)
		if err != nil {
			return nil, fmt.Errorf("courses[%d]: %w", i, err)
		}
		out = append(out, c)
	}
	return out, nil
}

func termStartDate(value string) (time.Time, error) {
	d, err := time.Parse("2006-01-02", value)
	if err != nil || d.Format("2006-01-02") != value {
		return time.Time{}, errors.New("--term-start 必须是有效的 YYYY-MM-DD 日期")
	}
	return d, nil
}

func buildICSEvents(courses []icsCourse, termStart time.Time) ([]icsEvent, error) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return nil, err
	}
	startWeekday := (int(termStart.Weekday()) + 6) % 7
	var events []icsEvent
	for courseIndex, c := range courses {
		weeks, err := parseWeeks(c.weeks)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.name, err)
		}
		for _, week := range weeks {
			day := termStart.AddDate(0, 0, (week-1)*7+(c.weekday-1-startWeekday+7)%7)
			startClock, _ := time.Parse("15:04", sectionTimes[c.start-1][0])
			endClock, _ := time.Parse("15:04", sectionTimes[c.end-1][1])
			start := time.Date(day.Year(), day.Month(), day.Day(), startClock.Hour(), startClock.Minute(), 0, 0, loc)
			end := time.Date(day.Year(), day.Month(), day.Day(), endClock.Hour(), endClock.Minute(), 0, 0, loc)
			seed := fmt.Sprintf("%d|%s|%s|%d|%d|%s", courseIndex, c.name, c.location, c.weekday, week, start.Format(time.RFC3339))
			hash := sha1.Sum([]byte(seed))
			desc := c.teacher
			events = append(events, icsEvent{UID: hex.EncodeToString(hash[:]) + "@seu-cli", Start: start.Format("20060102T150405"), End: end.Format("20060102T150405"), Summary: c.name, Location: c.location, Description: desc})
		}
	}
	return events, nil
}

func icsEscape(v string) string {
	v = strings.ReplaceAll(v, "\\", "\\\\")
	v = strings.ReplaceAll(v, "\r\n", "\n")
	v = strings.ReplaceAll(v, "\r", "\n")
	v = strings.ReplaceAll(v, "\n", "\\n")
	v = strings.ReplaceAll(v, ";", "\\;")
	return strings.ReplaceAll(v, ",", "\\,")
}

func renderICS(events []icsEvent) string {
	var b strings.Builder
	lines := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//SEU CLI//Timetable//ZH", "CALSCALE:GREGORIAN", "BEGIN:VTIMEZONE", "TZID:Asia/Shanghai", "X-LIC-LOCATION:Asia/Shanghai", "BEGIN:STANDARD", "TZOFFSETFROM:+0800", "TZOFFSETTO:+0800", "TZNAME:CST", "DTSTART:19700101T000000", "END:STANDARD", "END:VTIMEZONE"}
	for _, e := range events {
		lines = append(lines, "BEGIN:VEVENT", "UID:"+e.UID, "DTSTART;TZID=Asia/Shanghai:"+e.Start, "DTEND;TZID=Asia/Shanghai:"+e.End, "SUMMARY:"+icsEscape(e.Summary), "LOCATION:"+icsEscape(e.Location), "DESCRIPTION:"+icsEscape(e.Description), "END:VEVENT")
	}
	lines = append(lines, "END:VCALENDAR")
	for _, line := range lines {
		limit := 75
		for len(line) > limit {
			cut := limit
			for cut > 0 && cut < len(line) && line[cut]&0xc0 == 0x80 {
				cut--
			}
			b.WriteString(line[:cut])
			b.WriteString("\r\n ")
			line = line[cut:]
			limit = 74
		}
		b.WriteString(line)
		b.WriteString("\r\n")
	}
	return b.String()
}

func writeICS(path, content string, stdout io.Writer) error {
	if path == "-" {
		_, err := io.WriteString(stdout, content)
		return err
	}
	return os.WriteFile(path, []byte(content), 0600)
}

func addTimetableICS(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "timetable-ics", Short: "离线将课表 JSON 导出为 iCalendar 文件", Args: cobra.NoArgs}
	var input, output, start string
	cmd.Flags().StringVar(&input, "input", "", "课表 JSON 文件")
	cmd.Flags().StringVar(&output, "output", "", "输出文件；省略时在 JSON 中返回 ICS 内容")
	cmd.Flags().StringVar(&start, "term-start", "", "学期第一周周一日期 YYYY-MM-DD")
	cmd.MarkFlagRequired("input")
	cmd.MarkFlagRequired("term-start")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { _, err := termStartDate(start); return err }
	commands.add(group, cmd, "none", "export_ics", func(cmd *cobra.Command, _ []string) (result, error) {
		raw, err := os.ReadFile(input)
		if err != nil {
			return result{}, err
		}
		courses, err := timetableCourses(raw)
		if err != nil {
			return result{}, err
		}
		date, _ := termStartDate(start)
		events, err := buildICSEvents(courses, date)
		if err != nil {
			return result{}, err
		}
		ics := renderICS(events)
		if output != "" && output != "-" {
			if err := writeICS(output, ics, cmd.OutOrStdout()); err != nil {
				return result{}, err
			}
		}
		report := object{"state": "ok", "ics_events": len(events)}
		if output == "" || output == "-" {
			report["ics"] = ics
		}
		return result{body: report}, nil
	})
}

func timetableICSString(raw json.RawMessage, date time.Time) (string, int, error) {
	courses, err := timetableCourses(raw)
	if err != nil {
		return "", 0, err
	}
	events, err := buildICSEvents(courses, date)
	if err != nil {
		return "", 0, err
	}
	return renderICS(events), len(events), nil
}
