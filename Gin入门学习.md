# Gin 入门学习（对照 FastAPI）

写给已经会用 FastAPI、第一次碰 Go 后端的人。

这篇只做一件事：**把 FastAPI 里你熟悉的每件事，翻成 Gin 的写法**。不追求讲全，只追求你敲完能跑通。

---

## 0. 这篇怎么用（嗷，先说清楚）

老师，别急着看代码，先记住一句话：

> **FastAPI 是「你声明，框架全包」；Gin 是「你写啥它做啥」。**

所以你可以把这篇当成一本"翻译词典"：左边是你已经会的，右边是要新学的。

建议姿势：

1. 第 1 节照抄，**必须先跑通**，跑不通别往下看
2. 第 2 节最费时，多敲几遍
3. 第 4、5、6 节是"观念差异"，看的时候容易脑袋打结，慢一点
4. 每节末尾有「翻车现场」，是别人踩过的坑，可以省你半小时

小牢狼陪着你慢慢来，别慌，出错了就嗷一声~

---

## 1. 先把 Gin 跑起来（手把手）

### 1.1 建目录

```powershell
mkdir gin-demo
cd gin-demo
go mod init gin-demo
```

`go mod init` 相当于 Python 里创建 `requirements.txt` 的那个"项目身份证"，它会生成一个 `go.mod`。

> **对照**：Python 里 `pip install` 装完不记录版本；Go 的每个项目都强制有 `go.mod` 记录依赖，和 `package.json` 更接近。

### 1.2 装 Gin

```powershell
go get github.com/gin-gonic/gin
```

国内网络慢的话，先设代理（只需设置一次，会永久记住）：

```powershell
go env -w GOPROXY=https://goproxy.cn,direct
```

### 1.3 第一个文件 `main.go`

```go
package main

import "github.com/gin-gonic/gin"

func main() {
	r := gin.Default()
	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})
	r.Run(":8000")
}
```

三行读懂它：

| 代码 | 意思 |
|---|---|
| `r := gin.Default()` | 造一个"路由器"，自带日志和崩溃恢复 |
| `r.GET("/health", ...)` | 当有人 GET `/health` 时，执行后面那个函数 |
| `r.Run(":8000")` | 开始监听 8000 端口（不写参数默认 :8080） |

### 1.4 跑起来

```powershell
go run .
```

看到这行就是成了：

```text
[GIN-debug] Listening and serving HTTP on :8000
```

然后浏览器打开 `http://127.0.0.1:8000/health`，会看到 `{"status":"ok"}`。

**一定要真的看到这个 JSON 再往下走。** 没看到就是环境问题，跟语法无关，先解决它。

### 1.5 FastAPI 的等价物

```python
from fastapi import FastAPI

app = FastAPI()

@app.get("/health")
def health():
    return {"status": "ok"}
```

```bash
uvicorn main:app --port 8000
```

**唯一本质区别**：Python 用装饰器"贴"在函数上注册，Go 用函数调用把处理函数"交"给路由器。注册路由这个动作，两边是一回事。

> 换个比方：FastAPI 像在门口挂牌子，Gin 像把钥匙直接塞进锁里。效果一样，手感不同。

### 1.6 翻车现场

- **`go: cannot find main module`**：你在别的目录敲的，`cd` 回 `gin-demo`
- **`missing go.sum entry`**：先跑一次 `go mod tidy`
- **端口被占用**：换成 `r.Run(":8001")`
- **改了代码没反应**：`go run .` 是编译后跑，改了要重启（见第 13 节第 7 条）

---

## 2. 取参数：路径 / 查询 / 请求体

这是最容易出差异的部分。先背三句话，后面全靠它们：

- **路径参数**：路由写 `:name`，进去用 `c.Param()` 取
- **查询参数**：用 `c.Query()` 取，没传就是空字符串
- **请求体**：用 `c.ShouldBindJSON()` 取，自动填进 struct

### 2.1 路径参数（手把手）

```go
r.GET("/users/:id", func(c *gin.Context) {
	id := c.Param("id") // 注意：永远是 string
	c.JSON(200, gin.H{"id": id})
})
```

加完这行，重启，访问 `/users/42`，会返回 `{"id":"42"}`。

想要数字，得自己转：

```go
id, err := strconv.Atoi(c.Param("id"))
if err != nil {
	c.JSON(400, gin.H{"error": "id 必须是数字"})
	return // 这行千万别忘
}
```

