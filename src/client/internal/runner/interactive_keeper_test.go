package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/terminal"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// fakeNativeProgram stands in for Claude Code's own program, as the preflight K1 observed it. It
// asks for the cursor position and waits for the answer, runs the hook command of its --settings
// for SessionStart with the session of --session-id or --resume, takes a prompt up to a carriage
// return, runs UserPromptSubmit, writes an answer, and runs Stop, or StopFailure for a prompt that
// holds FAIL. A prompt that holds WAIT runs until an interrupt, which runs no hook, as Claude Code
// runs no Stop hook after an interrupt. An escape without a following bracket interrupts. /exit
// runs SessionEnd and exits. It writes its arguments and the names of its environment into its
// harness folder.
//
// Each event runs its own hook command, and the program honours the hook's output as the pinned
// program's documentation describes it (item X2). A prompt that holds ASK calls the tool Bash: the
// PermissionRequest hook decides, an allowed call runs PostToolUse, and a Stop hook that blocks
// continues the turn. The program appends each hook's input to fake-hooks.jsonl and each hook's
// output to fake-outputs.jsonl in its harness folder.
//
// As the pinned program does, it ends a hook at the hook's time limit, which a number in the file
// fake-timeout of its harness folder caps, and kills its process group. A hook whose failure blocks
// (onFailure) and that fails, by its time limit or by an exit status other than 0 and 2, denies a
// permission request. Otherwise a JSON output on any exit status other than 2 decides. A Stop hook
// that blocks continues the turn eight times in a row at most: the program overrides the ninth. A
// hook whose matcher does not match the tool's name does not run.
//
// As the pinned program does in the runs of issue 1913, it logs what the model would read of a
// hook's command line to fake-model.jsonl, draws its own dialog half a second into a permission
// hook that still waits, and takes the dialog's answer from a key while the hook's process stays:
// an allow runs the tool and PostToolUse, and a refusal interrupts the turn with no further hook.
// /clear ends the session and starts a new one with a new identifier and transcript file. A
// prompt that begins with ! writes the two records of an owner's shell command and runs a model
// turn without UserPromptSubmit.
const fakeNativeProgram = `
import json, os, re, select, signal, subprocess, sys, termios, time, tty, uuid
args = sys.argv[1:]
opening = '--resume' if '--resume' in args else '--session-id'
sid = args[args.index(opening) + 1]
settings = json.loads(args[args.index('--settings') + 1])
home = os.environ['CLAUDE_CONFIG_DIR']
turn = 0
def transcript_path():
    folder = re.sub(r'[^a-zA-Z0-9]', '-', os.getcwd())
    path = os.path.join(home, 'projects', folder, sid + '.jsonl')
    os.makedirs(os.path.dirname(path), exist_ok=True)
    return path
def transcript(kind, content, **fields):
    with open(transcript_path(), 'a') as f:
        f.write(json.dumps(dict(type=kind, sessionId=sid, uuid=str(uuid.uuid4()),
                                message=dict(content=content), **fields)) + '\n')
runs = len([n for n in os.listdir(home) if n.startswith('fake-run-')])
with open(os.path.join(home, 'fake-run-%d.json' % runs), 'w') as f:
    json.dump({'args': args, 'env': sorted(k for k in os.environ)}, f)
def log(name, value):
    with open(os.path.join(home, name), 'a') as f:
        f.write(json.dumps(value) + '\n')
def permission_dialog(run, deadline):
    os.write(1, ('\x1b[2J\x1b[H Bash command\r\n Do you want to proceed?\r\n'
                 ' ❯ 1. Yes\r\n   4. No\r\n\r\n Esc to cancel · Tab to amend').encode())
    while time.monotonic() < deadline:
        if run.poll() is not None:
            return run.communicate()[0].decode(), ''
        if not select.select([0], [], [], min(0.02, max(0, deadline - time.monotonic())))[0]:
            continue
        key = os.read(0, 1)
        if key not in (b'\r', b'\n', b'1', b'4', b'\x1b'):
            continue
        return '', 'allow' if key in (b'\r', b'\n', b'1') else 'deny'
    raise subprocess.TimeoutExpired(run.args, 0)
def stop_hook(run):
    try:
        os.killpg(run.pid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    run.communicate()
def hook(event, show_dialog=False, **extra):
    record = dict(hook_event_name=event, session_id=sid, cwd=os.getcwd(), transcript_path=transcript_path(), **extra)
    if turn:
        record['prompt_id'] = str(turn)
    log('fake-hooks.jsonl', record)
    group = settings['hooks'].get(event, [{}])[0]
    if not group.get('hooks') or 'matcher' in group and not re.search(group['matcher'], extra.get('tool_name', '')):
        log('fake-outputs.jsonl', {'event': event, 'output': '', 'code': 0, 'failure': '', 'decision': '', 'unmatched': True})
        return {}
    entry = group['hooks'][0]
    limit = entry.get('timeout', 600)
    try:
        with open(os.path.join(home, 'fake-timeout')) as f:
            limit = min(limit, float(f.read()))
    except OSError:
        pass
    run = subprocess.Popen(['/bin/sh', '-c', entry['command']], stdin=subprocess.PIPE, stdout=subprocess.PIPE, start_new_session=True)
    failure, terminal_answer = '', ''
    deadline = time.monotonic() + limit
    try:
        try:
            out = run.communicate(json.dumps(record).encode(), timeout=min(limit, 0.5) if show_dialog else limit)[0].decode()
        except subprocess.TimeoutExpired:
            if not show_dialog or limit <= 0.5:
                raise
            out, terminal_answer = permission_dialog(run, deadline)
    except subprocess.TimeoutExpired:
        stop_hook(run)
        out, failure = '', 'timeout'
    if terminal_answer:
        log('fake-outputs.jsonl', {'event': event, 'output': '', 'code': None, 'failure': '', 'decision': terminal_answer, 'terminal': True})
        return {'terminal': True, 'hookSpecificOutput': {'hookEventName': event, 'decision': {'behavior': terminal_answer}}}
    if not failure and run.returncode not in (0, 2):
        failure = 'exit %d' % run.returncode
    blocks = failure and entry.get('onFailure') == 'block'
    try:
        answer = json.loads(out) if out.strip() and not blocks and run.returncode != 2 else {}
    except ValueError:
        answer = {}
    if blocks and event == 'PermissionRequest':
        message = '[%s]: failed; blocking because onFailure is "block"' % entry['command']
        log('fake-model.jsonl', message)
        answer = {'hookSpecificOutput': {'hookEventName': event, 'decision': {'behavior': 'deny', 'message': message}}}
    if event == 'Stop' and answer.get('decision') == 'block':
        log('fake-model.jsonl', 'Stop hook blocking error from command: %s: %s' %
            (json.dumps(entry['command']), answer.get('reason', '')))
    decision = answer.get('hookSpecificOutput', {}).get('decision', {}).get('behavior', '')
    log('fake-outputs.jsonl', {'event': event, 'output': out, 'code': run.returncode, 'failure': failure, 'decision': decision})
    return answer
tty.setraw(0)
os.write(1, b'\x1b[6n')
answer = b''
while not answer.endswith(b'R'):
    answer += os.read(0, 1)
hook('SessionStart', source='resume' if opening == '--resume' else 'startup')
signal.signal(signal.SIGWINCH, lambda *_: os.write(1, ('resize %dx%d\r\n' % os.get_terminal_size()).encode()))
def draw(draft=b'', message=b'', working=False):
    cols = os.get_terminal_size().columns
    border = ('─' * cols).encode()
    out = b'\x1b[2J\x1b[H' + message + b'\r\n' + border + b'\r\n'
    out += '❯ '.encode() + draft + b'\r\n' + border + b'\r\n'
    out += '⏵⏵ auto mode on (shift+tab to cycle)'.encode()
    if working:
        out += ' · esc to interrupt'.encode()
    os.write(1, out + ('\x1b[3;%dH' % (len(draft) + 3)).encode())
draw(message=b'fake program ready')
line = b''
message = b'fake program ready'
working = False
dialog = False
while True:
    c = os.read(0, 1)
    if not c:
        sys.exit(1)
    if c == b'\x1b':
        if select.select([0], [], [], 0.2)[0]:
            rest = b''
            while not rest.endswith(b'~'):
                rest += os.read(0, 1)
            continue
        line, working, dialog = b'', False, False
        draw(message=b'interrupted')
        continue
    if c == b'\x15':
        line = b''
        draw(message=message, working=working)
        continue
    if c != b'\r':
        line += c
        if line == b'DIALOG':
            os.write(1, b'\x1b[2J\x1b[HQuick safety check: Is this a project you created or one you trust?\r\nEnter to confirm \xc2\xb7 Esc to cancel')
            line, dialog = b'', True
        elif not dialog:
            draw(line, message, working)
        continue
    if dialog:
        dialog = False
        draw()
        continue
    text, line = line.decode(), b''
    if text == '/exit':
        hook('SessionEnd', reason='prompt_input_exit')
        sys.exit(0)
    if text == '/clear':
        hook('SessionEnd', reason='clear')
        sid, turn = str(uuid.uuid4()), 0
        hook('SessionStart', source='clear')
        message, working = b'fake program ready', False
        draw(message=message)
        continue
    if 'SLOW' in text:
        time.sleep(1.5)
    turn += 1
    if text.startswith('!'):
        transcript('user', '<bash-input>' + text[1:] + '</bash-input>', promptId=str(turn), rowSource='local')
        transcript('user', '<bash-stdout>fixture output</bash-stdout>', promptId=str(turn), rowSource='local')
    else:
        hook('UserPromptSubmit', prompt=text)
        transcript('user', text)
    if 'WAIT' in text:
        working = True
        draw(message=b'working', working=True)
        continue
    if 'ASK' in text:
        tool = {'command': 'make check', 'description': 'Run the checks'}
        answer = hook('PermissionRequest', show_dialog=True, tool_name='Bash', tool_input=tool)
        if answer.get('hookSpecificOutput', {}).get('decision', {}).get('behavior') == 'allow':
            hook('PostToolUse', tool_name='Bash', tool_input=tool, tool_response={'stdout': 'ok'}, tool_use_id='toolu_1')
        elif answer.get('terminal'):
            message, working = b'interrupted', False
            draw(message=message)
            continue
    message, working = ('answer to ' + text.replace('\n', ' ')).encode(), False
    draw(message=message)
    if 'FAIL' in text:
        hook('StopFailure')
        continue
    transcript('assistant', message.decode())
    for n in range(9):
        if hook('Stop', stop_hook_active=n > 0).get('decision') != 'block':
            break
`

