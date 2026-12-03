# 第 3–6 步：可复制代码与接入位置

先完成第 2 步的 `main.py` 新建聊天接口，再按本文操作。以下四个参考文件已经放好；**先复制到目标位置**，不要改参考文件本身：

| 参考文件 | 复制到 |
| --- | --- |
| [NewChatSetup.vue](D:/Agent/guides/reference/NewChatSetup.vue) | `D:\Agent\fronted\src\components\NewChatSetup.vue` |
| [KnowledgePanel.vue](D:/Agent/guides/reference/KnowledgePanel.vue) | `D:\Agent\fronted\src\components\KnowledgePanel.vue` |
| [knowledge_store.py](D:/Agent/guides/reference/knowledge_store.py) | `D:\Agent\knowledge_store.py` |
| [knowledge_tools.py](D:/Agent/guides/reference/knowledge_tools.py) | `D:\Agent\knowledge_tools.py` |

参考文件不会自动生效；下面的改动全部完成后才运行应用。每段代码上方都标了**准确位置**。

## 第 3 步：把新建设置页接到 App.vue

**3-1. 文件 `fronted/src/App.vue`，顶部 `import ApiSettings ...` 后面加入：**

```javascript
import NewChatSetup from './components/NewChatSetup.vue'
import KnowledgePanel from './components/KnowledgePanel.vue'
```

**3-2. 在 `const input = ref('')` 下面加入：**

```javascript
// 新建聊天与当前聊天资料库的弹层显示状态。
const showNewChatSetup = ref(false)
const showKnowledgePanel = ref(false)
```

**3-3. 找到 `async function newChat()`，从函数声明到它的结束大括号整段替换：**

```javascript
async function newChat(settings = {}) { // 原来没有 settings 参数
  if (loading.value) return false
  loading.value = true
  error.value = ''
  progress.value = '正在新建聊天…'
  try {
    const chat = await requestJson('/chat/history', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(settings),
    })
    const { messages: unusedMessages, ...metadata } = chat
    savedChats.value = [metadata, ...savedChats.value]
    historyQuery.value = ''
    applyChat(chat)
    return chat
  } catch (cause) {
    error.value = cause.message
    return false
  } finally {
    progress.value = ''
    loading.value = false
  }
}
```

`send()` 中 `if (!conversationId.value && !(await newChat())) return` 可保持原样，因为对象为真、失败为假。

**3-4. 在 `newChat()` 的结束大括号后、`openChat()` 前加入完整函数：**

```javascript
async function createConfiguredChat({ title, persona, files }) {
  const chat = await newChat({ title, persona })
  if (!chat) return // 创建失败时保留设置页内容。
  showNewChatSetup.value = false
  if (!files.length) return

  loading.value = true
  error.value = ''
  try {
    for (const file of files) {
      const form = new FormData()
      form.append('file', file)
      const response = await fetch(`/chat/history/${chat.id}/knowledge`, {
        method: 'POST', body: form,
      })
      if (!response.ok) {
        const detail = await response.json().catch(() => ({}))
        throw new Error(`${file.name}：${detail.detail || response.status}`)
      }
    }
  } catch (cause) {
    // 会话已创建，不重复创建。失败的资料可在“资料库”面板重新上传。
    error.value = `部分资料上传失败：${cause.message}`
  } finally {
    loading.value = false
  }
}
```

**3-5. `<template>` 左侧 `class="sidebar-item new-chat-button"` 按钮中，替换 `@click="newChat"`：**

```vue
@click="showNewChatSetup = true"
```

**3-6. `App.vue` 顶部 `@lucide/vue` 的 import 列表加上 `FolderOpen`；然后在 `<template>` 顶部聊天栏的 `<ApiSettings ... />` 后面插入资料库按钮：**

```vue
<button type="button" class="icon-button" title="资料库" aria-label="资料库"
  :disabled="loading || !conversationId" @click="showKnowledgePanel = true">
  <FolderOpen :size="18" />
</button>
```

**3-7. 在 `<template>` 中 `<ApiSettings ... />` 后（但不要塞进 `<button>` 内）插入组件：**