> **对照**：FastAPI 里写 `user_id: int`，框架自动转换，转不了自动报 422。Gin 这四行你得自己写。
>
> **心理准备**：这就是"框架帮你做"变成"你自己做"的第一个具体例子。

### 2.2 查询参数

```go
r.GET("/search", func(c *gin.Context) {
	q := c.Query("q")                   // 没传就是 ""
	page := c.DefaultQuery("page", "1") // 带默认值
	c.JSON(200, gin.H{"q": q, "page": page})
})
```

访问 `/search?q=gin&page=2` 试试。

FastAPI 那边：

```python
@app.get("/search")
def search(q: str = "", page: int = 1):
    return {"q": q, "page": page}
```

形状几乎一样，只是 Python 用参数默认值，Go 用 `DefaultQuery`。

### 2.3 请求体 + 校验（本节重点）

Gin 靠 **struct tag**，FastAPI 靠 **类型注解**。目标完全一样，写的地方不同。

```go
type CreateUser struct {
	Name  string `json:"name"  binding:"required,min=2,max=20"`
	Email string `json:"email" binding:"required,email"`
	Age   int    `json:"age"   binding:"gte=0,lte=150"`
}

r.POST("/users", func(c *gin.Context) {
	var body CreateUser
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	c.JSON(201, gin.H{"name": body.Name})
})
```

**逐个解释 tag 里写了什么**：

| tag | 作用 |
|---|---|
| `json:"name"` | 前端传的 key 叫 `name`，对应这个字段 |
| `required` | 必须传，不传直接报错 |
| `min=2,max=20` | 长度在 2 到 20 之间 |
| `email` | 必须是邮箱格式 |

FastAPI 等价物：

```python
from pydantic import BaseModel, Field, EmailStr

class CreateUser(BaseModel):
    name: str = Field(min_length=2, max_length=20)
    email: EmailStr
    age: int = Field(ge=0, le=150)

@app.post("/users", status_code=201)
def create_user(body: CreateUser):
    return {"name": body.name}
```

**手把手验证**：用 PowerShell 传个错的试试。

```powershell
curl -X POST http://127.0.0.1:8000/users `
  -H "Content-Type: application/json" `
  -d '{\"name\":\"a\",\"email\":\"bad\",\"age\":200}'
```

你会看到一大串英文报错，大概是：

```text
Key: 'CreateUser.Name' Error:Field validation for 'Name' failed on the 'min' tag
Key: 'CreateUser.Email' Error:Field validation for 'Email' failed on the 'email' tag
```

**故意看一次这个报错**，比看文档记住得牢。

### 2.4 两边的差异表

| | FastAPI | Gin |
|---|---|---|
| 校验写在哪 | 类型注解 + `Field()` | struct 的 `binding` tag |
| 字段必填 | 默认必填 | 必须显式写 `required` |
| 校验失败返回 | 自动 422，结构化 JSON | 手动 400，一整条字符串 |
| 嵌套对象 | 自动递归校验 | 每层都要标 `required` |
| 值转换 | 自动 | 自己 `strconv` |

Gin 的报错是**一整条字符串**，前端不好解析。想漂亮点就自己包一层——这是第 5 节的内容。

### 2.5 翻车现场

- **字段首字母小写**：`name string` 是私有字段，`ShouldBindJSON` 填不进去，永远拿到空值。必须 `Name`。
- **tag 写错名字**：`binding` 里引用的名字对不上，报错信息会很奇怪。
- **以为不写 `binding` 也会校验**：不会。不写就是**什么都不检查**，零值照样通过。

---

## 3. 路由分组

FastAPI 用 `APIRouter`，Gin 用 `Group`。

```go
api := r.Group("/api/v1")
{
	users := api.Group("/users")
	users.GET("", listUsers)
	users.POST("", createUser)
	users.GET("/:id", getUser)
}
```

外面那对大括号 `{}` **不是语法要求**，是社区习惯——一眼能看出哪些路由属于这个组。Go 里这种"纯粹给人看"的块很常见，习惯就好。

FastAPI：

```python
router = APIRouter(prefix="/api/v1")

@router.get("/users")
def list_users(): ...

app.include_router(router)
```

**命名差异**：Python 用关键字参数 `prefix=`，Go 把路径直接当参数传进去。功能一一对应。

---

## 4. 中间件（结构差异最大）

这节值得单独坐着慢慢看，因为两边的"中间件"不是同一个东西。

### 4.1 Gin：中间件就是一个函数

