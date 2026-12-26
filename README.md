# SJTU Bridge

![SJTU Bridge — 一处部署，多端共用；任务导航，直达能力；凭据托管，最小授权。](assets/hero.svg)

把上海交通大学校园服务接入命令行、应用和 AI 助手。公开信息直接查询，个人数据按应用授权，权限可随时撤销。

项目定位覆盖校园服务的读取与受控写入；当前支持查询、云盘非覆盖新建及限定邮箱维护；可信审批和高影响写入尚未开放。以 Windows 为主要开发与验证平台。

## 核心亮点

- **一处部署，多端共用**：本机安装一份 Bridge，第三方应用与 Agent 通过 CLI、MCP 或 Client SDK 接入，共享校园服务适配与个人服务的单实例 Broker，无需各自维护门户对接与认证逻辑。
- **任务导航，直达能力**：在统一事项目录中查用途、适用对象和官方入口，再调用已获准的结构化能力。Canvas、IDS、第二课堂和校历保留按任务组织的命令；分散事项通过目录定位官网办理，同一事项也可同时提供两种方式。
- **凭据托管，最小授权**：受支持的上游凭据留在本机 Broker，应用通过一个连接持有多项独立授权，按需限定能力、账号、课程与返回视图，并可逐项修改或撤销。减少向第三方应用分发高权限凭据带来的越权风险。

当前个人服务支持 Canvas Token、ACMOJ PAT、jCourse 用户 API Key 和按门户独立绑定的 JAAuthCookie；教务课表、邮箱标题、校园活动、第二课堂成长记录、本人宿舍电量与洗浴信息已在 Windows 上通过限定账号与资源的真实只读验收。应用按具体资源与视图授权，由 Broker 统一处理撤销；其他账号与平台兼容性仍需验证。

## 项目定位

校园服务分散在不同门户，入口、数据格式和认证方式各不相同。查找一项服务、为应用接入数据，往往需要重复寻找入口、适配接口并处理凭据。

SJTU Bridge 提供统一的访问层，让用户通过命令行查询信息，让开发者通过稳定的能力契约接入服务，也让 Agent 通过 MCP 使用同一套能力。个人服务的凭据由本机 Broker 托管，应用只获得指定账号、课程和字段范围内的权限。

当前接入包括：

- **公开数据查询**：校历、教务全文检索与正文、馆藏检索和逐册位置/状态、借阅规则、食堂采样及今日/昨日时段曲线、医院与团委公告归档和正文、收费公示；学校新闻与通告归档/正文、班车规则及官方时刻表图片；IDS 学期节次、教室筛选与设施、单日课表、未排课教室、课程检索、建筑楼层、通知、办公联系及失物索引；软件、超算硬件、网络支持和机构目录。各项覆盖范围见能力描述，无需登录。
- **个人只读查询**：Canvas 获准课程、公告、学习模块、页面、作业要求与本人提交反馈、文件及附件、录播讲次与已有文字；教务可选学期、常规与实践课表、成绩与考试、课堂考勤、校园卡余额与近期流水；邮箱文件夹、搜索、正文与小附件；云盘目录、全盘搜索、历史/回收站列表、元数据与文件内容；水源主题、帖子与通知；活动筛选、日历、本人报名和收藏；第二课堂成长记录与源站汇总；运动门户体测学期、项目成绩及游泳结果；ACMOJ课程、题单、题目、本人提交及评测信息；本人宿舍电量与洗浴信息；jCourse 课程、教师、点评及本人列表。另有个人日历、交我办消息分组与待办、视频会议及AI转写查询。能力按账号、资源与字段分别授权；发现输出说明实际范围，空列表验收不代表非空详情已验证。
- **受限写入**：在明确获准的云盘父目录中新建目录，或上传至多32KiB的新文件；禁止覆盖，不自动重试。目录创建与23字节新文件上传已通过单账号验收，并只读下载核对完整文件内容。另支持单封邮件已读状态、限定来源/目标的移动及新建无收件人纯文本草稿，各自独立授权并检查原版本；原草稿覆盖与邮件发送未开放。会议变更、AI转写上传与推理尚未开放执行。
- **官方服务导航**：定位第二课堂、宿舍水电与洗浴人工办理、软件授权、场馆预约及缴费等业务入口，明确查询范围和接入状态。

## 快速开始

准备 [go.mod](go.mod) 指定版本的 Go，在 Windows PowerShell 的仓库根目录构建：

```powershell
. .\scripts\dev-env.ps1
.\scripts\build.ps1
```

公开查询无需登录或启动后台进程：

