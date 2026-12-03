"""把模型生成的多文件项目保存为可审核的项目清单和 ZIP。"""

import io
import json
import re
from uuid import uuid4
from zipfile import ZipFile, ZIP_DEFLATED

from chat_records import RECORDS


PROJECT_TOOL = {
    "type": "function",
    "function": {
        "name": "create_project",
        "description": "按用户需求创建一个包含多个源代码文件的全新项目，返回 ZIP 下载地址和文件清单。只创建新项目，不修改现有项目。",
        "parameters": {
            "type": "object",
            "properties": {
                "project_name": {"type": "string", "description": "新项目文件夹名称"},
                "files": {
                    "type": "array",
                    "items": {
                        "type": "object",
                        "properties": {
                            "path": {"type": "string", "description": "项目内相对路径，例如 src/App.vue"},
                            "content": {"type": "string", "description": "完整 UTF-8 文件内容"},
                        },
                        "required": ["path", "content"],
                        "additionalProperties": False,
                    },
                },
            },
            "required": ["project_name", "files"],
            "additionalProperties": False,
        },
    },
}


BEGIN_PROJECT_TOOL = {
    "type": "function", "function": {
        "name": "begin_project",
        "description": "开始一个可跨多轮聊天继续的大项目，返回 draft_id。",
        "parameters": {"type": "object", "properties": {
            "project_name": {"type": "string"},
            "planned_files": {"type": "array", "items": {"type": "string"}},
        }, "required": ["project_name", "planned_files"], "additionalProperties": False},
    },
}
ADD_PROJECT_FILES_TOOL = {
    "type": "function", "function": {
        "name": "add_project_files",
        "description": "向项目草稿分批添加完整源代码文件；每批最多 30 个，累计最多 200 个。",
        "parameters": {"type": "object", "properties": {
            "draft_id": {"type": "string"},
            "files": PROJECT_TOOL["function"]["parameters"]["properties"]["files"],
        }, "required": ["draft_id", "files"], "additionalProperties": False},
    },
}
FINISH_PROJECT_TOOL = {
    "type": "function", "function": {
        "name": "finish_project",
        "description": "完成已分批生成的项目草稿，产生 ZIP 和可保存到工作文件夹的清单。",
        "parameters": {"type": "object", "properties": {
            "draft_id": {"type": "string"},
        }, "required": ["draft_id"], "additionalProperties": False},
    },
}
PROJECT_CHANGES_TOOL = {
    "type": "function", "function": {
        "name": "propose_project_changes",
        "description": "为本轮已获用户批准读取的现有项目提出完整文件内容；只生成改动预览，桌面端另行确认才写入。",
        "parameters": {"type": "object", "properties": {
            "project_name": {"type": "string"},
            "files": {"type": "array", "items": {"type": "object", "properties": {
                "path": {"type": "string"}, "content": {"type": ["string", "null"]},
                "before_sha256": {"type": ["string", "null"]},
            }, "required": ["path", "content", "before_sha256"],
                "additionalProperties": False}},
        }, "required": ["project_name", "files"], "additionalProperties": False},
    },
}


_INVALID_SEGMENT = re.compile(r'[<>:"|?*/\\\x00-\x1f]')
_WINDOWS_DEVICE = re.compile(r"^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\.|$)", re.I)


def valid_part(part):
    return (bool(part) and part not in {".", ".."} and len(part) <= 100
            and part.casefold() != ".git"
            and not part.endswith((".", " ")) and not _INVALID_SEGMENT.search(part)
            and not _WINDOWS_DEVICE.match(part))


def valid_relative_path(value):
    if not isinstance(value, str) or len(value) > 240 or value.startswith("/"):
        return False
    return all(valid_part(part) for part in value.split("/"))