```go
func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.GetHeader("Authorization")
		if token == "" {
			c.JSON(401, gin.H{"error": "未登录"})
			c.Abort() // 终止，后面的都不执行了
			return
		}
		c.Set("token", token) // 存点东西给后面的 handler 用
		c.Next()              // 放行，继续走
	}
}

r.Use(AuthMiddleware())
```

四个要点：

- `c.Next()` = 放行；`c.Abort()` = 拦截
- `c.Set / c.Get` = 中间件之间传话
- `r.Use()` 只对**注册在它之后**的路由生效，顺序很重要
- `c.Abort()` 后面照样要写 `return`，否则函数继续跑

### 4.2 FastAPI：其实是两层东西

**第一层，全局包一层**：

```python
@app.middleware("http")
async def auth(request: Request, call_next):
    if not request.headers.get("authorization"):
        return JSONResponse({"error": "未登录"}, status_code=401)
    return await call_next(request)
```

**第二层，依赖注入（更常用，能按路由启用）**：

```python
def get_token(authorization: str = Header(...)):
    if not authorization:
        raise HTTPException(401, "未登录")
    return authorization

@app.get("/profile")
def profile(token: str = Depends(get_token)):
    return {"token": token}
```

### 4.3 关键区别

| | FastAPI | Gin |
|---|---|---|
| 能按路由启用吗 | 能（`Depends`） | 能（分组或单路由传参） |
| 中间件存的值有类型吗 | 有，Python 有类型注解 | 没有，`c.Get` 返回 `any` |
| 怎么拦截 | `raise HTTPException` | `c.Abort()` |
| 怎么继续 | 正常返回 | `c.Next()` |

Gin 拿值必须类型断言，这是新手最容易卡住的地方：

```go
v, ok := c.Get("token")
if !ok {
	c.JSON(401, gin.H{"error": "未登录"})
	return
}
token := v.(string) // 断言：我认为它是 string
```

写 `v.(string)` 时如果实际不是字符串，会 panic。所以稳妥写法是双返回值：

```go
token, ok := v.(string)
```

> 小提醒：Go 没有泛型容器帮你保存类型，`any` 这里就是"我不确定是什么，你自己检查"的意思。

---

## 5. 错误处理

FastAPI 用 `raise HTTPException(404, "找不到")`，一句话就中断了。

Gin 里，**错误不是异常，是一个要往下传的值**。

```go
r.GET("/users/:id", func(c *gin.Context) {
	u, err := findUser(c.Param("id"))
	if err != nil {
		c.JSON(404, gin.H{"detail": "找不到"})
		return // 必须写！不然代码继续往下跑
	}
	c.JSON(200, u)
})
```

**最容易踩的坑**：忘了 `return`，于是 404 已经发出去了，函数还在跑，又执行了 `c.JSON(200, u)`，浏览器就报错了，服务端日志出现 `headers already written`。

Python 里 `raise` 天然中断，不用惦记 `return`；从 Python 过来的人几乎人人中招一次。

Go 的错误一路往下传，长这样：

```go
func findUser(id string) (*User, error) {
	if id == "" {
		return nil, errors.New("id 为空")
	}
	return &User{ID: id}, nil
}
```

调用方永远要写 `if err != nil`。这看起来啰嗦，但好处是：**每个可能出错的地方都明晃晃摆在眼前**，不会像 Python 那样一个异常不知道从哪飞出来。

---

## 6. 并发：最大的真差异

坐稳，这节容易绕。

**FastAPI 的 `async def` 是单线程事件循环**：只有 `await` 那一刻才切换任务。一个 CPU 密集的活，还是只占一个核心。

**Gin 里每个请求一个 goroutine**，Go 运行时自动调度到多个核心上，你什么都不用写。

```go
// 就这样，没有任何特殊写法
r.GET("/slow", func(c *gin.Context) {
	time.Sleep(time.Second) // 只阻塞当前这个 goroutine，别人的请求照跑
	c.JSON(200, gin.H{"ok": true})
})
```

同一段逻辑搬到 FastAPI，会**卡住整个服务**：

```python
@app.get("/slow")
async def slow():
    time.sleep(1)   # 错！整个事件循环被堵死，别的请求全等着
    return {"ok": True}


@app.get("/slow")
def slow():         # 正确：普通 def 会跑进线程池
    time.sleep(1)
    return {"ok": True}
```

**结论**：Go 这边基本不用操心"同步还是异步"这个决定。代价是没有 `await` 那种描述执行顺序的语法，要组织顺序逻辑时用 channel 和 `errgroup`。

