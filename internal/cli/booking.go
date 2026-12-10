package cli

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/booking.js
var bookingBrowser string

const bookingServiceLibrary = "图书馆研修间"
const bookingServiceSports = "体育场馆"
const bookingServiceClassrooms = "教室借用"
const bookingServiceActivities = "第二课堂活动"

var bookingClockPattern = regexp.MustCompile(`^(?:[01]\d|2[0-3]):[0-5]\d$`)
var bookingSensitivePattern = regexp.MustCompile(`(?i)(cookie|ticket|authorization|access[_-]?token|refresh[_-]?token|手机号|身份证|\b1[1-9]\d{9}\b|\b\d{17}[\dXx]\b)`)

type bookingRequest struct {
	Action   string `json:"action"`
	Service  string `json:"service"`
	Campus   string `json:"campus,omitempty"`
	Area     string `json:"area,omitempty"`
	Building string `json:"building,omitempty"`
	Room     string `json:"room,omitempty"`
	Resource string `json:"resource,omitempty"`
	Date     string `json:"date,omitempty"`
	Start    string `json:"start,omitempty"`
	End      string `json:"end,omitempty"`
	Title    string `json:"title,omitempty"`
	Reason   string `json:"reason,omitempty"`
	ID       string `json:"id,omitempty"`
	Confirm  bool   `json:"confirm"`
}

func addBooking(root *cobra.Command, commands *registry) {
	groups := map[string]*cobra.Command{}
	for _, command := range root.Commands() {
		switch command.Name() {
		case "library", "sports", "classrooms", "activities":
			groups[command.Name()] = command
		}
	}
	addLibraryBooking(groups["library"], commands)
	addSportsBooking(groups["sports"], commands)
	addClassroomBooking(groups["classrooms"], commands)
	addActivityBooking(groups["activities"], commands)
}

func requiredString(cmd *cobra.Command, name, help string, target *string) {
	cmd.Flags().StringVar(target, name, "", help)
	_ = cmd.MarkFlagRequired(name)
}

func requiredBookingFields(req bookingRequest, fields ...string) error {
	values := map[string]string{
		"campus": req.Campus, "area": req.Area, "room": req.Room, "building": req.Building,
		"resource": req.Resource, "date": req.Date, "start": req.Start, "end": req.End,
		"reason": req.Reason, "id": req.ID,
	}
	for _, field := range fields {
		if strings.TrimSpace(values[field]) == "" {
			return fmt.Errorf("--%s 不能为空。", field)
		}
	}
	return nil
}

func validateBookingWindow(req *bookingRequest) error {
	dateRaw := req.Date
	if rel, err := resolveRelativeDate(dateRaw, shanghaiNow()); err == nil {
		dateRaw = rel
	}
	date, err := libraryDate(dateRaw)
	if err != nil {
		return err
	}
	if !bookingClockPattern.MatchString(req.Start) || !bookingClockPattern.MatchString(req.End) || req.End <= req.Start {
		return errors.New("--start 与 --end 必须为 HH:MM，且结束时间晚于开始时间。")
	}
	req.Date = date
	req.Start = strings.TrimSpace(req.Start)
	req.End = strings.TrimSpace(req.End)
	return nil
}

func normalizeBookingRequest(req *bookingRequest) {
	req.Campus = strings.TrimSpace(req.Campus)
	req.Area = strings.TrimSpace(req.Area)
	req.Building = strings.TrimSpace(req.Building)
	req.Room = strings.TrimSpace(req.Room)
	req.Resource = strings.TrimSpace(req.Resource)
	req.Date = strings.TrimSpace(req.Date)
	req.Start = strings.TrimSpace(req.Start)
	req.End = strings.TrimSpace(req.End)
	req.Title = strings.TrimSpace(req.Title)
	req.Reason = strings.TrimSpace(req.Reason)
	req.ID = strings.TrimSpace(req.ID)
}

func bookingTextSafe(req bookingRequest) bool {
	for _, value := range []string{req.Campus, req.Area, req.Building, req.Room, req.Resource, req.Title, req.Reason, req.ID} {
		if bookingSensitivePattern.MatchString(value) || strings.ContainsAny(value, "\r\n\x00") {
			return false
		}
	}
	return true
}

