package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// 任务空间状态机的合成台：listTaskSpaces / taskSpace / takeOverTaskSpace /
// claimTaskSpace 全是假实现，只记下被调用了什么，不开任何浏览器空间。
const spaceFixture = `
const input = { space: @@SPACE@@, resume: @@RESUME@@ };
const emitted = [];
const progressed = [];
const calls = [];
const realLog = console.log;
console.log = (...args) => {
  const line = args.join(" ");
  if (line.startsWith("SEU_CLI_RESULT ")) emitted.push(JSON.parse(line.slice("SEU_CLI_RESULT ".length)));
  else if (line.startsWith("SEU_CLI_PROGRESS ")) progressed.push(JSON.parse(line.slice("SEU_CLI_PROGRESS ".length)));
  else realLog(...args);
};
const planSpaces = @@SPACES@@;
function makeTask(id) { return { spaceId: id }; }
async function listTaskSpaces() { calls.push("list"); return planSpaces; }
async function taskSpace(arg) { calls.push("taskSpace:" + JSON.stringify(arg)); return makeTask("T" + arg); }
async function takeOverTaskSpace(id) { calls.push("takeOver:" + id); return makeTask(id); }
async function claimTaskSpace(id) { calls.push("claim:" + id); return makeTask(id); }
`

const (
	spaceName      = "东南大学余额查询"
	otherSpaceName = "东南大学校园卡流水"
	missingState   = "balance_space_missing"
)

type spaceReply struct {
	Probe     object
	Emitted   []object
	Progress  []object
	Calls     []string
	NewSpace  bool
	SpaceID   any
	LookupNil bool
}