> 打个比方：FastAPI 是一个很会安排时间的服务员，一次只干一件事但切换很快；Gin 是会分身的服务员，来一个客人就变一个自己出来。

---

## 7. 返回 JSON 结构

Gin 这边很直接：

```go
c.JSON(200, gin.H{"status": "ok", "data": user})
```

`gin.H` 就是 `map[string]any` 的别名，写起来顺手，但**字段没有类型保护**。要稳妥就用 struct：

```go
type Resp struct {
	Status string `json:"status"`
	Data   any    `json:"data"`
}
c.JSON(200, Resp{Status: "ok", Data: user})
```

FastAPI 里 return dict 或 Pydantic 模型都行，而且模型可以顺便过滤字段（`response_model` 只吐出声明过的）。Gin 想过滤字段，只能单独定义一个精简 struct 再赋值。

---

## 8. 自动文档（Gin 的短板）

FastAPI 白送 `/docs`（Swagger）和 `/redoc`，点开就能试接口。

Gin 要自己装工具：

```powershell
go install github.com/swaggo/swag/cmd/swag@latest
```

然后在 handler 上面写注释：

```go
// @Summary 获取用户
// @Param id path int true "用户ID"
// @Success 200 {object} User
// @Router /users/{id} [get]
func getUser(c *gin.Context) { ... }
```

再跑 `swag init` 生成文档，最后引入 `gin-swagger` 才能看页面。

**吐槽一句**：注释写起来不麻烦，但生成物是静态文件，改一次接口要再跑一次命令，时间久了注释和代码会脱节。**这块 FastAPI 明显省事**，选型时值得算进成本。

---

## 9. 数据库

FastAPI 通常配 SQLAlchemy + Alembic。

Gin 没有"官方推荐"，主流两条路：

| 路线 | 用什么 | 特点 |
|---|---|---|
| 手写 SQL | `database/sql`（+ `sqlx` 更顺手） | 完全可控，代码多一些 |
| ORM | `gorm.io/gorm` | 像 SQLAlchemy，但自动迁移更激进 |

### 9.1 先手写一次（推荐入门走这条）

```go
import (
	"database/sql"
	_ "modernc.org/sqlite" // 纯 Go 驱动，不需要 CGO
)

db, err := sql.Open("sqlite", "app.db")
if err != nil {
	panic(err)
}
defer db.Close()

_, err = db.Exec(`CREATE TABLE IF NOT EXISTS users (
	id   INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL
)`)
```

> 注意 `_ "modernc.org/sqlite"` 前面那个下划线：表示"我要它执行初始化注册驱动，但我不直接用这个名字"。这是 Go 的惯例写法。

查询：

```go
rows, err := db.Query("SELECT id, name FROM users")
if err != nil { ... }
defer rows.Close()
for rows.Next() {
	var id int
	var name string
	if err := rows.Scan(&id, &name); err != nil { ... }
	// 用 id / name
}
```

### 9.2 GORM 最小用法

```go
type User struct {
	ID   uint   `gorm:"primaryKey"`
	Name string `gorm:"size:20"`
}

db, _ := gorm.Open(sqlite.Open("app.db"), &gorm.Config{})
db.AutoMigrate(&User{})
db.Create(&User{Name: "张三"})
```

**和 SQLAlchemy 的两个差别**：

- **零值坑**：`Age int` 是 0 时，GORM 可能当成"没设置"而不更新。要区分就得用 `*int` 或显式 `Select`。
- **没有 model / schema 分离**：Python 常常一个表一个 Pydantic 模型，Go 通常**一个 struct 走到底**。

---

## 10. 项目结构

FastAPI 常见：

```text
app/
├── main.py
├── routers/
├── models/
├── schemas/
└── core/config.py
```

Gin 常见（没有强制规范，社区默认这一套）：

```text
.
├── main.go
├── go.mod
├── internal/
│   ├── handler/   # 相当于 routers
│   ├── service/   # 业务逻辑
│   ├── model/     # 数据库 struct
│   └── router/    # 路由注册
└── configs/
```

**关键差异**：`internal/` 是**编译期强制**的——外部模块 import 里面的包会直接编译失败。Python 靠下划线"约好别碰"，Go 是"想碰也碰不到"。这一点第一次见会觉得很爽。

配置方面，FastAPI 常用 `pydantic-settings` 读 `.env`；Gin 一般是 `os.Getenv` 手读，或者上 `viper`。

