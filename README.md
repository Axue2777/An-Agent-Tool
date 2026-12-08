# Agent 工作台 v0.1.5

一个以学习和本地使用为目标的 Agent 项目。Vue 3 提供页面，Go 提供本地接口，Electron 将前后端打包为 Windows 桌面程序。聊天可切换 DeepSeek、千问、智谱、OpenAI、Gemini，或填写其他 OpenAI 兼容接口；联网搜索使用单独配置的智谱密钥，可以与任意聊天模型组合。

支持在聊天中搜索公开资料、读取你选中的本机文件，并生成 Markdown、Word、Excel、PDF、PPTX、代码及图片。模型回复和工具进度通过事件流显示，聊天过程另存为 Markdown 日志。

## 当前功能

- 连续对话、Markdown 展示和模型回答流式输出。
- 可折叠侧栏，新建、切换、重命名、删除和置顶历史会话。
- SQLite 保存会话和消息；刷新后恢复上次选中的会话及未发送草稿。
- 多轮工具执行与可展开的执行记录。
- 新建聊天时自定义标题和 AI 角色；每个聊天有独立资料库。
- 检索式记忆：SQLite 为旧消息建立关键词目录，提问时先查目录再取当前聊天相关片段；通开记忆由用户手动添加，并按聊天开启。相关片段由 Agent 自动选取，文件读取仍需按权限模式确认。
- 每个聊天可随时重新编辑助手角色和语气；顶部展示当前及已使用的模型。
- 每个聊天独立绑定一个代码项目；顶部「项目」可选择、查看或解除绑定，未绑定时 Agent 不会主动读改项目文件。
- 项目内可按关键词搜索代码并返回文件与行号；安装依赖等 PowerShell 命令逐条展示、确认后执行。
- 项目快照可定位深层子目录文件；模型也可用相对路径列出和分段读取子文件夹内容。生成报告或图片后会按权限模式保存到当前聊天选中的工作项目文件夹；未选择时可以手动下载。
- 每个聊天可选择 Markdown 或纯文本输入，回答可选 Markdown、纯文本或 JSON；格式随聊天保存。
- 「主题」可设置铺满整个窗口的照片与不透明度，还能分别调整底色、侧栏、聊天区、顶部栏、信息卡片、输入区、文字、强调色和边框；安装版重开后保留设置。
- 「开发任务」可保存任务步骤和执行时间线，关闭软件后继续；当前聊天可以创建隔离工作副本、预览逐文件改动、尝试隔离检查并明确合入原项目。
- 项目快照会附带文件目录与 README 摘要，帮助 Agent 定位入口；开发任务可选择自定义 Markdown 技能，Git 面板可查看本地分支与差异。
- 独立文件框列出附件与资料库文件，并标出已经读取的文件。
- DeepSeek 深度思考可开关；思考过程在回答上方实时显示，可折叠，刷新后仍保留。
- 资料库支持 TXT、Markdown、PDF、Word 和 UTF-8 库存 CSV；Agent 可检索当前聊天的资料与库存。
- 智谱联网搜索，返回网页标题、链接和摘要；聊天可以同时选用其他服务商。
- 逐次确认后，Agent 可在当前聊天选定的项目中运行 PowerShell 命令、测试或打包项目；可停止本次命令。
- 文本、Markdown、Word 和图片附件的文字提取与分段读取。
- 图片 OCR，以及 PDF 无文字页面的 OCR 处理。
- Markdown 报告生成与下载。
- 可制作 DOCX、XLSX、PDF、常用代码和数据文件；桌面版可逐个选择目录另存成果。
- 上传按钮可一次选择多个本机文件，支持 Excel、PPT、CSV、JSON、代码和原有文档格式。
- 桌面版「复制文件」先选择本机原文件，再选择目标位置；原文件保留，同名目标会提示失败。
- 根据逐页内容生成可编辑 PPTX；智谱 `glm-image` 生成图片并保存在当前聊天。
- 图片即使没有文字也能上传；点击该文件的「识图」后，确认将选中的图片发送给智谱视觉 API。
- 每个会话独立保存 Markdown 聊天日志。
- 主动停止后可点击「继续上次任务」；失败任务的原因和已完成步骤会作为状态交给下一轮 Agent。
- 安装版后端把运行输出写入轮转日志，软件中的「后台日志」可直接打开日志目录。
- SQLite 保存新消息和成功回答的工具步骤，提供历史列表、详情接口。
- 软件内分别设置各服务商的模型编号和 API 密钥；密钥在当前 Windows 用户的凭据管理器中保存，重新打开软件无需重填。
- Windows 桌面版同时启动页面和本地后端。
- 原创紫色气泡与金色星光图标用于网页标签、侧栏、Windows 程序和安装包。