// nativeFixture writes the stand-in program as a verified member of a launch.
func nativeFixture(t *testing.T) adapterLaunch {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 runs the stand-in native program")
	}
	dir, err := os.MkdirTemp("/tmp", "lgtm-native-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	program := filepath.Join(dir, "claude")
	source := "#!" + python + " -I\n" + fakeNativeProgram
	if err := os.WriteFile(program, []byte(source), 0o500); err != nil {
		t.Fatal(err)
	}
	return adapterLaunch{
		Program: program, ClaudeOverride: program, Version: "fixture",
		Members: map[string][32]byte{program: sha256.Sum256([]byte(source))},
	}
}

// waitRow waits until the runner reported an event that match accepts, and returns it.
func waitRow(t *testing.T, f *runnerFixture, what string, match func(*linkv1.Event) bool) *linkv1.Event {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		for _, row := range f.reports.snapshot() {
			if match(row) {
				return row
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no %s among %v", what, f.reports.snapshot())
	return nil
}

func terminalState(state linkv1.AgentTerminalState) func(*linkv1.Event) bool {
	return func(e *linkv1.Event) bool { return e.GetAgentTerminal().GetState() == state }
}

// TestInteractiveKeeperRunsTheNativeProgram checks K3 and K4 on the client with the real guard and a
// stand-in program: the program starts on a chosen session in the agent's worktree with the
// sign-in's harness folder, the keeper answers its start-up question, reports AgentStarted with the
// session and READY with the terminal and fence, types the goal and reports WORKING, the goal's
// TurnEnded and IDLE, and serves the terminal by its identifier. A prompt runs a second turn. A stop
// closes the session with /exit, reports EXITED, and ends the agent as stopped. A resumed start
// opens the same session with --resume.
func TestInteractiveKeeperRunsTheNativeProgram(t *testing.T) {
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive mode is proven on Linux only")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
	})
	dir := f.repo(t, "lead")
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, dir, "Say hello"
	terminalID := request.GetTerminalId()
	start := f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil)
	start.require(t, runnerDone)

	started := waitRow(t, f, "AgentStarted", func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil }).GetAgentStarted()
	if !validUUID(started.GetSessionId()) {
		t.Fatalf("the start reported the session %q", started.GetSessionId())
	}
	ready := waitRow(t, f, "READY", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY)).GetAgentTerminal()
	if ready.GetTerminalId() != terminalID || ready.GetWriterFence() != 3 || ready.GetStartId() != runnerStart || ready.GetRunId() != runnerRun {
		t.Fatalf("READY is %v", ready)
	}
	waitRow(t, f, "WORKING", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING))
	goal := waitRow(t, f, "the goal's TurnEnded", func(e *linkv1.Event) bool { return e.GetTurnEnded() != nil }).GetTurnEnded()
	if goal.GetTurn() != 1 || goal.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		t.Fatalf("the goal's turn ended with %v", goal)
	}
	waitRow(t, f, "IDLE", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE))

	home, err := agentHarnessHome(f.root, runnerAgent)
	if err != nil {
		t.Fatal(err)
	}
	var run struct {
		Args []string
		Env  []string
	}
	data, err := os.ReadFile(filepath.Join(home, "fake-run-0.json"))
	if err != nil || json.Unmarshal(data, &run) != nil {
		t.Fatalf("the program's record is %s (%v)", data, err)
	}
	if run.Args[0] != "--session-id" || run.Args[1] != started.GetSessionId() {
		t.Fatalf("the program ran with %q", run.Args)
	}
	if !strings.Contains(strings.Join(run.Env, " "), "CLAUDE_CONFIG_DIR") {
		t.Fatalf("the program's environment is %q", run.Env)
	}

	// The owner's page attaches to the agent's terminal by its identifier.
	manager := terminal.NewManager(terminal.Options{StateDir: f.root})
	attachment, err := manager.Attach(f.ctx, terminalID, 0)
	if err != nil {
		t.Fatalf("the agent's terminal is not attachable: %v", err)
	}
	defer attachment.Close()
	var screen strings.Builder
	for !strings.Contains(screen.String(), "answer to Say hello") {
		event, err := attachment.Receive()
		if err != nil {
			t.Fatalf("the terminal ended with %v after %q", err, screen.String())
		}
		screen.Write(event.Data)
	}

	f.prompt(t, runnerStart, 2, "Now FAIL").require(t, runnerDone)
	second := waitRow(t, f, "the second TurnEnded", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 2 }).GetTurnEnded()
	if second.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FAILED {
		t.Fatalf("the failed turn ended with %v", second)
	}

	// A cancellation interrupts the running turn, which ends as cancelled.
	f.prompt(t, runnerStart, 3, "WAIT for me").require(t, runnerDone)
	working := 0
	waitRow(t, f, "the third turn's WORKING", func(e *linkv1.Event) bool {
		if e.GetNumber() == 1 {
			working = 0
		}
		if e.GetAgentTerminal().GetState() == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING {
			working++
		}
		return working == 3
	})
	f.admit(t, &linkv1.Command{Id: "cancel-3", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 3,
	}}}, nil).require(t, runnerDone)
	third := waitRow(t, f, "the third TurnEnded", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 3 }).GetTurnEnded()
	if third.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED {
		t.Fatalf("the cancelled turn ended with %v", third)
	}
	if last := f.reports.snapshot(); last[len(last)-1].GetAgentTerminal().GetState() != linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE {
		t.Fatalf("the last report after the cancellation is %v", last[len(last)-1])
	}

	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
	ended := waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil }).GetAgentEnded()
	if ended.GetReason() != runnerStop {
		t.Fatalf("the agent ended with %v", ended.GetReason())
	}
	rows := f.reports.snapshot()
	exited, endedAt := -1, -1
	for i, row := range rows {
		if row.GetAgentTerminal().GetState() == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED {
			exited = i
		}
		if row.GetAgentEnded() != nil {
			endedAt = i
		}
	}
	if exited < 0 || exited > endedAt {
		t.Fatalf("EXITED is at %d and AgentEnded at %d", exited, endedAt)
	}
	hooks, _ := os.ReadFile(filepath.Join(home, "fake-hooks.jsonl"))
	if !strings.Contains(string(hooks), `"reason": "prompt_input_exit"`) {
		t.Fatalf("the stop did not close the session with /exit: %s", hooks)
	}
	if _, err := manager.Attach(f.ctx, terminalID, 0); err == nil {
		t.Fatal("the agent's terminal outlived its program")
	}

	// A resumed start opens the same session in the program.
	resumed := proto.CloneOf(request)
	resumed.ResumeSessionId, resumed.Goal, resumed.WriterFence = proto.String(started.GetSessionId()), "", 4
	again := f.admit(t, &linkv1.Command{Id: "fixture-resumed", Action: &linkv1.Command_StartAgent{StartAgent: resumed}}, nil)
	again.require(t, runnerDone)
	waitRow(t, f, "the resumed AgentStarted", func(e *linkv1.Event) bool {
		return e.GetAgentStarted().GetStartId() == "fixture-resumed" && e.GetAgentStarted().GetSessionId() == started.GetSessionId()
	})
	data, err = os.ReadFile(filepath.Join(home, "fake-run-1.json"))
	if err != nil || json.Unmarshal(data, &run) != nil || run.Args[0] != "--resume" || run.Args[1] != started.GetSessionId() {
		t.Fatalf("the resumed program ran with %s (%v)", data, err)
	}
	f.stop(t, runnerAgent, "fixture-resumed").require(t, runnerDone)
}