func jsString(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

// spaceEntry 是一条合成空间记录；ownership 为空时不写这个字段。
func spaceEntry(id int, name string, ownership string) string {
	if ownership == "" {
		return fmt.Sprintf(`{ id: %d, name: %s }`, id, jsString(name))
	}
	return fmt.Sprintf(`{ id: %d, name: %s, ownership: %s }`, id, jsString(name), jsString(ownership))
}

// spaceScript 把合成台、campus.js 和探针拼起来交给 node 真实执行。
func spaceScript(t *testing.T, space string, resume string, spaces string, scenario string) spaceReply {
	t.Helper()
	replacer := strings.NewReplacer("@@SPACE@@", space, "@@RESUME@@", resume, "@@SPACES@@", spaces)
	output := runNodeScript(t, replacer.Replace(spaceFixture)+campusBrowser+"\n"+scenario, nil)
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	var last struct {
		Probe     object   `json:"probe"`
		Emitted   []object `json:"emitted"`
		Progress  []object `json:"progress"`
		Calls     []string `json:"calls"`
		NewSpace  bool     `json:"new_space"`
		SpaceID   any      `json:"space_id"`
		LookupNil bool     `json:"lookup_nil"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return spaceReply{
		Probe: last.Probe, Emitted: last.Emitted, Progress: last.Progress, Calls: last.Calls,
		NewSpace: last.NewSpace, SpaceID: last.SpaceID, LookupNil: last.LookupNil,
	}
}

func decideProbe(entry string, space string, resume string) string {
	return `
const decision = decideSpace(` + entry + `, {
  name: ` + jsString(spaceName) + `, space: ` + space + `, resume: ` + resume + `,
  missingState: ` + jsString(missingState) + `,
});
realLog(JSON.stringify({ probe: decision }));
`
}

// 状态机本身是纯函数：全部组合都要落到确定的 action / state / space 上。
func TestDecideSpace(t *testing.T) {
	var (
		agentSpace   = spaceEntry(8, spaceName, "agent")
		userSpace    = spaceEntry(8, spaceName, "user")
		handedOff    = spaceEntry(8, spaceName, "agentDelegatedToUser")
		unknownOwner = spaceEntry(8, spaceName, "someoneElse")
		noOwner      = spaceEntry(8, spaceName, "")
		otherName    = spaceEntry(8, otherSpaceName, "agent")
	)

	for _, test := range []struct {
		name     string
		entry    string
		space    string
		resume   string
		action   string
		state    any
		spaceOut any
		newSpace bool
	}{
		// 没有 --space：按名字匹配到的空间决定动作。
		{"no space, no entry", `null`, `null`, `false`, "create", nil, nil, true},
		{"no space, agent owned", agentSpace, `null`, `false`, "reuse", nil, float64(8), false},
		{"no space, agent owned with resume", agentSpace, `null`, `true`, "reuse", nil, float64(8), false},
		{"no space, user owned", userSpace, `null`, `false`, "blocked", "resume_required", float64(8), false},
		{"no space, user owned with resume", userSpace, `null`, `true`, "claim", nil, float64(8), false},
		{"no space, handed off", handedOff, `null`, `false`, "blocked", "login_pending", float64(8), false},
		{"no space, handed off with resume", handedOff, `null`, `true`, "takeover", nil, float64(8), false},
		// 所有权字段缺失或不是已知取值时按 agent 自己的空间复用，不误报。
		{"no space, ownership missing", noOwner, `null`, `false`, "reuse", nil, float64(8), false},
		{"no space, ownership unknown", unknownOwner, `null`, `false`, "reuse", nil, float64(8), false},

		// --space 命中且名字对得上：所有权决定动作，resume 只对 user / 交回的空间起作用。
		{"space hit, agent owned", agentSpace, `8`, `false`, "reuse", nil, float64(8), false},
		{"space hit, agent owned with resume", agentSpace, `8`, `true`, "reuse", nil, float64(8), false},
		{"space hit, user owned", userSpace, `8`, `false`, "blocked", "resume_required", float64(8), false},
		{"space hit, user owned with resume", userSpace, `8`, `true`, "claim", nil, float64(8), false},
		{"space hit, handed off", handedOff, `8`, `false`, "blocked", "login_pending", float64(8), false},
		{"space hit, handed off with resume", handedOff, `8`, `true`, "takeover", nil, float64(8), false},
		{"space hit, ownership unknown", unknownOwner, `8`, `false`, "reuse", nil, float64(8), false},

		// --space 找不到，或编号对应的空间不是这个命令的：一律报 missing，不新建、不接管。
		{"space missing", `null`, `9`, `false`, "missing", missingState, float64(9), false},
		{"space missing with resume", `null`, `9`, `true`, "missing", missingState, float64(9), false},
		{"space hit but another command's space", otherName, `8`, `false`, "missing", missingState, float64(8), false},
		{"space hit but another command's space with resume", otherName, `8`, `true`, "missing", missingState, float64(8), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := spaceScript(t, test.space, test.resume, `[]`, decideProbe(test.entry, test.space, test.resume))
			decision := reply.Probe
			if decision["action"] != test.action {
				t.Fatalf("action = %v, want %v: %v", decision["action"], test.action, decision)
			}
			if decision["state"] != test.state {
				t.Fatalf("state = %v, want %v: %v", decision["state"], test.state, decision)
			}
			if decision["space"] != test.spaceOut {
				t.Fatalf("space = %v, want %v: %v", decision["space"], test.spaceOut, decision)
			}
			if decision["newSpace"] != test.newSpace {
				t.Fatalf("new_space = %v, want %v: %v", decision["new_space"], test.newSpace, decision)
			}
		})
	}
}

// 挑空间：指定编号只认编号，否则按名字取第一个；都没有就是 null。
func TestFindSpace(t *testing.T) {
	probe := `
const spaces = [
  ` + spaceEntry(1, spaceName, "user") + `,
  ` + spaceEntry(2, spaceName, "agent") + `,
  ` + spaceEntry(3, otherSpaceName, "agent") + `,
];
const picked = wanted => findSpace(spaces, ` + jsString(spaceName) + `, wanted);
realLog(JSON.stringify({ probe: {
  byName: picked(null)?.id ?? null,
  byId: picked(3)?.id ?? null,
  byIdName: picked(3)?.name ?? null,
  byMissingId: picked(9)?.id ?? null,
  emptyList: findSpace([], ` + jsString(spaceName) + `, null),
} }));
`
	reply := spaceScript(t, "null", "false", `[]`, probe)
	if reply.Probe["byName"] != float64(1) {
		t.Fatalf("by name must take the first match: %v", reply.Probe)
	}
	if reply.Probe["byId"] != float64(3) || reply.Probe["byIdName"] != otherSpaceName {
		t.Fatalf("by id must not be filtered by name: %v", reply.Probe)
	}
	if reply.Probe["byMissingId"] != nil || reply.Probe["emptyList"] != nil {
		t.Fatalf("an unknown id must not fall back to the name: %v", reply.Probe)
	}
}

// lookupTask 只是把 decideSpace 的结论落到 emit / announce / 具体调用上。
func TestLookupTaskFollowsDecision(t *testing.T) {
	spaces := `[
  ` + spaceEntry(8, spaceName, "agent") + `,
  ` + spaceEntry(9, spaceName, "user") + `,
  ` + spaceEntry(10, spaceName, "agentDelegatedToUser") + `,
]`
	probe := `
const lookup = await lookupTask(` + jsString(spaceName) + `, ` + jsString(missingState) + `);
realLog(JSON.stringify({
  emitted, progress: progressed, calls,
  lookup_nil: lookup === null,
  new_space: lookup?.newSpace ?? null,
  space_id: lookup?.task?.spaceId ?? null,
}));
`
	for _, test := range []struct {
		name      string
		spaces    string
		space     string
		resume    string
		emitted   object
		calls     []string
		progress  object
		newSpace  bool
		spaceID   any
		lookupNil bool
	}{
		{
			name: "creates a space when there is none", spaces: `[]`, space: `null`, resume: `false`,
			calls:    []string{"list", `taskSpace:"` + spaceName + `"`},
			progress: object{"space": "T" + spaceName, "new_space": true},
			newSpace: true, spaceID: "T" + spaceName,
		},
		{
			name: "reuses the first space of the same name", space: `null`, resume: `false`,
			calls:    []string{"list", "taskSpace:8"},
			progress: object{"space": "T8", "new_space": false},
			newSpace: false, spaceID: "T8",
		},
		{
			name: "asks the user to resume a user owned space", space: `9`, resume: `false`,
			emitted:   object{"state": "resume_required", "space": float64(9)},
			calls:     []string{"list"},
			lookupNil: true,
		},
		{
			name: "claims a user owned space with resume", space: `9`, resume: `true`,
			calls:    []string{"list", "claim:9"},
			progress: object{"space": float64(9), "new_space": false},
			newSpace: false, spaceID: float64(9),
		},
		{
			name: "waits for the user to log in", space: `10`, resume: `false`,
			emitted:   object{"state": "login_pending", "space": float64(10)},
			calls:     []string{"list"},
			lookupNil: true,
		},
		{
			name: "takes over a handed off space with resume", space: `10`, resume: `true`,
			calls:    []string{"list", "takeOver:10"},
			progress: object{"space": float64(10), "new_space": false},
			newSpace: false, spaceID: float64(10),
		},
		{
			name: "reports a space of another command", space: `11`, resume: `false`,
			emitted:   object{"state": missingState, "space": float64(11)},
			calls:     []string{"list"},
			lookupNil: true,
		},
		{
			name: "reports a missing space even with resume", space: `11`, resume: `true`,
			emitted:   object{"state": missingState, "space": float64(11)},
			calls:     []string{"list"},
			lookupNil: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			wanted := test.spaces
			if wanted == "" {
				wanted = spaces
			}
			reply := spaceScript(t, test.space, test.resume, wanted, probe)
			if strings.Join(reply.Calls, "|") != strings.Join(test.calls, "|") {
				t.Fatalf("calls = %v, want %v", reply.Calls, test.calls)
			}
			if test.emitted == nil {
				if len(reply.Emitted) != 0 {
					t.Fatalf("want no result, got %v", reply.Emitted)
				}
			} else if len(reply.Emitted) != 1 || reply.Emitted[0]["state"] != test.emitted["state"] ||
				reply.Emitted[0]["space"] != test.emitted["space"] {
				t.Fatalf("emitted = %v, want %v", reply.Emitted, test.emitted)
			}
			if test.progress == nil {
				if len(reply.Progress) != 0 {
					t.Fatalf("want no progress line, got %v", reply.Progress)
				}
			} else if len(reply.Progress) != 1 || reply.Progress[0]["space"] != test.progress["space"] ||
				reply.Progress[0]["new_space"] != test.progress["new_space"] {
				t.Fatalf("progress = %v, want %v", reply.Progress, test.progress)
			}
			if reply.LookupNil != test.lookupNil {
				t.Fatalf("lookup nil = %v, want %v", reply.LookupNil, test.lookupNil)
			}
			if !test.lookupNil && (reply.NewSpace != test.newSpace || reply.SpaceID != test.spaceID) {
				t.Fatalf("lookup = %v/%v, want %v/%v", reply.NewSpace, reply.SpaceID, test.newSpace, test.spaceID)
			}
		})
	}
}