历史会话以 SQLite 为来源；浏览器 localStorage 只记住当前选中的会话和未发送草稿。旧版仅存于浏览器的数据不会自动迁移。

## 技术结构

```text
Vue 页面
  → Go /chat/stream
  → 当前选定的聊天模型：回答或提出工具请求
  → Go：按权限搜索、查询资料库、读取附件、保存报告
  → 聊天模型：根据工具结果继续行动或回答
  → SSE：向网页发送工具状态和文字片段

SQLite：保存新会话及消息
records/：保存 Markdown 日志、附件与报告
```

## 项目目录

```text
.
├── backend-go/             # Go 本地接口、Agent、数据库与文件生成
├── scripts/dev.cjs         # 开发环境一键启动
├── scripts/build-backend.cjs # 编译 Go 后端
├── electron/               # 桌面程序入口与后端进程管理
│   ├── preload.cjs          # 只暴露另存和复制两个桌面操作
│   └── local-files.cjs      # 限制成果地址和文件名
├── fronted/                # Vue 项目，目录名目前确实为 fronted
│   ├── src/App.vue         # 聊天、侧栏和会话交互
│   ├── src/chat_stream.js  # 浏览器事件流读取
│   └── vite.config.js      # 开发时转发 /chat 请求
├── package.json            # Electron 及桌面打包命令
├── backend-go/go.mod       # Go 后端依赖
├── .env.example            # 不含真实密钥的配置模板
├── GITHUB_UPLOAD.md        # 首次上传 GitHub 的操作说明
├── agent.db                # 运行后生成，不提交
└── records/                # 运行后生成，不提交
```

## 环境要求

- Go 1.26 或更新版本，用于开发和构建；安装版无需另装 Go。
- Node.js 22.12 或更新的兼容版本，配套 npm。
- 至少一个所选服务商的有效 API 密钥；智谱联网搜索还需要对应接口权限和额度。
- OCR 需要独立安装 Tesseract 及简体中文、英文语言数据。

下列命令以 Windows PowerShell 为例，在项目根目录执行。

## 本地启动

### 1. 安装依赖

```powershell
go version
npm.cmd ci
npm.cmd ci --prefix fronted
```

浏览器自动检查还需要在 `tests` 目录安装其单独的 npm 依赖。

### 2. 启动开发版

在项目根目录运行：

```powershell
npm.cmd run dev
```

按终端显示的前端地址打开页面。启动脚本自动选择空闲端口并启动 Go 与 Vite；按 `Ctrl+C` 停止。需要桌面窗口可运行 `npm.cmd run dev:desktop`。

页面右上角打开「API 设置」，选择服务商，填写模型编号和相应密钥并保存。切换服务商时，各自的模型编号和密钥会保留。千问的 Base URL 须与 API Key 所属地域一致；其他兼容服务可选「自定义 OpenAI 兼容接口」并填写可信任的 HTTPS Base URL。勾选联网搜索并配置智谱标准 API 密钥后，DeepSeek 等聊天模型也可调用智谱搜索接口；聊天和搜索分别计费。密钥保存在 Windows 凭据管理器；旧 `.env` 仅在未保存过软件设置时作为兼容来源。密钥不放入 Git 仓库。

生图使用智谱 `glm-image`，识图使用智谱 `glm-5.3-flash`；这两项需要智谱标准 API 密钥，即使聊天选择 DeepSeek 等其他服务也一样。选择其他聊天服务时，API 设置中也有单独的「智谱搜索、识图与生图密钥」输入框。模型、搜索、识图和生图可能分别计费。没有智谱密钥时，普通聊天、PPT 和本地 OCR 仍可使用。

### 3. 配置 OCR（需要识别图片时）