// TestInteractiveKeeperOutlivesTheClient checks the production path: the client hands an
// interactive start to a keeper process, which registers the program's terminal in the client's
// folder of terminals and reports through the keeper protocol. The client ends while a permission
// request of the program waits, the keeper and its program stay, and the next client attaches the
// same keeper: its inventory names the waiting request, so that the server keeps it open, and the
// owner's answer reaches the program. The client types a prompt, reads the turn's end with its own
// run, and its stop ends the agent once.
func TestInteractiveKeeperOutlivesTheClient(t *testing.T) {
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive mode is proven on Linux only")
	}
	f := newKeeperFixture(t, acpAutoScript())
	f.launch = nativeFixture(t)
	first, cancelFirst := f.open(t, "client-run-one")
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath = runnerAgent, f.dir
	terminalID := request.GetTerminalId()
	start := &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}
	if outcome := run(t, f.ctx, first, start); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	started := f.buffer.wait(t, f.ctx, "the start", func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil })
	f.buffer.wait(t, f.ctx, "the goal's end", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 1 })
	idle := f.buffer.wait(t, f.ctx, "IDLE", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE))
	if idle.GetAgentTerminal().GetRunId() != "client-run-one" || idle.GetAgentTerminal().GetTerminalId() != terminalID {
		t.Fatalf("IDLE is %v", idle)
	}
	record := f.record(t, first)
	data, err := os.ReadFile(filepath.Join(terminal.RecordsFolder(f.root), terminalID+".json"))
	var held struct {
		PID   int
		Agent string
	}
	if err != nil || json.Unmarshal(data, &held) != nil || held.PID != record.KeeperPID || held.Agent != runnerAgent {
		t.Fatalf("the terminal's record is %s (%v), want the keeper %d", data, err, record.KeeperPID)
	}
	ask := &linkv1.Command{Id: "prompt-ask", Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 2, Text: "ASK across the restart",
	}}}
	if outcome := run(t, f.ctx, first, ask); outcome != runnerDone {
		t.Fatalf("the prompt ended with %s", outcome)
	}
	f.buffer.wait(t, f.ctx, "the request", func(e *linkv1.Event) bool { return e.GetRequestAsked().GetRequest() == 1 })

	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the client did not end: %v", err)
	}
	done()
	cancelFirst()
	if !keeperAlive(record) {
		t.Fatal("the keeper ended with the client")
	}

	second, cancelSecond := f.open(t, "client-run-two")
	defer cancelSecond()
	var open []uint64
	if err := second.WithInventory(func(starts *linkv1.AgentStarts) error {
		for _, start := range starts.GetStarts() {
			open = append(open, start.GetOpenRequests()...)
		}
		return nil
	}); err != nil || !slices.Equal(open, []uint64{1}) {
		t.Fatalf("the inventory after the restart names the requests %v (%v), want the waiting one", open, err)
	}
	allow := &linkv1.Command{Id: "answer-kept", Action: &linkv1.Command_AnswerRequest{AnswerRequest: &linkv1.AnswerRequest{
		AgentId: runnerAgent, StartId: runnerStart, Request: 1,
		Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_ALLOW},
	}}}
	if outcome := run(t, f.ctx, second, allow); outcome != runnerDone {
		t.Fatalf("the answer after the restart ended with %s", outcome)
	}
	f.buffer.wait(t, f.ctx, "the asking turn's end", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 2 })
	manager := terminal.NewManager(terminal.Options{StateDir: f.root})
	attachment, err := manager.Attach(f.ctx, terminalID, 0)
	if err != nil {
		t.Fatalf("the agent's terminal is not attachable after the restart: %v", err)
	}
	defer attachment.Close()
	prompt := &linkv1.Command{Id: "prompt-3", Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 3, Text: "After the restart",
	}}}
	if outcome := run(t, f.ctx, second, prompt); outcome != runnerDone {
		t.Fatalf("the prompt ended with %s", outcome)
	}
	ended := f.buffer.wait(t, f.ctx, "the third turn's end", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 3 })
	if ended.GetTurnEnded().GetRunId() != "client-run-two" {
		t.Fatalf("the turn ended with the run %q", ended.GetTurnEnded().GetRunId())
	}
	var screen strings.Builder
	for !strings.Contains(screen.String(), "answer to After the restart") {
		event, err := attachment.Receive()
		if err != nil {
			t.Fatalf("the terminal ended with %v after %q", err, screen.String())
		}
		screen.Write(event.Data)
	}
	stop := &linkv1.Command{Id: "stop-kept", Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: runnerAgent, StartId: runnerStart},
	}}
	if outcome := run(t, f.ctx, second, stop); outcome != runnerDone {
		t.Fatalf("the stop ended with %s", outcome)
	}
	end := f.buffer.wait(t, f.ctx, "the end of the agent", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
	if end.GetAgentEnded().GetReason() != reasonStopped || end.GetAgentEnded().GetRunId() != "client-run-two" {
		t.Fatalf("the agent ended with %v", end.GetAgentEnded())
	}
	f.buffer.wait(t, f.ctx, "EXITED", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED))
	if started.GetAgentStarted().GetSessionId() == "" {
		t.Fatal("the start reported no session")
	}
}