func bookingPreview(req bookingRequest, notes ...string) result {
	return result{body: object{
		"state":   "dry_run_ready",
		"service": req.Service,
		"action":  req.Action,
		"dry_run": true,
		"booking_preview": object{
			"service": req.Service, "action": req.Action, "dry_run": true,
			"payload": object{
				"campus": req.Campus, "area": req.Area, "building": req.Building,
				"room": req.Room, "resource": req.Resource, "date": req.Date,
				"start": req.Start, "end": req.End, "title": req.Title,
				"reason": req.Reason, "id": req.ID,
			},
		},
		"confirm_token": bookingConfirmToken(req),
		"message": func() string {
			if req.Action == "cancel" {
				return "请加 --confirm 确认取消预约"
			}
			return "请加 --confirm 确认提交预约"
		}(),
		"notes": notes,
	}}
}

func bookingReply(req bookingRequest, reply browserReply) result {
	// Browser output is treated as untrusted. Return only fixed states and the request preview.
	state := reply.state()
	allowed := map[string]bool{
		"booked": true, "cancelled": true, "slot_unavailable": true,
		"captcha_required": true, "login_required": true, "booking_unverified": true,
	}
	if !allowed[state] || !bookingReplySafe(reply) {
		state = "booking_unverified"
	}
	code := 0
	if state == "slot_unavailable" || state == "captcha_required" || state == "login_required" || state == "booking_unverified" {
		code = 1
	}
	body := object{
		"state": state, "service": req.Service, "action": req.Action,
		"dry_run": false, "booking_preview": bookingPreview(req).body.(object)["booking_preview"],
	}
	if state == "login_required" || state == "captcha_required" {
		var space int
		if json.Unmarshal(reply["space"], &space) == nil && space > 0 {
			body["space"] = space
		}
	}
	if state == "captcha_required" {
		body["hint"] = "该场馆预约需要人机/短信验证码，已为你保留浏览器窗口，请在页面内完成验证。"
	}
	if bookingReplySafe(reply) {
		for _, key := range []string{"appointment_id", "audit_status", "reason"} {
			var val string
			if raw, ok := reply[key]; ok && json.Unmarshal(raw, &val) == nil && strings.TrimSpace(val) != "" {
				body[key] = val
			}
		}
		var followup bool
		if raw, ok := reply["needs_followup"]; ok && json.Unmarshal(raw, &followup) == nil && followup {
			body["needs_followup"] = true
		}
		var msgs []string
		if raw, ok := reply["messages"]; ok && json.Unmarshal(raw, &msgs) == nil && len(msgs) > 0 {
			body["messages"] = msgs
		}
	}
	return result{code: code, body: body}
}

func bookingReplySafe(reply browserReply) bool {
	encoded, err := json.Marshal(map[string]json.RawMessage(reply))
	return err == nil && !bookingSensitivePattern.Match(encoded)
}

func submitBooking(cmd *cobra.Command, req bookingRequest, session sessionFlags) (result, error) {
	input := session.input(cmd)
	input["request"] = req
	reply, err := callBrowser(cmd.Context(), campusBrowser+bookingBrowser, input, 120*time.Second)
	if err != nil {
		return result{body: object{"state": "booking_unverified", "service": req.Service, "action": req.Action}, code: 1}, nil
	}
	if reply.state() != "login_required" {
		var newSpace bool
		_ = json.Unmarshal(reply["new_space"], &newSpace)
		if newSpace {
			finishLookup(cmd.Context(), reply)
		}
	}
	return bookingReply(req, reply), nil
}

