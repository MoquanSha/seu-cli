package cli

import (
	_ "embed"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
)

//go:embed browser/library.js
var readLibrary string

const libraryService = "图书馆"
const libraryLoansPortal = "https://libopac.seu.edu.cn/opac/search_adv.php"
const libraryRoomsPortal = "https://libic.seu.edu.cn/"

// 只读范围写进回执，方便核对读到了什么、没读什么。
const libraryLoansScope = "self_account_current_loans"
const libraryRoomsScope = "campus_visible_space_menu"
const libraryRoomsOccupancyScope = "campus_room_occupancy"

// 本人账户空状态在 #mainbox 内的原文；不是这句话就不能判空。
const libraryLoansEmptyText = "您的该项记录为空！"

const libraryRoomsCampus = "九龙湖校区"

// 题名/书名、借阅日期、应还日期/应还时间：三组表头都必须恰好出现一次。
var libraryLoanHeaderGroups = [][]string{{"题名", "书名"}, {"借阅日期"}, {"应还日期", "应还时间"}}

// 接受页面真实出现的日期形状，原样返回，不改写。
var libraryDatePattern = regexp.MustCompile(`^\d{4}[-/]\d{1,2}[-/]\d{1,2}(?:[ T]\d{1,2}:\d{2}(?::\d{2})?)?$`)

type libraryLoanRecord struct {
	Title      string `json:"title"`
	BorrowDate string `json:"borrow_date"`
	DueDate    string `json:"due_date"`
}

func libraryCampus(raw string) (string, error) {
	campus := strings.TrimSpace(raw)
	if !libraryTextUsable(campus) {
		return "", errors.New("--campus 需要填写页面上的校区名称。")
	}
	return campus, nil
}

func libraryTextUsable(text string) bool {
	trimmed := strings.TrimSpace(text)
	return trimmed != "" && !strings.ContainsFunc(trimmed, unicode.IsControl)
}

// libraryHeaderIndexes 返回三组表头各自的列号；任何一组缺失或重复都算无法核验。
func libraryHeaderIndexes(headers []string) ([]int, bool) {
	indexes := make([]int, 0, len(libraryLoanHeaderGroups))
	for _, group := range libraryLoanHeaderGroups {
		found := []int{}
		for index, header := range headers {
			if slices.Contains(group, strings.TrimSpace(header)) {
				found = append(found, index)
			}
		}
		if len(found) != 1 {
			return nil, false
		}
		indexes = append(indexes, found[0])
	}
	return indexes, true
}

// summarizeLibraryLoans 只保留本人的书名和两个日期；表头或行核验不过就整条作废。
func summarizeLibraryLoans(headers []string, records []libraryLoanRecord) (object, error) {
	if _, ok := libraryHeaderIndexes(headers); !ok {
		return nil, errors.New("借阅表头无法核验。")
	}
	rows := make([]object, 0, len(records))
	for _, record := range records {
		title := strings.TrimSpace(record.Title)
		borrow := strings.TrimSpace(record.BorrowDate)
		due := strings.TrimSpace(record.DueDate)
		if !libraryTextUsable(title) || !libraryDatePattern.MatchString(borrow) || !libraryDatePattern.MatchString(due) {
			return nil, errors.New("借阅记录无法核验。")
		}
		rows = append(rows, object{"title": title, "borrow_date": borrow, "due_date": due})
	}
	return object{"count": len(rows), "records": rows}, nil
}

// libraryLoansEmpty 只认 #mainbox 里那句原文，且不能同时带着记录。
func libraryLoansEmpty(reply browserReply) (object, error) {
	var text string
	// 不做 trim：原文必须一字不差。
	if err := json.Unmarshal(reply["empty_text"], &text); err != nil || text != libraryLoansEmptyText {
		return nil, errors.New("空状态无法核验。")
	}
	if raw, present := reply["records"]; present {
		var records []libraryLoanRecord
		if err := json.Unmarshal(raw, &records); err != nil || len(records) != 0 {
			return nil, errors.New("空状态标记与记录数量不一致。")
		}
	}
	return object{"count": 0, "records": []object{}}, nil
}

func unverifiedLibraryLoans(reason string) result {
	return result{
		body: object{
			"state": "records_unverified", "service": libraryService,
			"scope": libraryLoansScope, "reason": reason,
		},
		code: 1,
	}
}

