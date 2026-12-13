package cli

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/network.js
var readNetwork string

type networkReport struct {
	name     string
	short    string
	required []string
}

var networkReports = []networkReport{
	{"summary", "查询校园网已用流量、账户余额和计费方式", []string{"used_traffic", "balance", "billing_method"}},
	{"bills", "查询校园网月账单的当前显示页", []string{"year", "page", "pagination", "records"}},
	{"topups", "查询校园网充值记录的当前显示页", []string{"range", "page", "pagination", "records"}},
}

func addNetwork(root *cobra.Command, commands *registry) {
	group := &cobra.Command{
		Use: "network", Short: "管理校园网连接并查询用量、账单和充值记录",
		Args: cobra.NoArgs, RunE: requireCommand,
	}
	root.AddCommand(group)
	group.AddCommand(&cobra.Command{Use: "_service-run", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return runNetworkWorker(cmd.Context()) }})
	addNetworkGateway(group, commands)
	addNetworkService(group, commands)
	for _, report := range networkReports {
		cmd := &cobra.Command{Use: report.name, Short: report.short, Args: cobra.NoArgs}
		var session sessionFlags
		session.bind(cmd, "校园网查询")
		commands.add(group, cmd, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
			input := session.input(cmd)
			input["report"] = report.name
			reply, err := callBrowser(cmd.Context(), campusBrowser+readNetwork, input, 90*time.Second)
			if err != nil {
				return result{}, err
			}
			var newSpace bool
			_ = json.Unmarshal(reply["new_space"], &newSpace)
			delete(reply, "new_space")
			if reply.state() != "ok" {
				return reply.result("ok"), nil
			}
			for _, field := range report.required {
				if len(reply[field]) == 0 {
					return result{}, fmt.Errorf("校园网 %s 结果无法核验。", report.name)
				}
			}
			if newSpace {
				finishLookup(cmd.Context(), reply)
			}
			return reply.result("ok"), nil
		})
	}
}