func libraryDryRun(cmd *cobra.Command, req bookingRequest, session sessionFlags) result {
	input := session.input(cmd)
	input["kind"], input["url"], input["campus"] = "rooms", libraryRoomsPortal, req.Campus
	input["area"], input["date"] = req.Area, req.Date
	reply, err := callBrowser(cmd.Context(), campusBrowser+readLibrary, input, bookingLiveCheckTimeout)
	if err != nil {
		return bookingPreview(req, "只读时段查询暂不可用，预约状态未核验。")
	}
	if reply.state() == "login_required" || reply.state() == "login_pending" {
		return result{code: 1, body: object{"state": reply.state(), "service": req.Service, "action": req.Action, "dry_run": true, "message": "需要先完成校园统一认证登录再进行实时时段核验。"}}
	}
	if reply.state() != "ok" {
		return bookingPreview(req, "只读时段查询未完成，预约状态未核验。")
	}
	libraryFinish(cmd, reply)
	checked, err := libraryRoomsOccupancy(req.Campus, req.Area, req.Date, reply)
	if err != nil || checked.code != 0 {
		return bookingPreview(req, "只读时段查询无法核验，预约状态未核验。")
	}
	report, ok := checked.body.(object)
	if !ok {
		return bookingPreview(req, "只读时段查询无法核验，预约状态未核验。")
	}
	rooms, ok := report["rooms"].([]object)
	if !ok {
		return bookingPreview(req, "只读时段查询无法核验，预约状态未核验。")
	}
	for _, room := range rooms {
		if room["name"] != req.Room {
			continue
		}
		if room["state"] != "ok" {
			return bookingPreview(req, "目标房间当前状态无法核验。")
		}
		windows, ok := room["unoccupied"].([]libraryWindow)
		if !ok {
			return bookingPreview(req, "目标房间当前状态无法核验。")
		}
		for _, free := range windows {
			if free.Start <= req.Start && req.End <= free.End {
				return bookingPreview(req, "只读查询显示该时段暂未发现冲突，提交前请在预约页面复核。")
			}
		}
		body := bookingPreview(req, "只读查询发现目标时段存在冲突，请改选空闲时段。").body.(object)
		body["state"] = "slot_conflict"
		body["conflict"] = true
		body["nearest_free_slots"] = windows
		body["message"] = "目标时段存在冲突，请从 nearest_free_slots 中改选空闲时段。"
		return result{body: body, code: 1}
	}
	return bookingPreview(req, "未找到完全匹配的房间名称，预约状态未核验。")
}

func sportsDryRun(cmd *cobra.Command, req bookingRequest, session sessionFlags) result {
	input := session.input(cmd)
	input["scope"], input["resource"], input["date"] = sportsWireSlots, req.Resource, req.Date
	input["limit"], input["offset"] = sportsDefaultLimit, 0
	reply, err := callBrowser(cmd.Context(), campusBrowser+readSports, input, bookingLiveCheckTimeout)
	if err != nil {
		return bookingPreview(req, "只读场馆查询暂不可用，实时可用状态未核验。")
	}
	if reply.state() == "login_required" || reply.state() == "login_pending" {
		return result{code: 1, body: object{"state": reply.state(), "service": req.Service, "action": req.Action, "dry_run": true, "message": "需要先完成校园统一认证登录再进行实时场馆核验。"}}
	}
	sportsFinish(cmd, reply)
	if reply.state() != "ok" {
		return bookingPreview(req, "只读场馆查询未完成，实时可用状态未核验。")
	}
	report, err := sportsSlotsReport(reply, req.Resource, req.Date)
	if err != nil {
		return bookingPreview(req, "只读场馆查询无法核验，实时可用状态未核验。")
	}
	for _, raw := range report["slots"].([]object) {
		if raw["start"] == req.Start && raw["end"] == req.End {
			note := "已核验场馆与目标时段实时状态。"
			if desc, _ := raw["can_appointment_number_desc"].(string); strings.TrimSpace(desc) != "" {
				note = "已核验场馆与目标时段（当前实时余量：" + desc + "）。"
			}
			preview := bookingPreview(req, note)
			if body, ok := preview.body.(object); ok {
				if rem, exists := raw["can_appointment_number"]; exists {
					body["live_remaining"] = rem
				}
				if desc, _ := raw["can_appointment_number_desc"].(string); strings.TrimSpace(desc) != "" {
					body["live_remaining_desc"] = desc
				}
			}
			return preview
		}
	}
	body := bookingPreview(req, "只读场馆查询未找到匹配的可用时段，请改选其它时段。").body.(object)
	body["state"] = "slot_conflict"
	body["conflict"] = true
	body["availability"] = "slot_unavailable"
	body["nearest_free_slots"] = report["slots"]
	body["message"] = "目标时段不可用，请从 nearest_free_slots 中改选时段。"
	return result{body: body, code: 1}
}