func addLibrary(root *cobra.Command, commands *registry) {
	group := &cobra.Command{
		Use: "library", Short: "查询图书馆借阅与研修间，及预演/提交研修间预约", Args: cobra.NoArgs, RunE: requireCommand,
	}
	root.AddCommand(group)
	addLibraryLoans(group, commands)
	addLibraryRooms(group, commands)
}

func addLibraryLoans(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "loans", Short: "查询本人的当前借阅", Args: cobra.NoArgs}
	var session sessionFlags
	session.bind(cmd, "图书馆借阅查询")
	commands.add(group, cmd, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		input := session.input(cmd)
		input["kind"], input["url"] = "loans", libraryLoansPortal
		reply, err := callBrowser(cmd.Context(), campusBrowser+readLibrary, input, 120*time.Second)
		if err != nil {
			return result{}, err
		}
		state := reply.state()
		if !slices.Contains([]string{"ok", "empty", "table_unverified", "rows_unverified"}, state) {
			// 登录、路由、标签页等状态原样回传；待登录的空间必须留给用户。
			delete(reply, "new_space")
			if _, hasHint := reply["hint"]; !hasHint {
				hint := libraryFailureHint("loans", state)
				if raw, err := json.Marshal(hint); err == nil {
					reply["hint"] = raw
				}
			}
			return reply.result("ok", "empty"), nil
		}
		libraryFinish(cmd, reply)
		var report object
		switch state {
		case "ok":
			var headers []string
			if err := json.Unmarshal(reply["headers"], &headers); err != nil || headers == nil {
				return unverifiedLibraryLoans("借阅表头无法核验。"), nil
			}
			var records []libraryLoanRecord
			if err := json.Unmarshal(reply["records"], &records); err != nil || len(records) == 0 {
				return unverifiedLibraryLoans("借阅记录无法核验。"), nil
			}
			summary, err := summarizeLibraryLoans(headers, records)
			if err != nil {
				return unverifiedLibraryLoans(err.Error()), nil
			}
			report = summary
		case "empty":
			summary, err := libraryLoansEmpty(reply)
			if err != nil {
				return unverifiedLibraryLoans(err.Error()), nil
			}
			report = summary
		case "table_unverified":
			return unverifiedLibraryLoans("借阅表头无法核验。"), nil
		case "rows_unverified":
			return unverifiedLibraryLoans("借阅记录无法核验。"), nil
		default:
			return reply.result("ok", "empty"), nil
		}
		report["state"], report["service"], report["scope"] = state, libraryService, libraryLoansScope
		if raw, present := reply["space"]; present {
			report["space"] = raw
		}
		return result{body: report}, nil
	})
}

func addLibraryRooms(group *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "rooms", Short: "查询校区研修间空间菜单与占用", Args: cobra.NoArgs}
	var campus, area, date string
	cmd.Flags().StringVar(&campus, "campus", libraryRoomsCampus, "校区名称，默认 "+libraryRoomsCampus)
	cmd.Flags().StringVar(&area, "area", "", "空间区域名称或唯一前缀，与 --date 同时给出")
	cmd.Flags().StringVar(&date, "date", "", "查询日期，格式为 YYYY-MM-DD，与 --area 同时给出")
	cmd.PreRunE = func(_ *cobra.Command, _ []string) error {
		if _, err := libraryCampus(campus); err != nil {
			return err
		}
		wantedArea, wantedDate := strings.TrimSpace(area), strings.TrimSpace(date)
		if (wantedArea == "") != (wantedDate == "") {
			return errors.New("--area 与 --date 必须同时给出或同时省略。")
		}
		if wantedArea == "" {
			return nil
		}
		if _, err := libraryArea(wantedArea); err != nil {
			return err
		}
		_, err := libraryDate(wantedDate)
		return err
	}
	var session sessionFlags
	session.bind(cmd, "图书馆研修间查询")
	commands.add(group, cmd, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		wanted, err := libraryCampus(campus)
		if err != nil {
			return result{}, err
		}
		input := session.input(cmd)
		input["kind"], input["url"], input["campus"] = "rooms", libraryRoomsPortal, wanted
		wantedArea, wantedDate := strings.TrimSpace(area), strings.TrimSpace(date)
		occupancy := wantedArea != "" && wantedDate != ""
		if occupancy {
			if wantedArea, err = libraryArea(wantedArea); err != nil {
				return result{}, err
			}
			if wantedDate, err = libraryDate(wantedDate); err != nil {
				return result{}, err
			}
			input["area"], input["date"] = wantedArea, wantedDate
		}
		reply, err := callBrowser(cmd.Context(), campusBrowser+readLibrary, input, 120*time.Second)
		if err != nil {
			return result{}, err
		}
		if reply.state() != "ok" {
			delete(reply, "new_space")
			if _, hasHint := reply["hint"]; !hasHint {
				hint := libraryFailureHint("rooms", reply.state())
				if raw, err := json.Marshal(hint); err == nil {
					reply["hint"] = raw
				}
			}
			return reply.result("ok"), nil
		}
		libraryFinish(cmd, reply)
		var selected string
		if err := json.Unmarshal(reply["campus"], &selected); err != nil || selected != wanted {
			return unverifiedLibraryRooms(wanted, "页面校区与查询条件不一致。"), nil
		}
		if occupancy {
			return libraryRoomsOccupancy(wanted, wantedArea, wantedDate, reply)
		}
		var items []string
		if err := json.Unmarshal(reply["items"], &items); err != nil || len(items) == 0 {
			return unverifiedLibraryRooms(wanted, "研修间列表无法核验。"), nil
		}
		names := make([]string, 0, len(items))
		for _, item := range items {
			// 展示名称可能被截断，只返回页面可见的原文。
			if !libraryTextUsable(item) {
				return unverifiedLibraryRooms(wanted, "研修间列表无法核验。"), nil
			}
			names = append(names, strings.TrimSpace(item))
		}
		return result{body: object{
			"state": "ok", "service": libraryService, "scope": libraryRoomsScope,
			"campus": wanted, "count": len(names), "items": names,
		}}, nil
	})
}

