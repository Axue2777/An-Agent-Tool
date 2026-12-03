"""流式聊天与桌面文件确认之间的一次性请求桥。"""
from threading import Event, Lock
from time import monotonic
from uuid import uuid4


class WorkspaceCancelled(Exception):
    pass


class WorkspaceBridge:
    def __init__(self):
        self._lock = Lock()
        self._pending = {}

    def request(self, task_id, conversation_id, operation, arguments,
                on_event, stop_event, timeout=600):
        request_id = str(uuid4())
        entry = {"task_id": task_id, "event": Event(), "result": None}
        with self._lock:
            self._pending[request_id] = entry
        try:
            on_event({"type": "workspace_request", "task_id": task_id,
                      "request_id": request_id, "conversation_id": str(conversation_id),
                      "operation": operation, "arguments": arguments})
            deadline = monotonic() + timeout
            while not entry["event"].wait(0.2):
                if stop_event.is_set():
                    raise WorkspaceCancelled("用户停止文件操作")
                if monotonic() >= deadline:
                    return {"error": "等待文件操作确认超时"}
            return entry["result"]
        finally:
            with self._lock:
                self._pending.pop(request_id, None)

    def resolve(self, task_id, request_id, result):
        with self._lock:
            entry = self._pending.get(request_id)
            if entry is None or entry["task_id"] != task_id or entry["event"].is_set():
                return False
            entry["result"] = result
            entry["event"].set()
            return True