func libraryClassroomDryRun(cmd *cobra.Command, req bookingRequest, preview result) result {
	input := object{"campus": req.Campus, "building": req.Building, "date": req.Date}
	reply, err := callBrowser(cmd.Context(), campusBrowser+readClassrooms, input, bookingLiveCheckTimeout)
	if err != nil {
		return bookingPreview(req, "只读占用查询暂不可用，借用时段未核验。")
	}
	classroomsFinish(cmd, reply)
	if reply.state() != "ok" {
		return bookingPreview(req, "只读占用查询未完成，借用时段未核验。")
	}
	report, err := classroomsOccupancyReport(reply, req.Campus, req.Building, req.Date)
	if err != nil {
		return bookingPreview(req, "只读占用查询无法核验，借用时段未核验。")
	}
	rows, ok := report["classrooms"].([]object)
	if !ok {
		return bookingPreview(req, "只读占用查询无法核验，借用时段未核验。")
	}
	for _, row := range rows {
		if row["classroom_name"] != req.Room && row["classroom_code"] != req.Room {
			continue
		}
		if row["occupied"] == true && len(row["occupancy"].([]object)) == 0 {
			return bookingPreview(req, "目标教室占用信息不一致，借用时段未核验。")
		}
		for _, segment := range row["occupancy"].([]object) {
			if start, _ := segment["start"].(string); start < req.End {
				if end, _ := segment["end"].(string); req.Start < end {
					body := preview.body.(object)
					body["state"] = "slot_conflict"
					body["conflict"] = true
					body["message"] = "只读查询发现目标教室时段存在占用，请改选空闲时段。"
					return result{body: body, code: 1}
				}
			}
		}
		return preview
	}
	return bookingPreview(req, "未找到完全匹配的教室名称或编码，借用时段未核验。")
}

func activityDryRun(cmd *cobra.Command, req bookingRequest, session sessionFlags) result {
	input := session.input(cmd)
	reply, err := callBrowser(cmd.Context(), campusBrowser+readActivities, input, activitiesTimeout)
	if err != nil {
		return bookingPreview(req, "只读活动查询暂不可用，报名状态未核验。")
	}
	var newSpace bool
	_ = json.Unmarshal(reply["new_space"], &newSpace)
	delete(reply, "new_space")
	state := reply.state()
	if !slices.Contains(activitiesVerifiedStates, state) || activitiesVerified(reply, state) != nil {
		if newSpace && !slices.Contains(activitiesKeepSpaceStates, state) {
			finishLookup(cmd.Context(), reply)
		}
		return bookingPreview(req, "只读活动查询未能核验活动是否存在或开放报名。")
	}
	if newSpace {
		finishLookup(cmd.Context(), reply)
	}
	encoded, err := json.Marshal(map[string]json.RawMessage(reply))
	var data any
	if err != nil || json.Unmarshal(encoded, &data) != nil || !activityContainsID(data, req.ID) {
		return bookingPreview(req, "只读活动列表中未找到该活动 ID。")
	}
	return bookingPreview(req, "只读活动列表包含该 ID，是否开放报名仍需在活动页面确认。")
}

func activityContainsID(value any, target string) bool {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			field := strings.ToLower(strings.ReplaceAll(key, "_", ""))
			if field == "id" || field == "hdid" || field == "activityid" {
				if fmt.Sprint(child) == target {
					return true
				}
			}
			if activityContainsID(child, target) {
				return true
			}
		}
	case []any:
		for _, child := range typed {
			if activityContainsID(child, target) {
				return true
			}
		}
	}
	return false
}

