package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// 报修脚本的空间分支合成台：listTaskSpaces / taskSpace / takeOverTaskSpace /
// claimTaskSpace 全是假实现，只记下被调用了什么，不开任何浏览器空间。
// 合成出来的任务空间一个标签页都没有，脚本挑完空间只会走到 portal_tab_ambiguous 就收手，
// 所以这个台子完全不碰浏览器，也不碰页面。
const repairSpaceFixture = `
const input = { space: @@SPACE@@, resume: @@RESUME@@, url: "https://jsjb.seu.edu.cn/h5/", draft: null };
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
function makeTask(id) {
  return {
    spaceId: id,
    async tabs() { return []; },
    async pages() { return []; },
    page() { throw new Error("no page in the synthetic space"); },
    async adopt() { throw new Error("no page in the synthetic space"); },
    async handOff() { calls.push("handOff"); },
  };
}
async function listTaskSpaces() { calls.push("list"); return planSpaces; }
async function taskSpace(arg) { calls.push("taskSpace:" + JSON.stringify(arg)); return makeTask("T" + arg); }
async function takeOverTaskSpace(id) { calls.push("takeOver:" + id); return makeTask(id); }
async function claimTaskSpace(id) { calls.push("claim:" + id); return makeTask(id); }
`

// 探针：除了脚本真实跑出来的结果，再按「重构前 repair.js 自己那份状态机」算一遍期望值，
// 两者必须逐字一致。期望值只是测试里的参照物，不是脚本的一部分。
const repairSpaceProbe = `
const legacyName = "东南大学报修";
function legacySpaceBranch(spaces, wanted, resume) {
  const entry = wanted ? spaces.find(space => space.id === wanted) : spaces.find(space => space.name === legacyName);
  const stop = (state, space) => ({ emitted: { state, space }, calls: ["list"], progressed: null });
  const go = (call, id, newSpace) => ({
    emitted: { state: "portal_tab_ambiguous", space: id },
    calls: ["list", call],
    progressed: { space: id, new_space: newSpace },
  });
  if (wanted && !entry) return stop("space_missing", wanted);
  if (entry && entry.name !== legacyName) return stop("wrong_space", entry.id);
  if (entry?.ownership === "agentDelegatedToUser" && !resume) return stop("login_pending", entry.id);
  if (!entry) return go("taskSpace:" + JSON.stringify(legacyName), "T" + legacyName, true);
  if (entry.ownership === "agentDelegatedToUser") return go("takeOver:" + entry.id, entry.id, false);
  if (entry.ownership === "user") {
    return resume ? go("claim:" + entry.id, entry.id, false) : stop("resume_required", entry.id);
  }
  return go("taskSpace:" + entry.id, "T" + entry.id, false);
}
const legacy = legacySpaceBranch(planSpaces, input.space, input.resume);
console.log = realLog;
console.log(JSON.stringify({ emitted, progressed, calls, legacy }));
`

const (
	repairSpaceName  = "东南大学报修"
	repairOtherSpace = "别的空间"
)

// repairSpaceLegacy 是探针按重构前那份内联状态机算出来的期望值。
type repairSpaceLegacy struct {
	Emitted  object   `json:"emitted"`
	Calls    []string `json:"calls"`
	Progress object   `json:"progressed"`
}

type repairSpaceReply struct {
	Emitted  []object
	Progress []object
	Calls    []string
	Legacy   repairSpaceLegacy
}

