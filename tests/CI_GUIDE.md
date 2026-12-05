# GitHub 自动检查

推送或创建合并请求后，`.github/workflows/checks.yml` 会在 Windows 运行 Go、Vue、Node 和桌面打包检查。它使用只读仓库权限，不配置真实 API 密钥，也不会自动部署或发布安装包。

## 检查顺序

1. 读取仓库并安装 Go、Node 22、前端和测试依赖。
2. 准备 Playwright 所需的 Edge 浏览器。
3. 运行 Go 测试和静态检查。
4. 构建 Vue，运行浏览器与 Node 测试。
5. 打包桌面程序，启动其中的 Go 服务做冒烟检查。

若某步失败，到 GitHub 的 **Actions → Agent Checks** 打开失败步骤，先看最早的报错。测试使用临时目录与模拟接口，不会上传本机数据库、聊天记录或密钥。

本机可按 [README.md](README.md) 的命令复现检查。更早的 Python 检查记录保存在 [CI_VERIFICATION.md](CI_VERIFICATION.md)，仅供迁移历史参考。
