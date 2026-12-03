"""把安装版后端的终端输出写入可轮转的本机日志。"""

import logging
import re
import sys
from logging.handlers import RotatingFileHandler
from threading import RLock
from runtime_paths import DATA_ROOT


def redact(text):
    """隐藏常见凭据格式，避免异常正文里的密钥直接进入日志。"""
    text = re.sub(r"(?i)(Bearer\s+)[A-Za-z0-9._~+/=-]+", r"\1[已隐藏]", text)
    text = re.sub(r"(?i)\b(?:sk|id)-[A-Za-z0-9_-]{8,}", "[已隐藏]", text)
    text = re.sub(r"(?i)((?:api[_-]?key|token|secret|password)\s*[=:]\s*)[^\s,;]+",
                  r"\1[已隐藏]", text)
    return text


class LogStream:
    """按完整行记录，跨 write 调用拼接后再隐藏敏感内容。"""
    encoding = "utf-8"
    errors = "replace"

    def __init__(self, handler, original, level):
        self.handler = handler
        self.original = original
        self.level = level
        self.pending = ""
        self.lock = RLock()

    def _record(self, line):
        if not line:
            return
        record = logging.LogRecord("agent-backend", self.level, "", 0,
                                   redact(line), (), None)
        self.handler.handle(record)

    def write(self, text):
        if not isinstance(text, str):
            text = str(text)
        with self.lock:
            if self.original:
                try:
                    self.original.write(text)
                except (OSError, ValueError):
                    # GUI 启动时控制台句柄可能不存在，文件日志仍应继续写入。
                    pass
            self.pending += text
            while "\n" in self.pending:
                line, self.pending = self.pending.split("\n", 1)
                self._record(line.rstrip("\r"))
            if len(self.pending) > 65536:
                self._record(self.pending)
                self.pending = ""
        return len(text)

    def flush(self):
        with self.lock:
            if self.pending:
                self._record(self.pending)
                self.pending = ""
            self.handler.flush()
            if self.original:
                try:
                    self.original.flush()
                except (OSError, ValueError):
                    pass

    def isatty(self):
        return False

    def writable(self):
        return True


def install_backend_logging():
    folder = DATA_ROOT / "logs"
    folder.mkdir(parents=True, exist_ok=True)
    path = folder / "backend.log"
    handler = RotatingFileHandler(path, maxBytes=2_000_000,
                                  backupCount=3, encoding="utf-8")
    handler.setFormatter(logging.Formatter("%(asctime)s %(levelname)s %(message)s"))
    sys.stdout = LogStream(handler, sys.stdout, logging.INFO)
    sys.stderr = LogStream(handler, sys.stderr, logging.ERROR)
    print(f"后台日志位置：{path}")
    return path