// repairSpaceScript 把合成台、campus.js、repair.js 和探针拼起来交给 node 真实执行。
func repairSpaceScript(t *testing.T, space string, resume string, spaces string) repairSpaceReply {
	t.Helper()
	replacer := strings.NewReplacer("@@SPACE@@", space, "@@RESUME@@", resume, "@@SPACES@@", spaces)
	output := runNodeScript(t, replacer.Replace(repairSpaceFixture)+campusBrowser+openRepair+repairSpaceProbe, nil)
	var last struct {
		Emitted   []object          `json:"emitted"`
		Progress  []object          `json:"progressed"`
		Calls     []string          `json:"calls"`
		LegacyRaw repairSpaceLegacy `json:"legacy"`
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return repairSpaceReply{
		Emitted: last.Emitted, Progress: last.Progress, Calls: last.Calls,
		Legacy: last.LegacyRaw,
	}
}

func canonicalJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode %v: %v", value, err)
	}
	return string(encoded)
}

// 报修脚本的空间分支：每一种命中/未命中、名字不匹配、所有权 × resume 组合，
// emit 的状态、空间编号、进度行和具体调用都必须钉死。
func TestRepairSpaceBranch(t *testing.T) {
	var (
		agentSpace   = spaceEntry(8, repairSpaceName, "agent")
		userSpace    = spaceEntry(8, repairSpaceName, "user")
		handedOff    = spaceEntry(8, repairSpaceName, "agentDelegatedToUser")
		unknownOwner = spaceEntry(8, repairSpaceName, "someoneElse")
		noOwner      = spaceEntry(8, repairSpaceName, "")
		otherName    = spaceEntry(8, repairOtherSpace, "agent")
		otherUser    = spaceEntry(8, repairOtherSpace, "user")
		otherHanded  = spaceEntry(8, repairOtherSpace, "agentDelegatedToUser")
	)
	created := "T" + repairSpaceName

	for _, test := range []struct {
		name     string
		spaces   string
		space    string
		resume   string
		state    string
		spaceOut any
		calls    []string
		progress object
	}{
		// 没有可用的空间：按名字新建，并报出 new_space 供超时收尾。
		{
			name: "creates a space when there is none", spaces: `[]`, space: `null`, resume: `false`,
			state: "portal_tab_ambiguous", spaceOut: created,
			calls:    []string{"list", `taskSpace:"` + repairSpaceName + `"`},
			progress: object{"space": created, "new_space": true},
		},
		{
			name: "creates a space when only another command's space exists", spaces: "[" + otherName + "]",
			space: `null`, resume: `false`,
			state: "portal_tab_ambiguous", spaceOut: created,
			calls:    []string{"list", `taskSpace:"` + repairSpaceName + `"`},
			progress: object{"space": created, "new_space": true},
		},
		// 命中：agent 自己的空间一律复用，不新建。
		{
			name:   "reuses the first space of the same name",
			spaces: "[" + agentSpace + ", " + spaceEntry(9, repairSpaceName, "agent") + "]",
			space:  `null`, resume: `false`,
			state: "portal_tab_ambiguous", spaceOut: "T8",
			calls:    []string{"list", "taskSpace:8"},
			progress: object{"space": "T8", "new_space": false},
		},
		{
			name: "reuses an agent owned space by id", spaces: "[" + agentSpace + "]",
			space: `8`, resume: `false`,
			state: "portal_tab_ambiguous", spaceOut: "T8",
			calls:    []string{"list", "taskSpace:8"},
			progress: object{"space": "T8", "new_space": false},
		},
		{
			name: "reuses an agent owned space by id with resume", spaces: "[" + agentSpace + "]",
			space: `8`, resume: `true`,
			state: "portal_tab_ambiguous", spaceOut: "T8",
			calls:    []string{"list", "taskSpace:8"},
			progress: object{"space": "T8", "new_space": false},
		},
		{
			name: "reuses a space whose owner is unknown", spaces: "[" + unknownOwner + "]",
			space: `null`, resume: `false`,
			state: "portal_tab_ambiguous", spaceOut: "T8",
			calls:    []string{"list", "taskSpace:8"},
			progress: object{"space": "T8", "new_space": false},
		},
		{
			name: "reuses a space without an ownership field", spaces: "[" + noOwner + "]",
			space: `null`, resume: `false`,
			state: "portal_tab_ambiguous", spaceOut: "T8",
			calls:    []string{"list", "taskSpace:8"},
			progress: object{"space": "T8", "new_space": false},
		},
		// 用户自己的空间：没有 --resume 先要用户确认，有 --resume 才认领。
		{
			name: "asks the user to resume a user owned space", spaces: "[" + userSpace + "]",
			space: `8`, resume: `false`,
			state: "resume_required", spaceOut: float64(8), calls: []string{"list"},
		},
		{
			name: "asks the user to resume a user owned space found by name", spaces: "[" + userSpace + "]",
			space: `null`, resume: `false`,
			state: "resume_required", spaceOut: float64(8), calls: []string{"list"},
		},
		{
			name: "claims a user owned space with resume", spaces: "[" + userSpace + "]",
			space: `8`, resume: `true`,
			state: "portal_tab_ambiguous", spaceOut: float64(8),
			calls:    []string{"list", "claim:8"},
			progress: object{"space": float64(8), "new_space": false},
		},
		// 已交回给用户的空间：没有 --resume 先等用户登录，有 --resume 才接管。
		{
			name: "waits for the user to log in", spaces: "[" + handedOff + "]",
			space: `8`, resume: `false`,
			state: "login_pending", spaceOut: float64(8), calls: []string{"list"},
		},
		{
			name: "waits for the user to log in for a space found by name", spaces: "[" + handedOff + "]",
			space: `null`, resume: `false`,
			state: "login_pending", spaceOut: float64(8), calls: []string{"list"},
		},
		{
			name: "takes over a handed off space with resume", spaces: "[" + handedOff + "]",
			space: `8`, resume: `true`,
			state: "portal_tab_ambiguous", spaceOut: float64(8),
			calls:    []string{"list", "takeOver:8"},
			progress: object{"space": float64(8), "new_space": false},
		},
		{
			name: "takes over a handed off space found by name with resume", spaces: "[" + handedOff + "]",
			space: `null`, resume: `true`,
			state: "portal_tab_ambiguous", spaceOut: float64(8),
			calls:    []string{"list", "takeOver:8"},
			progress: object{"space": float64(8), "new_space": false},
		},
		// 指定了编号却找不到：一律报 space_missing 并带上那个编号，绝不回落到名字。
		{
			name: "reports a missing space", spaces: `[]`, space: `9`, resume: `false`,
			state: "space_missing", spaceOut: float64(9), calls: []string{"list"},
		},
		{
			name: "reports a missing space even with resume", spaces: `[]`, space: `9`, resume: `true`,
			state: "space_missing", spaceOut: float64(9), calls: []string{"list"},
		},
		{
			name: "never falls back to the name when the id is unknown", spaces: "[" + agentSpace + "]",
			space: `9`, resume: `false`,
			state: "space_missing", spaceOut: float64(9), calls: []string{"list"},
		},
		{
			name: "never claims a user owned space of an unknown id", spaces: "[" + userSpace + "]",
			space: `9`, resume: `true`,
			state: "space_missing", spaceOut: float64(9), calls: []string{"list"},
		},
		// 编号命中但那个空间不是报修的：报修自己的口径是 wrong_space，带上那个空间的编号。
		{
			name: "reports another command's space", spaces: "[" + otherName + "]",
			space: `8`, resume: `false`,
			state: "wrong_space", spaceOut: float64(8), calls: []string{"list"},
		},
		{
			name: "reports another command's space even with resume", spaces: "[" + otherName + "]",
			space: `8`, resume: `true`,
			state: "wrong_space", spaceOut: float64(8), calls: []string{"list"},
		},
		{
			name: "reports another command's user owned space", spaces: "[" + otherUser + "]",
			space: `8`, resume: `true`,
			state: "wrong_space", spaceOut: float64(8), calls: []string{"list"},
		},
		{
			name: "reports another command's handed off space", spaces: "[" + otherHanded + "]",
			space: `8`, resume: `false`,
			state: "wrong_space", spaceOut: float64(8), calls: []string{"list"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := repairSpaceScript(t, test.space, test.resume, test.spaces)
			if len(reply.Emitted) != 1 {
				t.Fatalf("want exactly one result, got %v", reply.Emitted)
			}
			if reply.Emitted[0]["state"] != test.state || reply.Emitted[0]["space"] != test.spaceOut {
				t.Fatalf("emitted = %v, want %s/%v", reply.Emitted[0], test.state, test.spaceOut)
			}
			if strings.Join(reply.Calls, "|") != strings.Join(test.calls, "|") {
				t.Fatalf("calls = %v, want %v", reply.Calls, test.calls)
			}
			if test.progress == nil {
				if len(reply.Progress) != 0 {
					t.Fatalf("want no progress line, got %v", reply.Progress)
				}
			} else if len(reply.Progress) != 1 ||
				canonicalJSON(t, reply.Progress[0]) != canonicalJSON(t, test.progress) {
				t.Fatalf("progress = %v, want %v", reply.Progress, test.progress)
			}
		})
	}
}

