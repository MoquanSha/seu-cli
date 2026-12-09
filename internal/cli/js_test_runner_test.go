package cli

// This worker is deliberately test-only. Each request gets a fresh VM context,
// while the Node executable itself stays alive across the Go test process.
import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"sync"
	"testing"
)

type jsRequest struct {
	Source string            `json:"source"`
	Env    map[string]string `json:"env,omitempty"`
}

type jsResponse struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	Combined string `json:"combined"`
	ExitCode int    `json:"exitCode"`
}

const jsWorker = `
const readline = require("node:readline");
const vm = require("node:vm");
const path = require("node:path");
const fs = require("node:fs");
const { format } = require("node:util");
const lines = readline.createInterface({ input: process.stdin });

async function evaluate({ source, env = {} }) {
  const result = { stdout: "", stderr: "", combined: "", exitCode: 0 };
  function write(stream, args) {
    const line = format(...args) + "\n";
    result[stream] += line;
    result.combined += line;
  }
  // Drive synthetic browser polling by advancing to the next due timer.
  // Dispatch one callback per event-loop turn so promise continuations run first.
  const timers = new Map();
  let now = Date.now(), nextID = 0, pendingTick;
  function tick() {
    pendingTick = undefined;
    if (!timers.size) return;
    let first;
    for (const entry of timers.values()) {
      if (!first || entry.due < first.due) first = entry;
    }
    timers.delete(first.id);
    now = first.due;
    first.callback(...first.args);
    if (timers.size && !pendingTick) pendingTick = setImmediate(tick);
  }
  function delay(callback, ms, ...args) {
    const id = ++nextID;
    timers.set(id, {id, due: now + Math.max(1, Number(ms) || 0), callback, args});
    if (!pendingTick) pendingTick = setImmediate(tick);
    return id;
  }
  class FixtureDate extends Date {
    constructor(...args) { super(...(args.length ? args : [now])); }
    static now() { return now; }
  }
  const context = vm.createContext({
    console: { log: (...args) => write("stdout", args), warn: (...args) => write("stderr", args), error: (...args) => write("stderr", args) },
    process: { env, platform: process.platform },
    URL, URLSearchParams, Buffer, TextEncoder, TextDecoder, atob, btoa, structuredClone,
    Date: FixtureDate, setTimeout: delay, clearTimeout: id => timers.delete(id), queueMicrotask,
  });
  // Only the login fixture imports a module. Its subprocess can only be the
  // fake security executable installed in this request's temporary directory.
  async function importFixtureModule(name) {
    if (name !== "node:child_process") throw new Error("Unsupported fixture module " + name);
    const fakeExec = (command, args) => {
      const expected = env.PATH && path.join(env.PATH, "security" + (process.platform === "win32" ? ".exe" : ""));
      const installed = expected && fs.existsSync(expected);
      const norm = p => process.platform === "win32" ? path.resolve(p).toLowerCase() : path.resolve(p);
      const isMatch = command === "security" || norm(command) === norm(expected) || (process.platform === "win32" && norm(command + ".exe") === norm(expected));
      if (!installed || !isMatch) {
        throw Object.assign(new Error("Missing test executable"), {code: "ENOENT"});
      }
      fs.appendFileSync(env.SEU_CLI_TEST_SECURITY_MARKER, args.join(" ") + "\n");
      if (env.SEU_CLI_TEST_ENTRY_FAIL) throw new Error("Missing fixture entry");
      if (args.includes("-w")) {
        if (env.SEU_CLI_TEST_PASSWORD_FAIL) throw new Error("Unreadable fixture password");
        return env.SEU_CLI_TEST_PASSWORD + "\n";
      }
      return '"acct"<blob>="' + env.SEU_CLI_TEST_ACCOUNT + '"\n';
    };
    const mod = new vm.SyntheticModule(["execFileSync"], function () {
      this.setExport("execFileSync", fakeExec);
    }, { context });
    await mod.link(() => {});
    await mod.evaluate();
    return mod;
  }
  try {
    const mod = new vm.SourceTextModule(source, { context, importModuleDynamically: importFixtureModule });
    await mod.link(name => { throw new Error("Unsupported static fixture import " + name); });
    await mod.evaluate();
  } catch (error) {
    result.exitCode = 1;
    write("stderr", [String(error.stack || error)]);
  } finally {
    timers.clear();
    clearImmediate(pendingTick);
  }
  return result;
}

(async () => {
  for await (const line of lines) {
    const result = await evaluate(JSON.parse(line));
    process.stdout.write(JSON.stringify(result) + "\n");
  }
})();
`

type jsWorkerProcess struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines *bufio.Reader
}

// Nil slots start workers lazily. A slot is leased for exactly one request.
var jsWorkers chan *jsWorkerProcess
var jsWorkersOnce sync.Once
var jsSlots chan struct{}

func startJSWorker() (*jsWorkerProcess, error) {
	node := os.Getenv("SEU_CLI_TEST_NODE")
	if node == "" {
		var err error
		node, err = exec.LookPath("node")
		if err != nil {
			return nil, err
		}
	}
	cmd := exec.Command(node, "--experimental-vm-modules", "-e", jsWorker)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	return &jsWorkerProcess{cmd: cmd, stdin: in, lines: bufio.NewReader(out)}, nil
}

func initJSWorkers() {
	jsWorkers = make(chan *jsWorkerProcess, 8)
	jsSlots = make(chan struct{}, cap(jsWorkers))
}

func runNodeScript(t *testing.T, source string, env map[string]string) []byte {
	t.Helper()
	jsWorkersOnce.Do(initJSWorkers)
	jsSlots <- struct{}{}
	defer func() { <-jsSlots }()
	var worker *jsWorkerProcess
	select {
	case worker = <-jsWorkers:
	default:
		var err error
		worker, err = startJSWorker()
		if err != nil {
			t.Fatalf("start Node fixture worker: %v", err)
		}
	}
	defer func() { jsWorkers <- worker }()
	request, err := json.Marshal(jsRequest{Source: source, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.stdin.Write(append(request, '\n')); err != nil {
		t.Fatalf("write JS worker request: %v", err)
	}
	line, err := worker.lines.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read JS worker response: %v", err)
	}
	var response jsResponse
	if err = json.Unmarshal(bytes.TrimSpace(line), &response); err != nil {
		t.Fatalf("decode JS worker response: %v", err)
	}
	if response.ExitCode != 0 {
		t.Fatalf("browser script exited %d\n%s", response.ExitCode, response.Combined)
	}
	return []byte(response.Combined)
}

func closeJSWorkers() {
	if jsWorkers == nil {
		return
	}
	close(jsWorkers)
	for w := range jsWorkers {
		if w == nil {
			continue
		}
		_ = w.stdin.Close()
		_ = w.cmd.Wait()
	}
}