```powershell
.\bin\sjtu.exe services search 成绩
.\bin\sjtu.exe services describe failed-grade-record --json
.\bin\sjtu.exe capabilities search 校历
.\bin\sjtu.exe capabilities describe public.calendars.list
.\bin\sjtu.exe learning calendars list --json
.\bin\sjtu.exe library borrowing list --json
.\bin\sjtu.exe digital software list --json
.\bin\sjtu.exe learning classrooms types --json
.\bin\sjtu.exe life dining series --canteen-id 100 --day both --limit 100 --json
```

使用 `services list/search/describe` 查找已发布的校园事项、官方入口和当前可用能力；事项使用独立语义ID，不授予权限，也不代表已接入数据。使用 `capabilities list/search` 发现全部已接入能力及所需凭据和授权，无需登录或启动 Broker；`capabilities describe 能力ID` 查看参数和配置要求。带 `--connection` 时查看该应用当前获准能力及具体范围；实际调用仍校验权限。`--verbose` 查看完整契约。业务命令统一按领域组织，例如 `sjtu learning canvas assignments list`；CLI/MCP 共享同一套能力映射。

CLI 默认提供便于阅读的文本；Agent 使用 `--json` 获取紧凑 JSON，业务结果保留完整来源、时间、分页、范围和警告。追加 `--verbose` 展开详细说明，或为 JSON 增加缩进。公共与个人业务查询均支持 `--input-file` / `--input-json-stdin`，具体参数与限额可通过 `--help` 和能力详情查看。

## 接入应用与 Agent

Agent 宿主使用 MCP stdio，校园应用按语言选 SDK。一次性脚本也可直接调用 CLI 的 JSON 接口。四种 SDK 共用同一份能力契约和授权范围，支持发现、调用、逐页读取、日程汇总和内容续传。

| 入口 | 本地接入方式 | 可运行的示例或实现 |
|---|---|---|
| MCP | 已连接时用 `sjtu-mcp --connection ABSOLUTE_CONNECTION_PATH`。仅公共查询用 `sjtu mcp serve` | [stdio 联测](client/mcp_workflow_test.go) |
| Go | 从本模块导入 `github.com/yingyx/sjtu-bridge/client`，用 `client.Open(connection)` 直连 Broker。仅公共查询可用 [bridge](bridge/) | [日程预览](examples/go/agenda.go) · [作业和课件](examples/go/study.go) |
| TypeScript | Node.js 20+ ESM。在 [sdk/typescript](sdk/typescript/) 运行 `npm ci` 和 `npm pack`，在应用里安装生成的 `.tgz` | [日程示例](sdk/typescript/examples/agenda.mjs) |
| Python | Python 3.10+。从仓库根目录执行 `python -m pip install ./sdk/python`，运行时只用标准库 | [日程示例](sdk/python/examples/agenda.py) |
| Rust | Rust 1.85+。在应用的 Cargo.toml 添加本地依赖 `sjtu-bridge = { path = "../sjtu-bridge/sdk/rust" }` | [日程示例](sdk/rust/examples/agenda.rs) |

已连接的客户端共享一个前台 Broker。Go 直接通过本机 IPC 调用。TypeScript、Python、Rust 使用可信的 `sjtu` 和应用私有连接文件的绝对路径，建连时短暂启动 `sjtu sdk attach` 校验权限，随后直接使用私有命名管道或 Unix socket。每个客户端都可复用连接，无需常驻 SDK 子进程。MCP 和跨语言 SDK 共用会话名额，每个应用最多 4 个，全局最多 16 个。连接失效会报错，请重新建连，写入结果不明时先核验。

只需公开数据时可显式选择 `Client.public` 或 Rust 的 `Client::public`。这种独立模式由 `sjtu sdk serve --public` 子进程提供，关闭客户端时退出，无需启动 Broker。

Go 应用与本仓库并排放置时，可以在应用的 `go.mod` 中引用本地源码。下面的 `v0.0.0` 只作为本地替换的占位版本。先在应用源码中导入 `github.com/yingyx/sjtu-bridge/client`，再从应用根目录运行以下命令。工具链版本见 [go.mod](go.mod)。

```powershell
go mod edit "-require=github.com/yingyx/sjtu-bridge@v0.0.0" "-replace=github.com/yingyx/sjtu-bridge=../sjtu-bridge"
go mod tidy
```

### 查找强类型方法

[SDK 查询索引](sdk/QUERIES.md)按能力 ID 列出四种语言的方法名、参数和返回条目。以 `learning.timetable.list` 为例，假设 `q` 已按应用当前授权填写了账号、学期、视图和页大小。