// TestInteractiveHandoverClosesAnIdleProgram checks the handover of a keeper of an older build: the
// keeper closes the native program only while it waits for a prompt and no turn of the keeper runs,
// names the session, and the program's own end follows, which the keeper turns into HandedOver.
func TestInteractiveHandoverClosesAnIdleProgram(t *testing.T) {
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive mode is proven on Linux only")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
	})
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, f.repo(t, "lead"), "WAIT here"
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil).require(t, runnerDone)
	started := waitRow(t, f, "AgentStarted", func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil }).GetAgentStarted()
	waitRow(t, f, "WORKING", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING))

	k := inProcessKeeper()
	k.ctx, k.inner, k.handoff.StartID = t.Context(), f.runner, runnerStart
	if k.closeWhenIdle() {
		t.Fatal("the keeper closed a program whose turn runs")
	}
	f.admit(t, &linkv1.Command{Id: "cancel-1", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 1,
	}}}, nil).require(t, runnerDone)
	waitRow(t, f, "IDLE", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE))
	if !k.closeWhenIdle() {
		t.Fatal("the keeper did not close an idle program")
	}
	if k.handSession != started.GetSessionId() || !k.inputClosed {
		t.Fatalf("the keeper names the session %q", k.handSession)
	}
	ended := waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil }).GetAgentEnded()
	if ended.GetReason() != reasonExited {
		t.Fatalf("the handed program ended with %v, want the program's own end", ended.GetReason())
	}
	home, _ := agentHarnessHome(f.root, runnerAgent)
	if hooks, _ := os.ReadFile(filepath.Join(home, "fake-hooks.jsonl")); !strings.Contains(string(hooks), "prompt_input_exit") {
		t.Fatalf("the program did not close its session with /exit: %s", hooks)
	}
}

