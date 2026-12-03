"""后台日志的密钥清理和轮转，不读取真实聊天或密钥。"""
import logging
import tempfile
import unittest
from pathlib import Path
from logging.handlers import RotatingFileHandler
from backend_logging import LogStream, redact


class TestBackendLogging(unittest.TestCase):
    def test_redaction_handles_keys_split_across_writes(self):
        self.assertNotIn("sk-abcdefgh12345", redact("Bearer sk-abcdefgh12345"))
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "backend.log"
            handler = RotatingFileHandler(path, maxBytes=300, backupCount=2, encoding="utf-8")
            stream = LogStream(handler, None, logging.ERROR)
            stream.write("API_KEY=sk-abcdefgh")
            stream.write("12345\n错误已出现\n")
            stream.flush()
            text = path.read_text(encoding="utf-8")
            self.assertNotIn("sk-abcdefgh12345", text)
            self.assertIn("错误已出现", text)
            for number in range(15):
                stream.write(f"第 {number} 次运行：" + "x" * 30 + "\n")
            stream.flush()
            self.assertTrue(path.with_name("backend.log.1").exists())
            handler.close()

    def test_closed_gui_console_does_not_prevent_file_logging(self):
        class ClosedConsole:
            def write(self, _text):
                raise OSError("console unavailable")

            def flush(self):
                raise OSError("console unavailable")

        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "backend.log"
            handler = RotatingFileHandler(path, encoding="utf-8")
            stream = LogStream(handler, ClosedConsole(), logging.INFO)
            stream.write("已启动\n")
            stream.flush()
            self.assertIn("已启动", path.read_text(encoding="utf-8"))
            handler.close()
