"""文件操作确认桥的成功、拒绝和停止路径。"""

import threading
import unittest

from workspace_bridge import WorkspaceBridge, WorkspaceCancelled
from workspace_tools import checked_action


class TestWorkspaceBridge(unittest.TestCase):
    def test_approval_result_returns_to_waiting_tool(self):
        bridge = WorkspaceBridge()
        stop = threading.Event()
        events = []
        values = []
        worker = threading.Thread(target=lambda: values.append(bridge.request(
            "task", "chat", "list", {"path": "."}, events.append, stop, timeout=2)))
        worker.start()
        self.assertTrue(self._wait_event(events))
        request = events[0]
        self.assertTrue(bridge.resolve("task", request["request_id"], {"entries": []}))
        worker.join(2)
        self.assertEqual(values, [{"entries": []}])
        self.assertFalse(bridge.resolve("task", request["request_id"], {}))

    def test_stop_interrupts_pending_confirmation(self):
        bridge = WorkspaceBridge()
        stop = threading.Event()
        events = []
        errors = []
        def run():
            try:
                bridge.request("task", "chat", "read", {}, events.append, stop, timeout=2)
            except WorkspaceCancelled as error:
                errors.append(error)
        worker = threading.Thread(target=run)
        worker.start()
        self.assertTrue(self._wait_event(events))
        stop.set()
        worker.join(2)
        self.assertEqual(len(errors), 1)

    def test_tool_requires_hash_for_write(self):
        with self.assertRaises(ValueError):
            checked_action({"operation": "write", "path": "a.txt", "purpose": "生成",
                            "content": "hello"})
        self.assertEqual(checked_action({"operation": "write", "path": "a.txt",
                                        "purpose": "生成", "content": "hello",
                                        "expected_sha256": None})["content"], "hello")

    def test_project_run_only_accepts_fixed_actions(self):
        accepted = checked_action({"operation": "run", "path": "demo", "purpose": "启动项目",
                                   "runtime": "node", "run_action": "start"})
        self.assertEqual(accepted["run_action"], "start")
        with self.assertRaises(ValueError):
            checked_action({"operation": "run", "path": "demo", "purpose": "运行命令",
                            "runtime": "node", "run_action": "start", "command": "powershell"})
        with self.assertRaises(ValueError):
            checked_action({"operation": "run", "path": "demo", "purpose": "启动项目",
                            "runtime": "python", "run_action": "start"})

    def test_terminal_requires_exact_command_and_timeout(self):
        valid = {"operation": "terminal", "path": ".", "purpose": "检查版本",
                 "command": "$PSVersionTable.PSVersion", "timeout_seconds": 10}
        self.assertEqual(checked_action(valid)["command"], valid["command"])
        for invalid in ({"timeout_seconds": True}, {"timeout_seconds": 181},
                        {"command": " "}, {"extra": "unexpected"}):
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                checked_action({**valid, **invalid})

    @staticmethod
    def _wait_event(events):
        for _ in range(100):
            if events:
                return True
            threading.Event().wait(0.01)
        return False
