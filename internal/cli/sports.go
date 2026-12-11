package cli

import (
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/sports.js
var readSports string

const sportsService = "体育场馆预约"
const sportsScopeAppointments = "my_appointments"
const sportsScopeResources = "resources"
const sportsScopeSlots = "resource_slots"

// 拼给浏览器脚本的范围名；回执里的 scope 用上面那套报告名。
const sportsWireAppointments = "appointments"
const sportsWireResources = "resources"
const sportsWireSlots = "slots"

// 只有这些状态算读到了并核验过结构；其余一律按失败退出。
var sportsVerifiedStates = []string{"ok"}

// 页面「已预约」页签自己的分页大小；实测只验证过这个值。
const sportsDefaultLimit = 10
const sportsMaxLimit = 100
const sportsResourcesCacheTTL = 24 * time.Hour

type sportsAppointment struct {
	ID                 string   `json:"id"`
	Resource           string   `json:"resource"`
	ResourceType       string   `json:"resource_type"`
	AppointmentDate    float64  `json:"appointment_date"`
	AppointmentDateTxt string   `json:"appointment_date_text"`
	Start              string   `json:"start"`
	End                string   `json:"end"`
	State              *float64 `json:"state"`
	AppointmentState   *float64 `json:"appointment_state"`
	AuditStatus        string   `json:"audit_status"`
	AppointmentCate    string   `json:"appointment_category"`
	NeedSignIn         string   `json:"need_sign_in"`
	Theme              string   `json:"theme"`
	PersonTimes        *float64 `json:"person_times"`
	SignInTime         *float64 `json:"sign_in_time"`
}

type sportsResource struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Type             string   `json:"type"`
	Capacity         string   `json:"capacity"`
	Department       string   `json:"department"`
	Campus           string   `json:"campus"`
	Building         string   `json:"building"`
	Floor            string   `json:"floor"`
	AvailableNumber  *float64 `json:"available_number"`
	State            *float64 `json:"state"`
	ReservableStatus string   `json:"reservable_status"`
}

type sportsSlot struct {
	Start            string  `json:"start"`
	End              string  `json:"end"`
	CanAppointment   float64 `json:"can_appointment_number"`
	CanAppointmentCn string  `json:"can_appointment_number_desc"`
	CanAppointmentEn string  `json:"can_appointment_number_desc_en"`
}

func sportsDate(raw string) (string, error) {
	date := strings.TrimSpace(raw)
	parsed, err := time.Parse(time.DateOnly, date)
	if err != nil || parsed.Format(time.DateOnly) != date {
		return "", errors.New("--date 必须形如 2026-12-08。")
	}
	return date, nil
}

func sportsToday() (string, error) {
	location, err := shanghaiLocation()
	if err != nil {
		return "", err
	}
	return time.Now().In(location).Format(time.DateOnly), nil
}

func sportsLimit(value int) (int, error) {
	if value < 1 || value > sportsMaxLimit {
		return 0, errors.New("--limit 必须是 1 到 100 之间的整数。")
	}
	return value, nil
}

func sportsOffset(value int) (int, error) {
	if value < 0 {
		return 0, errors.New("--offset 不能为负数。")
	}
	return value, nil
}

func unverifiedSports(scope, reason string) result {
	return result{
		body: object{"state": "sports_unverified", "service": sportsService, "scope": scope, "reason": reason},
		code: 1,
	}
}

