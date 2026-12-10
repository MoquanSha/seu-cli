package cli

import (
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/classrooms.js
var readClassrooms string

const classroomsService = "教室查借"
const classroomsScopeTree = "campus_tree"
const classroomsScopeOccupancy = "classroom_occupancy"

// 只有这些状态算读到了并核验过结构；其余一律按失败退出。
var classroomsVerifiedStates = []string{"ok"}

// 占用记录必须落在查询日期上，且起止时间必须是页面的 HH:mm 形状。
type classroomsOccupancy struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	Type     string `json:"type"`
	TypeCode string `json:"type_code"`
}

type classroomsRow struct {
	ClassroomCode string                `json:"classroom_code"`
	ClassroomName string                `json:"classroom_name"`
	Occupied      bool                  `json:"occupied"`
	Occupancy     []classroomsOccupancy `json:"occupancy"`
	CampusName    string                `json:"campus_name"`
	BuildingName  string                `json:"building_name"`
	Floor         string                `json:"floor"`
	Seats         string                `json:"seats"`
	ExamSeats     string                `json:"exam_seats"`
	ClassroomType string                `json:"classroom_type"`
	UsageStatus   string                `json:"usage_status"`
	Outlets       *float64              `json:"outlets"`
	AllowBooking  string                `json:"allow_class_booking"`
	AllowStudy    string                `json:"allow_self_study"`
}

type classroomsBuilding struct {
	Name string `json:"name"`
	Code string `json:"code"`
}

type classroomsCampus struct {
	Name      string               `json:"name"`
	Code      string               `json:"code"`
	Buildings []classroomsBuilding `json:"buildings"`
}

func classroomsDate(raw string) (string, error) {
	date := strings.TrimSpace(raw)
	parsed, err := time.Parse(time.DateOnly, date)
	if err != nil || parsed.Format(time.DateOnly) != date {
		return "", errors.New("--date 必须形如 2026-12-08。")
	}
	return date, nil
}

func classroomsToday() (string, error) {
	location, err := shanghaiLocation()
	if err != nil {
		return "", err
	}
	return time.Now().In(location).Format(time.DateOnly), nil
}

func classroomsName(raw, flag string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New(flag + " 不能为空。")
	}
	return name, nil
}

func classroomsSeats(value int) (int, error) {
	if value < 1 || value > 9999 {
		return 0, errors.New("--seats 必须是 1 到 9999 之间的整数。")
	}
	return value, nil
}

func unverifiedClassrooms(scope, reason string) result {
	return result{
		body: object{"state": "classrooms_unverified", "service": classroomsService, "scope": scope, "reason": reason},
		code: 1,
	}
}

