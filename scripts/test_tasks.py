#!/usr/bin/env python3
"""Verify task ownership and concurrent claims without changing the real board."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

TOOL = Path(__file__).with_name("tasks.py")


class TasksTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        (self.root / "docs").mkdir()
        self.state = self.root / "docs/TASKS.json"
        tasks = [
            {"id": "A", "scope": ["kernel/main.go"], "depends": []},
            {"id": "B", "scope": ["kernel"], "depends": []},
            {"id": "C", "scope": ["internal/dtb"], "depends": []},
            {"id": "D", "scope": ["kernel"], "depends": ["A"]},
            {"id": "V", "scope": ["build"], "depends": [], "reusable": True},
        ]
        for task in tasks:
            task.update(title=task["id"], status="waiting" if task["depends"] else "ready", owner=None, note="")
        self.state.write_text(json.dumps({"updated_at": "test", "tasks": tasks, "history": []}), encoding="utf-8")

    def command(self, action, task=None, owner=None, note="test", evidence=None):
        command = [sys.executable, str(TOOL), action]
        if task:
            command.append(task)
        command += ["--workspace", str(self.root)]
        if owner:
            command += ["--owner", owner, "--note", note]
        if evidence:
            command += ["--evidence", evidence]
        return command

    def run_tool(self, *args, **kwargs):
        return subprocess.run(self.command(*args, **kwargs), capture_output=True, env={**os.environ, "PYTHONUTF8": "1"})

    def task(self, name):
        return next(t for t in json.loads(self.state.read_text(encoding="utf-8"))["tasks"] if t["id"] == name)

    def test_concurrent_claim_has_one_winner(self):
        command1 = self.command("claim", "A", "W1")
        command2 = self.command("claim", "A", "W2")
        with subprocess.Popen(command1, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as p1, subprocess.Popen(command2, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as p2:
            p1.communicate(timeout=15)
            p2.communicate(timeout=15)
            self.assertEqual(sorted([p1.returncode, p2.returncode]), [0, 1])
        self.assertIn(self.task("A")["owner"], ["W1", "W2"])
        self.assertFalse((self.root / ".coordination.lock").exists())

    def test_overlapping_scope_rejected_and_independent_scope_allowed(self):
        self.assertEqual(self.run_tool("claim", "A", "W1").returncode, 0)
        self.assertEqual(self.run_tool("claim", "B", "W2").returncode, 1)
        self.assertEqual(self.run_tool("claim", "C", "W2").returncode, 0)

    def test_dependency_requires_real_completion(self):
        self.assertEqual(self.run_tool("claim", "D", "W2").returncode, 1)
        self.assertEqual(self.run_tool("claim", "A", "W1").returncode, 0)
        self.assertEqual(self.run_tool("done", "A", "W1").returncode, 1)
        self.assertEqual(self.run_tool("done", "A", "W1", evidence="unit and QEMU tests passed").returncode, 0)
        self.assertEqual(self.task("D")["status"], "ready")
        self.assertEqual(self.run_tool("claim", "D", "W2").returncode, 0)

    def test_wrong_owner_cannot_change_occupied_task(self):
        self.run_tool("claim", "A", "W1")
        before = self.state.read_bytes()
        for action in ["note", "release", "block", "done"]:
            self.assertEqual(self.run_tool(action, "A", "W2", evidence="fake").returncode, 1)
            self.assertEqual(self.state.read_bytes(), before)

    def test_block_keeps_ownership_and_release_allows_new_owner(self):
        self.run_tool("claim", "A", "W1")
        self.assertEqual(self.run_tool("block", "A", "W1", note="waiting for hardware").returncode, 0)
        self.assertEqual(self.run_tool("claim", "B", "W2").returncode, 1)
        self.assertEqual(self.run_tool("release", "A", "W1", note="handoff: incomplete trap changes").returncode, 0)
        self.assertEqual(self.run_tool("claim", "A", "W2").returncode, 0)

    def test_verification_lock_is_reusable(self):
        self.assertEqual(self.run_tool("claim", "V", "W1").returncode, 0)
        self.assertEqual(self.run_tool("done", "V", "W1", evidence="passed").returncode, 1)
        self.assertEqual(self.run_tool("claim", "V", "W2").returncode, 1)
        self.assertEqual(self.run_tool("release", "V", "W1").returncode, 0)
        self.assertEqual(self.run_tool("claim", "V", "W2").returncode, 0)

    def test_existing_lock_does_not_get_stolen(self):
        lock = self.root / ".coordination.lock"
        lock.write_text("another process", encoding="utf-8")
        before = self.state.read_bytes()
        self.assertEqual(self.run_tool("claim", "A", "W1").returncode, 1)
        self.assertEqual(self.state.read_bytes(), before)
        self.assertEqual(lock.read_text(encoding="utf-8"), "another process")

    def test_board_can_be_rebuilt_from_state(self):
        self.assertEqual(self.run_tool("claim", "C", "W2", note="接口已确定").returncode, 0)
        board = self.root / "TODO.md"
        board.unlink()
        self.assertEqual(self.run_tool("render").returncode, 0)
        text = board.read_text(encoding="utf-8")
        self.assertIn("接口已确定", text)
        self.assertIn("W2", text)

    def test_deferred_is_visible_but_never_automatically_claimed(self):
        data=json.loads(self.state.read_text(encoding="utf-8"))
        next(t for t in data["tasks"] if t["id"]=="D")["status"]="deferred"
        data["direction"]="当前交付：可用内核，后续课程不再必做"
        self.state.write_text(json.dumps(data,ensure_ascii=False),encoding="utf-8")
        self.assertEqual(self.run_tool("claim","A","W1").returncode,0)
        self.assertEqual(self.run_tool("done","A","W1",evidence="validated").returncode,0)
        self.assertEqual(self.task("D")["status"],"deferred")
        self.assertEqual(self.run_tool("claim","D","W2").returncode,1)
        board=(self.root/"TODO.md").read_text(encoding="utf-8")
        self.assertIn("本期不做",board)
        self.assertLess(board.index(data["direction"]),board.index("## 进行中"))


if __name__ == "__main__":
    unittest.main()
