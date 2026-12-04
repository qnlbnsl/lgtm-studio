"""Offline checks for the interactive run mode preflight."""

import json
import os
from pathlib import Path
import tempfile
import unittest

import capture
import interactive


FIXTURE = interactive.FIXTURES / "observations.jsonl"


def recorded():
    return [json.loads(line) for line in FIXTURE.read_text().splitlines()]


class ScreenTest(unittest.TestCase):
    def test_control_sequences_are_removed(self):
        data = b"\x1b[?2004h\x1b[1;32m\xe2\x9d\xaf \x1b[0mReply\x1b]0;title\x07 PLUM\r\n"
        self.assertEqual(interactive.flat(interactive.screen_text(data)), "❯ReplyPLUM")

    def test_split_words_still_match(self):
        screen = interactive.screen_text(b"Reply with \x1b[2Cexactly the single wo\x1b[1Crd PLUM")
        self.assertIn(interactive.flat(interactive.PROMPTS["native-start"]), interactive.flat(screen))


class HookTest(unittest.TestCase):
    def test_hook_is_summarised_with_its_label(self):
        record = {"session_id": "abc", "hook_event_name": "SessionStart", "source": "resume",
                  "transcript_path": "/somewhere/abc.jsonl"}
        self.assertEqual(interactive.summarise_hook(record, {"abc": "session-1"}),
                         {"event": "hook", "hook": "SessionStart", "session": "session-1", "source": "resume"})
        self.assertEqual(interactive.summarise_hook(dict(record, session_id="other"), {})["session"], "unknown")

    def test_a_run_reads_only_hooks_written_after_it_started(self):
        with tempfile.TemporaryDirectory() as directory:
            hooks = Path(directory) / "hooks.jsonl"
            hooks.write_text(json.dumps({"hook_event_name": "SessionStart", "source": "startup"}) + "\n")
            run = interactive.Native(["/bin/sh", "-c", "exit 0"], directory, {"PATH": os.defpath}, hooks, 5)
            try:
                with hooks.open("a") as output:
                    output.write(json.dumps({"hook_event_name": "SessionStart", "source": "resume"}) + "\n")
                    output.write(json.dumps({"hook_event_name": "UserPromptSubmit"}) + "\n")
                collected = []
                found = run.until_hook({"SessionStart"}, collected)
                self.assertEqual(found["source"], "resume")
                # A record that arrived in the same read as the match waits for the next wait.
                self.assertEqual(run.until_hook({"UserPromptSubmit"}, collected)["hook_event_name"], "UserPromptSubmit")
                self.assertEqual(len(collected), 2)
            finally:
                run.kill()


class TranscriptTest(unittest.TestCase):
    def test_only_preflight_prompts_and_api_errors_are_counted(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "session.jsonl"
            lines = [
                {"type": "user", "sessionId": "a", "message": {"role": "user", "content": interactive.PROMPTS["recovery"]}},
                {"type": "user", "sessionId": "a", "isMeta": True, "message": {"role": "user", "content": "caveat"}},
                {"type": "user", "sessionId": "a", "message": {"role": "user", "content": [
                    {"type": "text", "text": "<system-reminder>private</system-reminder>"},
                    {"type": "text", "text": interactive.PROMPTS["give-back"]}]}},
                {"type": "assistant", "sessionId": "a", "isApiErrorMessage": True, "message": {"role": "assistant"}},
            ]
            path.write_text("\n".join(json.dumps(line) for line in lines) + "\nnot json\n")
            self.assertEqual(interactive.transcript_summary(path), {
                "prompts": [interactive.PROMPTS["recovery"], interactive.PROMPTS["give-back"]],
                "apiErrors": 1, "sessions": 1})


class CheckTest(unittest.TestCase):
    def test_recorded_fixture_passes(self):
        lines = interactive.check(recorded())
        self.assertTrue(all(line.endswith(": yes") for line in lines[1:]), lines)

    def test_missing_idle_fails(self):
        observations = [entry for entry in recorded()
                        if not (entry.get("phase") == "recovery" and entry.get("hook") in interactive.IDLE_EVENTS)]
        self.assertIn("idle detected: no", interactive.check(observations))

    def test_a_fresh_session_on_recovery_fails(self):
        observations = [dict(entry, source="startup") if entry.get("phase") == "recovery" and entry.get("hook") == "SessionStart"
                        else entry for entry in recorded()]
        self.assertIn("recovered on the same session: no", interactive.check(observations))


class SeedTest(unittest.TestCase):
    def test_native_command_and_settings_carry_no_key(self):
        command = interactive.native_command(Path("/pinned/claude"), "s", resume=True)
        self.assertEqual(command[1:3], ["--resume", "s"])
        settings = json.loads(command[command.index("--settings") + 1])
        self.assertEqual(settings["apiKeyHelper"], 'printf %s "$LGTM_PREFLIGHT_KEY"')
        self.assertEqual(set(settings["hooks"]), set(interactive.HOOK_EVENTS))
        self.assertEqual(interactive.profile_seed(Path("/w"))["projects"], {"/w": {"hasTrustDialogAccepted": True}})

    def test_fixture_holds_no_scratch_path(self):
        for path in interactive.FIXTURES.iterdir():
            text = path.read_text()
            self.assertNotIn("lgtm-preflight-", text, path.name)
            self.assertNotIn(str(Path.home()), text, path.name)
            self.assertNotRegex(text, r"sk-ant-[A-Za-z0-9]", path.name)


if __name__ == "__main__":
    unittest.main()
