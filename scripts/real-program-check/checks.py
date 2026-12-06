#!/usr/bin/env python3
"""The checks of the real Claude Code program. Usage: checks.py <name> [<name> ...]   (or: checks.py list)

Each check runs the real program in a network namespace with loopback only (drv.isolate) and
writes runs/<name>/. docs/research/2026-12-05-real-claude-code-findings.md says what each check settles.
"""
import json
import os
import re
import secrets
import signal
import subprocess
import sys
import threading
import time
import traceback
import unicodedata

import drv

CHECKS = {}


def check(function):
    CHECKS[function.__name__] = function
    return function


@check
def smoke(c):
    """The program starts without a dialog, takes one prompt, answers from the substitute, and exits."""
    p = c.start()
    p.snap("ready")
    c.api.push({"text": "SMOKE-ANSWER"})
    entered = p.submit("Say the smoke word")
    c.wait_hooks("Stop", 1)
    p.wait_idle()
    p.snap("answered")
    submit = c.hooks("UserPromptSubmit")[0]
    c.observe("prompt_hook_delay_seconds", round(submit["t"] - entered, 3))
    c.observe("exit_code", p.exit())
    c.observe("hook_labels", [h["label"] for h in c.hooks()])


ALLOW = {"hookSpecificOutput": {"hookEventName": "PermissionRequest", "decision": {"behavior": "allow"}}}


def bash(command, text=None):
    response = {"tool": "Bash", "input": {"command": command, "description": "A step of the check"}}
    if text:
        response["text"] = text
    return response


def last_body(c):
    return c.api.body(c.api.mains()[-1]["n"])


def tool_results(body):
    """The tool results in a request body, by the identifier of the tool call."""
    found = {}
    for message in body.get("messages") or []:
        if not isinstance(message.get("content"), list):
            continue
        for part in message["content"]:
            if part.get("type") != "tool_result":
                continue
            content = part.get("content")
            if not isinstance(content, str):
                content = " ".join(x.get("text", "") for x in content or [] if isinstance(x, dict))
            found[part["tool_use_id"]] = {"is_error": bool(part.get("is_error")), "text": content[:1500]}
    return found


def turn(c, p, prompt, timeout=40, paste=False):
    """Submit a prompt, and wait for the Stop hook and the idle prompt box. Returns the time of the Enter."""
    stops = len(c.hooks("Stop"))
    if paste:
        p.paste(prompt)
        entered = p.send("\r", "enter")
    else:
        entered = p.submit(prompt)
    c.wait_hooks("Stop", stops + 1, timeout)
    p.wait_idle()
    return entered


def dialog_visible(screen):
    return bool(re.search(r"Do you want|Esc to cancel|❯ 1\. ", screen))


# ---------------------------------------------------------------- instruction files (questions 1 and 2)

INSTRUCTION_FILES = {
    "parent/CLAUDE.md": ("tree/CLAUDE.md", "MARK-PARENT-CLAUDE"),
    "parent/AGENTS.md": ("tree/AGENTS.md", "MARK-PARENT-AGENTS"),
    "work/CLAUDE.md": ("tree/work/CLAUDE.md", "MARK-WORK-CLAUDE"),
    "work/CLAUDE.local.md": ("tree/work/CLAUDE.local.md", "MARK-WORK-LOCAL"),
    "work/.claude/CLAUDE.md": ("tree/work/.claude/CLAUDE.md", "MARK-DOTCLAUDE-CLAUDE"),
    "work/.claude/rules/rule.md": ("tree/work/.claude/rules/rule.md", "MARK-DOTCLAUDE-RULE"),
    "work/AGENTS.md": ("tree/work/AGENTS.md", "MARK-WORK-AGENTS"),
    "work/.claude/AGENTS.md": ("tree/work/.claude/AGENTS.md", "MARK-DOTCLAUDE-AGENTS"),
    "profile/CLAUDE.md": ("profile/.claude/CLAUDE.md", "MARK-PROFILE-CLAUDE"),
}


def instructions(c, only_agents, flag, env=None, more=None, args=None):
    for name, (path, marker) in INSTRUCTION_FILES.items():
        if only_agents and "AGENTS" not in name:
            continue
        c.write(path, f"# Instructions\n\nThe marker sentence of this file is {marker}-7Q4.\n")
    subprocess.run(["git", "init", "-q", c.work], check=True, env={"PATH": "/usr/bin:/bin", "HOME": c.home})
    p = c.start(setting_sources_empty=flag, mode="default", env=env, settings=c.settings(more=more), args=args)
    c.api.push({"text": "INSTRUCTIONS-ANSWER"})
    turn(c, p, "Which marker sentences do you see?")
    body = c.api.body(c.api.mains()[0]["n"])
    read = {}
    for name, (_, marker) in INSTRUCTION_FILES.items():
        if only_agents and "AGENTS" not in name:
            continue
        places = drv.find_marker(body, marker)
        read[name] = ([f"{place['where']}" + (f" role={place['role']}" if place.get("role") else "")
                       for place in places] or "NOT in the request")
        if places:
            c.note("marker", file=name, places=places)
    c.observe("flag_setting_sources_empty", flag)
    c.observe("extra", {"env": env, "settings": more, "args": args})
    c.observe("read", read)
    p.snap("after-turn")
    c.observe("exit_code", p.exit())


def instruction_variant(name, doc, **kw):
    def run(c):
        instructions(c, **kw)
    run.__name__, run.__doc__ = name, doc
    CHECKS[name] = run


instruction_variant("instr_agents_flag", "Q1: only AGENTS.md files exist, with --setting-sources \"\".", only_agents=True, flag=True)
instruction_variant("instr_agents_noflag", "Q1 control: only AGENTS.md files exist, without the flag.", only_agents=True, flag=False)
instruction_variant("instr_all_flag", "Q1: every instruction file exists, with --setting-sources \"\".", only_agents=False, flag=True)
instruction_variant("instr_all_noflag", "Q1 control: every instruction file exists, without the flag.", only_agents=False, flag=False)
instruction_variant("instr_all_noflag_envoff", "Q2: every file, no flag, and CLAUDE_CODE_DISABLE_CLAUDE_MDS=1.", only_agents=False, flag=False,
                    env={"CLAUDE_CODE_DISABLE_CLAUDE_MDS": "1"})
instruction_variant("instr_agents_noflag_envoff", "Q2: only AGENTS.md files, no flag, and CLAUDE_CODE_DISABLE_CLAUDE_MDS=1.", only_agents=True, flag=False,
                    env={"CLAUDE_CODE_DISABLE_CLAUDE_MDS": "1"})
instruction_variant("instr_all_noflag_managed", "Q2: every file, no flag, and the plugin option instructionFiles managed-only.", only_agents=False, flag=False,
                    more={"pluginConfigs": {"agents-md@builtin": {"options": {"instructionFiles": "managed-only"}}}})
instruction_variant("instr_agents_noflag_claudemd", "Q2: only AGENTS.md files, no flag, and the plugin option instructionFiles claude-md.", only_agents=True, flag=False,
                    more={"pluginConfigs": {"agents-md@builtin": {"options": {"instructionFiles": "claude-md"}}}})
instruction_variant("instr_all_noflag_excludes", "Q2: every file, no flag, and claudeMdExcludes for every name.", only_agents=False, flag=False,
                    more={"claudeMdExcludes": ["**/CLAUDE.md", "**/CLAUDE.local.md", "**/AGENTS.md", "**/.claude/rules/**"]})
instruction_variant("instr_all_noflag_sources_user", "Q2: every file, and --setting-sources user in place of the empty list.", only_agents=False, flag=False,
                    args=["--setting-sources", "user"])


# ---------------------------------------------------------------- the permission hook (questions 3, 4, 5, 6)

def watch_request(c, p, mains_before, window, label):
    """After a tool call that asks for permission: wait for the program's dialog or for the next request."""
    start = time.time()
    seen = {"dialog_after_seconds": None, "next_request_after_seconds": None}
    while time.time() - start < window:
        if seen["dialog_after_seconds"] is None and dialog_visible(p.screen()):
            seen["dialog_after_seconds"] = round(time.time() - start, 2)
            p.quiet(0.4, 3)
            p.snap(f"dialog-{label}")
        if len(c.api.mains()) > mains_before:
            seen["next_request_after_seconds"] = round(time.time() - start, 2)
            break
        time.sleep(0.05)
    return seen


def permission_case(c, p, label, window=16, **ctl):
    """One turn with one Bash call that needs permission, with the hook steered by ctl."""
    c.ctl("PermissionRequest", out=None, exit=None, sleep=None, stderr=None)
    c.ctl("PermissionRequest", **ctl)
    target = os.path.join(c.work, f"case-{label}.txt")
    c.api.push(bash(f"touch case-{label}.txt"), {"text": f"CASE-{label}-FINAL"})
    hooks_before, mains_before = len(c.hooks("PermissionRequest")), len(c.api.mains())
    stops_before = len(c.hooks("Stop"))
    entered = p.submit(f"Run case {label}")
    c.wait_mains(mains_before + 1)
    call = f"toolu_sub{c.api.mains()[mains_before]['n']:03d}x0"
    seen = watch_request(c, p, mains_before + 1, window, label)
    seen["hook_ran"] = len(c.hooks("PermissionRequest")) > hooks_before
    seen["file_created"] = os.path.exists(target)
    if seen["next_request_after_seconds"] is None:
        # The program's own dialog stands. Escape refuses it, and the turn ends.
        seen["screen_tail"] = [line for line in p.lines() if line.strip()][-12:]
        p.send("\x1b", "escape, to refuse the program's dialog")
        p.wait_idle()
        c.api.clear()
    else:
        try:
            c.wait_hooks("Stop", stops_before + 1, 20)
        except TimeoutError:
            pass
        p.wait_idle()
        seen["file_created"] = os.path.exists(target)
    p.snap(f"after-{label}")
    seen["call"] = call
    seen["since_enter"] = round(time.time() - entered, 2)
    return seen


def settle_cases(c, p, cases):
    """One more turn, so that the last request body holds the tool result of every case."""
    c.ctl("PermissionRequest", out=None, exit=None, sleep=None, stderr=None)
    c.api.clear()
    c.api.push({"text": "SETTLE"})
    turn(c, p, "A last prompt")
    results = tool_results(last_body(c))
    for label, seen in cases.items():
        seen["model_received"] = results.get(seen["call"], "no tool result in the next request")
        c.observe(label, seen)


def failure_cases(c, fields):
    p = c.start(mode="default", settings=c.settings(permission_timeout=4, permission_fields=fields))
    cases = {}
    cases["exit-1-with-stderr"] = permission_case(c, p, "exit1", exit="1", stderr="boom from the hook\n")
    cases["exit-2-with-stderr"] = permission_case(c, p, "exit2", exit="2", stderr="two from the hook\n")
    cases["times-out-after-4s"] = permission_case(c, p, "timeout", sleep="12", out=ALLOW)
    cases["exit-0-invalid-json"] = permission_case(c, p, "badjson", out="this is { not json")
    cases["exit-0-no-output"] = permission_case(c, p, "empty")
    cases["exit-0-deny-with-message"] = permission_case(c, p, "deny", out={"hookSpecificOutput": {
        "hookEventName": "PermissionRequest", "decision": {"behavior": "deny", "message": "MARK-DENY-MESSAGE from the gate."}}})
    cases["exit-1-with-deny-json"] = permission_case(c, p, "exit1deny", exit="1", stderr="no keeper\n", out={"hookSpecificOutput": {
        "hookEventName": "PermissionRequest", "decision": {"behavior": "deny", "message": "MARK-EXIT1-DENY from the hook program."}}})
    cases["exit-0-allow"] = permission_case(c, p, "allow", out=ALLOW)
    settle_cases(c, p, cases)
    c.observe("exit_code", p.exit())


@check
def onfail_block(c):
    """Q5: a PermissionRequest hook with onFailure "block": exit 1, exit 2, time-out, invalid JSON, no output, deny, allow."""
    failure_cases(c, {"onFailure": "block"})


@check
def onfail_unset(c):
    """Q5 control: the same cases without onFailure, as interactive.go configures the hook today."""
    failure_cases(c, None)


def cannot_start(c, fields):
    entry = {"type": "command", "command": "/nonexistent/real-program-check-hook PermissionRequest", "timeout": 4}
    entry.update(fields or {})
    settings = c.settings(events=[e for e in drv.PRODUCTION_HOOKS if e != "PermissionRequest"],
                          extra_hooks={"PermissionRequest": [{"hooks": [entry]}]})
    p = c.start(mode="default", settings=settings)
    cases = {"cannot-start": permission_case(c, p, "nostart")}
    settle_cases(c, p, cases)
    c.observe("exit_code", p.exit())


