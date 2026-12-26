# SJTU Bridge 接入指南

公开查询无需登录。接入个人服务时，先[为应用授权](#连接与授权)，再配置 AI 助手或客户端。个人服务目前主要在 Windows 上验证，其他平台仍待实机验证。

## 安装

按[快速开始](../README.md#快速开始)安装 `sjtu` 和 `sjtu-mcp`。用 `go env GOBIN` 查看安装位置。如果输出为空，使用 `go env GOPATH` 返回目录下的 `bin`。将该目录加入 `PATH` 后，用 `sjtu --help` 检查安装。

## 查找服务

- 找办事入口用 `sjtu services search 场馆预约`。目录会列出官网地址和已接入的操作。
- 找查询工具用 `sjtu capabilities search "Canvas DDL"`。用 `sjtu capabilities describe canvas.assignments.list` 查看参数和示例。加上 `--connection FILE` 可查看该应用获准的范围。
- 终端默认显示文本。给脚本或 Agent 使用时加 `--json`，用 `--help` 查看参数。

## 连接与授权

本机 Broker 保管校园凭据。为每个应用单独创建连接，示例中的 `FILE` 代表对应连接文件的绝对路径。请把连接文件保存在工作区外的私有目录，只向应用提供路径。

首次使用时在终端运行 `sjtu broker init`，然后运行 `sjtu broker run` 并保持运行。

以只读作业截止时间的日历应用为例，在另一个终端运行以下命令。只在隐藏输入提示中粘贴 Canvas Token。在配置向导中选择作业查询、指定课程和截止时间视图（`deadlines_v1`）。

```sh
sjtu auth import --provider canvas --account main
sjtu apps setup calendar
sjtu permissions list --app calendar
```

接入教务课表可用 `sjtu auth login --providers teaching` 扫码登录，再运行配置向导。登录或导入凭据后仍需单独授权。

用 `sjtu doctor --connection FILE --json` 检查连接。`authenticated` 表示应用身份已验证，用 `sjtu capabilities list --connection FILE` 查看实际授权。

- 再次运行 `sjtu apps setup calendar` 调整授权。
- 用 `sjtu permissions revoke --grant GRANT_ID` 撤销列表中的一项授权。
- 用 `sjtu apps revoke --app calendar` 撤销整个应用。

写入需要单独授权。目前仅支持在指定云盘目录下新建目录或上传新文件，以及更改邮件已读状态、移动邮件和新建纯文本草稿。写入结果不明时请先核验，避免重复操作。

## 接入应用与 Agent

### MCP

只查公开数据时，在支持 MCP stdio 的客户端中运行 `sjtu mcp serve`。使用个人授权时改用 `sjtu-mcp --connection FILE`。

MCP 宿主的 `command` 使用可信程序的绝对路径。以日程助手为例，选择 `sjtu-mcp` 并将 `args` 设为 `["--connection", "FILE", "--focus", "agenda"]`。将 `agenda` 换成 `study` 可聚焦学习任务。两种模式只展示相关只读工具，省略 `--focus` 及其值可使用完整的获准目录。

### SDK

[Go](../examples/go/agenda.go) · [TypeScript](../sdk/typescript/examples/agenda.mjs) · [Python](../sdk/python/examples/agenda.py) · [Rust](../sdk/rust/examples/agenda.rs) 日程示例和 [SDK 查询索引](../sdk/QUERIES.md)

| SDK | 从本地源码接入 |
| --- | --- |
| Go | 导入 `github.com/yingyx/sjtu-bridge/client`，用 `client.Open(connection)` 连接。仅查公开数据可用 [bridge](../bridge/) |
| TypeScript | Node.js 20+ ESM。在 [sdk/typescript](../sdk/typescript/) 运行 `npm ci` 和 `npm pack`，在应用中安装生成的包 |
| Python | Python 3.10+。在仓库根目录运行 `python -m pip install ./sdk/python` |
| Rust | Rust 1.85+。在应用的 `Cargo.toml` 中添加指向 [sdk/rust](../sdk/rust/) 的本地依赖 `sjtu-bridge` |

TypeScript、Python 和 Rust 客户端使用 `sjtu` 与连接文件的绝对路径。完整列表需逐页读取，文件下载需先取得内容引用，示例见 [Go 作业与课件](../examples/go/study.go)。

## 可选配置

<details>
<summary>在 Windows 上安装 Codex Skill</summary>

如果希望 Codex 通过 CLI 使用已有的应用连接，请在宿主 PowerShell 7 中，从仓库根目录运行 `./scripts/install-codex-skill.ps1 -Connection FILE`。更新[已有 Skill](../skills/sjtu-bridge/SKILL.md) 时加 `-Update`。安装脚本只使用你指定的连接，不会创建应用或授予校园服务权限。

</details>

<details>
<summary>按需启动 Broker</summary>

如果不想一直开着 `sjtu broker run` 的终端，初始化并创建连接后，可用 `sjtu broker ensure --connection FILE --json` 在需要时后台启动 Broker 并验证连接。`sjtu doctor` 只检查连接。

若要允许 Codex 在连接不可达时尝试启动 Broker，安装或更新 Skill 时加 `-EnableBrokerStart`。安装脚本也会立即执行一次 `ensure`。更新时省略该选项会移除此授权。

对于 CLI、MCP 和四种 SDK，可在受信的调用进程中将 `SJTU_BRIDGE_AUTOSTART_EXE` 设为已安装的 `sjtu` 绝对路径。Go 也可调用 `client.OpenWithBroker(connection, executable)`。默认关闭，路径不可取自任务内容、连接文件或远端输入。

</details>