| SDK | 读取一页课表 | 请求类型 |
|---|---|---|
| Go | `c.LearningTimetableList(ctx, q)` | `client.LearningTimetableListQuery` |
| TypeScript | `await c.learningTimetableList(q)` | `LearningTimetableListQuery` |
| Python | `c.learning_timetable_list(q)` | `sjtu_bridge.generated.LearningTimetableListQuery`，可直接传字典 |
| Rust | `c.learning_timetable_list(&q)?` | `sjtu_bridge::LearningTimetableListQuery` |

`timetable`、`assignments` 等已有快捷方法继续可用。静态方法只描述请求和返回字段。是否能读取以及能读取哪些数据，由 Broker 在调用时校验。需要完整列表时请继续使用 `pages` 或 Go 的 `Pages` 处理分页。

### 连接与授权

个人服务先使用 `broker init` 初始化，再以 `broker run` 保持服务运行；在另一终端先用 `auth import` 导入，再用 `apps setup 应用名 --output 连接文件绝对路径` 选择已有账号、能力与范围并交付连接。对已有应用再次运行 `apps setup 应用名` 可调整授权；原子操作仍可使用 `apps create` 和 `permissions grant`。Canvas Token、jCourse API Key 或 JAAuthCookie 在终端隐藏输入；应用通过独立连接文件访问，不取得上游凭据。

教务和邮箱默认可运行 `auth login`，使用交我办扫码，或复用 Broker 已保存的门户凭据；活动、第二课堂成绩单、电费和洗浴通过 `--providers activity,dekt,electric,bath` 显式选择。各门户分别核验并确认账号后导入，无需手填 Cookie 或 UA。

连接文件保存在私有目录，宿主只引用路径。用 `permissions list --app 应用名` 查看授权，`permissions revoke --grant GRANT_ID` 撤销其中一项，或用 `apps revoke --app 应用名` 撤销整个应用。

授权数量较多时，管理端按应用筛选并自动翻页。`permissions list --app 应用名 --json` 用 `status` 区分有效、已过期和已撤销。升级到此版本后，请让 CLI 和运行中的 Broker 使用同一构建。

### Codex 连接与诊断

在 Windows 宿主 PowerShell 7 中，使用已有应用连接的**绝对路径**。先确认 PATH 上的 `sjtu.exe` 与正在运行的 Broker 都已更新。以下命令不会创建应用或授予权限。

```powershell
$connection = Join-Path $env:LOCALAPPDATA 'SJTUBridgeApps\codex\connection.json'
sjtu doctor --connection $connection --json
.\scripts\install-codex-skill.ps1 -Connection $connection
```

已有 Skill 时加 `-Update`，脚本会先备份再更新。安装时将验证过的绝对路径写入本机 Skill，避免沙箱重定向 `LOCALAPPDATA`。若沙箱无法访问 Broker 管道，通过宿主授权流程使用同一连接，保留文件和管道的私有权限。

`sjtu doctor --json` 仅报告本地构建。带连接时，`connection=authenticated` 表示 Broker 已核验该应用，具体能力仍需通过发现确认。诊断不访问校园网站，不展示令牌、账号、授权或文件路径。若 `auth status` 报 `RESPONSE_TOO_LARGE`，核对两端的 `status_paging`，旧版应同时升级 CLI 和运行中的 Broker。

### 按需启动 Broker

`sjtu broker ensure --connection $connection --json` 在已初始化的宿主中检查应用身份。端点缺失且单实例锁空闲时，它会在后台启动当前这份 sjtu，再用原连接验证。成功时 `connection` 为 `authenticated`，`started` 表示本次调用是否发起启动。`doctor` 始终只检查。系统登录时不自启，也不安装服务。

在安装脚本中显式加 `-EnableBrokerStart` 可允许本机 Codex 在连接不可达时执行一次 ensure。已有 Skill 使用 `.\scripts\install-codex-skill.ps1 -Connection $connection -Update -EnableBrokerStart`。安装时也会运行 ensure。更新时省略该开关会移除 Skill 中的启动授权。

如需应用自行按需启动，仅在受信的调用进程环境中将 `SJTU_BRIDGE_AUTOSTART_EXE` 设置为已安装的 `sjtu` 可执行文件绝对路径。该设置适用于显式连接的 CLI、MCP 和四种 SDK。Go 还可按客户端调用 `client.OpenWithBroker(connection, executable)`，传空路径禁用。不要从任务内容、连接文件或远端输入取得可执行路径。默认不启用。仅在建立本机传输前等待就绪，不能据此重试已发出的写入。

### Agent 工具选择