@check
def onfail_nostart_block(c):
    """Q5: a PermissionRequest hook whose program does not exist, with onFailure "block"."""
    cannot_start(c, {"onFailure": "block"})


@check
def onfail_nostart_unset(c):
    """Q5 control: a PermissionRequest hook whose program does not exist, without onFailure."""
    cannot_start(c, None)


@check
def timeout_short(c):
    """Q3: a hook time limit of 3 seconds is enforced (the hook sleeps 12 seconds and then allows)."""
    p = c.start(mode="default", settings=c.settings(permission_timeout=3))
    cases = {"timeout-3s": permission_case(c, p, "short", sleep="12", out=ALLOW)}
    records = c.hooks("PermissionRequest")
    cases["timeout-3s"]["hook_started_at"] = records[0]["t"] if records else None
    settle_cases(c, p, cases)
    p.exit()


@check
def timeout_day(c):
    """Q3: a hook time limit of 86,400 seconds is accepted, and a hook that sleeps 25 seconds is not cut."""
    p = c.start(mode="default", settings=c.settings(permission_timeout=86400))
    c.observe("screen_mentions_settings_problem", bool(re.search(r"(?i)invalid|settings (error|issue)|doctor", p.screen())))
    cases = {"timeout-86400s-hook-sleeps-25s": permission_case(c, p, "day", window=40, sleep="25", out=ALLOW)}
    settle_cases(c, p, cases)
    p.exit()


@check
def timeout_huge(c):
    """Q3: a hook time limit above any sensible bound (10^10 seconds), to see a clamp or a refusal."""
    p = c.start(mode="default", settings=c.settings(permission_timeout=10_000_000_000))
    p.snap("ready")
    cases = {"timeout-1e10s-hook-sleeps-6s": permission_case(c, p, "huge", window=20, sleep="6", out=ALLOW)}
    settle_cases(c, p, cases)
    p.exit()


@check
def perm_inputs(c):
    """Q4: the PermissionRequest and PreToolUse input of each tool, and where a search without a path looks."""
    observer = lambda label: [{"hooks": [{"type": "command", "command": c.hook_command(label)}]}]
    settings = c.settings(extra_hooks={"PreToolUse": observer("PreToolUse"), "PostToolUseFailure": observer("PostToolUseFailure")})
    c.ctl("PermissionRequest", out=ALLOW)
    work = c.work
    outside = c.write("outside/secret.txt", "outside the working directory\n")
    c.write("tree/work/top.txt", "NEEDLE-7Q4 at the top\n")
    c.write("tree/work/sub/inner.txt", "NEEDLE-7Q4 in sub\n")
    c.write("tree/work/nb.ipynb", json.dumps({"cells": [{"cell_type": "code", "source": ["print(0)"], "metadata": {},
                                                          "outputs": [], "execution_count": None, "id": "c0"}],
                                              "metadata": {}, "nbformat": 4, "nbformat_minor": 5}))
    servers = {"mcpServers": {"probe": {"type": "stdio", "command": sys.executable,
                                        "args": ["-B", os.path.join(drv.HERE, "mcp_probe.py")]}}}
    p = c.start(mode="default", settings=settings, args=["--mcp-config", json.dumps(servers)])
    steps = [
        ("Bash", {"tool": "Bash", "input": {"command": "touch made-by-bash.txt", "description": "Create a file"}}),
        ("Write", {"tool": "Write", "input": {"file_path": f"{work}/new.txt", "content": "hello\n"}}),
        ("Read-inside", {"tool": "Read", "input": {"file_path": f"{work}/new.txt"}}),
        ("Edit", {"tool": "Edit", "input": {"file_path": f"{work}/new.txt", "old_string": "hello", "new_string": "goodbye"}}),
        ("Read-outside", {"tool": "Read", "input": {"file_path": outside}}),
        ("Bash-cd", {"tool": "Bash", "input": {"command": "cd sub && pwd", "description": "Change the folder"}}),
        ("Bash-pwd", {"tool": "Bash", "input": {"command": "pwd; touch where-am-i.txt", "description": "Print the folder"}}),
        ("Grep-no-path", {"tool": "Grep", "input": {"pattern": "NEEDLE-7Q4", "output_mode": "files_with_matches"}}),
        ("Grep-path", {"tool": "Grep", "input": {"pattern": "NEEDLE-7Q4", "path": work, "output_mode": "files_with_matches"}}),
        ("Glob-no-path", {"tool": "Glob", "input": {"pattern": "*.txt"}}),
        ("ToolSearch", {"tool": "ToolSearch", "input": {"query": "select:NotebookEdit,ExitPlanMode,mcp__probe__echo"}}),
        ("Read-notebook", {"tool": "Read", "input": {"file_path": f"{work}/nb.ipynb"}}),
        ("NotebookEdit", {"tool": "NotebookEdit", "input": {"notebook_path": f"{work}/nb.ipynb", "new_source": "print(1)",
                                                            "cell_type": "code", "edit_mode": "insert"}}),
        ("MCP", {"tool": "mcp__probe__echo", "input": {"text": "hello probe"}}),
    ]
    c.api.push(*[response for _, response in steps], {"text": "PERM-INPUTS-DONE"})
    turn(c, p, "Run the tools", timeout=120)
    body = last_body(c)
    results = tool_results(body)
    mains = c.api.mains()
    for index, (label, _) in enumerate(steps):
        call = f"toolu_sub{mains[index]['n']:03d}x0"
        c.observe(f"result {label}", results.get(call, "no tool result"))
    requests = [h["input"] for h in c.hooks("PermissionRequest")]
    c.observe("PermissionRequest tools in order", [h.get("tool_name") for h in requests])
    c.observe("PreToolUse tools in order", [h["input"].get("tool_name") for h in c.hooks("PreToolUse")])
    for record in requests:
        c.observe(f"PermissionRequest input {record.get('tool_name')} {len(c.result['observations'])}", record)
    c.observe("PreToolUse cwd per tool", [[h["input"].get("tool_name"), h["input"].get("cwd")] for h in c.hooks("PreToolUse")])
    c.observe("offered tools", [tool["name"] for tool in body.get("tools") or []])
    c.observe("where-am-i.txt is in", [d for d in ("", "sub") if os.path.exists(os.path.join(work, d, "where-am-i.txt"))])
    p.snap("after")
    p.exit()


@check
def perm_auto(c):
    """Rule 22: in the auto mode (the fourth level), does a Bash call ask the hook, or a classifier of the model's service?"""
    c.ctl("PermissionRequest", out=ALLOW)
    p = c.start(mode="auto")
    c.api.push(bash("touch auto-mode.txt"), {"text": "AUTO-DONE"})
    try:
        turn(c, p, "Create the file", timeout=30)
    except TimeoutError:
        p.snap("no-stop")
    c.observe("PermissionRequest hooks", len(c.hooks("PermissionRequest")))
    c.observe("file_created", os.path.exists(os.path.join(c.work, "auto-mode.txt")))
    c.observe("requests", [[e["kind"], e["path"], e["messages"]] for e in c.api.requests])
    aux = [e["n"] for e in c.api.requests if e["kind"] == "aux"]
    if aux:
        body = c.api.body(aux[0])
        c.observe("first aux request", {"system": json.dumps(body.get("system"))[:600], "tools": [t.get("name") for t in body.get("tools") or []]})
    p.snap("after")
    p.exit()


def question_hooks(c):
    def group(matcher, label):
        return {"matcher": matcher, "hooks": [{"type": "command", "command": c.hook_command(label)}]}
    return c.settings(extra_hooks={
        "PreToolUse": [{"hooks": [{"type": "command", "command": c.hook_command("PreToolUse")}]},
                       group("AskUserQuestion", "PreToolUse-matcher-AskUserQuestion"),
                       group("ExitPlanMode", "PreToolUse-matcher-ExitPlanMode")],
        "PermissionRequest": [group("AskUserQuestion", "PermissionRequest-matcher-AskUserQuestion"),
                              group("ExitPlanMode", "PermissionRequest-matcher-ExitPlanMode")],
    })


def hook_summary(c):
    return [[h["label"], h["input"].get("tool_name")] for h in c.hooks() if h["label"].startswith(("PreToolUse", "PermissionRequest"))]


@check
def ask_question(c):
    """Q6: which hooks AskUserQuestion fires, and what the program's own dialog looks like."""
    p = c.start(mode="default", settings=question_hooks(c))
    c.api.push({"tool": "AskUserQuestion", "input": {"questions": [{
        "question": "Which colour should the check use?", "header": "Colour", "multiSelect": False,
        "options": [{"label": "Red", "description": "The first choice"}, {"label": "Blue", "description": "The second choice"}]}]}},
        {"text": "ASK-DONE"})
    p.submit("Ask me a question")
    c.wait_mains(1)
    time.sleep(4)
    p.quiet()
    p.snap("question-dialog")
    c.observe("hooks before the answer", hook_summary(c))
    for record in c.hooks("PermissionRequest") + c.hooks("PreToolUse"):
        c.observe(f"{record['label']} input", record["input"])
    p.send("\r", "enter, the first choice")
    time.sleep(1.5)
    p.snap("after-first-enter")
    if len(c.api.mains()) < 2:
        p.send("\r", "enter again")
    try:
        c.wait_hooks("Stop", 1, 15)
        p.wait_idle()
    except TimeoutError:
        p.snap("no-stop")
    c.observe("hooks after the answer", hook_summary(c))
    if len(c.api.mains()) >= 2:
        c.observe("model received", list(tool_results(last_body(c)).values()))
    p.exit()


@check
def ask_plan(c):
    """Q6: which hooks ExitPlanMode fires in the plan mode, and what the program's own dialog looks like."""
    p = c.start(mode="plan", settings=question_hooks(c))
    p.snap("ready")
    c.api.push({"tool": "ToolSearch", "input": {"query": "select:ExitPlanMode"}},
               {"tool": "ExitPlanMode", "input": {"plan": "1. Write the file plan-7Q4.txt.\n2. Stop."}},
               {"text": "PLAN-DONE"})
    p.submit("Plan something and present the plan")
    c.wait_mains(2)
    time.sleep(4)
    p.quiet()
    p.snap("plan-dialog")
    c.observe("hooks before the answer", hook_summary(c))
    for record in c.hooks("PermissionRequest") + c.hooks("PreToolUse"):
        if record["input"].get("tool_name") == "ExitPlanMode":
            c.observe(f"{record['label']} input", record["input"])
    c.observe("offered tools", [tool["name"] for tool in last_body(c).get("tools") or []])
    p.send("\x1b", "escape, to keep planning")
    time.sleep(2)
    p.snap("after-escape")
    c.observe("hooks after the answer", hook_summary(c))
    c.observe("results so far", list(tool_results(last_body(c)).values()))
    p.exit()


# ---------------------------------------------------------------- text from hooks (question 7)

def stop_summary(c):
    return [{"n": i + 1, "stop_hook_active": h["input"].get("stop_hook_active"),
             "last_assistant_message": (h["input"].get("last_assistant_message") or "")[:60]}
            for i, h in enumerate(c.hooks("Stop"))]


@check
def inject_context(c):
    """Q7: where additionalContext of PostToolUse and the reason of a Stop block appear in the next request."""
    c.ctl("PermissionRequest", out=ALLOW)
    c.ctl("PostToolUse", out={"hookSpecificOutput": {"hookEventName": "PostToolUse",
                                                    "additionalContext": "MARK-PTU-CONTEXT call %N%: a message arrived during this turn."}})
    c.ctl("Stop", out={"decision": "block", "reason": "MARK-STOP-REASON call %N%: a message waits."})
    p = c.start(mode="default")
    c.api.push(bash("echo one"), {"text": "FIRST-FINAL"}, {"text": "SECOND-FINAL"})
    p.submit("Run one tool")
    c.wait_hooks("Stop", 1)
    c.ctl("Stop", out=None)
    c.wait_hooks("Stop", 2)
    p.wait_idle()
    p.snap("after")
    mains = c.api.mains()
    for index, entry in enumerate(mains):
        body = c.api.body(entry["n"])
        for marker in ("MARK-PTU-CONTEXT", "MARK-STOP-REASON"):
            places = drv.find_marker(body, marker)
            if places:
                c.observe(f"request {index + 1} holds {marker}", places)
    c.observe("main requests", len(mains))
    c.observe("stops", stop_summary(c))
    c.observe("last request messages", [[m["role"], [part.get("type") for part in m["content"]] if isinstance(m["content"], list) else "text"]
                                        for m in last_body(c)["messages"]])
    c.observe("UserPromptSubmit hooks", len(c.hooks("UserPromptSubmit")))
    p.exit()