// classroomsOccupancyReport 复核脚本回执：查询条件、解析出来的校区与楼宇、每一行教室都必须核验得过。
// campus_query / building_query 必须原样等于查询值；campus / building 是解析出来的名称，
// 按名称或编码精确命中时必须真的等于查询值，简称命中时至少要有可核验的编码。
func classroomsOccupancyReport(reply browserReply, campus, building, date string) (object, error) {
	var echoedCampusQuery, echoedCampus, echoedCampusCode, campusMatch, echoedDate string
	if err := json.Unmarshal(reply["campus_query"], &echoedCampusQuery); err != nil || echoedCampusQuery != campus {
		return nil, errors.New("页面校区与查询条件不一致。")
	}
	if err := json.Unmarshal(reply["campus"], &echoedCampus); err != nil || echoedCampus == "" {
		return nil, errors.New("页面校区无法核验。")
	}
	if err := json.Unmarshal(reply["campus_code"], &echoedCampusCode); err != nil || echoedCampusCode == "" {
		return nil, errors.New("校区编码无法核验。")
	}
	if err := json.Unmarshal(reply["campus_match"], &campusMatch); err != nil ||
		(campusMatch != "exact" && campusMatch != "short") {
		return nil, errors.New("校区匹配方式无法核验。")
	}
	if campusMatch == "exact" && echoedCampus != campus && echoedCampusCode != campus {
		return nil, errors.New("页面校区与查询条件不一致。")
	}
	if err := json.Unmarshal(reply["date"], &echoedDate); err != nil || echoedDate != date {
		return nil, errors.New("页面日期与查询条件不一致。")
	}
	var rows []classroomsRow
	if err := json.Unmarshal(reply["classrooms"], &rows); err != nil || rows == nil {
		return nil, errors.New("教室列表无法核验。")
	}
	report := object{
		"state": "ok", "service": classroomsService, "scope": classroomsScopeOccupancy,
		"campus": echoedCampus, "campus_code": echoedCampusCode,
		"campus_query": campus, "campus_match": campusMatch, "date": date,
	}
	if building != "" {
		var echoedBuildingQuery, echoedBuilding, echoedBuildingCode, buildingMatch string
		if err := json.Unmarshal(reply["building_query"], &echoedBuildingQuery); err != nil || echoedBuildingQuery != building {
			return nil, errors.New("页面楼宇与查询条件不一致。")
		}
		if err := json.Unmarshal(reply["building"], &echoedBuilding); err != nil || echoedBuilding == "" {
			return nil, errors.New("楼宇无法核验。")
		}
		if err := json.Unmarshal(reply["building_code"], &echoedBuildingCode); err != nil || echoedBuildingCode == "" {
			return nil, errors.New("楼宇编码无法核验。")
		}
		if err := json.Unmarshal(reply["building_match"], &buildingMatch); err != nil ||
			(buildingMatch != "exact" && buildingMatch != "short") {
			return nil, errors.New("楼宇匹配方式无法核验。")
		}
		if buildingMatch == "exact" && echoedBuilding != building && echoedBuildingCode != building {
			return nil, errors.New("页面楼宇与查询条件不一致。")
		}
		report["building"] = echoedBuilding
		report["building_code"] = echoedBuildingCode
		report["building_query"] = building
		report["building_match"] = buildingMatch
	}
	if raw, present := reply["seats"]; present {
		var seats int
		if err := json.Unmarshal(raw, &seats); err != nil || seats < 1 {
			return nil, errors.New("座位数筛选无法核验。")
		}
		report["seats"] = seats
	}
	if raw, present := reply["null_occupancy_rows"]; present {
		var nullRows int
		if err := json.Unmarshal(raw, &nullRows); err != nil || nullRows < 0 {
			return nil, errors.New("空占用行数无法核验。")
		}
		report["null_occupancy_rows"] = nullRows
	}
	records := make([]object, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		if row.ClassroomCode == "" || row.ClassroomName == "" {
			return nil, errors.New("教室名称无法核验。")
		}
		if seen[row.ClassroomCode] {
			return nil, errors.New("教室编码重复。")
		}
		seen[row.ClassroomCode] = true
		if row.Occupancy == nil {
			return nil, errors.New("占用记录无法核验。")
		}
		occupancy := make([]object, 0, len(row.Occupancy))
		for _, segment := range row.Occupancy {
			if segment.Start == "" || segment.End == "" || segment.Start >= segment.End || segment.Type == "" {
				return nil, errors.New("占用时间段无法核验。")
			}
			entry := object{"start": segment.Start, "end": segment.End, "type": segment.Type}
			if segment.TypeCode != "" {
				entry["type_code"] = segment.TypeCode
			}
			occupancy = append(occupancy, entry)
		}
		entry := object{
			"classroom_code": row.ClassroomCode,
			"classroom_name": row.ClassroomName,
			"occupied":       row.Occupied,
			"occupancy":      occupancy,
		}
		for field, value := range map[string]string{
			"campus_name": row.CampusName, "building_name": row.BuildingName, "floor": row.Floor,
			"seats": row.Seats, "exam_seats": row.ExamSeats, "classroom_type": row.ClassroomType,
			"usage_status": row.UsageStatus, "allow_class_booking": row.AllowBooking,
			"allow_self_study": row.AllowStudy,
		} {
			if value != "" {
				entry[field] = value
			}
		}
		if row.Outlets != nil {
			entry["outlets"] = *row.Outlets
		}
		records = append(records, entry)
	}
	report["count"] = len(records)
	report["empty"] = len(records) == 0
	report["classrooms"] = records
	return report, nil
}

func classroomsTreeReport(reply browserReply) (object, error) {
	var campuses []classroomsCampus
	if err := json.Unmarshal(reply["campuses"], &campuses); err != nil || campuses == nil {
		return nil, errors.New("校区列表无法核验。")
	}
	records := make([]object, 0, len(campuses))
	for _, campus := range campuses {
		if campus.Name == "" || campus.Code == "" || campus.Buildings == nil {
			return nil, errors.New("校区列表无法核验。")
		}
		buildings := make([]object, 0, len(campus.Buildings))
		for _, building := range campus.Buildings {
			if building.Name == "" || building.Code == "" {
				return nil, errors.New("楼宇列表无法核验。")
			}
			buildings = append(buildings, object{"name": building.Name, "code": building.Code})
		}
		records = append(records, object{"name": campus.Name, "code": campus.Code, "buildings": buildings})
	}
	return object{
		"state": "ok", "service": classroomsService, "scope": classroomsScopeTree,
		"count": len(records), "empty": len(records) == 0, "campuses": records,
	}, nil
}

