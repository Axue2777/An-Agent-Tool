# Agent 检查指南

本项目的自动检查以 Go、Node 和真实 Vue 页面为主。后端测试使用临时数据库和目录，不会读取真实聊天记录或调用付费模型接口。

## 本地运行

在项目根目录的 PowerShell 终端执行：

```powershell
Push-Location backend-go
$env:GOMAXPROCS='2'
go test -p 1 ./...
go vet -p 1 ./...
Pop-Location
node --test tests/test_chat_stream.mjs tests/test_electron_security.cjs tests/test_permission_policy.cjs tests/test_project_workflow.cjs tests/test_dev_workspace.cjs tests/test_workspace_ops.cjs tests/test_project_runner.cjs tests/test_terminal_runner.cjs tests/test_workspace_discovery.cjs tests/test_file_formats.cjs tests/test_drive_discovery.cjs tests/test_drive_scope.cjs
node tests/browser_checks.cjs
```

首次运行网页检查时，先执行 `npm.cmd ci --prefix fronted` 和 `npm.cmd ci --prefix tests`。桌面打包另执行 `npm.cmd ci`、`npm.cmd run pack:desktop`、`node tests/smoke_packaged.cjs`。需要 Go、Node 22 和 Playwright 可用的 Edge 浏览器。Windows 本机内存较少时，`GOMAXPROCS=2` 与 `-p 1` 可降低 Go 并行编译负荷。

## 覆盖范围

- Go：历史记录、配置与凭据、模型流、工具调用、附件和成果隔离、PDF OCR 回退、桌面操作审批。
- Go 记忆：隔离检索不跨聊天，通开记忆按聊天启用；发送时自动检索相关片段。旧版显式确认请求仍校验内容指纹，变动后必须重新预览。
- Node：前端事件流、Electron 安全规则、项目改动与运行器。
- 浏览器：聊天、草稿、文件、布局及交互，使用模拟后端。
- 打包冒烟：启动安装包内的 Go 服务，检查健康接口和 Vue 首页；测试数据写入临时目录。

这些测试不验证真实模型余额、搜索供应商可用性、回答质量或本机 Tesseract 识别质量。浏览器模拟测试也不能代替真实服务端联调。