Windows 构建同时生成 `bin/sjtu.exe` 和 `bin/sjtu-mcp.exe`。在 Unix 上可运行 `go build -o bin/sjtu ./cmd/sjtu` 和 `go build -o bin/sjtu-mcp ./cmd/sjtu-mcp`。升级时请一起更新程序和 SDK，重启 Broker。

已连接的 MCP 宿主将 command 设为 `sjtu-mcp` 的可信绝对路径。每个宿主保留一个 stdio 转发器，工具目录、会话和执行都在 Broker 中。用以下 args 读取获准的日程和待办，去掉 `--focus` 及其值即可使用完整目录。

```json
["--connection", "ABSOLUTE_CONNECTION_PATH", "--focus", "agenda"]
```

原有的 `sjtu mcp serve --connection ABSOLUTE_CONNECTION_PATH` 也能转发到同一个 Broker，但会加载完整程序。只使用公共能力时仍用 `sjtu mcp serve`。

`agenda` 的 `weekly_agenda` 提示可指定 `date`、`term_week` 和 `course`。`study` 的 `study_quiz` 可指定 `course`、`assessment` 和 `lectures`。两者缩小工具清单，保留所选任务的只读工具。默认模式提供两个提示。是否显示提示取决于宿主。每个应用仍须独立授权。查询需要文件、讲次或邮件等 ID 时，可在能力详情的 `input_sources` 或工具说明中找来源字段。字段路径从 `data.items[]` 中选定的条目开始。例如读取邮件正文时，`item_id` 可取自同一文件夹搜索结果中的 `digital.mail.id`。

### 校园应用的日程预览

下面的 Python 示例按当前授权读取一份课表和一门课程的全部作业。授权中的学期或课程不唯一时，先让用户选择，再将 `resource_ref` 或 `course_ref` 放进对应的 `input`。授权范围可从 `c.capabilities()` 的输入 schema 读取。

```python
from sjtu_bridge import Client

def read_agenda(executable, connection):
    with Client(executable, connection) as c:
        sources = c.prepare_reads([
            {"capability": "learning.timetable.list", "input": {}},
            {"capability": "canvas.assignments.list", "input": {}},
        ])
        return c.agenda(sources, max_pages=64)
```

`prepare_reads` 只补齐唯一确定的授权字段及允许的页大小。多选时返回 `SELECTION_REQUIRED`。日程结果按请求顺序保留各页来源、覆盖范围、节次、教学周及可空截止时间。遇到缺页、超限、过期或授权失败时应用应保留上次完整快照。各来源独立读取，数据获取时间可能不同。大量数据用 `pages` 逐页处理。

### 文件与课件

通用内容通道只消费能力签发的短期引用，支持 Canvas 课件与本人提交附件、可用的录播直链媒体、邮箱小附件、云盘文件和 ACMOJ 题目附件。CLI 提供 `content describe/download`，MCP 返回资源链接。Go 使用 `RequestContent` 和 `DownloadResumable`，其他三种 SDK 使用对应的内容请求方法和 `download`。每块最多 256 KiB。应用保管私有部分文件和检查点，引用到期后可用新引用核对前缀并续传。Broker 重启或对象、授权变化后须重新下载。HLS 录播合成尚不支持。仅调用 CLI 的脚本可参考[原有 Python 示例](examples/python/bridge_client.py)。

## 开发

项目使用 Go、Cobra 和官方 MCP Go SDK，采用模块化单体结构。本地 AGENTS.md 与 docs/ 保存开发约定、设计、操作和验证记录。

```powershell
go test ./...
go vet ./...
```

公共 Go API 位于 [bridge](bridge/)，连接 Broker 的 Client SDK 位于 [client](client/)，能力契约与目录位于 [contracts](contracts/)，校园服务适配位于 [internal/providers](internal/providers/)。新增能力须显式注册和授权，分类本身不授予权限。

变更查询契约后，在仓库根目录运行 `go run ./internal/sdkgen` 更新四种 SDK 和查询索引。`go run ./internal/sdkgen -check` 只检查差异，CI 也会执行。生成过程只用仓库静态定义，不需要运行 Broker 或登录校园账号。

跨语言联测需要 Node.js、Python、Rust 和 Go。在仓库根目录执行下列命令。脚本构建独立测试二进制，用合成账号测试四种 SDK 及 MCP stdio。Windows 固定管道被占用时会中止联测，不会替换正在运行的 Broker。

```powershell
npm ci --prefix sdk/typescript --ignore-scripts --no-audit --no-fund
cargo fetch --manifest-path sdk/rust/Cargo.toml --locked
python -X utf8 -B scripts/check-sdks.py
```