def _validated_files(project_name, files, *, min_files=1, max_files=30,
                     max_total=500_000):
    if not isinstance(project_name, str) or not valid_part(project_name):
        raise ValueError("项目名称无效，请使用普通文件夹名")
    if not isinstance(files, list) or not min_files <= len(files) <= max_files:
        raise ValueError(f"文件数量需在 {min_files} 到 {max_files} 之间")
    cleaned, seen, total = [], set(), 0
    for item in files:
        if not isinstance(item, dict) or set(item) != {"path", "content"}:
            raise ValueError("每个项目文件必须包含 path 和 content")
        path, content = item["path"], item["content"]
        if not valid_relative_path(path) or not isinstance(content, str):
            raise ValueError("项目文件路径或内容无效")
        folded = path.casefold()
        if folded in seen:
            raise ValueError("项目文件路径重复")
        if any(folded.startswith(other + "/") or other.startswith(folded + "/")
               for other in seen):
            raise ValueError("项目文件与目录重名")
        seen.add(folded)
        size = len(content.encode("utf-8"))
        if size > 100_000:
            raise ValueError(f"文件 {path} 超过 100 KB")
        total += size
        if total > max_total:
            raise ValueError("项目总内容超过限制")
        cleaned.append({"path": path, "content": content})
    return cleaned


def create_project(project_name, files, conversation_id, *, max_files=30,
                   max_total=500_000):
    """只写入聊天成果区；桌面工作文件夹仍需用户查看清单并批准。"""
    cleaned = _validated_files(project_name, files, min_files=2,
                               max_files=max_files, max_total=max_total)

    archive = io.BytesIO()
    with ZipFile(archive, "w", ZIP_DEFLATED) as zip_file:
        for item in cleaned:
            zip_file.writestr(f"{project_name}/{item['path']}", item["content"])
    file_id = uuid4()
    folder = RECORDS / str(conversation_id) / "artifacts"
    folder.mkdir(parents=True, exist_ok=True)
    manifest = {"project_name": project_name, "files": cleaned}
    (folder / f"{file_id}.json").write_text(
        json.dumps(manifest, ensure_ascii=False), encoding="utf-8")
    (folder / f"{file_id}.zip").write_bytes(archive.getvalue())
    return {
        "download_url": f"/chat/files/{conversation_id}/{file_id}",
        "manifest_url": f"/chat/projects/{conversation_id}/{file_id}",
        "filename": f"{project_name}.zip",
        "project_name": project_name,
        "files": [item["path"] for item in cleaned],
        "file_count": len(cleaned),
    }


def _draft_path(conversation_id, draft_id):
    from uuid import UUID
    try:
        safe_id = UUID(str(draft_id), version=4)
    except (ValueError, TypeError, AttributeError) as error:
        raise ValueError("项目草稿编号无效") from error
    return RECORDS / str(conversation_id) / "project_drafts" / f"{safe_id}.json"


def begin_project(project_name, planned_files, conversation_id):
    _validated_files(project_name, [], min_files=0)
    if not isinstance(planned_files, list) or not 2 <= len(planned_files) <= 200 \
            or any(not valid_relative_path(path) for path in planned_files) \
            or len({path.casefold() for path in planned_files}) != len(planned_files):
        raise ValueError("请列出 2 到 200 个不重复的计划文件路径")
    folded = [path.casefold() for path in planned_files]
    if any(a.startswith(b + "/") for a in folded for b in folded if a != b):
        raise ValueError("计划文件与目录重名")
    draft_id = uuid4()
    path = _draft_path(conversation_id, draft_id)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps({"project_name": project_name, "planned_files": planned_files,
                                "files": []},
                               ensure_ascii=False), encoding="utf-8")
    return {"draft_id": str(draft_id), "project_name": project_name,
            "file_count": 0, "planned_count": len(planned_files), "status": "draft"}


def add_project_files(draft_id, files, conversation_id):
    path = _draft_path(conversation_id, draft_id)
    if not path.is_file():
        raise ValueError("项目草稿不存在")
    draft = json.loads(path.read_text(encoding="utf-8"))
    if draft.get("status") == "complete":
        raise ValueError("项目草稿已完成，请新建草稿或修改现有项目")
    if not isinstance(files, list) or not 1 <= len(files) <= 30:
        raise ValueError("每批需要 1 到 30 个文件")
    combined = draft["files"] + files
    _validated_files(draft["project_name"], combined, max_files=200,
                     max_total=2_000_000)
    temp = path.with_suffix(".tmp")
    draft["files"] = combined
    temp.write_text(json.dumps(draft, ensure_ascii=False), encoding="utf-8")
    temp.replace(path)
    existing = {item["path"].casefold() for item in combined}
    remaining = [name for name in draft["planned_files"] if name.casefold() not in existing]
    return {"draft_id": str(draft_id), "project_name": draft["project_name"],
            "file_count": len(combined), "added": [item["path"] for item in files],
            "remaining_count": len(remaining), "remaining_paths": remaining[:40],
            "status": "draft"}