func addLibraryBooking(group *cobra.Command, commands *registry) {
	var session sessionFlags
	book := &cobra.Command{Use: "book", Short: "预演或预约图书馆研修间", Args: cobra.NoArgs}
	var req bookingRequest
	req.Service, req.Action = bookingServiceLibrary, "book"
	requiredString(book, "campus", "校区", &req.Campus)
	requiredString(book, "area", "区域", &req.Area)
	requiredString(book, "room", "房间", &req.Room)
	requiredString(book, "date", "日期 YYYY-MM-DD", &req.Date)
	requiredString(book, "start", "开始时间 HH:MM", &req.Start)
	requiredString(book, "end", "结束时间 HH:MM", &req.End)
	book.Flags().StringVar(&req.Title, "title", "", "预约主题")
	var checkLive bool
	var confirmToken, timetableFile string
	book.Flags().BoolVar(&req.Confirm, "confirm", false, "确认提交单次预约")
	book.Flags().BoolVar(&checkLive, "check-live", false, "预演时通过浏览器实时核验时段可用性（最多 15 秒）")
	book.Flags().StringVar(&confirmToken, "confirm-token", "", "预演返回的确认令牌，用于防止参数漂移")
	book.Flags().StringVar(&timetableFile, "timetable-file", "", "本地课表 JSON 路径，用于检测预约与上课时间冲突")
	session.bind(book, "图书馆预约")
	book.PreRunE = func(cmd *cobra.Command, args []string) error {
		normalizeBookingRequest(&req)
		if err := requiredBookingFields(req, "campus", "area", "room", "date", "start", "end"); err != nil {
			return err
		}
		if err := validateBookingWindow(&req); err != nil {
			return err
		}
		if !bookingTextSafe(req) {
			return errors.New("参数包含禁止输出的敏感内容。")
		}
		if err := validateSessionFlags(session, cmd); err != nil {
			return err
		}
		return nil
	}
	commands.add(group, book, "browser_session", "book_resource", func(cmd *cobra.Command, _ []string) (result, error) {
		if !req.Confirm {
			var res result
			if checkLive {
				res = libraryDryRun(cmd, req, session)
			} else {
				res = bookingPreview(req, "离线预演完成（未触发浏览器）；如需实时核验余量请加 --check-live。")
			}
			return attachTimetableConflicts(res, timetableFile, req), nil
		}
		if bad, ok := verifyConfirmToken(req, confirmToken); !ok {
			return bad, nil
		}
		return submitBooking(cmd, req, session)
	})
	addBookingCancel(group, commands, bookingServiceLibrary, session)
}

func addBookingCancel(group *cobra.Command, commands *registry, service string, session sessionFlags) {
	cmd := &cobra.Command{Use: "cancel", Short: "预演或取消预约", Args: cobra.NoArgs}
	var req bookingRequest
	req.Service, req.Action = service, "cancel"
	requiredString(cmd, "id", "预约 ID", &req.ID)
	cmd.Flags().StringVar(&req.Reason, "reason", "", "取消原因（可选，默认「用户取消」）")
	var confirmToken string
	cmd.Flags().BoolVar(&req.Confirm, "confirm", false, "确认单次取消预约")
	cmd.Flags().StringVar(&confirmToken, "confirm-token", "", "预演返回的确认令牌")
	session.bind(cmd, "预约取消")
	cmd.PreRunE = func(_ *cobra.Command, _ []string) error {
		normalizeBookingRequest(&req)
		if err := requiredBookingFields(req, "id"); err != nil {
			return err
		}
		if !bookingTextSafe(req) {
			return errors.New("参数包含禁止输出的敏感内容。")
		}
		if err := validateSessionFlags(session, cmd); err != nil {
			return err
		}
		return nil
	}
	commands.add(group, cmd, "browser_session", "cancel_booking", func(cmd *cobra.Command, _ []string) (result, error) {
		if !req.Confirm {
			return bookingPreview(req), nil
		}
		if bad, ok := verifyConfirmToken(req, confirmToken); !ok {
			return bad, nil
		}
		return submitBooking(cmd, req, session)
	})
}