// 共享状态机接管之后，报修脚本的空间分支必须和重构前那份内联状态机逐字一致：
// 所有权 × resume × 命中方式的全部组合都跑一遍，emit、进度行和调用都要对得上。
func TestRepairSpaceBranchMatchesTheLegacyInlineMachine(t *testing.T) {
	ownerships := []struct {
		name  string
		value string
	}{
		{"no ownership field", ""},
		{"agent owned", "agent"},
		{"user owned", "user"},
		{"handed off", "agentDelegatedToUser"},
		{"unknown owner", "someoneElse"},
	}
	modes := []struct {
		name   string
		spaces func(ownership string) string
		space  string
	}{
		{"found by name", func(ownership string) string {
			return "[" + spaceEntry(8, repairSpaceName, ownership) + "]"
		}, `null`},
		{"found by id", func(ownership string) string {
			return "[" + spaceEntry(8, repairSpaceName, ownership) + "]"
		}, `8`},
		{"unknown id", func(ownership string) string {
			return "[" + spaceEntry(8, repairSpaceName, ownership) + "]"
		}, `9`},
		{"another command's id", func(ownership string) string {
			return "[" + spaceEntry(8, repairOtherSpace, ownership) + "]"
		}, `8`},
		{"no space at all", func(string) string { return `[]` }, `null`},
		{"no space at all, by id", func(string) string { return `[]` }, `8`},
	}

	for _, ownership := range ownerships {
		for _, mode := range modes {
			for _, resume := range []string{"false", "true"} {
				t.Run(fmt.Sprintf("%s/%s/resume=%s", ownership.name, mode.name, resume), func(t *testing.T) {
					reply := repairSpaceScript(t, mode.space, resume, mode.spaces(ownership.value))
					if strings.Join(reply.Calls, "|") != strings.Join(reply.Legacy.Calls, "|") {
						t.Fatalf("calls = %v, want %v", reply.Calls, reply.Legacy.Calls)
					}
					if len(reply.Emitted) != 1 ||
						canonicalJSON(t, reply.Emitted[0]) != canonicalJSON(t, reply.Legacy.Emitted) {
						t.Fatalf("emitted = %v, want %v", reply.Emitted, reply.Legacy.Emitted)
					}
					if reply.Legacy.Progress == nil {
						if len(reply.Progress) != 0 {
							t.Fatalf("want no progress line, got %v", reply.Progress)
						}
					} else if len(reply.Progress) != 1 ||
						canonicalJSON(t, reply.Progress[0]) != canonicalJSON(t, reply.Legacy.Progress) {
						t.Fatalf("progress = %v, want %v", reply.Progress, reply.Legacy.Progress)
					}
				})
			}
		}
	}
}
