package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

type userConfig struct {
	Campus         string `json:"campus,omitempty"`
	Level          string `json:"level,omitempty"`
	Dorm           string `json:"dorm,omitempty"`
	TermStart      string `json:"term_start,omitempty"`
	Format         string `json:"format,omitempty"`
	BrowserBackend string `json:"browser_backend,omitempty"`
}

func userConfigPath() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("SEU_CLI_CONFIG")); custom != "" {
		return custom, nil
	}
	if callBrowserHook != nil {
		return "", nil
	}
	home, err := currentHomeDir()
	if err != nil || home == "" {
		return "", err
	}
	return filepath.Join(home, ".seu-cli", "config.json"), nil
}

func loadUserConfig() userConfig {
	p, err := userConfigPath()
	if err != nil || p == "" {
		return userConfig{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return userConfig{}
	}
	var cfg userConfig
	if json.Unmarshal(raw, &cfg) != nil {
		return userConfig{}
	}
	return cfg
}

func saveUserConfig(cfg userConfig) (string, error) {
	p, err := userConfigPath()
	if err != nil || p == "" {
		return "", errors.New("无法确定配置文件路径")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(p, append(data, '\n'), 0600); err != nil {
		return "", err
	}
	return p, nil
}

func setUserConfigKey(cfg *userConfig, key, value string) error {
	val := strings.TrimSpace(value)
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "campus":
		if val != "" {
			norm := normalizeCampusName(val)
			if norm != "九龙湖" && norm != "四牌楼" && norm != "丁家桥" {
				return errors.New("campus 只能是 九龙湖、四牌楼 或 丁家桥")
			}
			val = norm
		}
		cfg.Campus = val
	case "level":
		if val != "" && val != "auto" && val != "undergrad" && val != "grad" {
			return errors.New("level 只能是 auto、undergrad 或 grad")
		}
		cfg.Level = val
	case "dorm":
		cfg.Dorm = val
	case "term_start":
		if val != "" {
			if _, err := resolveRelativeDate(val, shanghaiNow()); err != nil {
				return errors.New("term_start 格式必须为 YYYY-MM-DD")
			}
		}
		cfg.TermStart = val
	case "format":
		if err := validateFormatFlag(val); err != nil {
			return err
		}
		cfg.Format = strings.ToLower(val)
	case "browser_backend":
		if val != "" && val != "auto" && val != "ego" && val != "chrome" {
			return errors.New("browser_backend 只能是 auto、ego 或 chrome")
		}
		cfg.BrowserBackend = val
	default:
		return errors.New("不支持的配置项（仅允许 campus、level、dorm、term_start、format、browser_backend；禁止存放凭据）")
	}
	return nil
}

func addConfig(root *cobra.Command, commands *registry) {
	group := &cobra.Command{
		Use:   "config",
		Short: "管理本地用户偏好配置（~/.seu-cli/config.json，不存任何凭据）",
		Args:  cobra.NoArgs,
		RunE:  requireCommand,
	}
	root.AddCommand(group)

	var campus, level, dorm, termStart, format, backend string
	initCmd := &cobra.Command{Use: "init", Short: "初始化或更新本地偏好配置", Args: cobra.NoArgs}
	initCmd.Flags().StringVar(&campus, "campus", "", "默认校区（九龙湖|四牌楼|丁家桥）")
	initCmd.Flags().StringVar(&level, "level", "", "默认学段（auto|undergrad|grad）")
	initCmd.Flags().StringVar(&dorm, "dorm", "", "常用宿舍或地标（如 桃园/梅园/橘园）")
	initCmd.Flags().StringVar(&termStart, "term-start", "", "本学期第一周周一日期 YYYY-MM-DD")
	initCmd.Flags().StringVar(&format, "format", "", "默认输出格式（auto|human|json|compact）")
	initCmd.Flags().StringVar(&backend, "browser-backend", "", "浏览器后端（auto|ego|chrome）")
	initCmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		tmp := loadUserConfig()
		for k, v := range map[string]string{
			"campus": campus, "level": level, "dorm": dorm,
			"term_start": termStart, "format": format, "browser_backend": backend,
		} {
			if v != "" {
				if err := setUserConfigKey(&tmp, k, v); err != nil {
					return err
				}
			}
		}
		return nil
	}
	commands.add(group, initCmd, "none", "write_config", func(cmd *cobra.Command, _ []string) (result, error) {
		cfg := loadUserConfig()
		for k, v := range map[string]string{
			"campus": campus, "level": level, "dorm": dorm,
			"term_start": termStart, "format": format, "browser_backend": backend,
		} {
			if v != "" {
				if err := setUserConfigKey(&cfg, k, v); err != nil {
					return result{}, err
				}
			}
		}
		p, err := saveUserConfig(cfg)
		if err != nil {
			return result{}, err
		}
		return result{body: object{"state": "ok", "path": p, "config": cfg}}, nil
	})

	getCmd := &cobra.Command{Use: "get [key]", Short: "查看当前配置或指定键", Args: cobra.MaximumNArgs(1)}
	commands.add(group, getCmd, "none", "read", func(_ *cobra.Command, args []string) (result, error) {
		cfg := loadUserConfig()
		p, _ := userConfigPath()
		if len(args) == 0 {
			return result{body: object{"state": "ok", "path": p, "config": cfg}}, nil
		}
		key := strings.ToLower(strings.TrimSpace(args[0]))
		vals := map[string]string{
			"campus": cfg.Campus, "level": cfg.Level, "dorm": cfg.Dorm,
			"term_start": cfg.TermStart, "format": cfg.Format, "browser_backend": cfg.BrowserBackend,
		}
		val, ok := vals[key]
		if !ok {
			return result{body: object{"state": "invalid_key", "key": key}, code: 1}, nil
		}
		return result{body: object{"state": "ok", "key": key, "value": val}}, nil
	}, positional("key", "可选配置项名", "?", ""))

	setCmd := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "设置单项偏好配置",
		Long: `设置单项本地偏好配置（写入 ~/.seu-cli/config.json，禁止存放密码/凭据）。
可用配置键：
  campus           默认校区（九龙湖 | 四牌楼 | 丁家桥）
  level            默认学段（auto | undergrad | grad）
  dorm             常用宿舍或地标（如 桃园/梅园/橘园）
  term_start       本学期第一周周一日期（YYYY-MM-DD）
  format           默认输出格式（auto | human | json | compact）
  browser_backend  浏览器后端（auto | chrome | ego）`,
		Args: cobra.ExactArgs(2),
	}
	setCmd.PreRunE = func(_ *cobra.Command, args []string) error {
		tmp := loadUserConfig()
		return setUserConfigKey(&tmp, args[0], args[1])
	}
	commands.add(group, setCmd, "none", "write_config", func(_ *cobra.Command, args []string) (result, error) {
		cfg := loadUserConfig()
		if err := setUserConfigKey(&cfg, args[0], args[1]); err != nil {
			return result{}, err
		}
		p, err := saveUserConfig(cfg)
		if err != nil {
			return result{}, err
		}
		return result{body: object{"state": "ok", "path": p, "key": args[0], "value": args[1], "config": cfg}}, nil
	}, positional("key", "配置项名（campus|level|dorm|term_start|format|browser_backend）", "1", ""), positional("value", "配置值", "1", ""))
}