func sportsAppointmentsReport(reply browserReply, limit, offset int) (object, error) {
	var echoedLimit, echoedOffset int
	if err := json.Unmarshal(reply["limit"], &echoedLimit); err != nil || echoedLimit != limit {
		return nil, errors.New("分页大小与查询条件不一致。")
	}
	if err := json.Unmarshal(reply["offset"], &echoedOffset); err != nil || echoedOffset != offset {
		return nil, errors.New("分页偏移与查询条件不一致。")
	}
	var total float64
	if err := json.Unmarshal(reply["total_count"], &total); err != nil || total < 0 {
		return nil, errors.New("总数无法核验。")
	}
	var records []sportsAppointment
	if err := json.Unmarshal(reply["appointments"], &records); err != nil || records == nil {
		return nil, errors.New("预约列表无法核验。")
	}
	rows := make([]object, 0, len(records))
	seen := map[string]bool{}
	for _, record := range records {
		if record.ID == "" || record.Resource == "" {
			return nil, errors.New("预约记录无法核验。")
		}
		if seen[record.ID] {
			return nil, errors.New("预约编号重复。")
		}
		seen[record.ID] = true
		if record.Start == "" || record.End == "" || record.Start >= record.End {
			return nil, errors.New("预约时段无法核验。")
		}
		if record.AppointmentDateTxt == "" {
			return nil, errors.New("预约日期无法核验。")
		}
		entry := object{
			"id": record.ID, "resource": record.Resource,
			"appointment_date": record.AppointmentDate, "appointment_date_text": record.AppointmentDateTxt,
			"start": record.Start, "end": record.End,
		}
		for field, value := range map[string]string{
			"resource_type": record.ResourceType, "audit_status": record.AuditStatus,
			"appointment_category": record.AppointmentCate, "need_sign_in": record.NeedSignIn,
			"theme": record.Theme,
		} {
			if value != "" {
				entry[field] = value
			}
		}
		for field, value := range map[string]*float64{
			"state": record.State, "appointment_state": record.AppointmentState,
			"person_times": record.PersonTimes, "sign_in_time": record.SignInTime,
		} {
			if value != nil {
				entry[field] = *value
			}
		}
		if record.AppointmentState != nil {
			entry["appointment_state_label"] = sportsAppointmentStateLabel(int(*record.AppointmentState))
		}
		rows = append(rows, entry)
	}
	return object{
		"state": "ok", "service": sportsService, "scope": sportsScopeAppointments,
		"limit": limit, "offset": offset, "total_count": total,
		"count": len(rows), "empty": len(rows) == 0, "appointments": rows,
	}, nil
}

func sportsAppointmentStateLabel(code int) string {
	switch code {
	case 0:
		return "待开始/未签到"
	case 1:
		return "已预约"
	case 2:
		return "已签到/进行中"
	case 3:
		return "已完成"
	case 4:
		return "已取消"
	case 5:
		return "已爽约/逾期"
	default:
		return "未知状态"
	}
}

func isTestSportsResource(name, typ string) bool {
	return strings.Contains(typ, "测试") ||
		strings.Contains(name, "(测试)") ||
		strings.Contains(name, "（测试）") ||
		strings.Contains(name, "批量修改")
}

func sportsResourcesReport(reply browserReply, campusFilter, keywordFilter string, includeTest bool) (object, error) {
	var records []sportsResource
	if err := json.Unmarshal(reply["resources"], &records); err != nil || records == nil {
		return nil, errors.New("资源列表无法核验。")
	}
	normCampus := normalizeCampusName(campusFilter)
	normKeyword := strings.ToLower(strings.TrimSpace(keywordFilter))
	rows := make([]object, 0, len(records))
	seen := map[string]bool{}
	for _, record := range records {
		// 场馆名称可能重名，编码才是唯一键；--resource 可以按名称或编码挑。
		cleanName := strings.TrimSpace(record.Name)
		if record.ID == "" || cleanName == "" {
			return nil, errors.New("资源名称无法核验。")
		}
		if seen[record.ID] {
			return nil, errors.New("资源编码重复。")
		}
		seen[record.ID] = true
		if !includeTest && isTestSportsResource(cleanName, record.Type) {
			continue
		}
		if normCampus != "" {
			haystack := strings.Join([]string{record.Campus, cleanName, record.Department, record.Building}, " ")
			if !strings.Contains(haystack, normCampus) {
				continue
			}
		}
		if normKeyword != "" {
			haystack := strings.ToLower(strings.Join([]string{cleanName, record.Type, record.Campus, record.Department, record.Building}, " "))
			if !strings.Contains(haystack, normKeyword) {
				continue
			}
		}
		entry := object{"id": record.ID, "name": cleanName}
		for field, value := range map[string]string{
			"type": record.Type, "capacity": record.Capacity, "department": record.Department,
			"campus": record.Campus, "building": record.Building, "floor": record.Floor,
			"reservable_status": record.ReservableStatus,
		} {
			if value != "" {
				entry[field] = value
			}
		}
		for field, value := range map[string]*float64{
			"available_number": record.AvailableNumber, "state": record.State,
		} {
			if value != nil {
				entry[field] = *value
			}
		}
		rows = append(rows, entry)
	}
	report := object{
		"state": "ok", "service": sportsService, "scope": sportsScopeResources,
		"count": len(rows), "empty": len(rows) == 0, "resources": rows,
	}
	if normCampus != "" {
		report["campus_filter"] = normCampus
	}
	if strings.TrimSpace(keywordFilter) != "" {
		report["keyword_filter"] = strings.TrimSpace(keywordFilter)
	}
	return report, nil
}

