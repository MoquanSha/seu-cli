package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func addMCP(root *cobra.Command, commands *registry) {
	commands.add(root, &cobra.Command{Use: "mcp", Short: "MCP 工具服务（标准输入输出）"}, "none", "serve_mcp", func(cmd *cobra.Command, _ []string) (result, error) {
		return result{silent: true}, serveMCP(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), *commands)
	})
}

func serveMCP(ctx context.Context, input io.Reader, output io.Writer, commands registry) error {
	toolIndex := make(map[string]commandSpec, len(commands))
	for _, spec := range commands {
		path := strings.Fields(spec.command.CommandPath())[1:]
		if len(path) > 0 && !(len(path) == 1 && path[0] == "mcp") {
			toolIndex["seu_"+strings.ReplaceAll(strings.Join(path, "_"), "-", "_")] = spec
		}
	}
	toolsJSON, err := json.Marshal(object{"tools": mcpTools(commands)})
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	writer := bufio.NewWriter(output)
	defer writer.Flush()
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var request rpcRequest
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			if err := writeRPC(writer, json.RawMessage("null"), nil, []any{-32700, "Parse error"}); err != nil {
				return err
			}
			continue
		}
		if request.JSONRPC != "2.0" || request.Method == "" {
			if len(request.ID) == 0 {
				continue
			}
			if err := writeRPC(writer, request.ID, nil, []any{-32600, "Invalid Request"}); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(request.Method, "notifications/") && len(request.ID) == 0 {
			continue
		}
		if len(request.ID) == 0 {
			continue
		}
		var value any
		var rpcErr []any
		switch request.Method {
		case "initialize":
			var params struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if len(request.Params) > 0 {
				_ = json.Unmarshal(request.Params, &params)
			}
			version := "2025-03-26"
			if params.ProtocolVersion == "2024-11-05" || params.ProtocolVersion == "2025-03-26" {
				version = params.ProtocolVersion
			}
			value = object{"protocolVersion": version, "capabilities": object{"tools": object{}}, "serverInfo": object{"name": "seu-cli", "version": Version}, "instructions": "通过工具访问 seu-cli 命令。"}
		case "ping":
			value = object{}
		case "tools/list":
			value = json.RawMessage(toolsJSON)
		case "tools/call":
			value, rpcErr = callMCPTool(ctx, request.Params, toolIndex)
		default:
			rpcErr = []any{-32601, "Method not found"}
		}
		if err := writeRPC(writer, request.ID, value, rpcErr); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func writeRPC(w *bufio.Writer, id json.RawMessage, result any, rpcErr []any) error {
	reply := object{"jsonrpc": "2.0", "id": id}
	if len(rpcErr) > 0 {
		reply["error"] = object{"code": rpcErr[0], "message": rpcErr[1]}
	} else {
		reply["result"] = result
	}
	line, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	if _, err = w.Write(append(line, '\n')); err != nil {
		return err
	}
	return w.Flush()
}

func mcpTools(commands registry) []object {
	tools := []object{}
	for _, spec := range commands {
		path := strings.Fields(spec.command.CommandPath())[1:]
		if len(path) == 1 && path[0] == "mcp" {
			continue
		}
		name := "seu_" + strings.ReplaceAll(strings.Join(path, "_"), "-", "_")
		props, required := object{}, []string{}
		spec.command.Flags().VisitAll(func(f *pflag.Flag) {
			if f.Hidden || f.Name == "help" {
				return
			}
			p := flagSchema(f)
			props[f.Name] = mcpProperty(p)
			if p["required"] == true {
				required = append(required, f.Name)
			}
		})
		for _, p := range spec.positionals {
			key, _ := p["name"].(string)
			if key == "" {
				continue
			}
			props[key] = mcpProperty(p)
			if p["required"] == true {
				required = append(required, key)
			}
		}
		schema := object{"type": "object", "properties": props}
		if len(required) > 0 {
			schema["required"] = required
		}
		tools = append(tools, object{"name": name, "description": spec.command.Short, "inputSchema": schema, "annotations": object{"readOnlyHint": spec.effect == "read", "destructiveHint": mcpDestructive(spec.effect), "openWorldHint": spec.authentication != "none"}})
	}
	return tools
}

func mcpDestructive(effect string) bool {
	switch effect {
	case "book_resource", "cancel_booking", "end_browser_session":
		return true
	default:
		return false
	}
}

func mcpProperty(p object) object {
	typ, _ := p["type"].(string)
	if nargs, _ := p["nargs"].(string); nargs == "*" || nargs == "+" {
		typ = "array"
	}
	if typ == "" {
		typ = "string"
	}
	out := object{"type": typ}
	for _, key := range []string{"description", "default"} {
		if v, ok := p[key]; ok {
			out[key] = v
		}
	}
	if typ == "array" {
		out["items"] = object{"type": "string"}
	}
	return out
}

func callMCPTool(ctx context.Context, raw json.RawMessage, commands map[string]commandSpec) (any, []any) {
	var p struct {
		Name      string                     `json:"name"`
		Arguments map[string]json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Name == "" {
		return nil, []any{-32602, "Invalid params"}
	}
	if spec, ok := commands[p.Name]; ok {
		path := strings.Fields(spec.command.CommandPath())[1:]
		argv := append([]string{}, path...)
		for _, positional := range spec.positionals {
			key, _ := positional["name"].(string)
			value, ok := p.Arguments[key]
			if !ok {
				continue
			}
			items, _ := positional["nargs"].(string)
			array := items == "*" || items == "+"
			if array {
				var values []string
				if json.Unmarshal(value, &values) != nil {
					return nil, []any{-32602, "Invalid params"}
				}
				argv = append(argv, values...)
				continue
			}
			var v string
			if json.Unmarshal(value, &v) != nil {
				return nil, []any{-32602, "Invalid params"}
			}
			argv = append(argv, v)
		}
		var argumentErr bool
		spec.command.Flags().VisitAll(func(f *pflag.Flag) {
			if argumentErr || f.Hidden || f.Name == "help" {
				return
			}
			value, ok := p.Arguments[f.Name]
			if !ok {
				return
			}
			switch f.Value.Type() {
			case "bool":
				var v bool
				if json.Unmarshal(value, &v) != nil {
					argumentErr = true
				} else if v {
					argv = append(argv, "--"+f.Name)
				}
			case "int":
				var n json.Number
				d := json.NewDecoder(strings.NewReader(string(value)))
				d.UseNumber()
				var v any
				if d.Decode(&v) != nil {
					argumentErr = true
					return
				}
				n, _ = v.(json.Number)
				i, e := strconv.ParseInt(string(n), 10, 64)
				if e != nil || strconv.IntSize == 32 && (i < math.MinInt32 || i > math.MaxInt32) {
					argumentErr = true
					return
				}
				argv = append(argv, "--"+f.Name, strconv.FormatInt(i, 10))
			case "stringSlice", "stringArray":
				var values []string
				if json.Unmarshal(value, &values) != nil {
					argumentErr = true
					return
				}
				for _, v := range values {
					argv = append(argv, "--"+f.Name, v)
				}
			default:
				var v string
				if json.Unmarshal(value, &v) != nil {
					argumentErr = true
					return
				}
				argv = append(argv, "--"+f.Name, v)
			}
		})
		if argumentErr {
			return nil, []any{-32602, "Invalid params"}
		}
		var stdout, stderr strings.Builder
		code := Run(ctx, argv, &stdout, &stderr)
		text := stdout.String()
		if stderr.Len() > 0 {
			if text != "" {
				text += "\n"
			}
			text += stderr.String()
		}
		if text == "" {
			text = fmt.Sprintf("command exited with status %d", code)
		}
		var compact bytes.Buffer
		if json.Compact(&compact, []byte(text)) == nil {
			text = compact.String()
		}
		return object{"content": []object{{"type": "text", "text": text}}, "isError": code != 0}, nil
	}
	return nil, []any{-32602, "Unknown tool"}
}
