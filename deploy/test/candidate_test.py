"""Fast regressions for the Linux candidate launcher. Run with python3 deploy/test/candidate_test.py."""

import os
from pathlib import Path
import runpy
import subprocess
import tempfile
import unittest
from unittest.mock import patch


launcher = runpy.run_path("scripts/candidate")
scope = launcher["main"].__globals__


class CandidateTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.folder = self.root / "lgtm-c-123456789abc"
        self.folder.mkdir(mode=0o700)

    def test_change_during_build(self):
        # Real Git, with stand-ins for the expensive compile and bundle steps.
        for change in ["edit", "commit"]:
            with self.subTest(change=change), patch.dict(scope, ROOT=self.root):
                env = launcher["clean_env"](self.folder)
                def git(*args):
                    subprocess.run(["git", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid",
                                    *args], cwd=self.root, env=env, check=True, stdout=subprocess.DEVNULL)
                git("init", "-q")
                (self.root / ".gitignore").write_text(self.folder.name + "/\n")
                git("add", ".gitignore")
                git("commit", "--allow-empty", "-qm", "before")
                def run(cmd, *args, **kwargs):
                    if cmd[0] == "git":
                        return launcher["run"](cmd, *args, cwd=self.root, **kwargs)
                    if cmd[0] == "go":
                        Path(env["GOCACHE"]).mkdir(exist_ok=True)
                    if "--input-type=module" in cmd:
                        if change == "edit":
                            (self.root / "index.html").write_text("changed")
                        else:
                            git("commit", "--allow-empty", "-qm", "after")
                with patch.dict(scope, run=run), patch("shutil.which", side_effect=lambda name: name):
                    with self.assertRaisesRegex(ValueError, "changed during the build"):
                        launcher["build"](self.folder, env, subprocess.DEVNULL, os.getppid())
                (self.root / "index.html").unlink(missing_ok=True)

    def test_swap_before_rename(self):
        with patch.dict(scope, BASE=self.root):
            (self.folder / launcher["MARK"]).write_text(launcher["mark"](self.folder))
            rename = os.rename
            def swap(src, dst):
                if src == self.folder:
                    rename(src, self.root / "original")
                    self.folder.mkdir(mode=0o700)
                    (self.folder / "unrelated").write_text("keep")
                rename(src, dst)
            with patch("os.rename", side_effect=swap):
                with self.assertRaises((ValueError, OSError)):
                    launcher["control"](self.folder, "remove")
            self.assertEqual((self.folder / "unrelated").read_text(), "keep")

    def test_partial_removal_can_be_retried(self):
        with patch.dict(scope, BASE=self.root):
            (self.folder / launcher["MARK"]).write_text(launcher["mark"](self.folder))
            (self.folder / "data").mkdir()
            with patch("shutil.rmtree", side_effect=PermissionError):
                with self.assertRaises(PermissionError):
                    launcher["control"](self.folder, "remove")
            launcher["control"](self.folder, "remove")
            self.assertFalse(self.folder.exists())


if __name__ == "__main__":
    unittest.main()