func sportsSlotsReport(reply browserReply, resource, date string) (object, error) {
	// 查询条件可以是名称或编码：回执里的 resource_query 必须原样等于查询值，resource 是解析出来的名称。
	var echoedQuery, echoedResource, echoedDate string
	if err := json.Unmarshal(reply["resource_query"], &echoedQuery); err != nil || echoedQuery != resource {
		return nil, errors.New("页面资源与查询条件不一致。")
	}
	if err := json.Unmarshal(reply["resource"], &echoedResource); err != nil || echoedResource == "" {
		return nil, errors.New("页面资源无法核验。")
	}
	if err := json.Unmarshal(reply["date"], &echoedDate); err != nil || echoedDate != date {
		return nil, errors.New("页面日期与查询条件不一致。")
	}
	var records []sportsSlot
	if err := json.Unmarshal(reply["slots"], &records); err != nil || records == nil {
		return nil, errors.New("时段列表无法核验。")
	}
	rows := make([]object, 0, len(records))
	for _, record := range records {
		if record.Start == "" || record.End == "" || record.Start >= record.End {
			return nil, errors.New("时段无法核验。")
		}
		entry := object{"start": record.Start, "end": record.End, "can_appointment_number": record.CanAppointment}
		if record.CanAppointmentCn != "" {
			entry["can_appointment_number_desc"] = record.CanAppointmentCn
		}
		if record.CanAppointmentEn != "" {
			entry["can_appointment_number_desc_en"] = record.CanAppointmentEn
		}
		rows = append(rows, entry)
	}
	report := object{
		"state": "ok", "service": sportsService, "scope": sportsScopeSlots,
		"resource": echoedResource, "resource_query": resource, "date": date,
		"count": len(rows), "empty": len(rows) == 0, "slots": rows,
	}
	if raw, present := reply["resource_type"]; present {
		var resourceType string
		if err := json.Unmarshal(raw, &resourceType); err != nil || resourceType == "" {
			return nil, errors.New("资源类型无法核验。")
		}
		report["resource_type"] = resourceType
	}
	return report, nil
}

// sportsFinish 只收掉本次自己新建的任务空间；待登录的空间必须留给用户。
func sportsFinish(cmd *cobra.Command, reply browserReply) {
	var newSpace bool
	_ = json.Unmarshal(reply["new_space"], &newSpace)
	delete(reply, "new_space")
	if !newSpace {
		return
	}
	if slices.Contains([]string{"login_required", "login_pending", "resume_required"}, reply.state()) {
		return
	}
	finishLookup(cmd.Context(), reply)
}

