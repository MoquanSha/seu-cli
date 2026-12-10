package cli

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/spf13/cobra"
)

const repairPortal = "https://jsjb.seu.edu.cn/h5/"
const repairService = "总务报修"
const maxDescription = 500

type repairFlags struct {
	campus      string
	building    string
	room        string
	description string
	category    string
	photo       string
}

func (f *repairFlags) bind(cmd *cobra.Command, prepare bool) {
	for _, field := range []struct {
		name  string
		label string
		value *string
	}{
		{"campus", "校区", &f.campus},
		{"building", "平台楼栋名称", &f.building},
		{"room", "设施地点与房号", &f.room},
		{"description", "故障描述", &f.description},
	} {
		cmd.Flags().StringVar(field.value, field.name, "", field.label)
		_ = cmd.MarkFlagRequired(field.name)
	}
	cmd.Flags().StringVar(&f.category, "category", "", "平台分类名称，多级以 > 分隔")
	if prepare {
		_ = cmd.MarkFlagRequired("category")
	} else {
		cmd.Flags().StringVar(&f.photo, "photo", "", "现场照片的本机路径")
	}
}

func (f repairFlags) fields(prepare bool) (object, error) {
	campus, building, room := strings.TrimSpace(f.campus), strings.TrimSpace(f.building), strings.TrimSpace(f.room)
	description := strings.TrimSpace(f.description)
	if campus == "" || building == "" || room == "" || description == "" {
		return nil, errors.New("校区、楼栋、房间和描述都需要内容。")
	}
	if len(utf16.Encode([]rune(description))) > maxDescription {
		return nil, errors.New("诉求描述超出表单的 500 字符限制。")
	}
	fields := object{
		"campus": campus, "building": building, "room": room, "description": description, "category": nil,
	}
	if f.category != "" || prepare {
		parts := strings.Split(f.category, ">")
		for i, part := range parts {
			parts[i] = strings.TrimSpace(part)
			if parts[i] == "" {
				return nil, errors.New("服务分类应使用平台名称，多级以 > 分隔。")
			}
		}
		fields["category"] = strings.Join(parts, ">")
	}
	if f.photo != "" {
		path, err := repairPhoto(f.photo)
		if err != nil {
			return nil, err
		}
		fields["photo"] = path
	}
	return fields, nil
}

func repairPhoto(path string) (string, error) {
	unexpanded, expandable := strings.CutPrefix(path, "~")
	if expandable {
		var name, rest string
		if idx := strings.IndexAny(unexpanded, `/\`); idx >= 0 {
			name, rest = unexpanded[:idx], unexpanded[idx+1:]
		} else {
			name = unexpanded
		}
		var home string
		if name == "" {
			dir, err := currentHomeDir()
			if err != nil {
				return "", err
			}
			home = dir
		} else {
			account, err := user.Lookup(name)
			if err != nil {
				return "", err
			}
			home = account.HomeDir
		}
		path = filepath.Join(home, rest)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return "", errors.New("请提供非空的现场照片文件。")
	}
	return resolved, nil
}

func addRepair(root *cobra.Command, commands *registry) {
	group := &cobra.Command{
		Use: "repair", Short: repairService, Args: cobra.NoArgs, RunE: requireCommand,
	}
	root.AddCommand(group)
	commands.add(group, &cobra.Command{
		Use: "schema", Short: "查看报修表单字段", Args: cobra.NoArgs,
	}, "none", "read", func(_ *cobra.Command, _ []string) (result, error) {
		return result{body: object{
			"service": repairService, "portal": repairPortal,
			"required_fields": object{
				"campus": "所属校区", "building": "校区楼宇", "category": "服务分类",
				"room": "设施地点", "description": "诉求描述", "photo": "拍照上传",
			},
			"description_max_utf16_units": maxDescription,
			"integration":                 "复用浏览器的学校认证会话",
		}}, nil
	})

	draft := &cobra.Command{Use: "draft", Short: "校验并打印报修草稿", Args: cobra.NoArgs}
	var draftFields repairFlags
	draftFields.bind(draft, false)
	commands.add(group, draft, "none", "preview", func(_ *cobra.Command, _ []string) (result, error) {
		fields, err := draftFields.fields(false)
		if err != nil {
			return result{}, err
		}
		missing := []string{}
		for _, key := range []string{"category", "photo"} {
			if fields[key] == nil {
				missing = append(missing, key)
			}
		}
		return result{body: object{
			"state": "draft", "service": repairService, "fields": fields, "missing": missing,
		}}, nil
	})

	prepare := &cobra.Command{Use: "prepare", Short: "在已登录的报修表单填写草稿", Args: cobra.NoArgs}
	var formFields repairFlags
	formFields.bind(prepare, true)
	addRepairForm(group, commands, prepare, "prepare_draft", &formFields)
	open := &cobra.Command{Use: "open", Short: "在浏览器中打开学校报修表单", Args: cobra.NoArgs}
	addRepairForm(group, commands, open, "open_form", nil)
	addRepairHistory(group, commands)
}

func addRepairForm(group *cobra.Command, commands *registry, form *cobra.Command, effect string, fields *repairFlags) {
	var session sessionFlags
	session.bind(form, "报修")
	commands.add(group, form, "browser_session", effect, func(cmd *cobra.Command, _ []string) (result, error) {
		input := session.input(cmd)
		input["url"], input["draft"] = repairPortal, nil
		if fields != nil {
			values, err := fields.fields(true)
			if err != nil {
				return result{}, err
			}
			input["draft"] = values
		}
		reply, err := callBrowser(cmd.Context(), campusBrowser+openRepair, input, 90*time.Second)
		if err != nil {
			return result{}, err
		}
		return reply.result("form_ready", "prepared"), nil
	})
}
