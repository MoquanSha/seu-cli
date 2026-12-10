package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var Version = "dev" // Set from package.json when building the distribution.

func init() {
	cobra.MousetrapHelpText = ""
}

type object map[string]any

type result struct {
	body   any
	code   int
	silent bool
}

type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", e) }

func writeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

type operation func(*cobra.Command, []string) (result, error)

type commandSpec struct {
	command        *cobra.Command
	authentication string
	effect         string
	positionals    []object
}

type registry []commandSpec

func (commands *registry) add(parent, cmd *cobra.Command, auth, effect string, operate operation, args ...object) {
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		reply, err := operate(cmd, args)
		if err != nil {
			if reply.silent {
				fmt.Fprintln(cmd.ErrOrStderr(), err)
				return exitCode(1)
			}
			reply = result{body: object{"state": "error", "message": err.Error()}, code: 1}
		}
		if !reply.silent {
			fmtFlag := cmd.Root().PersistentFlags().Lookup("format")
			fmtVal, fmtChanged := "auto", false
			if fmtFlag != nil {
				fmtVal, fmtChanged = fmtFlag.Value.String(), fmtFlag.Changed
			}
			mode := resolveOutputFormat(fmtVal, fmtChanged, cmd.OutOrStdout())
			if err := writeFormatted(cmd.OutOrStdout(), mode, reply.body); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), err)
				return exitCode(1)
			}
		}
		if reply.code != 0 {
			return exitCode(reply.code)
		}
		return nil
	}
	parent.AddCommand(cmd)
	*commands = append(*commands, commandSpec{cmd, auth, effect, args})
}

// Run gives usage errors and business errors distinct exit codes.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cmd := newRoot()
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	if err := cmd.ExecuteContext(ctx); err != nil {
		var status exitCode
		if errors.As(err, &status) {
			return int(status)
		}
		fmt.Fprintln(stderr, err)
		return 2
	}
	return 0
}

func newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:   "seu-cli",
		Short: "东南大学校园服务 CLI",
		Long: `东南大学校园服务命令行工具与 MCP Server（支持本科与研究生）。
快速上手：
  1. 环境检测：seu-cli doctor
  2. 统一登录：seu-cli login（或先 seu-cli auth setup 后 seu-cli login --auto）
  3. 常用查询：seu-cli today | seu-cli academic timetable | seu-cli grades | seu-cli sports --resources`,
		Version:       Version,
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE:          requireCommand,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	var outputFormat string
	root.PersistentFlags().StringVar(&outputFormat, "format", "auto", "输出格式：auto、human、json 或 compact")
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if cmd.Root().PersistentFlags().Changed("format") {
			return validateFormatFlag(outputFormat)
		}
		return nil
	}
	root.SetVersionTemplate("{{.Name}} {{.Version}}\n")
	var commands registry
	commands.add(root, &cobra.Command{
		Use: "schema [command ...]", Short: "查看命令的参数、登录要求和操作影响",
	}, "none", "read", func(cmd *cobra.Command, args []string) (result, error) {
		if target, remaining, err := cmd.Root().Find(args); err == nil && len(remaining) == 0 {
			args = strings.Fields(target.CommandPath())[1:]
		}
		return commands.describe(args), nil
	}, positional("command", "命令路径，例如 repair prepare", "*", []string{}))

	addDoctor(root, &commands)
	addMCP(root, &commands)
	addLogin(root, &commands)
	addSession(root, &commands)
	addLogout(root, &commands)
	addServices(root, &commands)
	addCatalog(root, &commands)
	addPortal(root, &commands)
	addAcademic(root, &commands)
	addLibrary(root, &commands)
	addSpending(root, &commands)
	addBalance(root, &commands)
	addRecharge(root, &commands)
	addNetwork(root, &commands)
	addRepair(root, &commands)
	addCampusInfo(root, &commands)
	addFinance(root, &commands)
	addGrades(root, &commands)
	addClassrooms(root, &commands)
	addSports(root, &commands)
	addActivities(root, &commands)
	addEvaluation(root, &commands)
	addNotices(root, &commands)
	addBooking(root, &commands)
	addToday(root, &commands)
	addConfig(root, &commands)
	addAuth(root, &commands)
	return root
}

func requireCommand(cmd *cobra.Command, _ []string) error {
	return fmt.Errorf("请选择子命令，使用 %s --help 查看用法", cmd.CommandPath())
}

func positional(name, description, nargs string, value any) object {
	return object{
		"name": name, "flags": []string{}, "type": "string", "description": description,
		"required": nargs == "1" || nargs == "+", "default": value, "nargs": nargs,
	}
}

func (commands registry) describe(query []string) result {
	matches := []object{}
	for _, spec := range commands {
		path := strings.Fields(spec.command.CommandPath())[1:]
		if len(path) < len(query) || !slices.Equal(path[:len(query)], query) {
			continue
		}
		description := object{
			"command": path, "description": spec.command.Short,
			"authentication": spec.authentication, "effect": spec.effect,
		}
		if len(path) == len(query) {
			parameters := append([]object{}, spec.positionals...)
			spec.command.Flags().VisitAll(func(flag *pflag.Flag) {
				if !flag.Hidden && flag.Name != "help" {
					parameters = append(parameters, flagSchema(flag))
				}
			})
			description["state"] = "ok"
			description["usage"] = "usage: " + spec.command.UseLine()
			description["parameters"] = parameters
			return result{body: description}
		}
		matches = append(matches, description)
	}
	if len(matches) == 0 {
		return result{body: object{"state": "command_not_found", "command": query}, code: 1}
	}
	return result{body: object{"state": "ok", "commands": matches}}
}

func flagSchema(flag *pflag.Flag) object {
	_, required := flag.Annotations[cobra.BashCompOneRequiredFlag]
	parameter := object{
		"name": flag.Name, "flags": []string{"--" + flag.Name}, "description": flag.Usage,
		"required": required, "type": "string",
	}
	var defaultValue any = flag.DefValue
	switch flag.Value.Type() {
	case "bool":
		parameter["type"] = "boolean"
		parameter["nargs"] = 0
		defaultValue, _ = strconv.ParseBool(flag.DefValue)
	case "int":
		parameter["type"] = "integer"
		defaultValue, _ = strconv.Atoi(flag.DefValue)
	case "stringSlice", "stringArray":
		parameter["type"] = "array"
		parameter["items"] = object{"type": "string"}
		defaultValue = []string{}
	}
	if flag.Name == "space" {
		defaultValue = nil
	}
	if !required {
		parameter["default"] = defaultValue
	}
	return parameter
}

// Parse integers in base ten so a leading zero keeps its meaning.
type decimalInt struct{ value *int }

func (d decimalInt) String() string { return strconv.Itoa(*d.value) }
func (d decimalInt) Type() string   { return "int" }

func (d decimalInt) Set(raw string) error {
	value, err := strconv.Atoi(raw)
	if err == nil {
		*d.value = value
	}
	return err
}