```vue
<NewChatSetup v-if="showNewChatSetup" :busy="loading"
  @cancel="showNewChatSetup = false" @create="createConfiguredChat" />
<KnowledgePanel v-if="showKnowledgePanel && conversationId"
  :conversation-id="conversationId" @close="showKnowledgePanel = false" />
```

**3-8. `applyChat(chat)` 的 `menuChatId.value = null` 后面加入 `showKnowledgePanel.value = false`。** 切换聊天时关闭旧资料面板，避免看见另一会话的列表。

## 第 4、5 步：数据库表与资料上传接口

**4-1. 文件 `database.py` 的 `init_db()`：在 `db.executescript("""` 内，原 `idx_messages_conversation` 索引后、结尾 `""")` 前加入：**

```sql
CREATE TABLE IF NOT EXISTS knowledge_files (
    id TEXT PRIMARY KEY,
    conversation_id TEXT NOT NULL,
    filename TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('document', 'inventory')),
    created_at TEXT NOT NULL,
    FOREIGN KEY (conversation_id) REFERENCES conversations(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS knowledge_chunks (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    file_id TEXT NOT NULL,
    chunk_index INTEGER NOT NULL,
    content TEXT NOT NULL,
    FOREIGN KEY (file_id) REFERENCES knowledge_files(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_knowledge_chat ON knowledge_files(conversation_id);
CREATE TABLE IF NOT EXISTS inventory_items (
    conversation_id TEXT NOT NULL,
    product_name TEXT NOT NULL,
    stock INTEGER NOT NULL CHECK (stock >= 0),
    file_id TEXT NOT NULL,
    PRIMARY KEY (conversation_id, product_name),
    FOREIGN KEY (conversation_id) REFERENCES conversations(id) ON DELETE CASCADE,
    FOREIGN KEY (file_id) REFERENCES knowledge_files(id) ON DELETE CASCADE
);
```

解释：外键级联会在删除文件时删除它的片段和库存行，在删除聊天时清除这个聊天的资料。`connect_db()` 已开启外键。已有数据库只增新表，不清除旧聊天。

**4-2. 文件 `main.py` 顶部的 `from document_parser import parse_document` 后面加入：**

```python
from knowledge_store import add_document, add_inventory_csv, list_files, delete_file
```

**4-3. 文件 `main.py`，现有 `@app.post("/chat/upload/{conversation_id}")` 之前插入以下三个路由。不能放在文件末尾 `app.mount("/", ...)` 后面：**

```python
@app.post("/chat/history/{conversation_id}/knowledge", status_code=201)
async def upload_knowledge(conversation_id: UUID, file: UploadFile = File(...)):
    if get_conversation(conversation_id) is None:
        raise HTTPException(404, "聊天不存在")
    filename = (file.filename or "资料")[:120]
    suffix = Path(filename).suffix.lower()
    if suffix not in {".txt", ".md", ".pdf", ".docx", ".csv"}:
        raise HTTPException(400, "资料库只支持 txt、md、pdf、docx、csv")
    try:
        content = await file.read(10 * 1024 * 1024 + 1)
        if len(content) > 10 * 1024 * 1024:
            raise HTTPException(413, "资料不能超过 10 MB")
        try:
            if suffix == ".csv":
                return await run_in_threadpool(add_inventory_csv, conversation_id, filename, content)
            text = await run_in_threadpool(parse_document, content, suffix)
            return await run_in_threadpool(add_document, conversation_id, filename, text)
        except ValueError as cause:
            raise HTTPException(400, str(cause)) from None
        except Exception:
            raise HTTPException(400, "资料解析或保存失败") from None
    finally:
        await file.close()


@app.get("/chat/history/{conversation_id}/knowledge")
def knowledge_list(conversation_id: UUID):
    if get_conversation(conversation_id) is None:
        raise HTTPException(404, "聊天不存在")
    return {"files": list_files(conversation_id)}


@app.delete("/chat/history/{conversation_id}/knowledge/{file_id}")
def knowledge_delete(conversation_id: UUID, file_id: UUID):
    if not delete_file(conversation_id, file_id):
        raise HTTPException(404, "资料不存在")
    return {"deleted": True}
```

解释：普通附件仍走旧 `/chat/upload/{id}`；资料库走新路径，且 CSV 单独解析。三条路由使用 UUID 和会话存在检查。`Path`、`run_in_threadpool` 等现有 `main.py` 已导入。