---

## 11. 测试

FastAPI 用 `TestClient`，一行发请求。

Gin 用标准库 `net/http/httptest`，不需要第三方。

```go
func TestHealth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/health", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/health", nil)
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("期望 200，实际 %d", w.Code)
	}
}
```

```python
from fastapi.testclient import TestClient

def test_health():
    client = TestClient(app)
    assert client.get("/health").status_code == 200
```

思路一样，Go 只是要自己构造 router 和 recorder。跑测试：

```powershell
go test ./...
```

---

## 12. 一张总对照表（抄下来当词典）

| 做的事 | FastAPI | Gin |
|---|---|---|
| 注册路由 | `@app.get("/x")` | `r.GET("/x", h)` |
| 路径参数 | `{id}` + 类型注解 | `:id` + `c.Param()` |
| 查询参数 | 函数参数默认值 | `c.Query()` / `c.DefaultQuery()` |
| 请求体 | Pydantic 类 | struct + `binding` tag |
| 校验失败 | 自动 422，结构化 | 手动 400，字符串 |
| 路由分组 | `APIRouter(prefix=)` | `r.Group()` |
| 中间件 | `@app.middleware` / `Depends` | `c.Next()` / `c.Abort()` |
| 跨中间件传值 | 返回值 + 依赖注入 | `c.Set()` / `c.Get()` + 断言 |
| 抛错 | `raise HTTPException` | `c.JSON(...)` + `return` |
| 异步 | `async def` + `await` | 默认 goroutine，无需声明 |
| 自动文档 | 自带 `/docs` | `swag` 生成 |
| 测试 | `TestClient` | `httptest` |
| 依赖文件 | `requirements.txt` | `go.mod` + `go.sum` |
| 部署 | 要 Python 环境 | 编译成单个 exe |

---

## 13. 从 FastAPI 过来最容易踩的 8 个坑

1. **忘了 `return`**：错误响应发出去后代码继续跑，响应被写两次。
2. **把 `c.Param()` 当数字用**：它永远是 `string`，要 `strconv.Atoi`。
3. **以为会自动校验**：不写 `binding` tag 就什么都不检查。
4. **`c.Get` 忘了断言**：返回的是 `any`，当 string 用会编译报错。
5. **struct 字段首字母小写**：`name` 是私有字段，JSON 序列化不出来，必须 `Name`。
6. **`json` tag 和 `binding` 名字对不上**：前端传的 key 找不到，看着有值实际是零值。
7. **改完代码没重编译**：`go run .` 跑的是编译后的程序，改了就重启。想要热重载装 `air`，FastAPI 的 `--reload` 是白送的。
8. **零值 vs 没传**：`Age int` 传 0 和不传都是 0，要区分得用 `*int`。

---

## 14. 学习顺序（照着打卡就行）

| 天 | 干什么 | 多久 |
|---|---|---|
| 1 | 用 `net/http` 写一个 handler，搞懂 `http.ResponseWriter` 是啥 | 30 分钟 |
| 2 | 换 Gin，写 `/health` + 一个带路径参数的路由 | 1 小时 |
| 3 | 加 POST 接口 + `binding` 校验，故意传错看报错 | 1 小时 |
| 4 | 加路由分组 + 一个鉴权中间件 | 1 小时 |
| 5 | 用 `database/sql` 手写一次增删改查 | 2 小时 |
| 6 | 用 `httptest` 给接口写测试 | 1 小时 |
| 7 | 再考虑 GORM、swag、viper 这些 | — |

第 1 天别跳。直接上 Gin 会让你以为 `c *gin.Context` 是 Go 自带的语法，后面全是糊的。

---

## 15. 什么时候该选哪个

**继续用 FastAPI**：

- 团队本来就是 Python
- 需要 numpy / pandas / torch 这些生态
- 极度依赖自动文档和快速迭代
- 主要是 IO 密集、并发量中等

**换成 Gin**：

- 要单二进制部署、镜像小、启动快
- 并发量大，不想调 `uvicorn workers`
- 不想在服务器上装 Python 环境和依赖
- 团队本来就会 Go

**别只因为"Go 更快"就换**。大部分业务的瓶颈在数据库和网络，不在 Web 框架。FastAPI 配几个 worker，量级不够时换框架解决不了问题。

---

嗷，看完了就快去敲第 1 节，光看是学不会的~ 卡住了回来问我，小牢狼摇着尾巴等你。
