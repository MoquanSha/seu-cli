package cli

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/spf13/cobra"
)

//go:embed catalog.json
var serviceCatalog []byte

var catalogOnce sync.Once
var catalogEntries []catalogService
var catalogErr error

func loadCatalog() ([]catalogService, error) {
	catalogOnce.Do(func() { catalogErr = json.Unmarshal(serviceCatalog, &catalogEntries) })
	entries := append([]catalogService(nil), catalogEntries...)
	for i := range entries {
		entries[i].Commands = append([]string(nil), entries[i].Commands...)
	}
	return entries, catalogErr
}

type catalogService struct {
	Area         string   `json:"area"`
	Name         string   `json:"name"`
	Entry        string   `json:"entry"`
	Evidence     string   `json:"evidence"`
	Read         string   `json:"read"`
	Prepare      string   `json:"prepare,omitempty"`
	Confirmation string   `json:"confirmation,omitempty"`
	Commands     []string `json:"commands,omitempty"`
	Source       string   `json:"source,omitempty"`
}

func addCatalog(root *cobra.Command, commands *registry) {
	const areas = "academic、library、administration、identity、finance"
	cmd := &cobra.Command{
		Use:   "catalog [keyword]",
		Short: "查询已盘点的校园服务、验证范围和办理条件",
		Args:  cobra.MaximumNArgs(1),
	}
	var area string
	cmd.Flags().StringVar(&area, "area", "", "按领域筛选（"+areas+"）")
	cmd.PreRunE = func(*cobra.Command, []string) error {
		switch area {
		case "", "academic", "library", "administration", "identity", "finance":
			return nil
		default:
			return fmt.Errorf("--area 必须为 %s", areas)
		}
	}
	commands.add(root, cmd, "none", "read", func(_ *cobra.Command, args []string) (result, error) {
		keyword := ""
		if len(args) == 1 {
			keyword = strings.ToLower(strings.TrimSpace(args[0]))
		}
		entries, err := loadCatalog()
		if err != nil {
			return result{}, fmt.Errorf("读取校园服务目录: %w", err)
		}
		matches := make([]catalogService, 0, len(entries))
		for _, entry := range entries {
			if area != "" && entry.Area != area {
				continue
			}
			if strings.Contains(strings.ToLower(entry.Name), keyword) || strings.Contains(strings.ToLower(entry.Entry), keyword) {
				matches = append(matches, entry)
			}
		}
		return result{body: object{
			"state": "ok", "scope": "service_survey", "count": len(matches), "services": matches,
		}}, nil
	}, positional("keyword", "按服务名称或入口名称筛选", "?", nil))
}