**4-4. 文件 `database.py` 的 `delete_conversation()` 不需要再写手动删除资料 SQL**，因为上面的三张新表都设置了 `ON DELETE CASCADE`；保留原来的“先删 messages 再删 conversations”即可。

## 第 6 步：让 Agent 真正调用资料库工具

**6-1. 文件 `agent_tools.py` 顶部 `from search_tools ...` 后加入：**

```python
from knowledge_tools import LOOKUP_INVENTORY_TOOL, SEARCH_KNOWLEDGE_TOOL
from knowledge_store import lookup_inventory, search_chunks
```

**6-2. `TOOLS = [REPORT_TOOL, READ_ATTACHMENT_TOOL, SEARCH_TOOL]` 整行替换为：**

```python
TOOLS = [REPORT_TOOL, READ_ATTACHMENT_TOOL, SEARCH_TOOL,
         LOOKUP_INVENTORY_TOOL, SEARCH_KNOWLEDGE_TOOL]
```

**6-3. `execute_tool()` 内，原 `if call.function.name == "search_web":` 前插入：**

```python
        if call.function.name == "lookup_inventory":
            if set(args) != {"product_name"} or not isinstance(args["product_name"], str):
                raise ValueError("库存查询需要 product_name 字符串")
            return lookup_inventory(conversation_id, args["product_name"])
        if call.function.name == "search_knowledge":
            if set(args) != {"query"} or not isinstance(args["query"], str):
                raise ValueError("资料检索需要 query 字符串")
            return search_chunks(conversation_id, args["query"])
```

解释：`conversation_id` 只能来自后端，不允许模型自行指定，这样 A 聊天不能读取 B 聊天的资料。

**6-4. `run_agent()` 函数参数末尾的 `search_api_key=None` 改成 `search_api_key=None, persona=""`。在系统提示词现有的 `messages = [...]` 结束后、`# 提醒模型如实说明` 注释之前加入：**

```python
    messages[0]["content"] += (
        "库存数量必须调用 lookup_inventory，以当前聊天上传的 CSV 为准；"
        "查不到时说明资料库中未知，不能编造。"
        "回答资料库文档的问题先调用 search_knowledge；"
        "检索不到时说明没有找到依据。"
    )
    if persona:
        # 角色只控制回答风格，不能改变工具权限或覆盖系统规则。
        messages[0]["content"] += "\n用户设定的角色与风格：\n" + persona
```

**6-5. 文件 `main.py` 的 `process_chat()`：在 `conversation_id = request.conversation_id or uuid4()` 之后加入：**

```python
    chat_info = get_conversation(conversation_id)
    persona = chat_info["persona"] if chat_info else ""
```

**6-6. 同函数里现有 `run_agent(...)` 调用的 `search_api_key=...` 参数后加逗号和 `persona=persona`：**

```python
                search_api_key=search_key(config) if use_search else "",
                persona=persona,
```

解释：角色按当前会话读取并传给 Agent；无角色的旧会话仍用空字符串。不要把角色放进普通聊天历史，否则每轮会重复存储。

**6-7. 文件 `fronted/src/App.vue` 的 `toolNames` 对象里加两行：**

```javascript
      lookup_inventory: '查询资料库库存',
      search_knowledge: '检索资料库',
```

## 验证顺序

1. 完成第 3 步后，先执行 `npm.cmd --prefix fronted run build`，检查 Vue 编译。
2. 完成第 4–6 步后，执行 `.\.venv\Scripts\python.exe tests\run_checks.py --browser`。旧测试若假设“新建按钮立即创建聊天”，应改成先填写/提交新界面，而不是删掉测试。
3. 用 `.\.venv\Scripts\python.exe dev.py --built --desktop` 启动；新建“店员”聊天并上传库存 CSV，再问数量。
4. 新建另一个空聊天问相同商品，必须回答“当前聊天没有对应库存资料”，不能沿用上个聊天的数据。

这是一版**关键词检索**，不是向量/RAG 检索。文档用更短、更具体的关键词搜索会更准；以后需要语义检索再升级。真实库存可能变化，请只把 CSV 当作上传时的快照，并在回答中说明资料来源。