func unverifiedLibraryRooms(campus, reason string) result {
	return result{
		body: object{
			"state": "rooms_unverified", "service": libraryService,
			"scope": libraryRoomsScope, "campus": campus, "reason": reason,
		},
		code: 1,
	}
}

func libraryArea(raw string) (string, error) {
	area := strings.TrimSpace(raw)
	if !libraryTextUsable(area) {
		return "", errors.New("--area 必须是列表中显示的非空名称。")
	}
	return area, nil
}

func libraryDate(raw string) (string, error) {
	date := strings.TrimSpace(raw)
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil || parsed.Format("2006-01-02") != date {
		return "", errors.New("--date 必须形如 2026-12-04。")
	}
	return date, nil
}

var librarySegmentKinds = []string{"reserved", "unavailable", "unverified"}

var libraryClockPattern = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func libraryClockUsable(start, end string) bool {
	return libraryClockPattern.MatchString(start) && libraryClockPattern.MatchString(end) && start < end
}

type libraryWindow struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type librarySegment struct {
	Kind   string `json:"kind"`
	Start  string `json:"start"`
	End    string `json:"end"`
	Reason string `json:"reason"`
}

type libraryRoom struct {
	Name     string           `json:"name"`
	State    string           `json:"state"`
	Reason   string           `json:"reason"`
	Window   libraryWindow    `json:"window"`
	Segments []librarySegment `json:"segments"`
}

// unoccupiedWindows returns the gaps between verified markings on the timeline.
// A nil slice indicates that part of the timeline could not be interpreted.
func unoccupiedWindows(window libraryWindow, segments []librarySegment) []libraryWindow {
	blocked := slices.Clone(segments)
	slices.SortFunc(blocked, func(a, b librarySegment) int { return strings.Compare(a.Start, b.Start) })
	free := []libraryWindow{}
	start := window.Start
	for _, segment := range blocked {
		if segment.Kind == "unverified" || segment.Reason != "" {
			return nil
		}
		if segment.Start > start {
			free = append(free, libraryWindow{Start: start, End: segment.Start})
		}
		start = max(start, segment.End)
	}
	if start < window.End {
		free = append(free, libraryWindow{Start: start, End: window.End})
	}
	return free
}