def finish_project(draft_id, conversation_id):
    path = _draft_path(conversation_id, draft_id)
    if not path.is_file():
        raise ValueError("项目草稿不存在")
    draft = json.loads(path.read_text(encoding="utf-8"))
    if draft.get("status") == "complete":
        return draft["result"]
    existing = {item["path"].casefold() for item in draft["files"]}
    missing = [name for name in draft["planned_files"] if name.casefold() not in existing]
    if missing:
        raise ValueError(f"项目仍缺少 {len(missing)} 个计划文件：{', '.join(missing[:10])}")
    result = create_project(draft["project_name"], draft["files"], conversation_id,
                            max_files=200, max_total=2_000_000)
    result["draft_id"] = str(draft_id)
    result["status"] = "complete"
    draft["status"] = "complete"
    draft["result"] = result
    path.write_text(json.dumps(draft, ensure_ascii=False), encoding="utf-8")
    return result


def list_project_drafts(conversation_id):
    folder = RECORDS / str(conversation_id) / "project_drafts"
    drafts = []
    for path in folder.glob("*.json") if folder.is_dir() else []:
        try:
            item = json.loads(path.read_text(encoding="utf-8"))
            if item.get("status") == "complete":
                continue
            drafts.append({"draft_id": path.stem, "project_name": item["project_name"],
                           "file_count": len(item["files"]),
                           "remaining_paths": [name for name in item.get("planned_files", [])
                                               if name.casefold() not in {
                                                   file["path"].casefold() for file in item["files"]
                                               }][:40]})
        except (ValueError, KeyError, TypeError):
            continue
    return drafts[:20]


def propose_project_changes(project_name, files, conversation_id):
    if not isinstance(project_name, str) or not valid_part(project_name):
        raise ValueError("项目名称无效")
    if not isinstance(files, list) or not 1 <= len(files) <= 20:
        raise ValueError("每次改动需要 1 到 20 个文件")
    changes = []
    seen, total = set(), 0
    for source in files:
        if not isinstance(source, dict) or set(source) != {"path", "content", "before_sha256"}:
            raise ValueError("每项改动需要 path、content 和 before_sha256")
        path, content = source["path"], source["content"]
        if not valid_relative_path(path) or (content is not None and not isinstance(content, str)):
            raise ValueError("改动路径或内容无效")
        folded = path.casefold()
        if folded in seen:
            raise ValueError("改动路径重复")
        seen.add(folded)
        size = len(content.encode("utf-8")) if content is not None else 0
        if size > 100_000:
            raise ValueError("单个改动文件超过 100 KB")
        total += size
        if total > 300_000:
            raise ValueError("本次改动超过 300 KB")
        before = source["before_sha256"]
        if before is not None and (not isinstance(before, str) or
                                   not re.fullmatch(r"[0-9a-f]{64}", before)):
            raise ValueError("原文件校验值无效")
        if content is None and before is None:
            raise ValueError("删除文件必须提供原文件校验值")
        changes.append({"path": path, "content": content, "before_sha256": before})
    file_id = uuid4()
    folder = RECORDS / str(conversation_id) / "artifacts"
    folder.mkdir(parents=True, exist_ok=True)
    (folder / f"{file_id}.patch.json").write_text(
        json.dumps({"project_name": project_name, "files": changes}, ensure_ascii=False),
        encoding="utf-8")
    return {"changes_url": f"/chat/project-changes/{conversation_id}/{file_id}",
            "project_name": project_name, "files": [item["path"] for item in changes],
            "file_count": len(changes)}
