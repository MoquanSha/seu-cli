package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var bookingSectionTimes = [][2]string{
	{"08:00", "08:45"}, {"08:50", "09:35"}, {"09:50", "10:35"}, {"10:40", "11:25"}, {"11:30", "12:15"},
	{"14:00", "14:45"}, {"14:50", "15:35"}, {"15:50", "16:35"}, {"16:40", "17:25"}, {"17:30", "18:15"},
	{"18:30", "19:15"}, {"19:20", "20:05"}, {"20:10", "20:55"},
}

const bookingLiveCheckTimeout = 15 * time.Second

func bookingConfirmToken(req bookingRequest) string {
	parts := strings.Join([]string{
		req.Service, req.Action, req.Campus, req.Area, req.Building,
		req.Room, req.Resource, req.ID, req.Date, req.Start, req.End,
	}, "|")
	sum := sha256.Sum256([]byte(parts))
	return hex.EncodeToString(sum[:6])
}

func checkTimetableConflicts(timetableFile, date, start, end string) []object {
	if date == "" || start == "" || end == "" {
		return nil
	}
	parsedDate, err := time.Parse("2006-01-02", date)
	if err != nil {
		return nil
	}
	// Go Weekday: Sunday=0, Monday=1..Saturday=6 -> SEU weekday: Monday=1..Sunday=7
	weekday := int(parsedDate.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	path := strings.TrimSpace(timetableFile)
	if path == "" {
		home, err := currentHomeDir()
		if err != nil || home == "" {
			return nil
		}
		candidate := filepath.Join(home, ".seu-cli", "timetable-cache.json")
		info, err := os.Stat(candidate)
		if err != nil || time.Since(info.ModTime()) > 7*24*time.Hour {
			return nil
		}
		path = candidate
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Courses []struct {
			CourseName   string `json:"course_name"`
			Location     string `json:"location"`
			Weekday      int    `json:"weekday"`
			StartSection int    `json:"start_section"`
			EndSection   int    `json:"end_section"`
		} `json:"courses"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Courses) == 0 {
		return nil
	}
	var conflicts []object
	for _, c := range doc.Courses {
		if c.Weekday != weekday || c.StartSection < 1 || c.EndSection < c.StartSection || c.EndSection > len(bookingSectionTimes) {
			continue
		}
		cStart := bookingSectionTimes[c.StartSection-1][0]
		cEnd := bookingSectionTimes[c.EndSection-1][1]
		if start < cEnd && cStart < end {
			conflicts = append(conflicts, object{
				"course_name": c.CourseName,
				"location":    c.Location,
				"start":       cStart,
				"end":         cEnd,
			})
		}
	}
	return conflicts
}

func attachTimetableConflicts(res result, timetableFile string, req bookingRequest) result {
	conflicts := checkTimetableConflicts(timetableFile, req.Date, req.Start, req.End)
	if len(conflicts) == 0 {
		return res
	}
	if body, ok := res.body.(object); ok {
		body["timetable_conflicts"] = conflicts
	}
	return res
}

func verifyConfirmToken(req bookingRequest, token string) (result, bool) {
	if strings.TrimSpace(token) == "" {
		return result{}, true
	}
	want := bookingConfirmToken(req)
	if strings.TrimSpace(token) != want {
		return result{
			code: 1,
			body: object{
				"state":           "confirm_token_mismatch",
				"service":         req.Service,
				"action":          req.Action,
				"dry_run":         false,
				"expected_action": "请先去掉 --confirm 重新预演获取最新 confirm_token。",
				"message":         "确认令牌与当前预约参数不匹配，已拒绝提交。",
			},
		}, false
	}
	return result{}, true
}