// summarizeLibraryRooms 只保留房间、视窗和时间范围；任何一格核验不过就整条作废。
func summarizeLibraryRooms(window libraryWindow, rooms []libraryRoom) ([]object, error) {
	if len(rooms) == 0 {
		return nil, errors.New("房间列表无法核验。")
	}
	rows := make([]object, 0, len(rooms))
	for _, room := range rooms {
		if !libraryTextUsable(room.Name) {
			return nil, errors.New("房间名称无法核验。")
		}
		if room.State != "ok" && room.State != "unverified" {
			return nil, errors.New("房间状态无法核验。")
		}
		span := object{"start": window.Start, "end": window.End}
		if room.State == "unverified" {
			if len(room.Segments) != 0 {
				return nil, errors.New("未核验的房间不应带时间段。")
			}
			rows = append(rows, object{
				"name": strings.TrimSpace(room.Name), "state": "unverified",
				"reason": room.Reason, "window": span, "segments": []object{},
			})
			continue
		}
		if room.Window != window {
			return nil, errors.New("房间时间视窗与页面不一致。")
		}
		segments := make([]object, 0, len(room.Segments))
		for _, segment := range room.Segments {
			if !slices.Contains(librarySegmentKinds, segment.Kind) || !libraryClockUsable(segment.Start, segment.End) ||
				segment.Start < window.Start || segment.End > window.End {
				return nil, errors.New("占用时间段无法核验。")
			}
			row := object{"kind": segment.Kind, "start": segment.Start, "end": segment.End}
			if segment.Reason != "" {
				row["reason"] = segment.Reason
			}
			segments = append(segments, row)
		}
		row := object{
			"name": strings.TrimSpace(room.Name), "state": "ok",
			"window": span, "segments": segments,
		}
		if free := unoccupiedWindows(window, room.Segments); free != nil {
			row["unoccupied"] = free
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// libraryRoomsOccupancy 核验区域和日期回显后输出已读时间轴。
func libraryRoomsOccupancy(campus, area, date string, reply browserReply) (result, error) {
	unverified := func(reason string) result {
		return result{
			body: object{
				"state": "rooms_unverified", "service": libraryService,
				"scope": libraryRoomsOccupancyScope, "campus": campus,
				"area": area, "date": date, "reason": reason,
			},
			code: 1,
		}
	}
	var echoedArea, echoedDate string
	if err := json.Unmarshal(reply["area"], &echoedArea); err != nil ||
		!(echoedArea == area || strings.HasPrefix(echoedArea, area)) {
		return unverified("页面区域与查询条件不一致。"), nil
	}
	if err := json.Unmarshal(reply["date"], &echoedDate); err != nil || echoedDate != date {
		return unverified("页面日期与查询条件不一致。"), nil
	}
	var window libraryWindow
	if err := json.Unmarshal(reply["window"], &window); err != nil || !libraryClockUsable(window.Start, window.End) {
		return unverified("时间视窗无法核验。"), nil
	}
	var rooms []libraryRoom
	if err := json.Unmarshal(reply["rooms"], &rooms); err != nil || rooms == nil {
		return unverified("房间列表无法核验。"), nil
	}
	rows, err := summarizeLibraryRooms(window, rooms)
	if err != nil {
		return unverified(err.Error()), nil
	}
	report := object{
		"state": "ok", "service": libraryService, "scope": libraryRoomsOccupancyScope,
		"campus": campus, "area": echoedArea, "date": date,
		"window": object{"start": window.Start, "end": window.End},
		"count":  len(rows), "rooms": rows,
	}
	return result{body: report}, nil
}

// libraryFinish 只收掉本次自己新建的任务空间；用户空间和待登录的空间一律不动。
func libraryFinish(cmd *cobra.Command, reply browserReply) {
	var newSpace bool
	_ = json.Unmarshal(reply["new_space"], &newSpace)
	delete(reply, "new_space")
	if newSpace {
		finishLookup(cmd.Context(), reply)
	}
}

func libraryFailureHint(kind, state string) string {
	switch state {
	case "login_required", "login_pending":
		return "请先运行 seu-cli login 完成校园统一认证登录。"
	case "loans_entry_ambiguous":
		return "图书馆 OPAC 存在多个「我的图书馆」入口，自动匹配受阻；请在浏览器打开 " + libraryLoansPortal + " 确认登录状态后重试。"
	case "stale_unverified":
		if kind == "rooms" {
			return "图书馆研修间页面（" + libraryRoomsPortal + "）未能按预期加载出空间菜单（可能需校园网/VPN 或页面已改版）；请检查网络并在浏览器确认该页面可正常打开。"
		}
		return "图书馆页面加载超时或结构未就绪，请检查校园网/VPN 及登录状态后重试。"
	default:
		return "图书馆页面返回状态 " + state + "，请先运行 seu-cli session 检查会话状态后重试。"
	}
}
