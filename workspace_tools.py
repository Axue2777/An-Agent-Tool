"""模型只能提出工作文件夹操作；实际读写由桌面进程审批执行。"""

WORKSPACE_TOOL = {
    "type": "function",
    "function": {
        "name": "workspace_action",
        "description": "在当前聊天选中的项目（未选时为工作文件夹）内搜索、读改和生成文件，或安装依赖、运行命令。每次都需要用户确认。路径使用相对路径。",
        "parameters": {
            "type": "object",
            "properties": {
                "operation": {"type": "string", "enum": [
                    "list", "search", "read", "write", "mkdir", "move", "copy", "delete", "save_artifact", "run", "terminal"]},
                "path": {"type": "string", "description": "相对工作文件夹的路径；列根目录时填 ."},
                "purpose": {"type": "string", "description": "向用户说明本次操作的用途"},
                "content": {"type": "string", "description": "写入文本时的完整文件内容"},
                "destination": {"type": "string", "description": "移动或复制时的目标相对路径"},
                "artifact_url": {"type": "string", "description": "保存聊天成果时的工具返回地址"},
                "offset": {"type": "integer", "description": "分段读取文件的起始字符位置"},
                "query": {"type": "string", "description": "search 时要查找的文字，按字面内容搜索项目代码"},
                "expected_sha256": {"type": ["string", "null"], "description": "写入前读取到的原文件校验值；新文件填 null"},
                "runtime": {"type": "string", "enum": ["node", "python"], "description": "运行项目使用的环境"},
                "run_action": {"type": "string", "enum": ["install", "start", "test", "status", "stop"]},
                "entry": {"type": "string", "description": "仅 Python 启动需要，项目目录中的 .py 文件名"},
                "command": {"type": "string", "description": "终端中要执行的完整 PowerShell 命令，先给用户预览"},
                "timeout_seconds": {"type": "integer", "description": "终端命令超时，1 到 180 秒"},
            },
            "required": ["operation", "path", "purpose"],
            "additionalProperties": False,
        },
    },
}


def checked_action(args):
    if not isinstance(args, dict) or not isinstance(args.get("operation"), str) \
            or not isinstance(args.get("path"), str) \
            or not isinstance(args.get("purpose"), str) \
            or not args["purpose"].strip() or len(args["purpose"]) > 300:
        raise ValueError("文件操作需要 operation、path 和简短用途")
    operation = args["operation"]
    if operation not in {"list", "search", "read", "write", "mkdir", "move", "copy",
                         "delete", "save_artifact", "run", "terminal"}:
        raise ValueError("不支持的文件操作")
    allowed = {"operation", "path", "purpose"}
    if operation == "search":
        allowed.add("query")
        if not isinstance(args.get("query"), str) or not 1 <= len(args["query"].strip()) <= 120:
            raise ValueError("搜索文字须为 1 到 120 个字符")
    if operation == "write":
        allowed.update({"content", "expected_sha256"})
        if not isinstance(args.get("content"), str) or len(args["content"].encode("utf-8")) > 500_000:
            raise ValueError("文本内容必须是字符串且不超过 500 KB")
        expected = args.get("expected_sha256")
        if "expected_sha256" not in args or (expected is not None and (
                not isinstance(expected, str) or len(expected) != 64
                or any(character not in "0123456789abcdef" for character in expected))):
            raise ValueError("写入需要原文件校验值；新文件填 null")
    if operation in {"move", "copy"}:
        allowed.add("destination")
        if not isinstance(args.get("destination"), str):
            raise ValueError("移动或复制需要目标路径")
    if operation == "save_artifact":
        allowed.add("artifact_url")
        if not isinstance(args.get("artifact_url"), str):
            raise ValueError("保存成果需要 artifact_url")
    if operation == "read":
        allowed.add("offset")
        if not isinstance(args.get("offset", 0), int) or isinstance(args.get("offset", 0), bool) \
                or args.get("offset", 0) < 0:
            raise ValueError("读取偏移量无效")
    if operation == "run":
        allowed.update({"runtime", "run_action", "entry"})
        if args.get("runtime") not in {"node", "python"} or args.get("run_action") not in {
                "install", "start", "test", "status", "stop"}:
            raise ValueError("项目运行环境或操作无效")
        if args["runtime"] == "python" and args["run_action"] == "start":
            if not isinstance(args.get("entry"), str):
                raise ValueError("Python 启动需要 entry 文件名")
        elif "entry" in args:
            raise ValueError("只有 Python 启动可以指定 entry")
    if operation == "terminal":
        allowed.update({"command", "timeout_seconds"})
        command = args.get("command")
        timeout = args.get("timeout_seconds")
        if not isinstance(command, str) or not command.strip() or len(command) > 2000 or "\0" in command:
            raise ValueError("终端命令必须为 1 到 2000 字符")
        if not isinstance(timeout, int) or isinstance(timeout, bool) or not 1 <= timeout <= 180:
            raise ValueError("终端命令超时须为 1 到 180 秒")
    if set(args) - allowed:
        raise ValueError("文件操作包含多余参数")
    return args