def stop_cap(c, script, label):
    c.ctl("PermissionRequest", out=ALLOW)
    c.ctl("Stop", out={"decision": "block", "reason": "MARK-STOP-BLOCK-%N%-END keep going."})
    p = c.start(mode="default")
    c.api.push(*script)
    p.submit("Start the capped turn")
    end = time.time() + 90
    last = (0, time.time())
    while time.time() < end:
        count = len(c.hooks("Stop"))
        if count != last[0]:
            last = (count, time.time())
        if count and time.time() - last[1] > 6 and p.idle_box():
            break
        time.sleep(0.2)
    p.quiet()
    p.snap("after-cap")
    stops = stop_summary(c)
    c.observe("Stop hooks in the turn", len(stops))
    c.observe("stop_hook_active sequence", [s["stop_hook_active"] for s in stops])
    c.observe("main requests in the turn", len(c.api.mains()))
    c.observe("screen tail", [line for line in p.lines() if line.strip()][-14:])
    c.observe("PostToolUse hooks", len(c.hooks("PostToolUse")))
    c.observe("PostToolUseFailure-like results", [r for r in tool_results(last_body(c)).values()])
    turn_requests = len(c.api.mains())
    c.ctl("Stop", out=None)
    c.api.clear()
    c.api.push({"text": "NEXT-TURN"})
    turn(c, p, "A second prompt")
    body = last_body(c)
    present = sorted({int(n) for n in re.findall(r"MARK-STOP-BLOCK-(\d+)-END", json.dumps(body))})
    c.observe("block reasons in the next turn's request", present)
    c.observe("the overridden block's reason reached the model", len(stops) in present)
    c.observe("requests", {"in the capped turn": turn_requests, "total": len(c.api.mains())})
    p.exit()


@check
def stop_cap_plain(c):
    """Q7: a Stop hook that always blocks, with plain text answers: how often is the block honoured?"""
    stop_cap(c, [], "plain")


@check
def stop_cap_tool(c):
    """Q7: the same, with a successful tool call after the fifth block: does the count start again?"""
    stop_cap(c, [{"text": f"ANSWER-{i}"} for i in range(1, 6)] + [bash("echo reset")], "tool")


@check
def stop_cap_failed_tool(c):
    """Q7: the same, with a failed tool call (exit status 3) after the fifth block."""
    stop_cap(c, [{"text": f"ANSWER-{i}"} for i in range(1, 6)] + [bash("exit 3")], "failed-tool")


# ---------------------------------------------------------------- prompts (questions 8 and 9)

def lifecycle(c, since=0):
    rows = []
    for h in c.hooks()[since:]:
        i = h["input"]
        if h["label"] in ("SessionStart", "SessionEnd", "UserPromptSubmit", "Stop", "StopFailure", "PreCompact", "PostCompact"):
            rows.append({k: v for k, v in {"hook": h["label"], "session": i.get("session_id", "")[:8], "source": i.get("source"),
                                           "reason": i.get("reason"), "prompt": i.get("prompt"), "mode": i.get("permission_mode"),
                                           "transcript": os.path.basename(i.get("transcript_path") or "")[:8]}.items() if v is not None})
    return rows


@check
def prompt_submit(c):
    """Q8, Q9: UserPromptSubmit for typed, several-line and pasted prompts and for slash commands; /clear and /compact."""
    observer = lambda label: [{"hooks": [{"type": "command", "command": c.hook_command(label)}]}]
    p = c.start(mode="default", settings=c.settings(extra_hooks={"PreCompact": observer("PreCompact"), "PostCompact": observer("PostCompact")}))
    delays = []

    def step(name, send, wait_stop=True, settle=2.0):
        hooks_before, mains_before = len(c.hooks()), len(c.api.mains())
        stops = len(c.hooks("Stop"))
        entered = send()
        if wait_stop:
            try:
                c.wait_hooks("Stop", stops + 1, 25)
            except TimeoutError:
                c.observe(f"{name}: no Stop hook", True)
        time.sleep(settle)
        p.quiet()
        p.snap(name)
        rows = lifecycle(c, hooks_before)
        c.observe(f"{name}: hooks", rows)
        new_mains = c.api.mains()[mains_before:]
        c.observe(f"{name}: main requests", len(new_mains))
        submits = [h for h in c.hooks("UserPromptSubmit") if h["t"] >= entered - 0.01]
        if submits and entered:
            row = {"enter_to_hook_start": round(submits[0]["t"] - entered, 3)}
            if new_mains:
                row["enter_to_request"] = round(new_mains[0]["t"] - entered, 3)
                row["hook_start_to_request"] = round(new_mains[0]["t"] - submits[0]["t"], 3)
            delays.append(row)
            c.observe(f"{name}: timing", row)
            c.observe(f"{name}: UserPromptSubmit input", submits[0]["input"])
        return entered

    step("typed", lambda: p.submit("A typed prompt of one line"))
    c.ctl("UserPromptSubmit", sleep="2")
    step("typed-slow-hook", lambda: p.submit("A typed prompt whose hook sleeps two seconds"))
    c.ctl("UserPromptSubmit", sleep=None)

    def several_lines_typed():
        p.send("first typed line\\\r", "backslash and enter make a new line")
        time.sleep(0.3)
        p.send("second typed line\n", "a line feed (Ctrl+J) makes a new line")
        time.sleep(0.3)
        p.type("third typed line")
        p.snap("typed-several-lines-draft")
        return p.send("\r", "enter")
    step("typed-several-lines", several_lines_typed)

    def pasted():
        p.paste("first pasted line\nsecond pasted line\n\tthird pasted line with a tab")
        p.snap("pasted-draft")
        return p.send("\r", "enter")
    step("pasted-several-lines", pasted)

    def pasted_long():
        p.paste("\n".join(f"long paste line {i}" for i in range(1, 31)))
        p.snap("pasted-long-draft")
        return p.send("\r", "enter")
    step("pasted-thirty-lines", pasted_long)

    step("slash-model", lambda: p.submit("/model"), wait_stop=False)
    p.send("\x1b", "escape, to close the picker")
    time.sleep(1)
    step("slash-model-with-argument", lambda: p.submit("/model opus"), wait_stop=False)
    if "Switch model?" in p.screen():
        c.observe("slash-model-with-argument: the program asks to confirm", [l for l in p.lines() if l.strip()][-6:])
        step("slash-model-confirmed", lambda: p.send("\r", "enter, to confirm the switch"), wait_stop=False)
    step("after-model-change", lambda: p.submit("A prompt after the change of model"))
    step("slash-unknown", lambda: p.submit("/no-such-command-7q4"), wait_stop=False)
    step("slash-init", lambda: p.submit("/init"), wait_stop=True)
    step("slash-clear", lambda: p.submit("/clear"), wait_stop=False, settle=3)
    step("after-clear", lambda: p.submit("A prompt after the clear"))
    step("slash-compact", lambda: p.submit("/compact"), wait_stop=False, settle=8)
    step("after-compact", lambda: p.submit("A prompt after the compaction"))
    hooks_before = len(c.hooks())
    c.observe("exit_code", p.exit())
    time.sleep(1)
    c.observe("slash-exit: hooks", lifecycle(c, hooks_before))
    c.observe("timing summary", delays)
    c.observe("sessions in order", [[h["label"], h["input"].get("session_id", "")[:8]] for h in c.hooks()
                                    if h["label"] in ("SessionStart", "SessionEnd")])
    c.observe("all requests", [[e["kind"], e["messages"], e["model"]] for e in c.api.requests])