// TestWriterFenceClosesTheEarlierWriter checks the one writer of a conversation: a start with a
// higher fence ends the agent's earlier start before its own program opens the session, and a
// start with a lower fence is refused.
func TestWriterFenceClosesTheEarlierWriter(t *testing.T) {
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive mode is proven on Linux only")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
	})
	dir := f.repo(t, "lead")
	first := interactiveRequest()
	first.AgentId, first.ResolvedPath = runnerAgent, dir
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: first}}, nil).require(t, runnerDone)
	waitRow(t, f, "IDLE", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE))

	lower := proto.CloneOf(first)
	lower.WriterFence = 2
	f.admit(t, &linkv1.Command{Id: "fixture-lower", Action: &linkv1.Command_StartAgent{StartAgent: lower}}, nil).require(t, runnerFail)

	higher := proto.CloneOf(first)
	higher.WriterFence, higher.Goal = 5, "Second writer"
	f.admit(t, &linkv1.Command{Id: "fixture-higher", Action: &linkv1.Command_StartAgent{StartAgent: higher}}, nil).require(t, runnerDone)
	rows := f.reports.snapshot()
	endedAt, startedAt := -1, -1
	for i, row := range rows {
		if row.GetAgentEnded().GetStartId() == runnerStart {
			endedAt = i
			if row.GetAgentEnded().GetReason() != runnerStop {
				t.Fatalf("the earlier writer ended with %v", row.GetAgentEnded().GetReason())
			}
		}
		if row.GetAgentStarted().GetStartId() == "fixture-higher" {
			startedAt = i
		}
		if row.GetAgentStarted().GetStartId() == "fixture-lower" || row.GetAgentStartFailed().GetStartId() == "fixture-lower" {
			t.Fatal("the start with a lower fence ran")
		}
	}
	if endedAt < 0 || startedAt < endedAt {
		t.Fatalf("the earlier writer ended at %d and the new one started at %d", endedAt, startedAt)
	}
	f.stop(t, runnerAgent, "fixture-higher").require(t, runnerDone)
}

// TestInteractiveRefusesAnUnprovenHarness checks that an interactive start of Codex, whose native
// preflight waits for the owner's sign-in, fails with "other" before anything is launched.
func TestInteractiveRefusesAnUnprovenHarness(t *testing.T) {
	build := buildACPFixture(t)
	launches := 0
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) {
			launches++
			return adapterLaunch{}, errGuardAdapter
		}
	})
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Harness = runnerAgent, f.repo(t, "lead"), codexHarness
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil).require(t, runnerFail)
	failed := waitRow(t, f, "AgentStartFailed", func(e *linkv1.Event) bool { return e.GetAgentStartFailed() != nil }).GetAgentStartFailed()
	if failed.GetReason() != runnerOther || launches != 0 {
		t.Fatalf("the start failed with %v after %d launches", failed.GetReason(), launches)
	}
}
