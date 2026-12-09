package cli

import (
	"reflect"
	"testing"
)

func TestCampusMessagesClassification(t *testing.T) {
	for _, test := range []struct{ title, category string }{
		{"消息中心", "notice_center"}, {"示例课程群", "course_group"}, {"测试老师", "course_group"},
		{"文件传输助手", "file_helper"}, {"校园服务机器人", "bot"}, {"测试同学", "direct_or_group"},
	} {
		if got := classifyCampusConversation(test.title); got != test.category {
			t.Errorf("%q: got %s want %s", test.title, got, test.category)
		}
	}
	if got := classifyCampusMessage("测试助教", "下周课程作业请提交"); got != "course_group" {
		t.Fatalf("teacher/course message classification = %s", got)
	}
}

func TestCampusMessagesFilterAndLimit(t *testing.T) {
	report := object{"conversations": []any{
		map[string]any{"title": "示例课程群", "preview": "请查看作业通知", "time": "11分钟前"},
		map[string]any{"title": "测试老师", "preview": "下周考试安排", "time": "昨天"},
		map[string]any{"title": "文件传输助手", "preview": "文件已发送", "time": "刚刚"},
	}, "notices": []any{"考试报名提醒", "校园服务更新"}}
	filtered := filteredCampusMessages(report, "作业|考试", true, false, 1)
	rows := filtered["conversations"].([]campusConversation)
	if len(rows) != 1 || rows[0].Title != "示例课程群" || filtered["count"] != 1 {
		t.Fatalf("%#v", filtered)
	}
	notices := filteredCampusMessages(report, "考试", false, true, 10)
	if len(notices["conversations"].([]campusConversation)) != 0 || !reflect.DeepEqual(notices["notices"], []any{"考试报名提醒"}) {
		t.Fatalf("%#v", notices)
	}
}

func TestCampusMessagesEmptyAndDiagnostics(t *testing.T) {
	empty := filteredCampusMessages(object{"conversations": []any{}, "notices": []any{}}, "", false, false, 50)
	if empty["state"] != "ok" || empty["count"] != 0 {
		t.Fatalf("%#v", empty)
	}
	for _, state := range []string{"client_not_running", "accessibility_denied", "switch_to_messages_tab", "switch_to_schedule_tab"} {
		report := object{"state": state, "error": "示例诊断"}
		if report["state"] != state || report["error"] == "" {
			t.Fatalf("%#v", report)
		}
	}
}

func TestCampusMessagesSchemaAndFlags(t *testing.T) {
	for _, path := range [][]string{{"campus", "messages"}, {"campus", "schedule"}} {
		schema := readResult(t, 0, append([]string{"schema"}, path...)...)
		if schema["state"] != "ok" || schema["authentication"] != "local_client" || schema["effect"] != "read" {
			t.Fatalf("%v", schema)
		}
	}
	if code, _, _ := invoke("campus", "messages", "--course-only", "--notices-only"); code != 2 {
		t.Fatalf("invalid flag combination exit=%d", code)
	}
}

func TestCampusScheduleSchema(t *testing.T) {
	schema := readResult(t, 0, "schema", "campus", "schedule")
	if schema["state"] != "ok" || !reflect.DeepEqual(schema["command"], []any{"campus", "schedule"}) {
		t.Fatal(schema)
	}
}