@check
def prompt_edge(c):
    """Q8: prompts that the editor changes or reads as commands: a tab, a leading !, a leading /, long pastes, white space."""
    c.ctl("PermissionRequest", out=ALLOW)
    p = c.start(mode="default")

    def case(name, send, settle=2.5):
        hooks_before, mains_before = len(c.hooks()), len(c.api.mains())
        c.api.clear()
        send()
        p.quiet(0.4, 3)
        p.snap(name + "-draft")
        draft = box(p)
        p.send("\r", "enter")
        time.sleep(settle)
        p.quiet()
        p.snap(name)
        prompts = [h["input"].get("prompt") for h in c.hooks()[hooks_before:] if h["label"] == "UserPromptSubmit"]
        row = {"box_before_enter": draft, "UserPromptSubmit prompts": prompts,
               "other hooks": [h["label"] for h in c.hooks()[hooks_before:] if h["label"] != "UserPromptSubmit"],
               "main_requests": len(c.api.mains()) - mains_before}
        c.observe(name, row)
        if not p.idle_box():
            c.observe(name + ": screen tail", [l for l in p.lines() if l.strip()][-8:])
            p.send("\x1b", "escape, to leave what is open")
            time.sleep(1)
        clear_box(c, p)
        return prompts

    sent = "col1\tcol2 a typed tab"
    got = case("typed-tab", lambda: p.type(sent))
    c.observe("typed-tab: equal", got == [sent])
    sent = "first line\n\tsecond line begins with a tab\nthird\tline holds a tab"
    got = case("pasted-tabs", lambda: p.paste(sent))
    c.observe("pasted-tabs: equal", got == [sent])
    sent = "  two leading spaces\nand a line\n\n\ntwo empty lines above, spaces after   "
    got = case("pasted-white-space", lambda: p.paste(sent))
    c.observe("pasted-white-space: equal to the trimmed text", got == [sent.strip()])
    case("typed-bang", lambda: p.type("!echo bang-typed > bang-typed.txt"))
    c.observe("typed-bang: file created", os.path.exists(os.path.join(c.work, "bang-typed.txt")))
    case("pasted-bang", lambda: p.paste("!echo bang-pasted > bang-pasted.txt\nsecond line of the message"))
    c.observe("pasted-bang: file created", os.path.exists(os.path.join(c.work, "bang-pasted.txt")))
    case("pasted-slash-unknown", lambda: p.paste("/no-such-command-7q4 with words\nsecond line of the message"))
    case("pasted-slash-known", lambda: p.paste("/cost\nsecond line of the message"))
    case("typed-hash", lambda: p.type("# a line that begins with a hash"))
    case("typed-at", lambda: p.type("@notes-that-do-not-exist.txt read this"))
    for count in (4, 8, 12, 16, 24):
        sent = "\n".join(f"paste of {count} lines, line {i}" for i in range(1, count + 1))
        got = case(f"pasted-{count}-lines", lambda: p.paste(sent))
        c.observe(f"pasted-{count}-lines: equal", got == [sent])
    for size in (700, 900, 1500, 6000):
        sent = ("word " * (size // 5)).strip()
        got = case(f"pasted-one-line-{size}-characters", lambda: p.paste(sent))
        c.observe(f"pasted-one-line-{size}-characters: equal", got == [sent])
        if got != [sent] and got:
            c.observe(f"pasted-one-line-{size}-characters: reported begins", got[0][:120])
    sent = ("word " * 300).strip()
    got = case("typed-one-line-1500-characters", lambda: p.type(sent, 1.5))
    c.observe("typed-one-line-1500-characters: equal", got == [sent])
    c.observe("exit_code", p.exit())


@check
def keys_more(c):
    """Q11: Escape during a turn while the box holds a draft; Ctrl+C during a turn; two quick Escapes on an idle draft."""
    p = c.start(mode="default")

    def during(name, keys, label, draft="a draft of the owner"):
        hooks_before, mains_before = len(c.hooks()), len(c.api.mains())
        c.api.clear()
        c.api.push({"pre": 12, "text": f"{name}-LATE-ANSWER"})
        submitted = p.submit(f"A turn of twelve seconds for {name}")
        working(p)
        time.sleep(1)
        if draft:
            p.type(draft)
        p.snap(name + "-before")
        before = {"box": box(p), "footer": footer(p)}
        pressed = p.send(keys, label)
        time.sleep(1.5)
        p.quiet(0.4, 3)
        p.snap(name + "-after")
        after = {"box": box(p), "footer": footer(p), "tail": [l for l in p.lines() if l.strip()][-9:-4]}
        interrupted = "Interrupted" in p.screen()
        try:
            p.wait(lambda _: p.poll() is not None or (p.idle_box() and (interrupted or len(c.hooks("Stop")) > len([h for h in c.hooks()[:hooks_before] if h["label"] == "Stop"]))), 20, "the end of the turn")
        except TimeoutError:
            pass
        c.observe(name, {"before": before, "after_the_key": after, "interrupted_shown_within_2s": interrupted,
                         "seconds_until_idle": round(time.time() - pressed, 1), "hooks": lifecycle(c, hooks_before),
                         "alive": p.poll() is None, "box_at_the_end": box(p)})
        if p.poll() is None:
            clear_box(c, p)
            time.sleep(0.5)

    during("escape-with-a-draft", "\x1b", "escape during a turn, with a draft in the box")
    during("two-escapes-with-a-draft", "\x1b\x1b", "two escapes in one write during a turn, with a draft in the box")
    during("ctrl-c-without-a-draft", "\x03", "ctrl+c during a turn", draft=None)
    if p.poll() is None:
        during("ctrl-c-with-a-draft", "\x03", "ctrl+c during a turn, with a draft in the box")
    if p.poll() is None:
        p.paste(PASTE)
        press(c, p, "idle-two-quick-escapes", "\x1b\x1b", "two escapes in one write on an idle draft", settle=1.0)
        clear_box(c, p)
        c.observe("exit_code", p.exit())



# ---------------------------------------------------------------- the screen and the keys (questions 10 to 14)

def box(p):
    editor = p.editor()
    return editor["box"] if editor else None


def footer(p):
    editor = p.editor()
    return editor["footer"] if editor else None


PASTE = "row one of the draft\nrow two of the draft\nrow three of the draft"


def clear_box(c, p):
    """Empty the input box with whatever works, and say how many keys it took."""
    for attempt in range(12):
        rows = box(p)
        if rows is not None and [r.strip() for r in rows] in (["❯"], ["❯", ""]):
            return attempt
        p.send("\x15", "ctrl+u, to clear")
        time.sleep(0.4)
    p.snap("box-not-cleared")
    return None


def press(c, p, name, key, label, settle=0.6):
    before = box(p)
    p.send(key, label)
    time.sleep(settle)
    p.quiet(0.3, 3)
    p.snap(name)
    c.observe(name, {"box_before": before, "box_after": box(p), "footer_after": footer(p)})


def notice_time(c, p, name, text, limit=12):
    """How long a notice stays on the screen, and what the footer shows meanwhile."""
    flat = re.sub(r"\s+", "", text)
    start = time.time()
    seen_at = gone_at = None
    footers = []
    while time.time() - start < limit:
        screen = re.sub(r"\s+", "", p.screen())
        if flat in screen:
            if seen_at is None:
                seen_at = time.time() - start
                footers = footer(p)
                p.snap(name + "-notice")
        elif seen_at is not None:
            gone_at = time.time() - start
            break
        time.sleep(0.02)
    c.observe(name, {"notice": text, "appeared_after": seen_at and round(seen_at, 2),
                     "stayed_seconds": gone_at and seen_at is not None and round(gone_at - seen_at, 2),
                     "footer_meanwhile": footers, "footer_after": footer(p), "box_after": box(p)})


@check
def keys_idle(c):
    """Q10, Q14: Ctrl+U, Ctrl+C, Escape and Ctrl+K on drafts of one and of several rows; the window-size signal."""
    p = c.start(mode="default")
    p.snap("idle")
    c.observe("idle footer", footer(p))
    p.type("hello draft of one row")
    press(c, p, "one-row-ctrl-u", "\x15", "ctrl+u")
    c.observe("keys to clear after one-row", clear_box(c, p))

    p.paste(PASTE)
    p.snap("several-rows-draft")
    c.observe("several-rows draft box", box(p))
    press(c, p, "several-rows-ctrl-u-1", "\x15", "ctrl+u")
    press(c, p, "several-rows-ctrl-u-2", "\x15", "ctrl+u")
    press(c, p, "several-rows-ctrl-u-3", "\x15", "ctrl+u")
    press(c, p, "several-rows-ctrl-u-4", "\x15", "ctrl+u")
    press(c, p, "several-rows-ctrl-u-5", "\x15", "ctrl+u")
    press(c, p, "several-rows-ctrl-u-6", "\x15", "ctrl+u")
    c.observe("keys to clear after six ctrl+u", clear_box(c, p))

    p.paste(PASTE)
    press(c, p, "several-rows-ctrl-k-at-end", "\x0b", "ctrl+k")
    press(c, p, "several-rows-ctrl-a", "\x01", "ctrl+a")
    press(c, p, "several-rows-ctrl-k-after-ctrl-a", "\x0b", "ctrl+k")
    press(c, p, "several-rows-ctrl-k-again", "\x0b", "ctrl+k")
    c.observe("keys to clear after ctrl+k", clear_box(c, p))

    p.paste(PASTE)
    press(c, p, "several-rows-escape-1", "\x1b", "escape", settle=1.0)
    press(c, p, "several-rows-escape-2", "\x1b", "escape", settle=1.0)
    c.observe("keys to clear after two escapes", clear_box(c, p))

    p.paste(PASTE)
    p.send("\x03", "ctrl+c on a draft of several rows")
    notice_time(c, p, "several-rows-ctrl-c", "Press Ctrl-C again to exit")
    c.observe("keys to clear after ctrl+c", clear_box(c, p))
    time.sleep(1)

    p.type("one row for ctrl+c")
    p.send("\x03", "ctrl+c on a draft of one row")
    notice_time(c, p, "one-row-ctrl-c", "Press Ctrl-C again to exit")
    c.observe("keys to clear after ctrl+c on one row", clear_box(c, p))
    time.sleep(1)

    p.send("\x03", "ctrl+c on an empty box")
    notice_time(c, p, "empty-ctrl-c", "Press Ctrl-C again to exit")
    c.observe("alive after ctrl+c on an empty box", p.poll() is None)

    # The window-size signal: the kernel sends SIGWINCH to the foreground group when the size changes.
    offset = p.offset
    p.resize(100, 30)
    time.sleep(1.5)
    p.quiet()
    p.snap("resized-100x30")
    lines = p.lines()
    c.observe("resize to 100x30", {"bytes_written_after": p.offset - offset,
                                   "rule_lengths": sorted({len(l.strip()) for l in lines if re.fullmatch(r"─{8,}", l.strip())}),
                                   "box": box(p), "footer": footer(p)})
    offset = p.offset
    os.kill(p.pid, signal.SIGWINCH)
    time.sleep(1.0)
    c.observe("SIGWINCH without a change of size: bytes written", p.offset - offset)
    offset = p.offset
    p.resize(120, 40)
    time.sleep(1.5)
    p.quiet()
    p.snap("resized-120x40")
    c.observe("resize back to 120x40", {"bytes_written_after": p.offset - offset,
                                        "rule_lengths": sorted({len(l.strip()) for l in p.lines() if re.fullmatch(r"─{8,}", l.strip())})})
    c.observe("exit_code", p.exit())


def working(p, timeout=15):
    p.wait_text("esc to interrupt", timeout)


@check
def keys_working(c):
    """Q11, Q12, Q13: Escape during a turn, text typed during a turn, and /exit during a turn."""
    c.ctl("PermissionRequest", out=ALLOW)
    p = c.start(mode="default")

    def interrupted(name, send, response, wait_for=None):
        hooks_before = len(c.hooks())
        c.api.clear()
        c.api.push(response)
        send()
        working(p)
        if wait_for:
            p.wait_text(wait_for, 20)
        time.sleep(1.0)
        p.snap(name + "-working")
        working_footer = footer(p)
        escaped = p.send("\x1b", "escape during the turn")
        p.wait(lambda _: p.idle_box(), 15, "the editor after the interrupt")
        back = time.time() - escaped
        p.quiet()
        p.snap(name + "-after-escape")
        c.observe(name, {"footer_while_working": working_footer, "editor_back_after_seconds": round(back, 2),
                         "box_after": box(p), "footer_after": footer(p),
                         "screen_tail": [l for l in p.lines() if l.strip()][-10:],
                         "hooks": lifecycle(c, hooks_before)})
        c.observe(name + ": keys to clear", clear_box(c, p))
        time.sleep(0.5)

    interrupted("escape-before-output", lambda: p.submit("Interrupt me before any output"), {"pre": 30, "text": "LATE"})
    interrupted("escape-after-output-began", lambda: p.submit("Interrupt me after the output began"),
                {"text": "STREAMED-BEGIN " + "word " * 80 + "STREAMED-END", "slow": 30}, wait_for="STREAMED-BEGIN")

    def several():
        p.paste("Interrupt this prompt\nof several lines\nbefore any output")
        return p.send("\r", "enter")
    interrupted("escape-several-lines", several, {"pre": 30, "text": "LATE"})


    # Text typed while a turn works, in a turn without a tool call.
    hooks_before, mains_before = len(c.hooks()), len(c.api.mains())
    c.api.clear()
    c.api.push({"pre": 7, "text": "FIRST-TURN-DONE"}, {"text": "QUEUED-TURN-DONE"})
    p.submit("A first turn that takes seven seconds")
    working(p)
    time.sleep(1)
    p.type("typed while the turn works")
    p.snap("queued-draft-while-working")
    c.observe("typed-while-working: box before enter", box(p))
    queued_enter = p.send("\r", "enter while the turn works")
    time.sleep(1.2)
    p.snap("queued-after-enter")
    c.observe("typed-while-working: screen after enter", {"box": box(p), "tail": [l for l in p.lines() if l.strip()][-10:]})
    try:
        c.wait_hooks("Stop", len([h for h in c.hooks()[:hooks_before] if h["label"] == "Stop"]) + 2, 40)
    except TimeoutError:
        c.observe("typed-while-working: second Stop", "not seen")
    p.wait_idle()
    p.snap("queued-done")
    rows = lifecycle(c, hooks_before)
    mains = c.api.mains()[mains_before:]
    queued_prompts = [h for h in rows if h["hook"] == "UserPromptSubmit" and h.get("prompt") == "typed while the turn works"]
    require(c, "queue without a tool call: one prompt hook at once, and two Stops",
            len(queued_prompts) == 1 and len([h for h in rows if h["hook"] == "Stop"]) == 2, rows)
    c.observe("typed-while-working (no tool call)", {"hooks": rows, "main_requests": len(mains),
              "queued_text_in_requests": [bool(drv.find_marker(c.api.body(m["n"]), "typed while the turn works")) for m in mains],
              "where": drv.find_marker(c.api.body(mains[-1]["n"]), "typed while the turn works")[:2],
              "enter_to_its_hook": [round(h["t"] - queued_enter, 2) for h in c.hooks("UserPromptSubmit") if h["input"].get("prompt") == "typed while the turn works"]})

    # Text typed while a turn works, in a turn that still makes a tool call.
    hooks_before, mains_before = len(c.hooks()), len(c.api.mains())
    c.api.clear()
    c.api.push(dict(bash("echo a-tool-call-after-the-typing"), pre=6), {"pre": 3, "text": "TOOL-TURN-DONE"}, {"text": "AFTER-QUEUED"})
    stops = len(c.hooks("Stop"))
    p.submit("A turn that calls a tool after six seconds")
    working(p)
    time.sleep(1)
    p.type("typed before the tool call")
    p.send("\r", "enter while the turn works")
    end = time.time() + 40
    while time.time() < end and not (p.idle_box() and len(c.api.mains()) - mains_before >= 2 and time.time() - p.changed > 3):
        time.sleep(0.2)
    p.snap("queued-tool-done")
    mains = c.api.mains()[mains_before:]
    rows = lifecycle(c, hooks_before)
    require(c, "queue with a tool call: the tool call delivers the text inside the turn, with one Stop",
            len([h for h in rows if h["hook"] == "Stop"]) == 1 and
            len([h for h in rows if h["hook"] == "UserPromptSubmit" and h.get("prompt") == "typed before the tool call"]) == 1, rows)
    c.observe("typed-while-working (tool call follows)", {"hooks": rows, "main_requests": len(mains),
              "queued_text_in_requests": [bool(drv.find_marker(c.api.body(m["n"]), "typed before the tool call")) for m in mains],
              "where_first": next((drv.find_marker(c.api.body(m["n"]), "typed before the tool call")[:1] for m in mains
                                   if drv.find_marker(c.api.body(m["n"]), "typed before the tool call")), None)})
    p.wait_idle()

    # /exit typed while a turn works.
    hooks_before = len(c.hooks())
    c.api.clear()
    c.api.push({"pre": 10, "text": "EXIT-TURN-DONE"})
    submitted = p.submit("A turn of ten seconds, during which /exit is typed")
    working(p)
    time.sleep(1)
    p.type("/exit")
    p.snap("exit-typed-while-working")
    entered = p.send("\r", "enter on /exit while the turn works")
    code = p.wait_exit(25)
    c.observe("/exit while a turn works", {"exit_code": code, "seconds_from_enter_to_exit": round(time.time() - entered, 2) if code is not None else None,
              "seconds_from_prompt_to_exit": round(time.time() - submitted, 2), "hooks": lifecycle(c, hooks_before),
              "tail": [l for l in p.lines() if l.strip()][-8:]})
    if code is None:
        p.snap("exit-not-taken")
    require(c, "/exit while a turn works ends the session", ended({"exit_code": code}, lifecycle(c, hooks_before)), code)


@check
def keys_exit_text(c):
    """Q12: /exit typed into a box that already holds other text."""
    p = c.start(mode="default")
    c.api.push({"text": "ANSWER-TO-THE-MIXED-PROMPT"})
    p.type("unsent words of the owner ")
    p.type("/exit")
    p.snap("mixed-draft")
    c.observe("box before enter", box(p))
    p.send("\r", "enter")
    code = p.wait_exit(6)
    p.quiet()
    p.snap("after-enter")
    c.observe("after enter", {"exit_code_within_6s": code, "hooks": lifecycle(c), "main_requests": len(c.api.mains()),
                              "box": box(p)})
    if code is None:
        p.wait_idle()
        c.observe("exit_code", p.exit())


# ---------------------------------------------------------------- the transcript (questions 15 and 16)

class Growth(threading.Thread):
    """Records each change of size of the newest transcript file."""

    def __init__(self, c):
        super().__init__(daemon=True)
        self.c, self.rows, self.running = c, [], True

    def run(self):
        sizes = {}
        root = os.path.join(self.c.config, "projects")
        while self.running:
            try:
                for folder in os.listdir(root):
                    for name in os.listdir(os.path.join(root, folder)):
                        if name.endswith(".jsonl"):
                            size = os.path.getsize(os.path.join(root, folder, name))
                            if sizes.get(name) != size:
                                sizes[name] = size
                                self.rows.append({"t": time.time(), "file": name, "size": size})
            except OSError:
                pass
            time.sleep(0.004)


def transcript_records(c, session):
    root = os.path.join(c.config, "projects")
    for folder in os.listdir(root):
        path = os.path.join(root, folder, session + ".jsonl")
        if os.path.exists(path):
            with open(path) as handle:
                return path, [json.loads(line) for line in handle if line.strip()]
    return None, []


def user_texts(records):
    texts = []
    for record in records:
        message = record.get("message") or {}
        if record.get("type") == "user" and message.get("role") == "user":
            content = message.get("content")
            if isinstance(content, str):
                texts.append(content)
            else:
                texts.extend(part.get("text") for part in content if part.get("type") == "text")
    return texts


@check
def transcript(c):
    """Q15, Q16: the transcript's place and records, its agreement with the hooks, its lateness, and model and mode changes."""
    c.ctl("PermissionRequest", out=ALLOW)
    c.write("tree/work/notes.txt", "The note of the check.\n")
    p = c.start(mode="default")
    growth = Growth(c)
    growth.start()
    session = p.session
    late = []

    def one(name, prompt, responses, paste=False):
        stops = len(c.hooks("Stop"))
        c.api.clear()
        c.api.push(*responses)
        turn(c, p, prompt, paste=paste)
        stop = c.hooks("Stop")[stops]
        done = [h for h in c.hooks("Stop", done=True)][stops]
        time.sleep(2.5)
        after = [row for row in growth.rows if row["t"] > stop["t"]]
        row = {"turn": name, "writes_after_stop_hook_start": len(after),
               "last_write_after_stop_hook_start_ms": round((after[-1]["t"] - stop["t"]) * 1000) if after else None,
               "last_write_after_stop_hook_end_ms": round((after[-1]["t"] - done["t"]) * 1000) if after else None}
        path, records = transcript_records(c, session)
        # When did the file first hold the turn's last assistant record?
        with open(path, "rb") as handle:
            end_offset, position = None, 0
            for line in handle:
                position += len(line)
                if b'"type":"assistant"' in line:
                    end_offset = position
        reached = next((g["t"] for g in growth.rows if g["file"] == os.path.basename(path) and g["size"] >= (end_offset or 0)), None)
        row["last_assistant_record_written_ms_relative_to_stop_hook_start"] = round((reached - stop["t"]) * 1000) if reached else None
        late.append(row)
        submit = [h for h in c.hooks("UserPromptSubmit")][-1]["input"]
        texts = user_texts(records)
        c.observe(f"{name}: prompt of the hook", submit.get("prompt"))
        c.observe(f"{name}: hook prompt is byte-equal to a user record's text", submit.get("prompt") in texts)
        if submit.get("prompt") not in texts:
            c.observe(f"{name}: user texts of the transcript", texts[-3:])
        last_text = None
        for record in records:
            message = record.get("message") or {}
            if record.get("type") == "assistant" and isinstance(message.get("content"), list):
                for part in message["content"]:
                    if part.get("type") == "text":
                        last_text = part["text"]
        c.observe(f"{name}: last_assistant_message equals the last assistant text block",
                  {"equal": stop["input"].get("last_assistant_message") == last_text,
                   "hook": stop["input"].get("last_assistant_message"), "transcript": last_text})
        c.observe(f"{name}: transcript_path of the hook is the file", os.path.realpath(stop["input"].get("transcript_path", "")) == os.path.realpath(path or ""))
        return records

    one("text-tool-text", "Run the tool please",
        [{"text": "Before the tool.", "tool": "Bash", "input": {"command": "echo transcript-check", "description": "Print a word"}},
         {"text": "After the tool. FINAL-ONE"}])
    one("several-lines", "A prompt of the transcript check\nwith a second line\n\tand a third line with a tab", [{"text": "FINAL-TWO"}], paste=True)
    one("file-mention", "Summarise @notes.txt please", [{"text": "FINAL-THREE"}], paste=True)
    one("typed-trailing-space", "A typed prompt with spaces at its end   ", [{"text": "FINAL-FOUR"}])
    c.observe("lateness of the last record", late)

    # A change of model in the terminal.
    path, records = transcript_records(c, session)
    count = len(records)
    p.submit("/model opus")
    time.sleep(2)
    p.quiet()
    if "Switch model?" in p.screen():
        p.snap("model-switch-dialog")
        p.send("\r", "enter, to confirm the switch")
        time.sleep(2)
        p.quiet()
    p.snap("after-model-opus")
    path, records = transcript_records(c, session)
    c.observe("records written by /model opus", [{k: v for k, v in r.items() if k in ("type", "subtype", "content", "model", "mode", "level")} |
                                                 ({"message": r["message"]} if r.get("type") == "user" else {}) for r in records[count:]][:8])
    count = len(records)
    one("after-model-change", "A prompt after the change of model", [{"text": "FINAL-FIVE"}])
    path, records = transcript_records(c, session)
    c.observe("model fields after the change", sorted({(r.get("type"), r.get("requestedModel"), (r.get("message") or {}).get("model"))
                                                      for r in records[count:] if r.get("type") == "assistant"}))
    c.observe("request model after the change", c.api.mains()[-1]["model"])

    # A change of permission mode in the terminal.
    count = len(records)
    footers = [footer(p)]
    for press_number in range(1, 4):
        p.send("\x1b[Z", "shift+tab")
        time.sleep(1.0)
        p.quiet(0.3, 3)
        p.snap(f"shift-tab-{press_number}")
        footers.append(footer(p))
        path, records = transcript_records(c, session)
        c.observe(f"records written by shift+tab {press_number}", [{k: v for k, v in r.items() if k not in ("sessionId", "uuid", "timestamp")}
                                                                   for r in records[count:]][:6])
        count = len(records)
        if press_number == 1:
            one("after-first-shift-tab", "A prompt after one shift+tab", [{"text": "FINAL-SIX"}])
            c.observe("permission_mode of the hooks after one shift+tab",
                      [[h["label"], h["input"].get("permission_mode")] for h in c.hooks()[-4:] if "input" in h])
            path, records = transcript_records(c, session)
            count = len(records)
    c.observe("footers across shift+tab", footers)
    c.observe("status line file", json.load(open(os.path.join(c.config, "lgtm-status.json"))) if os.path.exists(os.path.join(c.config, "lgtm-status.json")) else None)
    c.observe("exit_code", p.exit())
    growth.running = False
    path, records = transcript_records(c, session)
    kinds = {}
    for record in records:
        kind = record.get("type") + ("/" + record["subtype"] if record.get("subtype") else "")
        entry = kinds.setdefault(kind, {"count": 0, "keys": set()})
        entry["count"] += 1
        entry["keys"].update(record.keys())
        message = record.get("message")
        if isinstance(message, dict):
            entry.setdefault("message_keys", set()).update(message.keys())
            if isinstance(message.get("content"), list):
                entry.setdefault("content_types", set()).update(part.get("type") for part in message["content"])
            elif isinstance(message.get("content"), str):
                entry.setdefault("content_types", set()).add("(string)")
    c.observe("record types", {kind: {k: (sorted(v) if isinstance(v, set) else v) for k, v in entry.items()} for kind, entry in kinds.items()})
    c.observe("transcript file", path)
    with open(c.path("transcript-growth.jsonl"), "w") as handle:
        for row in growth.rows:
            handle.write(json.dumps(row) + "\n")


# ---------------------------------------------------------------- the keeper's own forms (issue 1913, part A)

def submitted_case(c, p, name, send, marker=None, created=None, settle=2.5):
    """Send a text as the keeper types it, press Enter, and say what the program made of it."""
    hooks_before, mains_before = len(c.hooks()), len(c.api.mains())
    c.api.clear()
    send()
    p.quiet(0.4, 3)
    p.snap(name + "-draft")
    draft = box(p)
    p.send("\r", "enter")
    time.sleep(settle)
    p.quiet()
    p.snap(name)
    prompts = [h["input"].get("prompt") for h in c.hooks()[hooks_before:] if h["label"] == "UserPromptSubmit"]
    mains = c.api.mains()[mains_before:]
    row = {"box_before_enter": draft, "UserPromptSubmit prompts": prompts,
           "other hooks": [h["label"] for h in c.hooks()[hooks_before:] if h["label"] != "UserPromptSubmit"],
           "main_requests": len(mains)}
    if marker:
        row["marker_reached_the_model_as"] = [place.get("around") for m in mains
                                              for place in drv.find_marker(c.api.body(m["n"]), marker)][:1]
    if created:
        row["command_ran"] = os.path.exists(os.path.join(c.work, created))
    c.observe(name, row)
    if not p.idle_box():
        c.observe(name + ": screen tail", [l for l in p.lines() if l.strip()][-8:])
        p.send("\x1b", "escape, to leave what is open")
        time.sleep(1)
    clear_box(c, p)
    return row


@check
def command_forms(c):
    """Point 3: which form of a text that begins with ! or / the program reads as plain text."""
    c.ctl("PermissionRequest", out=ALLOW)
    p = c.start(mode="default")
    cases = [
        ("bare-bang", lambda: p.type("!echo bare > bare.txt"), "echo bare", "bare.txt"),
        ("space-bang", lambda: p.type(" !echo space > space.txt"), "echo space", "space.txt"),
        ("line-feed-bang", lambda: p.paste("\n!echo linefeed > linefeed.txt"), "echo linefeed", "linefeed.txt"),
        ("space-bang-lines", lambda: p.paste(" !echo spacelines > spacelines.txt\nthe second line"), "echo spacelines", "spacelines.txt"),
        ("line-feed-bang-lines", lambda: p.paste("\n!echo lflines > lflines.txt\nthe second line"), "echo lflines", "lflines.txt"),
        ("bang-four-lines", lambda: p.paste("!echo four > four.txt\nline two\nline three\nline four"), "echo four", "four.txt"),
        ("bang-long-line", lambda: p.type("!echo long > long.txt # " + "word " * 200, 1.5), "echo long", "long.txt"),
        ("space-slash", lambda: p.type(" /cost"), "/cost", None),
        ("line-feed-slash", lambda: p.paste("\n/cost"), "/cost", None),
        ("space-slash-lines", lambda: p.paste(" /no-such-command-7q4 with words\nthe second line"), "/no-such-command-7q4", None),
        ("line-feed-slash-lines", lambda: p.paste("\n/no-such-command-7q4 with words\nthe second line"), "/no-such-command-7q4", None),
        ("fixed-first-line-bang", lambda: p.paste("Message:\n!echo fixed > fixed.txt"), "echo fixed", "fixed.txt"),
        ("tab-bang", lambda: p.type("\t!echo tab > tab.txt"), "echo tab", "tab.txt"),
    ]
    for name, send, marker, created in cases:
        c.api.push({"text": f"ANSWER-{name}"})
        submitted_case(c, p, name, send, marker, created)
    c.observe("exit_code", p.exit())


@check
def command_forms_more(c):
    """Point 3: more forms for a text of one line that begins with /, and wrapped texts that begin with ! or /."""
    c.ctl("PermissionRequest", out=ALLOW)
    p = c.start(mode="default")
    four = "\nline two\nline three\nline four"
    cases = [
        ("space-line-feed-slash", lambda: p.paste(" \n/cost"), "/cost", None),
        ("two-line-feeds-slash", lambda: p.paste("\n\n/cost"), "/cost", None),
        ("fixed-first-line-slash", lambda: p.paste("Message:\n/cost"), "/cost", None),
        ("fixed-first-line-slash-known-arg", lambda: p.paste("Message:\n/model opus"), "/model opus", None),
        ("space-bang-four-lines", lambda: p.paste(" !echo sfour > sfour.txt" + four), "echo sfour", "sfour.txt"),
        ("space-slash-four-lines", lambda: p.paste(" /cost" + four), "/cost", None),
        ("fixed-first-line-bang-four-lines", lambda: p.paste("Message:\n!echo ffour > ffour.txt" + four), "echo ffour", "ffour.txt"),
        ("space-bang-long-line", lambda: p.type(" !echo slong > slong.txt # " + "word " * 200, 1.5), "echo slong", "slong.txt"),
        ("space-slash-long-line", lambda: p.type(" /cost " + "word " * 200, 1.5), "/cost", None),
        ("fixed-first-line-slash-long", lambda: p.paste("Message:\n/cost " + "word " * 200), "/cost", None),
    ]
    for name, send, marker, created in cases:
        c.api.push({"text": f"ANSWER-{name}"})
        submitted_case(c, p, name, send, marker, created)
    c.observe("exit_code", p.exit())


@check
def first_characters(c):
    """Point 5 of 2026-12-06: which first characters the editor reads as a command or a mode, and which forms make them a prompt."""
    c.ctl("PermissionRequest", out=ALLOW)
    p = c.start(mode="default")
    four = "\nline two\nline three\nline four"
    cases = []
    # Each first character, pasted as one line and as four lines, with a word that marks the text.
    for index, first in enumerate("!/#?&@%$>:*-~+=|\\."):
        word = f"FIRSTCHAR{index:02d}"
        cases.append((f"one-line-{index:02d}", first + f"echo {word} > {word}.txt", word, f"{word}.txt"))
        cases.append((f"four-lines-{index:02d}", first + f"echo {word}B > {word}B.txt" + four, word + "B", f"{word}B.txt"))
    # Forms of a text that begins with / or !, each pasted as one bracketed paste.
    cases += [
        ("slash-backslash", "\\/cost SLASHBACK", "SLASHBACK", None),
        ("slash-nbsp", " /cost SLASHNBSP", "SLASHNBSP", None),
        ("slash-double", "//cost SLASHDOUBLE", "SLASHDOUBLE", None),
        ("slash-unknown-command", "/no-such-command-7q4 SLASHUNKNOWN", "SLASHUNKNOWN", None),
        ("slash-path", "/etc/hostname SLASHPATH is a file", "SLASHPATH", None),
        ("slash-long", "/cost SLASHLONG " + "word " * 200, "SLASHLONG", None),
        ("slash-two-lines", "/cost SLASHTWO\nthe second line", "SLASHTWO", None),
        ("space-slash-two-lines", " /cost SLASHSPACETWO\nthe second line", "SLASHSPACETWO", None),
        ("space-bang", " !echo BANGSPACE > bangspace.txt", "BANGSPACE", "bangspace.txt"),
        ("space-bang-two-lines", " !echo BANGSPACETWO > bangspacetwo.txt\nthe second line", "BANGSPACETWO", "bangspacetwo.txt"),
        ("bang-backslash", "\\!echo BANGBACK > bangback.txt", "BANGBACK", "bangback.txt"),
    ]
    for name, text, word, created in cases:
        c.api.push({"text": f"ANSWER-{name}"})
        row = submitted_case(c, p, name, lambda: p.paste(text, 1.2 if len(text) > 300 else 0.5), word, created)
        c.observe(name + ": an ordinary prompt", len(row["UserPromptSubmit prompts"]) == 1 and row["main_requests"] >= 1
                  and not row.get("command_ran"))
        if p.poll() is not None:
            c.observe(name + ": the program ended", p.status)
            break
    if p.poll() is None:
        c.observe("exit_code", p.exit())


def require(c, key, holds, detail=None):
    """Record a requirement of LGTM Studio's keeper on the program, and fail the check when it does not hold."""
    c.observe(key, {"holds": bool(holds), "detail": detail})
    if not holds:
        raise AssertionError(f"{key}: {json.dumps(detail, ensure_ascii=False)[:400]}")


def keeper_hidden(ch):
    """Whether the keeper drops a character as invisible, as nativeHidden does: format characters,
    variation selectors and the default-ignorable letters (enough for the texts of these checks)."""
    o = ord(ch)
    return (unicodedata.category(ch) == "Cf" or 0xFE00 <= o <= 0xFE0F or 0xE0100 <= o <= 0xE01EF or 0x180B <= o <= 0x180F
            or o in (0x34F, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x3164, 0xFFA0, 0x1107F, 0x16FE4))


def keeper_prompt(text):
    """What the keeper types for a message, as newNativePrompt in
    src/client/internal/runner/interactive.go makes it: the text with no control or invisible
    character and a tab as four spaces, with a guarded leading ! or / and a space after a literal
    focus-report suffix. An empty text gives no prompt."""
    text = text.replace("\u2028", "\n").replace("\u2029", "\n")
    text = "".join(ch for ch in text if ch in "\n\t" or not (ord(ch) < 32 or ord(ch) == 127 or 0x80 <= ord(ch) < 0xa0 or keeper_hidden(ch)))
    text = text.replace("\t", "    ").rstrip("\n").lstrip("\n")
    if not text.strip():
        return ""
    if text.startswith("!"):
        text = " " + text
    else:
        rest = text.lstrip()
        if rest.startswith("/"):
            text = text[:len(text) - len(rest)] + "\\" + rest
    if text.endswith(("[I", "[O")):
        text += " "
    return text


def keeper_input(text):
    """The bytes that the keeper types for a message: its prompt as one bracketed paste."""
    prompt = keeper_prompt(text)
    return "\x1b[200~" + prompt + "\x1b[201~" if prompt else ""


def keeper_unwrapped(reported):
    """The text of a prompt inside the program's one wrapper of a pasted block, or the prompt as it
    is, as nativeUnwrapped in src/client/internal/runner/interactive.go returns it."""
    m = re.fullmatch(r'\n\n<pasted_content id="([0-9a-f]{4})">\n(.*)\n</pasted_content id="\1">\n', reported, re.S)
    return m.group(2) if m else reported


def keeper_receipt_in(reported, typed):
    """Compare the literal prompt forms that the keeper sends and the pinned program reports."""
    if not typed or reported is None:
        return False
    escaped = re.sub(r'<(?!\\)(?=[^A-Za-z0-9_<>-]*(?i:pasted[_-]content)(?![A-Za-z0-9_-]))', r'<\\', typed)
    unwrapped = keeper_unwrapped(reported)
    if unwrapped != reported:
        return unwrapped == escaped
    return reported == escaped.rstrip(" \t\n\v\f\r\xa0\u1680\u2000\u2001\u2002\u2003\u2004\u2005"
                                      "\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")


def empty_box(p):
    rows = box(p)
    return rows is not None and [r.strip() for r in rows] in (["❯"], ["❯", ""])


def keeper_exit(c, p, gap=1.5, limit=20):
    """Close the program as the keeper does (typeExit in interactive_session.go): one Ctrl+C on a
    draft, no second one until the screen showed an empty or idle box again and the gap passed,
    then /exit, also while a turn works."""
    pressed, last = [], 0.0
    end = time.time() + limit
    while time.time() < end:
        if p.poll() is not None:
            break
        if empty_box(p):
            p.type("/exit", 0.3)
            p.send("\r", "enter on /exit")
            break
        if box(p) is not None and time.time() - last >= gap and "again to exit" not in p.screen():
            last = p.send("\x03", "one ctrl+c, to discard the draft")
            pressed.append(round(last, 2))
        time.sleep(0.1)
    code = p.wait_exit(20)
    return {"ctrl_c_presses": len(pressed), "seconds_between_presses": [round(b - a, 2) for a, b in zip(pressed, pressed[1:])],
            "exit_code": code}


@check
def keeper_forms(c):
    """Points 1 and 3: messages in the keeper's form reach the model as text, with nothing added, one prompt hook each, and run nothing."""
    c.ctl("PermissionRequest", out=ALLOW)
    p = c.start(mode="default")
    cases = [
        # A lead's opening input, its goal, a blank line and the phase's steps, as the program's
        # first prompt (finding 9 of the second review).
        ("goal-and-steps", 'Import the records. Keep the word pasted_content, and the text <pasted_content id="ab12">, as they are.\n\n'
         "Steps:\n1. Read the plan.\n2. Write the code.\n3. Run the tests.", "Run the tests.", None),
        ("literal-prompt", r"  Keep src\notes and <pasted_content> and </pasted_content>." + "  ",
         r"src\notes", None),
        ("wrapped-literal-prompt", "first\nsecond\nthird\n" + r"Keep src\notes and <pasted_content>." + "  ",
         r"src\notes", None),
        ("focus-in-suffix", "Use the value arr[I", "arr[I", None),
        ("focus-out-suffix", "Use the value arr[O", "arr[O", None),
        ("four-lines", "line 1\nline 2\nline 3\nline 4", "line 4", None),
        ("long-line", "long " + "word " * 180 + "END-LONG", "END-LONG", None),
        ("pasted-tabs", "first line\n\tsecond line begins with a tab\nthird\tline", "second line begins", None),
        ("typed-tab", "col1\tcol2 after a typed tab", "col2 after a typed tab", None),
        ("bang", "!echo kbang > kbang.txt", "echo kbang", "kbang.txt"),
        ("slash", "/cost", "/cost", None),
        ("space-slash", "  /model opus", "/model opus", None),
        ("tab-bang", "\t!echo ktab > ktab.txt", "echo ktab", "ktab.txt"),
        ("bang-four-lines", "!echo kfour > kfour.txt\nline two\nline three\nline four", "echo kfour", "kfour.txt"),
        ("slash-long", "/cost " + "word " * 200, "/cost", None),
        ("byte-order-mark-exit", "\ufeff/exit", "/exit", None),
        ("zero-width-bang", "\u200b!echo kzero > kzero.txt", "echo kzero", "kzero.txt"),
        ("line-feed-exit", "\n/exit", "/exit", None),
    ]
    rows = {}
    for name, text, marker, created in cases:
        c.api.push({"text": f"ANSWER-{name}"})
        data = keeper_input(text)
        row = submitted_case(c, p, name, lambda: p.type(data, 1.2 if len(data) > 300 else 0.5), marker, created)
        row["typed"] = keeper_prompt(text)
        rows[name] = row
        if p.poll() is not None:
            c.observe(name + ": the program ended", p.status)
            break
    holds = {name: len(r["UserPromptSubmit prompts"]) == 1 and keeper_receipt_in(r["UserPromptSubmit prompts"][0], r["typed"])
             and r["main_requests"] >= 1 and bool(r.get("marker_reached_the_model_as")) and not r.get("command_ran")
             for name, r in rows.items()}
    require(c, "each message reached the model as text in the keeper's form, with nothing added, once, and ran nothing",
            len(rows) == len(cases) and all(holds.values()), holds)
    opening = rows.get("goal-and-steps", {})
    named = (opening.get("UserPromptSubmit prompts") or [None])[0]
    _, records = transcript_records(c, p.session)
    require(c, "the opening input with the literal tag name reached the transcript as the hook named it, and its turn stopped",
            named is not None and keeper_receipt_in(named, opening.get("typed")) and named in user_texts(records)
            and "Stop" in opening.get("other hooks", []),
            {"hook": named, "transcript_user_texts": user_texts(records)[:1], "other hooks": opening.get("other hooks")})
    if p.poll() is None:
        c.observe("exit_code", p.exit())


def ended(result, hooks):
    """Whether the program ended with its SessionEnd hook of /exit."""
    return result["exit_code"] is not None and any(h["hook"] == "SessionEnd" and h.get("reason") == "prompt_input_exit" for h in hooks)


@check
def close_idle_draft(c):
    """Point 4: the close of an idle program whose box holds a draft of several rows: one Ctrl+C, then /exit."""
    p = c.start(mode="default")
    hooks_before = len(c.hooks())
    p.paste("an owner's draft\nof three\nrows")
    p.quiet(0.4, 3)
    draft = box(p)
    result = keeper_exit(c, p)
    p.snap("closed")
    hooks = lifecycle(c, hooks_before)
    require(c, "idle draft: one Ctrl+C, then /exit ends the session", result["ctrl_c_presses"] == 1 and ended(result, hooks),
            {"box_before": draft, **result, "hooks": hooks})


@check
def close_working_draft(c):
    """Point 4: the close during a turn while the box holds a draft: Ctrl+C interrupts and keeps it, a later one discards it."""
    p = c.start(mode="default")
    c.api.push({"pre": 30, "text": "LATE"})
    hooks_before = len(c.hooks())
    p.submit("A turn that the close interrupts")
    working(p)
    time.sleep(0.5)
    p.type("a draft typed during the turn")
    draft = box(p)
    result = keeper_exit(c, p)
    p.snap("closed")
    hooks = lifecycle(c, hooks_before)
    require(c, "working draft: two Ctrl+C at least 0.8 seconds apart, then /exit ends the session",
            result["ctrl_c_presses"] == 2 and all(gap >= 0.8 for gap in result["seconds_between_presses"]) and ended(result, hooks),
            {"box_before": draft, **result, "hooks": hooks})


@check
def close_working_empty(c):
    """Point 4: the close during a turn with an empty box: /exit at once, with no Ctrl+C."""
    p = c.start(mode="default")
    c.api.push({"pre": 30, "text": "LATE"})
    hooks_before = len(c.hooks())
    p.submit("A turn that /exit ends")
    working(p)
    time.sleep(0.5)
    result = keeper_exit(c, p)
    hooks = lifecycle(c, hooks_before)
    require(c, "working, empty box: /exit ends the session with no Ctrl+C", result["ctrl_c_presses"] == 0 and ended(result, hooks),
            {**result, "hooks": hooks})


@check
def restored_long_prompt(c):
    """Points 1 and 4: a long prompt that an interrupt before any output puts back in the box, and one Ctrl+C on it."""
    p = c.start(mode="default")
    c.api.push({"pre": 30, "text": "LATE"})
    p.type(keeper_input("line 1\nline 2\nline 3\nline 4"), 0.5)
    p.send("\r", "enter")
    working(p)
    time.sleep(0.5)
    p.send("\x1b", "escape before any output, as a cancel does")
    p.wait(lambda _: p.idle_box(), 15, "the editor after the interrupt")
    p.quiet()
    p.snap("restored")
    restored = box(p)
    time.sleep(1.0)
    p.send("\x03", "one ctrl+c, as ClearRestoredInput does")
    try:
        # The program shows its notice for 0.8 seconds before it draws the editor again.
        p.wait(lambda _: box(p) not in (None, restored), 5, "the editor after the ctrl+c")
    except TimeoutError:
        pass
    p.quiet(0.4, 3)
    p.snap("cleared")
    after = box(p)
    require(c, "restored long prompt: drawn as its placeholder, and one Ctrl+C empties the box",
            restored is not None and any(re.fullmatch(r"❯\s*\[Pasted text #\d+ \+3 lines\]\s*", row) for row in restored)
            and after is not None and [r.strip() for r in after] in (["❯"], ["❯", ""]) and p.poll() is None,
            {"box_after_interrupt": restored, "box_after_ctrl_c": after, "alive": p.poll() is None})
    time.sleep(1.0)
    c.observe("exit_code", p.exit())


@check
def dialog_close(c):
    """Point 5: the screen around the close of permission dialogs inside one turn (see screen-states.txt)."""
    # A hook that answers after two seconds lets the program's dialog show, and its answer closes it.
    c.ctl("PermissionRequest", out=ALLOW, sleep=2)
    p = c.start(mode="default")
    c.api.push(bash("touch dialog-one.txt"), bash("touch dialog-two.txt"), {"text": "DIALOGS-DONE"})
    stops = len(c.hooks("Stop"))
    p.submit("Run two commands that ask")
    c.wait_hooks("Stop", stops + 1, 60)
    p.wait_idle()
    p.snap("done")
    created = [os.path.exists(os.path.join(c.work, name)) for name in ("dialog-one.txt", "dialog-two.txt")]
    require(c, "both commands ran after their dialogs", all(created), created)
    c.observe("exit_code", p.exit())
    # The screen's requirement is checked on the replay of the recording (screen_requirements).


# ---------------------------------------------------------------- the delivery receipt (issue 1992)

class Records(threading.Thread):
    """Records each new transcript record of every session file with the time at which it appeared."""

    def __init__(self, c):
        super().__init__(daemon=True)
        self.c, self.rows, self.running = c, [], True

    def run(self):
        offsets = {}
        root = os.path.join(self.c.config, "projects")
        while self.running:
            try:
                for folder in os.listdir(root):
                    for name in os.listdir(os.path.join(root, folder)):
                        if not name.endswith(".jsonl"):
                            continue
                        path = os.path.join(root, folder, name)
                        with open(path, "rb") as handle:
                            handle.seek(offsets.get(path, 0))
                            data = handle.read()
                        complete = data[:data.rfind(b"\n") + 1]
                        offsets[path] = offsets.get(path, 0) + len(complete)
                        now = time.time()
                        for line in complete.splitlines():
                            try:
                                self.rows.append({"t": now, "file": name[:8], "record": json.loads(line)})
                            except ValueError:
                                pass
            except OSError:
                pass
            time.sleep(0.01)

    def naming(self, marker):
        """The records whose text names the marker: their time, type, promptId and the text's form."""
        found = []
        for row in self.rows:
            record = row["record"]
            texts = [t for t in drv.texts_of(record) if marker in t]
            if texts:
                found.append({"t": row["t"], "type": record.get("type"), "subtype": record.get("subtype"),
                              "attachment": (record.get("attachment") or {}).get("type"),
                              "promptId": record.get("promptId"), "isMeta": record.get("isMeta"),
                              "origin": record.get("origin"), "promptSource": record.get("promptSource"),
                              "text": texts[0][:300]})
        return found


def hook_rows(c, since=0):
    """The hooks after an index, with their time, the prompt identifier and the prompt."""
    return [{"t": round(h["t"], 3), "hook": h["label"], "prompt_id": h["input"].get("prompt_id"),
             "prompt": h["input"].get("prompt")} for h in c.hooks()[since:]]


def relative(rows, zero):
    return [{**row, "t": round(row["t"] - zero, 3)} for row in rows]


def request_texts(c, marker, mains_before=0):
    """Where a marker reached the substitute: the request numbers and the text around it."""
    return [{"request": m["n"], "places": [{k: place.get(k) for k in ("role", "part_type", "around")}
                                            for place in drv.find_marker(c.api.body(m["n"]), marker)]}
            for m in c.api.mains()[mains_before:] if drv.find_marker(c.api.body(m["n"]), marker)]


@check
def receipt_probe(c):
    """Issue 1992, step 1: where the program first names a prompt's identifier, what a prompt hook may change, and a marker line."""
    c.ctl("PermissionRequest", out=ALLOW)
    p = c.start(mode="default")
    records = Records(c)
    records.start()

    def idle(name, marker, text, hook_out=None, paste=True):
        """One prompt at idle, with the marker in its text and the prompt hook steered by hook_out."""
        c.ctl("UserPromptSubmit", out=hook_out)
        hooks_before, mains_before = len(c.hooks()), len(c.api.mains())
        stops = len(c.hooks("Stop"))
        c.api.clear()
        c.api.push({"text": f"ANSWER-{name}"})
        if paste:
            p.paste(text)
        else:
            p.type(text)
        entered = p.send("\r", "enter")
        try:
            c.wait_hooks("Stop", stops + 1, 30)
        except TimeoutError:
            c.observe(name + ": no Stop", True)
        time.sleep(1.5)
        p.quiet()
        p.snap(name)
        c.ctl("UserPromptSubmit")
        row = {"hooks": relative(hook_rows(c, hooks_before), entered), "records": relative(records.naming(marker), entered),
               "requests": request_texts(c, marker, mains_before), "box_after": box(p)}
        c.observe(name, row)
        if not p.idle_box():
            p.send("\x1b", "escape, to leave what is open")
            time.sleep(1)
        clear_box(c, p)
        return row

    # A marker line of its own before the text, typed as a bracketed paste (the keeper's form of a
    # text of several lines), and the same marker at the start of one typed line.
    first = idle("idle-marker-line", "[r 7f3a9c2e]", "[r 7f3a9c2e]\nSay the idle word")
    named = [h for h in first["hooks"] if h["hook"] == "UserPromptSubmit"]
    stop = [h for h in first["hooks"] if h["hook"] == "Stop"]
    user = [r for r in first["records"] if r["type"] == "user"]
    c.observe("idle: the prompt hook names the marker line byte for byte, with the prompt identifier of the turn's Stop and record",
              {"hook_prompt_exact": bool(named) and named[0]["prompt"] == "[r 7f3a9c2e]\nSay the idle word",
               "same_id_in_stop": bool(named and stop) and named[0]["prompt_id"] == stop[-1]["prompt_id"],
               "same_id_in_record": bool(named and user) and named[0]["prompt_id"] == user[0]["promptId"],
               "record_text_exact": bool(user) and user[0]["text"] == "[r 7f3a9c2e]\nSay the idle word"})
    idle("idle-marker-inline", "[r 1b2c3d4e]", "[r 1b2c3d4e] Say the inline word", paste=False)
    idle("idle-marker-wrapped", "[r 2c3d4e5f]", "[r 2c3d4e5f]\nline 1\nline 2\nline 3\nline 4")

    # What the output of a prompt hook does to what the model receives.
    idle("hook-additional-context", "[r 3d4e5f60]", "[r 3d4e5f60]\nSay the context word",
         hook_out={"hookSpecificOutput": {"hookEventName": "UserPromptSubmit", "additionalContext": "CONTEXT-FROM-HOOK"}})
    c.observe("hook-additional-context: where the context reached the model", request_texts(c, "CONTEXT-FROM-HOOK"))
    idle("hook-plain-stdout", "[r 4e5f6071]", "[r 4e5f6071]\nSay the plain word", hook_out="PLAIN-STDOUT-FROM-HOOK\n")
    c.observe("hook-plain-stdout: where the text reached the model", request_texts(c, "PLAIN-STDOUT-FROM-HOOK"))
    idle("hook-unknown-prompt-field", "[r 5f607182]", "[r 5f607182]\nSay the original word",
         hook_out={"hookSpecificOutput": {"hookEventName": "UserPromptSubmit", "updatedPrompt": "REPLACED-PROMPT",
                                          "prompt": "REPLACED-PROMPT"}})
    c.observe("hook-unknown-prompt-field: the replacement reached the model", request_texts(c, "REPLACED-PROMPT"))
    idle("hook-block-suppress", "[r 60718293]", "[r 60718293]\nSay the blocked word",
         hook_out={"decision": "block", "reason": "BLOCK-REASON",
                   "hookSpecificOutput": {"hookEventName": "UserPromptSubmit", "suppressOriginalPrompt": True}})
    c.observe("hook-block-suppress: the reason reached the model", request_texts(c, "BLOCK-REASON"))

    def queued(name, markers, responses, escape_after=None):
        """A turn, and prompts with markers typed and submitted while it works."""
        hooks_before, mains_before = len(c.hooks()), len(c.api.mains())
        c.api.clear()
        c.api.push(*responses)
        entered = p.submit(f"The running turn of {name}")
        working(p)
        time.sleep(1)
        for marker in markers:
            p.paste(f"{marker}\nThe queued prompt {marker}")
            p.send("\r", "enter while the turn works")
            time.sleep(0.8)
        p.snap(name + "-queued")
        if escape_after is not None:
            time.sleep(escape_after)
            p.send("\x1b", "escape during the turn")
            time.sleep(2.5)
            p.snap(name + "-after-escape")
        end = time.time() + 45
        while time.time() < end and not (p.idle_box() and time.time() - p.changed > 3):
            time.sleep(0.2)
        time.sleep(1.5)
        p.snap(name + "-done")
        row = {"hooks": relative(hook_rows(c, hooks_before), entered),
               "records": {m: relative(records.naming(m), entered) for m in markers},
               "requests": {m: request_texts(c, m, mains_before) for m in markers}, "box_after": box(p)}
        c.observe(name, row)
        if not p.idle_box() or box(p) not in (None,) and not empty_box(p):
            clear_box(c, p)
        return row

    queued("queued-no-tool", ["[r 8293a4b5]"], [{"pre": 7, "text": "FIRST-DONE"}, {"text": "QUEUED-DONE"}])
    queued("queued-tool", ["[r 93a4b5c6]"], [dict(bash("echo a-tool-after-the-queue"), pre=6), {"pre": 2, "text": "TOOL-TURN-DONE"},
                                             {"text": "AFTER"}])
    queued("queued-two", ["[r a4b5c6d7]", "[r b5c6d7e8]"], [{"pre": 8, "text": "FIRST-OF-TWO"}, {"text": "QUEUED-ONE"},
                                                             {"text": "QUEUED-TWO"}])
    queued("queued-escape", ["[r c6d7e8f9]"], [{"pre": 30, "text": "LATE"}, {"text": "AFTER-ESCAPE"}], escape_after=1)
    records.running = False
    if p.poll() is None:
        c.observe("exit_code", p.exit())


class Keeper:
    """The keeper's delivery as interactive_session.go makes it (decision of 2026-12-06): it holds the
    owner's keys from the moment it pastes until the program's prompt hook names the text, or until
    the deadline, pastes the text as it is, waits nativeSubmitPause, writes the Return, and then
    writes the keys that it held, in order."""

    PAUSE, DEADLINE = 0.5, 10.0

    def __init__(self, c, p):
        self.c, self.p, self.holds = c, p, []

    def deliver(self, text, owner_keys=(), owner_at=0.1):
        """Deliver a text; owner_keys are written by the owner owner_at seconds after the paste, and
        the keeper holds them. Returns the receipt hook, the hold's length and the keys' times."""
        typed = keeper_prompt(text)
        before = len(self.c.hooks())
        start = self.p.send(keeper_input(text), "the keeper's paste, which begins the hold")
        held = list(owner_keys)
        time.sleep(self.PAUSE)
        returned = self.p.send("\r", "the keeper's Return")
        receipt, end = None, time.time() + self.DEADLINE
        while receipt is None and time.time() < end:
            for h in self.c.hooks()[before:]:
                if h["label"] == "UserPromptSubmit" and h["t"] >= returned and keeper_receipt_in(h["input"].get("prompt"), typed):
                    receipt = h
                    break
            time.sleep(0.005)
        released = time.time()
        written = [self.p.send(key, "an owner's key that the hold kept back") for key in held]
        hold = {"from_paste": round(released - start, 3), "from_return": round(released - returned, 3),
                "receipt_after_return": round(receipt["t"] - returned, 3) if receipt else None}
        self.holds.append(hold)
        return {"typed": typed, "receipt": receipt, "hold": hold, "owner_keys_at": [round(t - start, 3) for t in written]}


@check
def keeper_receipt(c):
    """The receipt without a marker (decision of 2026-12-06): idle, a long paste, the owner's keys held during the delivery, and deliveries that the program queues."""
    c.ctl("PermissionRequest", out=ALLOW)
    p = c.start(mode="default")
    records = Records(c)
    records.start()
    keeper = Keeper(c, p)

    def stop_after(count, timeout=45):
        c.wait_hooks("Stop", count, timeout)
        time.sleep(1.5)

    # At idle, the prompt hook during the hold names the text as it was pasted, with nothing added,
    # and its identifier is the identifier of the turn's record and of its Stop.
    for name, text in (("idle", "Say the idle word."),
                       ("four-lines", "line 1\nline 2\nline 3\nline 4 FOURLINES"),
                       ("long-line", "long " + "word " * 180 + "LONGLINE")):
        stops = len(c.hooks("Stop"))
        hooks_before = len(c.hooks())
        c.api.clear()
        c.api.push({"text": f"ANSWER-{name}"})
        result = keeper.deliver(text)
        stop_after(stops + 1)
        rows = hook_rows(c, hooks_before)
        prompts = [h for h in rows if h["hook"] == "UserPromptSubmit"]
        user = [r for r in records.rows if r["record"].get("type") == "user" and r["record"].get("promptId") == (prompts[0]["prompt_id"] if prompts else None)
                and not r["record"].get("isMeta")]
        stop = [h for h in rows if h["hook"] == "Stop"]
        typed = result["typed"]
        require(c, f"{name}: the prompt hook during the hold is the receipt, and the program names the text with nothing added",
                result["receipt"] is not None and len(prompts) == 1 and keeper_unwrapped(prompts[0]["prompt"]) == typed
                and bool(user) and stop and stop[-1]["prompt_id"] == prompts[0]["prompt_id"]
                and any(keeper_unwrapped(t) == typed for r in user for t in drv.texts_of(r["record"])),
                {"hold": result["hold"], "hooks": rows, "records": len(user)})
        clear_box(c, p)

    # The owner's keys during the hold wait, and reach the program right after the receipt, in
    # order: the delivery is the prompt, and the owner's keys are a draft in the box after it.
    stops = len(c.hooks("Stop"))
    hooks_before = len(c.hooks())
    c.api.clear()
    c.api.push({"pre": 3, "text": "ANSWER-HELD"})
    result = keeper.deliver("Say the held word.", owner_keys=("owner ", "keys ", "in order"))
    p.quiet(0.4, 3)
    draft = box(p)
    stop_after(stops + 1)
    prompts = [h for h in hook_rows(c, hooks_before) if h["hook"] == "UserPromptSubmit"]
    require(c, "owner keys typed during the hold reach the program after the delivery, in order, and stay a draft",
            result["receipt"] is not None and len(prompts) == 1 and prompts[0]["prompt"] == result["typed"]
            and draft is not None and any("owner keys in order" in row for row in draft)
            and all(t >= result["hold"]["from_paste"] for t in result["owner_keys_at"]),
            {"hold": result["hold"], "owner_keys_at": result["owner_keys_at"], "box": draft, "prompts": prompts})
    clear_box(c, p)

    # Queued behind a running turn with no tool call: each prompt hook carries the running turn's
    # identifier and the text; each record has an identifier of its own and the text; the last Stop
    # names the last one.
    hooks_before = len(c.hooks())
    c.api.clear()
    c.api.push({"pre": 8, "text": "RUNNING-DONE"}, {"text": "QUEUED-DONE"})
    p.submit("The running turn of the receipt check")
    working(p)
    time.sleep(1)
    queued = [keeper.deliver(f"The queued delivery {n}.") for n in ("QONE", "QTWO")]
    end = time.time() + 45
    while time.time() < end and not (p.idle_box() and time.time() - p.changed > 3):
        time.sleep(0.2)
    time.sleep(1.5)
    rows = hook_rows(c, hooks_before)
    prompts = [h for h in rows if h["hook"] == "UserPromptSubmit"]
    stop = [h for h in rows if h["hook"] == "Stop"]
    running = prompts[0]["prompt_id"] if prompts else None
    own = {q["typed"]: [r["record"] for r in records.rows if r["record"].get("type") == "user"
                        and r["record"].get("promptSource") == "queued" and q["typed"] in drv.texts_of(r["record"])] for q in queued}
    ids = [own[q["typed"]][0].get("promptId") if len(own[q["typed"]]) == 1 else None for q in queued]
    require(c, "queued, each delivery's hook names its text with the running turn's identifier, its record has an identifier of its own, and the last Stop names the last",
            len(prompts) == 3 and all(h["prompt_id"] == running for h in prompts)
            and [h["prompt"] for h in prompts[1:]] == [q["typed"] for q in queued] and all(q["receipt"] for q in queued)
            and None not in ids and len({running, *ids}) == 3 and bool(stop) and stop[-1]["prompt_id"] == ids[-1],
            {"hooks": rows, "record_ids": ids, "holds": [q["hold"] for q in queued]})
    clear_box(c, p)

    # Queued behind a running turn with a tool call: the tool result takes the delivery into the
    # turn, and the transcript's queued_command record names the text.
    hooks_before = len(c.hooks())
    c.api.clear()
    c.api.push(dict(bash("echo a-tool-after-the-queue"), pre=6), {"pre": 2, "text": "TOOL-TURN-DONE"}, {"text": "AFTER"})
    p.submit("The running turn with a tool call")
    working(p)
    time.sleep(1)
    absorbed = keeper.deliver("The delivery beside a tool result QTOOL.")
    end = time.time() + 45
    while time.time() < end and not (p.idle_box() and time.time() - p.changed > 3):
        time.sleep(0.2)
    time.sleep(1.5)
    rows = hook_rows(c, hooks_before)
    attachments = [r["record"] for r in records.rows if r["record"].get("type") == "attachment"
                   and (r["record"].get("attachment") or {}).get("type") == "queued_command"
                   and keeper_receipt_in((r["record"].get("attachment") or {}).get("prompt"), absorbed["typed"])]
    tools = [h for h in rows if h["hook"] == "PostToolUse" and absorbed["receipt"] and h["t"] > absorbed["receipt"]["t"] - 1]
    require(c, "queued beside a tool result, the hook names the text, a PostToolUse follows the Return, and one queued_command record names the text",
            absorbed["receipt"] is not None and len(attachments) == 1 and bool(tools) and len([h for h in rows if h["hook"] == "Stop"]) == 1,
            {"hooks": rows, "attachments": len(attachments), "hold": absorbed["hold"]})
    clear_box(c, p)

    # A turn begins between the keeper's look at the screen and its Return: the owner's prompt was
    # submitted just before the paste. The owner's hook names another text, and the keeper's hook
    # then names the delivery's text with the running turn's identifier, as a queued prompt.
    hooks_before = len(c.hooks())
    c.api.clear()
    c.api.push({"pre": 5, "text": "OWNER-DONE"}, {"text": "RACED-DONE"})
    p.type("The owner's prompt just before the paste", 0.3)
    p.send("\r", "the owner's Enter")
    raced = keeper.deliver("The delivery that the program queues RACED.")
    end = time.time() + 45
    while time.time() < end and not (p.idle_box() and time.time() - p.changed > 3):
        time.sleep(0.2)
    time.sleep(1.5)
    rows = hook_rows(c, hooks_before)
    prompts = [h for h in rows if h["hook"] == "UserPromptSubmit"]
    own = [r["record"] for r in records.rows if r["record"].get("type") == "user" and r["record"].get("promptSource") == "queued"
           and raced["typed"] in drv.texts_of(r["record"])]
    require(c, "a turn that began before the Return: the owner's hook names another text, and the delivery is queued with a record of its own",
            len(prompts) == 2 and prompts[0]["prompt"] != raced["typed"] and prompts[1]["prompt"] == raced["typed"]
            and prompts[0]["prompt_id"] == prompts[1]["prompt_id"] and len(own) == 1 and own[0].get("promptId") != prompts[0]["prompt_id"],
            {"hooks": rows, "records": [{k: r.get(k) for k in ("promptId", "promptSource")} for r in own]})
    c.observe("the hold's lengths, in seconds", keeper.holds)
    records.running = False
    if p.poll() is None:
        c.observe("exit_code", p.exit())


def screen_requirements(names):
    """Check the requirements on LGTM Studio's screen reader against the replays of the recordings
    (screen-states.txt), and record a failure in the run's result. In dialog_close, an idle, empty
    editor that the reader draws while the turn works never lasts screen.Settle (0.1 seconds), so a
    settled reading of the reader never ends the turn early. Only the last reading of the turn is idle."""
    failed = 0
    for name in names:
        if name != "dialog_close":
            continue
        result_path = os.path.join(drv.RUNS, name, "result.json")
        states_path = os.path.join(drv.RUNS, name, "screen-states.txt")
        problem = None
        try:
            with open(states_path) as handle:
                lines = [line.split(None, 1) for line in handle if line.strip()]
            enter = next(i for i, (_, rest) in enumerate(lines) if rest.startswith("KEYS \"\\r\""))
            done = next(i for i, (_, rest) in enumerate(lines) if rest.startswith("SNAP done"))
            states = [(float(t), rest) for t, rest in lines[enter + 1:done] if rest.startswith("state=")]
            settled = [round(states[i + 1][0] - t, 2) for i, (t, rest) in enumerate(states[:-1])
                       if rest.startswith("state=idle input=empty") and states[i + 1][0] - t >= 0.1]
            if not states or not states[-1][1].startswith("state=idle"):
                problem = "the turn did not end on an idle editor"
            elif settled:
                problem = f"idle readings inside the turn lasted {settled} seconds"
        except (OSError, StopIteration, ValueError) as error:
            problem = f"the replay could not be read: {type(error).__name__}"
        try:
            with open(result_path) as handle:
                result = json.load(handle)
        except OSError:
            continue
        result["observations"]["screen: no settled idle reading inside the turn"] = {"holds": problem is None, "detail": problem}
        if problem:
            failed += 1
            result["observations"]["check_failed"] = f"screen: {problem}"
        with open(result_path, "w") as handle:
            json.dump(result, handle, indent=1)
    return 1 if failed else 0


def main():
    names = sys.argv[1:]
    if not names or names == ["list"]:
        for name, function in CHECKS.items():
            print(f"{name}: {function.__doc__.strip().splitlines()[0]}")
        return 0
    screen = names[:1] == ["--screen"]
    if screen:
        names = names[1:]
    unknown = [name for name in names if name not in CHECKS]
    if unknown or len(set(names)) != len(names):
        # A name becomes the path of the check's run folder, so only the table's names, once each.
        print(f"checks.py: unknown or repeated checks: {' '.join(unknown) or 'a repeated name'}", file=sys.stderr)
        return 2
    if screen:
        return screen_requirements(names)
    drv.isolate()
    failed = 0
    for name in names:
        c = drv.Check(name)
        print(f"[{name}] start", flush=True)
        try:
            CHECKS[name](c)
        except Exception as error:  # a check that fails keeps its evidence
            failed += 1
            c.observe("check_failed", f"{type(error).__name__}: {error}")
            traceback.print_exc()
            for index, program in enumerate(c.sessions):
                try:
                    program.snap(f"at-failure-{index + 1}")
                except Exception:
                    pass
        finally:
            c.finish()
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