// classroomsFinish 只收掉本次自己新建的任务空间；待登录的空间必须留给用户。
func classroomsFinish(cmd *cobra.Command, reply browserReply) {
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

func addClassrooms(root *cobra.Command, commands *registry) {
	cmd := &cobra.Command{
		Use:   "classrooms",
		Short: "查询教室占用、推荐空闲教室与预演教室借用申请",
		Args:  cobra.NoArgs,
	}
	var campus, building, date string
	var seats int
	cmd.Flags().StringVar(&campus, "campus", "", "校区名称或编码；省略时只列出校区与楼宇")
	cmd.Flags().StringVar(&building, "building", "", "楼宇名称或编码，须与 --campus 同用")
	cmd.Flags().StringVar(&date, "date", "", "查询日期 YYYY-MM-DD，默认今天（Asia/Shanghai）")
	cmd.Flags().Var(decimalInt{&seats}, "seats", "上课座位数下限；实测只返回座位数不小于该值的教室")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if strings.TrimSpace(building) != "" && strings.TrimSpace(campus) == "" {
			return errors.New("--building 需要同时给出 --campus。")
		}
		if cmd.Flags().Changed("seats") {
			if strings.TrimSpace(campus) == "" {
				return errors.New("--seats 需要同时给出 --campus。")
			}
			if _, err := classroomsSeats(seats); err != nil {
				return err
			}
		}
		if cmd.Flags().Changed("date") {
			if _, err := classroomsDate(date); err != nil {
				return err
			}
		}
		return nil
	}
	var session sessionFlags
	session.bind(cmd, "教室查借查询")
	commands.add(root, cmd, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		wantedCampus := ""
		if strings.TrimSpace(campus) != "" {
			name, err := classroomsName(campus, "--campus")
			if err != nil {
				return result{}, err
			}
			wantedCampus = name
		}
		wantedBuilding := ""
		if strings.TrimSpace(building) != "" {
			name, err := classroomsName(building, "--building")
			if err != nil {
				return result{}, err
			}
			wantedBuilding = name
		}
		wantedDate := strings.TrimSpace(date)
		if wantedDate == "" {
			today, err := classroomsToday()
			if err != nil {
				return result{}, err
			}
			wantedDate = today
		} else {
			checked, err := classroomsDate(wantedDate)
			if err != nil {
				return result{}, err
			}
			wantedDate = checked
		}
		input := session.input(cmd)
		input["campus"], input["building"], input["date"] = wantedCampus, wantedBuilding, wantedDate
		if cmd.Flags().Changed("seats") {
			value, err := classroomsSeats(seats)
			if err != nil {
				return result{}, err
			}
			input["seats"] = value
		}
		reply, err := callBrowser(cmd.Context(), campusBrowser+readClassrooms, input, 120*time.Second)
		if err != nil {
			return result{}, err
		}
		state := reply.state()
		classroomsFinish(cmd, reply)
		if !slices.Contains(classroomsVerifiedStates, state) {
			if res, ok := classrooms421HintResult(reply); ok {
				return res, nil
			}
			return reply.result("ok"), nil
		}
		var scope string
		if err := json.Unmarshal(reply["scope"], &scope); err != nil {
			return unverifiedClassrooms("", "回执范围无法核验。"), nil
		}
		var report object
		switch scope {
		case classroomsScopeTree:
			report, err = classroomsTreeReport(reply)
		case classroomsScopeOccupancy:
			report, err = classroomsOccupancyReport(reply, wantedCampus, wantedBuilding, wantedDate)
		default:
			return unverifiedClassrooms(scope, "回执范围无法核验。"), nil
		}
		if err != nil {
			return unverifiedClassrooms(scope, err.Error()), nil
		}
		if raw, present := reply["notes"]; present {
			var notes []string
			if err := json.Unmarshal(raw, &notes); err != nil || len(notes) == 0 {
				return unverifiedClassrooms(scope, "说明无法核验。"), nil
			}
			report["notes"] = notes
		}
		if raw, present := reply["space"]; present {
			report["space"] = raw
		}
		return result{body: report}, nil
	})
}

func classrooms421HintResult(reply browserReply) (result, bool) {
	if reply.state() != "response_unverified" {
		return result{}, false
	}
	var status int
	if raw, ok := reply["status"]; !ok || json.Unmarshal(raw, &status) != nil || status != 421 {
		return result{}, false
	}
	annotated := object{
		"state":  "response_unverified",
		"status": 421,
		"reason": "campus_network_required",
		"hint":   "教室查借系统（its.seu.edu.cn）仅限校园网或东南大学 VPN 访问（HTTP 421）；请连接校园网或 SEU VPN 后重试。",
	}
	if rawSpace, ok := reply["space"]; ok {
		annotated["space"] = rawSpace
	}
	return result{body: annotated, code: 1}, true
}