func addSportsBooking(group *cobra.Command, commands *registry) {
	var session sessionFlags
	cmd := &cobra.Command{Use: "book", Short: "预演或预约体育场馆", Args: cobra.NoArgs}
	var req bookingRequest
	req.Service, req.Action = bookingServiceSports, "book"
	requiredString(cmd, "resource", "场馆名称或 ID", &req.Resource)
	requiredString(cmd, "date", "日期 YYYY-MM-DD", &req.Date)
	requiredString(cmd, "start", "开始时间 HH:MM", &req.Start)
	requiredString(cmd, "end", "结束时间 HH:MM", &req.End)
	var checkLive bool
	var confirmToken, timetableFile string
	cmd.Flags().BoolVar(&req.Confirm, "confirm", false, "确认提交单次预约")
	cmd.Flags().BoolVar(&checkLive, "check-live", false, "预演时通过浏览器实时核验时段可用性（最多 15 秒）")
	cmd.Flags().StringVar(&confirmToken, "confirm-token", "", "预演返回的确认令牌")
	cmd.Flags().StringVar(&timetableFile, "timetable-file", "", "本地课表 JSON 路径，用于检测上课时间冲突")
	session.bind(cmd, "体育场馆预约")
	cmd.PreRunE = func(_ *cobra.Command, _ []string) error {
		normalizeBookingRequest(&req)
		if err := requiredBookingFields(req, "resource", "date", "start", "end"); err != nil {
			return err
		}
		if err := validateBookingWindow(&req); err != nil {
			return err
		}
		if !bookingTextSafe(req) {
			return errors.New("参数包含禁止输出的敏感内容。")
		}
		if err := validateSessionFlags(session, cmd); err != nil {
			return err
		}
		return nil
	}
	commands.add(group, cmd, "browser_session", "book_resource", func(cmd *cobra.Command, _ []string) (result, error) {
		if !req.Confirm {
			var res result
			if checkLive {
				res = sportsDryRun(cmd, req, session)
			} else {
				res = bookingPreview(req, "离线预演完成（未触发浏览器）；如需实时核验场馆请加 --check-live。")
			}
			return attachTimetableConflicts(res, timetableFile, req), nil
		}
		if bad, ok := verifyConfirmToken(req, confirmToken); !ok {
			return bad, nil
		}
		return submitBooking(cmd, req, session)
	})
	addBookingCancel(group, commands, bookingServiceSports, session)
}

