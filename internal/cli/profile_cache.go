package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const studentProfileTTL = 7 * 24 * time.Hour

type studentProfileCache struct {
	Level     string    `json:"level"`
	UpdatedAt time.Time `json:"updated_at"`
}

func studentProfilePath() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("SEU_CLI_PROFILE_FILE")); custom != "" {
		return custom, nil
	}
	home, err := currentHomeDir()
	if err != nil || home == "" {
		return "", err
	}
	return filepath.Join(home, ".seu-cli", "profile.json"), nil
}

func readCachedStudentLevel() string {
	if callBrowserHook != nil && strings.TrimSpace(os.Getenv("SEU_CLI_PROFILE_FILE")) == "" {
		return ""
	}
	p, err := studentProfilePath()
	if err != nil || p == "" {
		return ""
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var cached studentProfileCache
	if json.Unmarshal(raw, &cached) != nil {
		return ""
	}
	if cached.Level != "undergrad" && cached.Level != "grad" {
		return ""
	}
	if cached.UpdatedAt.IsZero() || time.Since(cached.UpdatedAt) > studentProfileTTL {
		return ""
	}
	return cached.Level
}

func writeCachedStudentLevel(level string) {
	if level != "undergrad" && level != "grad" {
		return
	}
	if callBrowserHook != nil && strings.TrimSpace(os.Getenv("SEU_CLI_PROFILE_FILE")) == "" {
		return
	}
	p, err := studentProfilePath()
	if err != nil || p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return
	}
	data, err := json.Marshal(studentProfileCache{Level: level, UpdatedAt: time.Now().UTC()})
	if err != nil {
		return
	}
	_ = os.WriteFile(p, data, 0600)
}

type timetableCacheDoc struct {
	Term        string                     `json:"term"`
	CurrentWeek int                        `json:"current_week,omitempty"`
	UpdatedAt   time.Time                  `json:"updated_at"`
	Courses     []undergradTimetableCourse `json:"courses"`
}

func timetableCachePath() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("SEU_CLI_TIMETABLE_CACHE")); custom != "" {
		return custom, nil
	}
	home, err := currentHomeDir()
	if err != nil || home == "" {
		return "", err
	}
	return filepath.Join(home, ".seu-cli", "timetable-cache.json"), nil
}

func writeTimetableCache(term string, currentWeek int, courses []undergradTimetableCourse) {
	if callBrowserHook != nil && strings.TrimSpace(os.Getenv("SEU_CLI_TIMETABLE_CACHE")) == "" {
		return
	}
	p, err := timetableCachePath()
	if err != nil || p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return
	}
	safeCourses := make([]undergradTimetableCourse, 0, len(courses))
	for _, c := range courses {
		safeCourses = append(safeCourses, undergradTimetableCourse{
			CourseName:   c.CourseName,
			CourseCode:   c.CourseCode,
			Teacher:      c.Teacher,
			Location:     c.Location,
			Weekday:      c.Weekday,
			StartSection: c.StartSection,
			EndSection:   c.EndSection,
			WeeksText:    c.WeeksText,
		})
	}
	data, err := json.MarshalIndent(timetableCacheDoc{
		Term:        term,
		CurrentWeek: currentWeek,
		UpdatedAt:   time.Now().UTC(),
		Courses:     safeCourses,
	}, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(p, append(data, '\n'), 0600)
}