func addSports(root *cobra.Command, commands *registry) {
	cmd := &cobra.Command{
		Use:   "sports",
		Short: "查询体育场馆时段、我的预约，以及预演/提交预约与取消",
		Args:  cobra.NoArgs,
	}
	var resource, date, campusFilter, keywordFilter string
	var listResources, includeTest, refresh bool
	var limit, offset int
	cmd.Flags().BoolVar(&listResources, "resources", false, "列出本账号可预约的场馆资源")
	cmd.Flags().StringVar(&campusFilter, "campus", "", "按校区筛选场馆（九龙湖|四牌楼|丁家桥，仅与 --resources 同用）")
	cmd.Flags().StringVar(&keywordFilter, "keyword", "", "按名称/类型关键词筛选场馆（仅与 --resources 同用）")
	cmd.Flags().BoolVar(&includeTest, "include-test", false, "列出场馆时保留名称或类型含「测试」的测试条目（仅与 --resources 同用）")
	cmd.Flags().StringVar(&resource, "resource", "", "场馆资源名称；给出后查询该资源的可预约时段")
	cmd.Flags().StringVar(&date, "date", "", "查询日期 YYYY-MM-DD，默认今天（Asia/Shanghai），仅与 --resource 同用")
	cmd.Flags().Var(decimalInt{&limit}, "limit", "我的预约每页条数，实测只验证过 10")
	cmd.Flags().Var(decimalInt{&offset}, "offset", "我的预约分页偏移，从 0 开始")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "跳过本地缓存并强制重新获取最新数据")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if listResources && strings.TrimSpace(resource) != "" {
			return errors.New("--resources 与 --resource 不能同时给出。")
		}
		if (strings.TrimSpace(campusFilter) != "" || strings.TrimSpace(keywordFilter) != "" || includeTest) && !listResources {
			return errors.New("--campus、--keyword 与 --include-test 需要与 --resources 同用。")
		}
		if cmd.Flags().Changed("date") && strings.TrimSpace(resource) == "" {
			return errors.New("--date 需要同时给出 --resource。")
		}
		if cmd.Flags().Changed("limit") {
			if _, err := sportsLimit(limit); err != nil {
				return err
			}
		}
		if cmd.Flags().Changed("offset") {
			if _, err := sportsOffset(offset); err != nil {
				return err
			}
		}
		if cmd.Flags().Changed("date") {
			if _, err := sportsDate(date); err != nil {
				return err
			}
		}
		return nil
	}
	var session sessionFlags
	session.bind(cmd, "体育场馆查询")
	commands.add(root, cmd, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		scope := sportsScopeAppointments
		wire := sportsWireAppointments
		wantedResource := ""
		switch {
		case strings.TrimSpace(resource) != "":
			// 两端空白在这里裁掉；服务端资源名自带的空白在脚本里两侧规范化后再匹配。
			scope, wire, wantedResource = sportsScopeSlots, sportsWireSlots, strings.TrimSpace(resource)
		case listResources:
			scope, wire = sportsScopeResources, sportsWireResources
		}
		resourcesCacheKey := "sports-resources|" + strings.TrimSpace(campusFilter) + "|" + strings.TrimSpace(keywordFilter) + "|" + strconv.FormatBool(includeTest)
		if scope == sportsScopeResources && !refresh && !cmd.Flags().Changed("space") {
			if cached, ok := readResponseCache(resourcesCacheKey, sportsResourcesCacheTTL, false); ok {
				return result{body: cached}, nil
			}
		}
		wantedDate := strings.TrimSpace(date)
		if wantedDate == "" {
			today, err := sportsToday()
			if err != nil {
				return result{}, err
			}
			wantedDate = today
		} else {
			checked, err := sportsDate(wantedDate)
			if err != nil {
				return result{}, err
			}
			wantedDate = checked
		}
		wantedLimit, wantedOffset := sportsDefaultLimit, 0
		if cmd.Flags().Changed("limit") {
			value, err := sportsLimit(limit)
			if err != nil {
				return result{}, err
			}
			wantedLimit = value
		}
		if cmd.Flags().Changed("offset") {
			value, err := sportsOffset(offset)
			if err != nil {
				return result{}, err
			}
			wantedOffset = value
		}
		input := session.input(cmd)
		input["scope"], input["resource"], input["date"] = wire, wantedResource, wantedDate
		input["limit"], input["offset"] = wantedLimit, wantedOffset
		reply, err := callBrowser(cmd.Context(), campusBrowser+readSports, input, 120*time.Second)
		if err != nil {
			return result{}, err
		}
		state := reply.state()
		sportsFinish(cmd, reply)
		if !slices.Contains(sportsVerifiedStates, state) {
			return reply.result("ok"), nil
		}
		var echoedScope string
		if err := json.Unmarshal(reply["scope"], &echoedScope); err != nil || echoedScope != scope {
			return unverifiedSports(scope, "回执范围无法核验。"), nil
		}
		var report object
		switch scope {
		case sportsScopeAppointments:
			report, err = sportsAppointmentsReport(reply, wantedLimit, wantedOffset)
		case sportsScopeResources:
			report, err = sportsResourcesReport(reply, campusFilter, keywordFilter, includeTest)
		case sportsScopeSlots:
			report, err = sportsSlotsReport(reply, wantedResource, wantedDate)
		default:
			return unverifiedSports(scope, "回执范围无法核验。"), nil
		}
		if err != nil {
			return unverifiedSports(scope, err.Error()), nil
		}
		if raw, present := reply["notes"]; present {
			var notes []string
			if err := json.Unmarshal(raw, &notes); err != nil || len(notes) == 0 {
				return unverifiedSports(scope, "说明无法核验。"), nil
			}
			report["notes"] = notes
		}
		if raw, present := reply["space"]; present {
			report["space"] = raw
		}
		if scope == sportsScopeResources {
			writeResponseCache(resourcesCacheKey, report, false)
		}
		return result{body: report}, nil
	})
}