func addClassroomBooking(group *cobra.Command, commands *registry) {
	var session sessionFlags
	find := &cobra.Command{Use: "find", Short: "推荐指定时段空闲教室", Args: cobra.NoArgs}
	var campus, building, date, start, end string
	var seats int
	limit := 10
	var socket bool
	requiredString(find, "campus", "校区名称或编码", &campus)
	find.Flags().StringVar(&building, "building", "", "楼栋")
	find.Flags().StringVar(&date, "date", "", "日期 YYYY-MM-DD")
	find.Flags().StringVar(&start, "start", "", "开始时间 HH:MM")
	find.Flags().StringVar(&end, "end", "", "结束时间 HH:MM")
	find.Flags().Var(decimalInt{&seats}, "seats", "最少座位数")
	find.Flags().BoolVar(&socket, "socket", false, "要求有插座")
	find.Flags().Var(decimalInt{&limit}, "limit", "最多推荐数量，默认 10")
	find.Flags().Lookup("limit").DefValue = "10"
	var findSession sessionFlags
	findSession.bind(find, "教室查借查询")
	find.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if strings.TrimSpace(campus) == "" {
			return errors.New("--campus 不能为空。")
		}
		if cmd.Flags().Changed("seats") {
			if _, err := classroomsSeats(seats); err != nil {
				return err
			}
		}
		if cmd.Flags().Changed("date") {
			if _, err := classroomsDate(date); err != nil {
				return err
			}
		}
		if cmd.Flags().Changed("limit") && limit < 1 {
			return errors.New("--limit 必须是 1 到 100 之间的整数。")
		}
		if (start == "") != (end == "") {
			return errors.New("--start 与 --end 必须同时提供。")
		}
		if start != "" && (!bookingClockPattern.MatchString(start) || !bookingClockPattern.MatchString(end) || end <= start) {
			return errors.New("--start 与 --end 必须为 HH:MM，且结束时间晚于开始时间。")
		}
		if limit < 0 || limit > 100 {
			return errors.New("--limit 必须在 1 到 100 之间。")
		}
		if err := validateSessionFlags(findSession, cmd); err != nil {
			return err
		}
		return nil
	}
	commands.add(group, find, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		wantedDate := strings.TrimSpace(date)
		if wantedDate == "" {
			var err error
			wantedDate, err = classroomsToday()
			if err != nil {
				return result{}, err
			}
		}
		input := findSession.input(cmd)
		input["campus"], input["building"], input["date"] = strings.TrimSpace(campus), strings.TrimSpace(building), wantedDate
		reply, err := callBrowser(cmd.Context(), campusBrowser+readClassrooms, input, 120*time.Second)
		if err != nil {
			return result{}, err
		}
		classroomsFinish(cmd, reply)
		if reply.state() != "ok" {
			if res, ok := classrooms421HintResult(reply); ok {
				return res, nil
			}
			return reply.result("ok"), nil
		}
		report, err := classroomsOccupancyReport(reply, strings.TrimSpace(campus), strings.TrimSpace(building), wantedDate)
		if err != nil {
			return unverifiedClassrooms(classroomsScopeOccupancy, err.Error()), nil
		}
		rows := report["classrooms"].([]object)
		minimum := 0
		if cmd.Flags().Changed("seats") {
			minimum = seats
		}
		if start == "" {
			start, end = "00:00", "23:59"
		}
		matches := filterFreeClassrooms(rows, start, end, minimum, socket, limitOrDefault(limit))
		return result{body: object{"state": "ok", "service": classroomsService, "date": wantedDate, "start": start, "end": end, "count": len(matches), "classrooms": matches}}, nil
	})

	book := &cobra.Command{Use: "book", Short: "预演教室借用申请", Args: cobra.NoArgs}
	var req bookingRequest
	req.Service, req.Action = bookingServiceClassrooms, "book"
	requiredString(book, "campus", "校区", &req.Campus)
	requiredString(book, "building", "楼栋", &req.Building)
	requiredString(book, "room", "教室", &req.Room)
	requiredString(book, "date", "日期 YYYY-MM-DD", &req.Date)
	requiredString(book, "start", "开始时间 HH:MM", &req.Start)
	requiredString(book, "end", "结束时间 HH:MM", &req.End)
	requiredString(book, "reason", "借用事由", &req.Reason)
	var checkLive bool
	var confirmToken, timetableFile string
	book.Flags().BoolVar(&req.Confirm, "confirm", false, "确认预填借用申请")
	book.Flags().BoolVar(&checkLive, "check-live", false, "预演时通过浏览器实时核验占用（最多 15 秒）")
	book.Flags().StringVar(&confirmToken, "confirm-token", "", "预演返回的确认令牌")
	book.Flags().StringVar(&timetableFile, "timetable-file", "", "本地课表 JSON 路径")
	book.PreRunE = func(_ *cobra.Command, _ []string) error {
		normalizeBookingRequest(&req)
		if err := requiredBookingFields(req, "campus", "building", "room", "date", "start", "end", "reason"); err != nil {
			return err
		}
		if err := validateBookingWindow(&req); err != nil {
			return err
		}
		if !bookingTextSafe(req) {
			return errors.New("参数包含禁止输出的敏感内容。")
		}
		if err := validateSessionFlags(session, book); err != nil {
			return err
		}
		return nil
	}
	commands.add(group, book, "browser_session", "book_resource", func(cmd *cobra.Command, _ []string) (result, error) {
		preview := bookingPreview(req, "请按校内流程提交教室借用申请并等待审批。")
		body := preview.body.(object)
		if req.Confirm {
			if bad, ok := verifyConfirmToken(req, confirmToken); !ok {
				return bad, nil
			}
			body["state"], body["dry_run"], body["message"] = "booking_unverified", false, "教室借用需通过校内审批流程，CLI 不会代替审批提交。"
			return result{body: body, code: 1}, nil
		}
		if checkLive {
			return attachTimetableConflicts(libraryClassroomDryRun(cmd, req, preview), timetableFile, req), nil
		}
		return attachTimetableConflicts(preview, timetableFile, req), nil
	})
}