安装 [Tesseract](https://tesseract-ocr.github.io/tessdoc/Installation.html)，并安装 chi_sim、eng 语言数据。Go 后端会先查找 PATH，再查找这个 Windows 路径：

```text
C:\Program Files\Tesseract-OCR\tesseract.exe
```

安装在其他位置时，请把 Tesseract 所在目录加入 PATH。

```powershell
# 检查识别程序和语言数据。
& "C:\Program Files\Tesseract-OCR\tesseract.exe" --version
& "C:\Program Files\Tesseract-OCR\tesseract.exe" --list-langs
```

### 4. 构建和运行桌面版

```powershell
npm.cmd run pack:desktop
```

运行 `release\win-unpacked\AgentWorkspace.exe` 验证。需要安装包时执行 `npm.cmd run dist:desktop`，输出在 `release/`。这两个命令都会依次重建 Vue 页面、Go 后端，再打包桌面程序。桌面版将聊天数据保存在 `%LOCALAPPDATA%\AgentWorkspace`。

也可执行 `npm.cmd run build:frontend` 后运行 `npm.cmd run dev:built`，由 Go 服务同时提供已构建的页面与接口。

## 使用示例

新建聊天时可填写名称、助手名字、角色与个性；创建后也能在顶部修改助手名字和设定。选择本机文件后会先询问是否允许读取。库存 CSV 表头为 `product_name,stock`，例如 `机械键盘,12`；库存只属于上传它的聊天，不能当作实时商家库存。普通“上传资料”按钮用于当前聊天附件，与资料库分开。

顶部「记忆」可管理两种检索范围。隔离式默认开启，只检索本聊天中超过最近 20 条即时上下文的旧消息；通开式默认关闭，只使用你手动保存的通开条目，不会自动搬运其他聊天内容。发送问题时，Agent 自动检索并选取相关片段，不再逐条弹出确认；检索使用本地关键词匹配，换一种说法可能找不到。删除聊天会删除对应的隔离记忆来源，通开条目须在「记忆」里单独删除。

- 普通聊天：“请解释 Vue 的响应式。”
- 搜索：“联网搜索 Vue 官方 computed 文档，并附来源链接。”
- 报告：“根据刚才的资料生成一份带来源的 Markdown 报告。”
- 附件：选择本机文件并确认，文件显示在「本聊天文件」框；输入问题后发送，附件编号不会写入输入框。之后要再次读取，可点文件旁的「下轮读取」并确认用途；也可在文件框删除。
- 工作项目文件夹：顶部点「项目与文件」，为当前聊天选择唯一的文件夹。Agent 在此列目录、搜索代码、读文件、创建、修改、复制、移动、删除和保存生成物；不会自动访问兄弟项目。操作按权限模式评分，必要时在聊天框底部询问。成功操作的文件显示在「本聊天文件」框；删除会移入项目内的 `.agent-trash`。
- 生成文件：普通文本和代码可直接在当前聊天选中的项目里新建；Word、Excel、PDF、图片等先由相应工具生成，再逐份确认目标路径后保存。还可以继续使用「另存到…」选择其他位置。PDF、Office 文档和图片从项目读取时会经过附件解析，模型再按附件编号分段读取文字；没有文字的图片仍需你点击「识图」并确认。
- 制作代码项目：只要下载项目时，Agent 可生成多文件项目、README 和 ZIP。若要从头做到运行，先在当前聊天选择一个空项目文件夹，再说“制作 Vue 待办清单项目，生成代码、安装依赖、启动并给我预览地址”。Agent 会在所选项目中逐步创建源文件，再申请安装、测试或启动权限；每次运行前会先确认读取项目配置，随后展示实际命令供你确认。项目运行后可请 Agent 查看状态或停止；关闭软件时会停止由本软件启动的项目进程。
- 继续大型项目：说“开始做一个较大的项目，先规划再分批写文件”；Agent 可跨多轮保存草稿、继续追加文件，完成后再生成 ZIP。单个草稿最多 200 个文件、约 2 MB，单批最多 30 个文件。
- 修改现有项目：在当前聊天顶部点「项目与文件」，选择项目。发送修改需求时，聊天框底部会询问是否允许本轮读取该项目，确认后模型才能看见快照内容；更多文件可由模型逐项申请搜索或读取。收到改动建议后，在预览框逐文件对照原文与新文，再点「确认应用」。新建、修改、删除均会先保存检查点；文件在预览后发生变化时会拒绝覆盖。
- 较大的现有项目每轮最多向模型提供 120 个文件、约 240 KB 内容；这只是单轮快照上限。项目文件可按需分段读取，单个普通文件最多 240 MB，项目搜索最多扫描 240 MB；不会一次把 240 MB 发给模型。在问题中写明目标文件路径（如 `src/App.vue`），软件会优先读取该文件，并显示本轮未读取的文件数量。
- 恢复检查点：在「本聊天文件」框的「改动检查点」中选择要恢复的版本；软件会列出目标文件并再次确认。若这些文件后来被手动修改，恢复会被拒绝，避免覆盖手工成果。
- 隔离检查与修复：点「运行项目检查」，同意读取后在 Docker 容器中执行 Python 或 Node 检查。容器禁用网络，并设有时间、内存和进程限制。需要先在本机安装并启动 Docker，准备 `python:3.11-alpine` 与 `node:22-alpine` 镜像。声明了外部依赖的项目目前仅做可执行的语法检查，不把它显示成测试通过。应用改动后的检查若失败，Agent 最多继续尝试三轮修复，每轮代码仍需你预览并确认。
- 本机运行项目：Agent 可在当前项目中执行固定的 Node 操作（`npm install/ci --ignore-scripts`、`npm run dev/start`、`npm run test`）和 Python 操作（运行你确认的 `.py` 入口、运行 unittest）。安装 Python 依赖可提出例如 `.\\.venv\\Scripts\\python.exe -m pip install 包名` 的完整 PowerShell 命令；聊天框底部和系统弹窗都会展示命令，只有你逐次允许才运行。命令最长执行 180 秒，输出最多交回 16 KB，停止聊天会中断本次命令。命令以当前 Windows 用户权限运行，可能访问项目之外的资源或网络，请核对后再批准。
- 多文件：在「上传资料」一次选中多个文件，Agent 会根据本轮所选附件按需读取；Excel 和 PPT 会提取工作表或幻灯片文字。
- Word、Excel、PDF、代码：“根据这份资料制作一份 Word 总结 / Excel 表格 / PDF / Python 脚本。”成果可点「下载」；桌面版还可点「另存到…」选择具体目录。
- 复制文件：桌面版顶部点击「复制文件」，先选择现有文件，再选择目标目录与文件名。
- 识图：上传 PNG/JPG 后，在「本聊天文件」框点击对应的「识图」并确认发送给智谱；只有点击的图片会被发送。
- PPT：“制作一份三页的 Vue 入门 PPT，每页列出要点。”完成后点「下载 PPTX」。
- 生图：“画一张粉彩色的原创动漫风海边插画。”完成后在回答或执行记录中查看图片。
- 深度思考：选择 DeepSeek 后勾选输入框上方的「深度思考」，可展开或收起回答上方的思考过程。
- 中断与恢复：点击「停止」后，本轮流会结束；点击「继续上次任务」会发起新请求，并先核对上次真正完成的文件或工具操作。失败后的下一轮也会收到上次失败的简要原因；不把失败回答当成成功记录。
- 后台日志：安装版在「本聊天文件」框点击「后台日志」，打开 `%LOCALAPPDATA%\AgentWorkspace\logs`。当前日志为 `backend.log`，最多约 2 MB，保留三份轮转旧日志。日志可能包含错误信息、文件路径和聊天相关内容，只用于本机排查。

## 主要接口

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| POST | /chat | 一次返回完整回答 |
| POST | /chat/stream | 事件流返回状态、正文片段和最终结果 |
| POST | /chat/tasks/{task_id}/workspace/{request_id} | 将一次经用户确认的文件操作结果交回 Agent |
| POST | /chat/upload/{conversation_id} | 上传并解析当前会话的附件 |
| GET | /chat/files/{conversation_id}/{file_id} | 下载报告、Word、Excel、PDF、PPTX、代码或查看生成图片 |
| GET | /chat/history | 查询 SQLite 会话列表 |
| GET | /chat/history/{conversation_id} | 查询某个会话的已保存消息 |
| POST | /chat/history | 创建聊天，可附自定义标题和角色 |
| PATCH | /chat/history/{conversation_id}/assistant | 修改当前聊天的助手设定 |
| PATCH | /chat/history/{conversation_id}/memory-settings | 设置当前聊天的两种记忆开关 |
| POST | /chat/history/{conversation_id}/memory-preview | 在本机预览本轮相关记忆，不发送给模型 |
| GET | /chat/history/{conversation_id}/memories | 搜索当前聊天的历史内容 |
| GET/POST | /chat/memories/shared | 列出或新增通开记忆 |
| PATCH/DELETE | /chat/memories/shared/{memory_id} | 编辑或删除通开记忆 |
| GET | /chat/history/{conversation_id}/files | 查看附件和资料库文件 |
| DELETE | /chat/history/{conversation_id}/attachments/{file_id} | 删除当前聊天的附件 |
| POST | /chat/history/{conversation_id}/analyze-image | 显式识别选中的上传图片 |
| POST | /chat/history/{conversation_id}/knowledge | 上传当前聊天的资料库文件 |
| GET | /chat/history/{conversation_id}/knowledge | 查看当前聊天的资料库文件 |
| GET | /chat/settings | 查看当前服务商和配置状态，不返回密钥 |

conversation_id、file_id 使用 UUID。详情接口中的会话编号应来自历史列表，不是消息的自增数字编号。

## 数据保存

```text
records/
  会话UUID/
    chat.md                    # 消息、工具调用与错误事件
    attachments/附件UUID.txt    # 统一提取后的文字
    attachments/图片UUID.png    # 上传图片的原图
    artifacts/成果UUID.md       # Markdown 报告
    artifacts/成果UUID.pptx     # 可编辑演示文稿
    artifacts/成果UUID.docx     # Word 文档
    artifacts/成果UUID.xlsx     # Excel 表格
    artifacts/成果UUID.pdf      # PDF 文档
    artifacts/成果UUID.png      # 生成图片
agent.db                       # SQLite 会话与消息
```

源码运行时数据位于项目目录；安装版数据位于 `%LOCALAPPDATA%\AgentWorkspace`。旧 localStorage 和 Markdown 不会自动迁移。数据库与 Markdown 尚无跨存储事务，异常时两者可能不一致。

## Agent 文件权限模式

在聊天右上角打开「项目与文件」，可为该聊天选择电脑上的任意现有文件夹，并设置文件权限模式。模式保存在桌面端，重新打开后继续生效。

| 模式 | 执行规则 |
| --- | --- |
| 手动批准（默认） | Agent 每项文件或终端操作都先评分，再在聊天框底部询问。 |
| AI 批准 | 评分 0–6 分自动执行；7–10 分显示警告并等待你确认。 |
| 宽松自动批准 | 评分 0–8 分自动执行；9–10 分显示警告并等待你确认。 |

评分使用当前聊天模型的 API，可能产生少量调用费用。评分请求只发送操作类别和固定风险标签，不发送真实路径、命令、文件内容或用途。本地规则会提高删除、移动、覆盖、运行命令、敏感路径的最低分；AI 无法降低该最低分。模型不可用或评分格式异常时按 10 分处理。恰好 7 分也需要确认。

Agent 的文件读写范围是该聊天选择的文件夹，包括桌面上的文件夹。删除、移动、运行代码、终端命令和敏感文件的本地最低评分为 9 分，在宽松自动批准模式下也会询问。终端命令以当前 Windows 用户身份运行，可能访问项目之外。你从系统选择器手动选中的单个文件也会评分，并始终由你确认后读取。不同聊天的目录选择相互独立。

## 当前限制与待完成事项

- 本项目用于本地单用户学习，尚无登录、多用户隔离或面向公网的权限控制；桌面版只监听本机地址。
- 资料库文档目前使用简单关键词匹配，提问与原文措辞差异较大时可能检索不到。
- PDF 和其他格式的文字提取不保证完整还原原文排版；OCR 结果需要人工核对。
- Word 主要读取正文和顶层表格；文本框、图片、页眉页脚等未完整处理。
- OCR 可能有错字，混合图文页面仅在提取不到文字时尝试识别。
- 附件最多 10 MB，PDF 限制 100 页；项目内普通文件最多 240 MB，超过 5 MB 时按字节分段读取、每次最多 8000 字节，不直接覆盖大文件；小文件每段最多 8000 字符，写入文本最多 500 KB，单次复制最多 500 项、30 MB。Agent 每轮最多调用工具 20 次、请求模型 22 轮。
- 本机运行项目要求已安装对应的 Node.js 或 Python。Node 固定依赖安装跳过安装脚本；Python 依赖通过逐条确认的终端命令安装。终端命令最多等待 180 秒；固定项目运行器的安装最多等待 4 分钟，测试最多等待 90 秒。开发服务只在软件打开期间由软件管理。
- 分段读取仍会累计占用模型上下文，不适用于任意长度文档。
- 搜索返回摘要，不代表已经阅读全文；搜索结果和模型结论需要核对来源。
- 深度思考开关目前仅适用于 DeepSeek；其他聊天服务是否返回思考过程取决于其模型接口。PPT 当前采用文字与要点模板，复杂图表仍需手工排版。
- 识图会将用户确认选择的原图发送给智谱；本地 OCR 不需要上传图片到第三方。智谱生图与识图需要相应额度和模型权限。
- 自定义接口须支持 OpenAI Chat Completions 的流式输出和函数调用；不同服务商的模型能力并不完全相同，可先使用「测试聊天」验证连接，再在聊天里验证工具调用。
- 「读取本机文件」按钮可手动选择电脑上任意位置的不超过 10 MB 的普通文件；聊天框底部会显示评分、完整路径、用途和接收方，允许后才读取并解析。Agent 自行提出的文件读改限于当前聊天绑定的目录，按权限模式执行。读取到的文字会随聊天请求发送给当前模型服务；图片的视觉识别仍需单独确认。
- 桌面版另存操作由系统窗口选择具体位置；网页模式仍使用浏览器下载。生成的 Word、Excel、PDF 与 PPT 使用基础模板，复杂排版和公式可能需要后续人工调整。

## 常见问题

| 现象 | 排查方向 |
| --- | --- |
| 聊天密钥未配置 | 在页面「API 设置」里选择服务商、填写相应密钥并保存 |
| 智谱返回 429 或 1305 | 可能是模型繁忙或调用限制；稍后重试或切换到 DeepSeek 聊天 |
| 搜索 HTTP 401 | 检查智谱密钥是否有效、是否保存，重新加载配置 |
| HTTP 422 | 查看请求字段和 UUID 是否符合接口定义 |
| “任务失败，请查看后端终端” | 安装版点击「后台日志」查看 `backend.log`；开发版查看 VS Code 终端。事件流的 HTTP 200 不代表任务最终成功 |
| Go 依赖下载失败 | 检查 Go 环境和网络，然后在 `backend-go` 目录运行 `go mod download` |
| OCR 找不到程序或语言 | 检查 Tesseract 路径和 chi_sim、eng 数据 |
| 新环境前端缺少依赖 | 在根目录执行 `npm.cmd ci` 与 `npm.cmd ci --prefix fronted` |

## 开发与上传

首次上传步骤见 [GITHUB_UPLOAD.md](GITHUB_UPLOAD.md)。

### 自动检查

本地完整检查命令：

~~~powershell
npm.cmd run build:frontend
Push-Location backend-go
$env:GOMAXPROCS = '2'
go test -p 1 ./...
go vet -p 1 ./...
Pop-Location
node tests/browser_checks.cjs # 在项目根目录运行
~~~

测试使用模拟模型、搜索和临时数据库，不需要真实 API 密钥。
GitHub 配置位于 .github/workflows/checks.yml，推送或合并请求后自动检查，
并保存报告和模拟页面截图；不会自动部署应用。
完整操作说明及每一步的作用见 [tests/CI_GUIDE.md](tests/CI_GUIDE.md)。

仓库保留源码、依赖清单、锁文件和空白配置模板。真实 .env、.venv、node_modules、agent.db、records、私人测试图片等通过 .gitignore 排除。

本项目采用 [MIT 许可证](LICENSE)。

## 参考

- [Vue](https://cn.vuejs.org/)
- [Go](https://go.dev/)
- [DeepSeek API](https://api-docs.deepseek.com/zh-cn/)
- [千问 OpenAI 兼容接口](https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope)
- [OpenAI Chat API](https://developers.openai.com/api/reference/resources/chat)
- [Gemini OpenAI 兼容接口](https://ai.google.dev/gemini-api/docs/openai)
- [智谱联网搜索](https://docs.bigmodel.cn/cn/guide/tools/web-search)
