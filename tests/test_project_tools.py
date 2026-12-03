"""验证项目文件生成、目录安全和清单下载。"""
from io import BytesIO
from unittest.mock import patch
from uuid import uuid4
from zipfile import ZipFile

import project_tools
from tests.support import AppCase


class TestProjectTools(AppCase):
    def test_create_project_zip_and_manifest(self):
        files = [
            {"path": "README.md", "content": "# 演示项目\n"},
            {"path": "src/main.py", "content": "print('hello')\n"},
        ]
        with patch.object(project_tools, "RECORDS", self.records), patch.object(
            self.main, "RECORDS", self.records
        ):
            result = project_tools.create_project("demo", files, self.chat_id)
            self.assertEqual(result["files"], ["README.md", "src/main.py"])
            response = self.api.get(result["download_url"])
            self.assertEqual(response.status_code, 200)
            with ZipFile(BytesIO(response.content)) as archive:
                self.assertEqual(archive.read("demo/src/main.py").decode(), "print('hello')\n")
            manifest = self.api.get(result["manifest_url"])
            self.assertEqual(manifest.status_code, 200)
            self.assertEqual(manifest.json()["files"], files)

    def test_reject_unsafe_paths_before_writing(self):
        base = [{"path": "README.md", "content": "ok"}]
        for bad in ("../secret.py", "C:/secret.py", "src/../../secret.py",
                    "src\\secret.py", "CON.txt", "src//main.py", ".git/hooks/pre-commit"):
            with self.subTest(path=bad), self.assertRaises(ValueError), patch.object(
                project_tools, "RECORDS", self.records
            ):
                project_tools.create_project("demo", base + [
                    {"path": bad, "content": "bad"}], self.chat_id)
        self.assertFalse((self.records / str(self.chat_id)).exists())

    def test_reject_case_insensitive_duplicates(self):
        with patch.object(project_tools, "RECORDS", self.records), self.assertRaises(ValueError):
            project_tools.create_project("demo", [
                {"path": "src/App.vue", "content": "a"},
                {"path": "SRC/app.vue", "content": "b"},
            ], uuid4())

    def test_reject_file_directory_conflict(self):
        with patch.object(project_tools, "RECORDS", self.records), self.assertRaises(ValueError):
            project_tools.create_project("demo", [
                {"path": "src", "content": "file"},
                {"path": "src/main.py", "content": "print(1)"},
            ], uuid4())

    def test_large_project_can_continue_across_batches(self):
        with patch.object(project_tools, "RECORDS", self.records), patch.object(
            self.main, "RECORDS", self.records
        ):
            planned = ["README.md"] + [f"src/file_{number}.py" for number in range(31)]
            draft = project_tools.begin_project("large-demo", planned, self.chat_id)
            project_tools.add_project_files(draft["draft_id"], [
                {"path": "README.md", "content": "# 项目"}], self.chat_id)
            for start, stop in ((0, 20), (20, 31)):
                project_tools.add_project_files(draft["draft_id"], [
                    {"path": f"src/file_{number}.py", "content": f"VALUE = {number}"}
                    for number in range(start, stop)
                ], self.chat_id)
            result = project_tools.finish_project(draft["draft_id"], self.chat_id)
            self.assertEqual(result["file_count"], 32)
            self.assertEqual(self.api.get(result["manifest_url"]).status_code, 200)
            self.assertEqual(project_tools.finish_project(draft["draft_id"], self.chat_id), result)
            self.assertEqual(project_tools.list_project_drafts(self.chat_id), [])

    def test_draft_cannot_finish_with_missing_planned_file(self):
        with patch.object(project_tools, "RECORDS", self.records):
            draft = project_tools.begin_project("demo", ["README.md", "main.py"], self.chat_id)
            project_tools.add_project_files(draft["draft_id"], [
                {"path": "README.md", "content": "# Demo"}], self.chat_id)
            with self.assertRaisesRegex(ValueError, "仍缺少"):
                project_tools.finish_project(draft["draft_id"], self.chat_id)

    def test_change_proposal_only_creates_preview_artifact(self):
        with patch.object(project_tools, "RECORDS", self.records), patch.object(
            self.main, "RECORDS", self.records
        ):
            result = project_tools.propose_project_changes("demo", [
                {"path": "main.py", "content": "print(2)",
                 "before_sha256": "a" * 64},
            ], self.chat_id)
            response = self.api.get(result["changes_url"])
            self.assertEqual(response.status_code, 200)
            self.assertEqual(response.json()["files"][0]["content"], "print(2)")
            deleted = project_tools.propose_project_changes("demo", [
                {"path": "old.py", "content": None,
                 "before_sha256": "a" * 64},
            ], self.chat_id)
            self.assertIsNone(self.api.get(deleted["changes_url"]).json()["files"][0]["content"])