func addActivityBooking(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "book", Short: "预演或报名第二课堂活动", Args: cobra.NoArgs}
	var req bookingRequest
	req.Service, req.Action = bookingServiceActivities, "book"
	requiredString(cmd, "id", "活动 ID", &req.ID)
	var checkLive bool
	var confirmToken string
	cmd.Flags().BoolVar(&req.Confirm, "confirm", false, "确认单次报名")
	cmd.Flags().BoolVar(&checkLive, "check-live", false, "预演时通过浏览器实时核验活动列表（最多 15 秒）")
	cmd.Flags().StringVar(&confirmToken, "confirm-token", "", "预演返回的确认令牌")
	var session sessionFlags
	session.bind(cmd, "第二课堂报名")
	cmd.PreRunE = func(_ *cobra.Command, _ []string) error {
		normalizeBookingRequest(&req)
		if err := requiredBookingFields(req, "id"); err != nil {
			return err
		}
		if !bookingTextSafe(req) {
			return errors.New("参数包含禁止输出的敏感内容。")
		}
		if err := validateSessionFlags(session, cmd); err != nil {
			return err
		}
		return nil
	}
	commands.add(group, cmd, "browser_session", "book_resource", func(cmd *cobra.Command, _ []string) (result, error) {
		if !req.Confirm {
			if checkLive {
				return activityDryRun(cmd, req, session), nil
			}
			return bookingPreview(req, "离线预演完成（未触发浏览器）；如需实时核验活动请加 --check-live。"), nil
		}
		if bad, ok := verifyConfirmToken(req, confirmToken); !ok {
			return bad, nil
		}
		return submitBooking(cmd, req, session)
	})
}

func validateSessionFlags(session sessionFlags, cmd *cobra.Command) error {
	if session.resume && !cmd.Flags().Changed("space") {
		return errors.New("--resume 需要通过 --space 指定已有任务空间编号。")
	}
	if cmd.Flags().Changed("space") && session.space <= 0 {
		return errors.New("--space 必须是正整数。")
	}
	return nil
}

func limitOrDefault(limit int) int {
	if limit == 0 {
		return 10
	}
	return limit
}

func filterFreeClassrooms(rows []object, start, end string, minSeats int, needsSocket bool, limit int) []object {
	if !bookingClockPattern.MatchString(start) || !bookingClockPattern.MatchString(end) || end <= start {
		return []object{}
	}
	free := make([]object, 0, len(rows))
	for _, row := range rows {
		building, _ := row["building_name"].(string)
		seats, _ := strconv.Atoi(strings.TrimSpace(fmt.Sprint(row["seats"])))
		if seats < minSeats {
			continue
		}
		outlets, hasOutlets := row["outlets"].(float64)
		if needsSocket && (!hasOutlets || outlets <= 0) {
			continue
		}
		segments, ok := row["occupancy"].([]object)
		if !ok {
			continue
		}
		if row["occupied"] == true && len(segments) == 0 {
			continue
		}
		blocked := false
		for _, segment := range segments {
			segmentStart, _ := segment["start"].(string)
			segmentEnd, _ := segment["end"].(string)
			if !bookingClockPattern.MatchString(segmentStart) || !bookingClockPattern.MatchString(segmentEnd) || segmentEnd <= segmentStart || start < segmentEnd && segmentStart < end {
				blocked = true
				break
			}
		}
		if !blocked {
			row["_sort_building"] = building
			row["_sort_seats"] = seats
			free = append(free, row)
		}
	}
	slices.SortFunc(free, func(a, b object) int {
		ab, _ := a["_sort_building"].(string)
		bb, _ := b["_sort_building"].(string)
		if c := strings.Compare(ab, bb); c != 0 {
			return c
		}
		as, _ := a["_sort_seats"].(int)
		bs, _ := b["_sort_seats"].(int)
		if as < bs {
			return -1
		}
		if as > bs {
			return 1
		}
		return strings.Compare(fmt.Sprint(a["classroom_name"]), fmt.Sprint(b["classroom_name"]))
	})
	if limit > 0 && len(free) > limit {
		free = free[:limit]
	}
	for _, row := range free {
		delete(row, "_sort_building")
		delete(row, "_sort_seats")
	}
	return free
}
