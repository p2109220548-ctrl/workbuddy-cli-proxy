# workbuddy-cli-proxy

把**腾讯 CodeBuddy**（`copilot.tencent.com`）封装成 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)（CPA）插件。任何支持 OpenAI / Anthropic 协议的客户端（Claude Code、Cursor、Cline、SDK……）都能直接调用 CodeBuddy 背后的模型。

对 [Sliverkiss/cpa-plugin](https://github.com/Sliverkiss/cpa-plugin) 公开 `workbuddy.so` 的 clean-room 逆向重写，补齐了源码与多架构构建；workbuddy 的原始设计归属 Sliverkiss。

本仓库基于 [WslzGmzs/workbuddy-cli-proxy](https://github.com/WslzGmzs/workbuddy-cli-proxy) v0.3.2。感谢上游与原始作者。

插件 ID：`workbuddy` · 模块：`github.com/p2109220548-ctrl/workbuddy-cli-proxy` · 本次正式版本 **v0.3.4**

## v0.3.4 有什么变化

- 模型表扩到 **22 个**，新增 `minimax-m2.7` 与 `minimax-m3.1-flash` 两个 MiniMax 条目。
- 思考档位覆盖 **6 款模型**，其中 MiniMax M3.1 Flash 支持五档，完整表见[思考模式](#思考模式)。
- Windows 安装包和校验清单见 Release，升级步骤见[安装](#安装)。
- 已在 CPA **v8.0.15 / v8.1.10**（Windows x64，带插件支持）实测，其他版本未逐一验证。

可通过下列页面下载正式安装包。

- [最新发布页](https://github.com/p2109220548-ctrl/workbuddy-cli-proxy/releases/latest)
- [v0.3.4 发布页](https://github.com/p2109220548-ctrl/workbuddy-cli-proxy/releases/tag/v0.3.4)

### 三处版本号核对

安装时可以分别核对以下三处。

| 位置 | 是什么 | 谁决定 |
|------|--------|--------|
| `main` 分支 | 源码，给开发者和构建用 | 最后一次提交 |
| GitHub Release | 可安装的 ZIP，内含编译好的 DLL | 打 tag 后由 Actions 生成 |
| 本机 `plugins\workbuddy.dll` | CPA 真正加载的库 | 你替换的文件和重启动作 |

推送 main 会更新源码。推送版本标签并完成 Actions 构建后，商店才会读到新 Release。管理端插件列表显示当前已加载的 DLL 版本。安装新版本后重启 CPA，再查看 WorkBuddy 的版本。

## 工作原理

在 CPA 里注册为 `workbuddy` provider：

- **OAuth / 扫码登录** + token 刷新
- **手动 API Key** 凭据（上传 JSON 即可）
- 请求转发到 `copilot.tencent.com/v2/chat/completions`

## 模型

共 22 个模型 id，v0.3.4 起包含 `minimax-m2.7` 与 `minimax-m3.1-flash`：

`glm-5.2` · `glm-5.1` · `glm-5.3` · `glm-5.3-flash` · `glm-5.3-flashx` · `glm-5v-turbo` · `kimi-k2.6` · `kimi-k2.7` · `kimi-k2.8-preview` · `kimi-k3` · `minimax-m2.7` · `minimax-m3-pay` · `minimax-m3.1-flash` · `hy3` · `hy3-preview` · `hy3-preview-agent` · `hy4-preview` · `deepseek-v4-pro` · `deepseek-v4-flash` · `deepseek-v4.1-flash` · `step-5-preview` · `space-bunny`

具体可用性以 CodeBuddy 账号权限为准：同一份凭据不一定能调全部模型，权限不足时上游会直接报错。

## 安装

先判断自己属于哪种情况：

- 管理端已经加过本仓库商店源：走[商店源安装](#a-商店源安装)，让商店按 latest Release 自己拉 zip。
- Windows 上已装过旧 DLL，或商店装不上：走[Windows 手工升级](#b-windows-手工升级)。

宿主需支持原生插件，安装包架构需与 CPA 一致。本次实测宿主为 Windows x64 上的 CPA v8.0.15 与 v8.1.10。

### A. 商店源安装

仓库根目录的 [`registry.json`](registry.json) 符合 CPA 校验（`schema_version: 1`，`install` 默认 `github-release`）。CPA 读到条目后，会去 **GitHub latest Release** 拉对应平台的 zip。

`config.yaml` 加上商店源：

```yaml
plugins:
  enabled: true
  dir: "plugins"
  # 额外商店源：指向 raw registry.json（GitHub / 自建 HTTP 均可）
  store-sources:
    - "https://raw.githubusercontent.com/p2109220548-ctrl/workbuddy-cli-proxy/main/registry.json"
  configs:
    workbuddy: { enabled: true, priority: 100 }
```

然后在管理端 **插件商店** 刷新，应能看到 **WorkBuddy (CodeBuddy)**；也可以直接走接口：

```http
GET  /v0/management/plugin-store
POST /v0/management/plugin-store/workbuddy/install
```

同 ID 多源时用 `?source=` 指定。本地未推送时，也可以起个静态文件服务挂 `registry.json`，把 `store-sources` 写成那个 URL。

安装成功后确认 `plugins.configs.workbuddy.enabled: true`，重启或热加载后日志出现 `plugin loaded ... plugin_id=workbuddy`。若商店能看到插件但安装失败，多半是对应版本的 Release 资产还没生成。

### B. Windows 手工升级

从已安装的 Windows x64 版本升级时，按下列步骤操作。

1. **停止现有 CPA 实例**。确认对应的 cli-proxy-api.exe 已退出，释放 DLL 占用。
2. **备份旧 DLL**。把 `plugins\workbuddy.dll` 复制到别处，文件名带旧版本号，例如 `workbuddy_0.3.3.dll.bak`。
3. **下载安装包与校验清单**。两份文件都在 [v0.3.4 Release](https://github.com/p2109220548-ctrl/workbuddy-cli-proxy/releases/tag/v0.3.4)。
   - `workbuddy_0.3.4_windows_amd64.zip`
   - `checksums.txt`
4. **核对 SHA-256**。在下载目录打开 PowerShell：

    ```powershell
    Get-FileHash .\workbuddy_0.3.4_windows_amd64.zip -Algorithm SHA256
    Select-String -Path .\checksums.txt -Pattern 'workbuddy_0.3.4_windows_amd64.zip'
    ```

    核对两处 SHA-256 一致后再安装。

5. **解压并替换**。zip 根目录只有一个 `workbuddy.dll`，把它覆盖到 CPA 的 `plugins\` 下与旧文件同名的位置。宿主若按平台分目录，则放进 `plugins\windows\amd64\`。文件名保持 `workbuddy` 不变，它要和插件 ID 对应。
6. **启动 CPA 并验证加载**。检查管理端与模型列表。
    - 管理端插件列表中 WorkBuddy 已启用，版本为 0.3.4。
    - 也可通过管理接口 `GET /v0/management/plugins` 核对插件和版本。
    - 有效 WorkBuddy 凭据启用后，`/v1/models` 应列出 `deepseek-v4.1-flash`。发一次短流式请求确认实答。

任何一项不符就回滚：停 CPA，把备份的旧 DLL 改回 `workbuddy.dll`，再启动。

### C. 官方商店（可选）

把根 [`registry.json`](registry.json) 的 `plugins` 数组里那条 workbuddy 条目追加到
[CLIProxyAPI-Plugins-Store/registry.json](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store) 提 PR；合并后无需自配 `store-sources`。条目中的 `repository` 必须是 `https://github.com/p2109220548-ctrl/workbuddy-cli-proxy`，不带结尾斜杠，也不带 `.git`。

### D. 本地编译

构建需要 Go 1.26+ 和匹配目标架构的 C 工具链。加载需要支持原生插件的 CPA。以下命令在 Bash 中执行。

```bash
git clone https://github.com/p2109220548-ctrl/workbuddy-cli-proxy.git
cd workbuddy-cli-proxy

# 当前平台
make build
# → dist/workbuddy.so | .dylib | .dll

# 指定平台并打成商店兼容 zip
make package VERSION=0.3.4 GOOS=windows GOARCH=amd64
```

也可手写：

```bash
CGO_ENABLED=1 GOOS=windows GOARCH=amd64 \
  go build -buildmode=c-shared -ldflags "-s -w -X main.pluginVersion=0.3.4" \
  -o workbuddy.dll .
```

把产物放到 CPA 的 `plugins/`（或 `plugins/<goos>/<goarch>/`），启用配置后重启，日志出现 `plugin loaded ... plugin_id=workbuddy` 即成功。

## 凭据

### 1. 扫码 / OAuth（面板登录）

CPA 管理界面添加 workbuddy 凭据 → 扫码登录 CodeBuddy。登录后由宿主持久化（形态与 `workbuddy.json` 兼容）。

### 2. 管理页 / API 添加 API Key（推荐）

CPA 自带的 OAuth「回调 URL / 授权码」框 **不能** 用来贴 Key：宿主接口 `/v0/management/oauth-callback` 要求 `state` + `code`，面板常把内容塞进 `redirect_url` 且不带 `state`，请求在进插件前就被拒（`state is required`）。扫码登录不受影响。

#### 管理菜单

加载插件后，管理端会出现 **WorkBuddy API Key**（资源路径）：

```text
https://<cpa-host>/v0/resource/plugins/workbuddy/api-key
```

填写 Management Token + CodeBuddy API Key 即可保存。

#### HTTP API（需 management Bearer）

```bash
curl -X POST 'https://<cpa-host>/v0/management/workbuddy/api-key' \
  -H 'Authorization: Bearer <management-key>' \
  -H 'Content-Type: application/json' \
  -d '{"api_key":"YOUR_CODEBUDDY_API_KEY","user_id":"anonymous","prefix":"wb","proxy_url":"http://127.0.0.1:7890","priority":100}'
```

成功返回 `{"status":"ok","fileName":"workbuddy-key-....json",...}`，凭据经 `host.auth.save` 写入 CPA auth 目录。

### 3. 上传 auth JSON 文件

把 CodeBuddy 控制台的 API Key 写成 JSON，作为 CPA auth 文件上传 / 放入 auth 目录：

```json
{
  "type": "workbuddy",
  "auth_type": "api_key",
  "api_key": "YOUR_CODEBUDDY_API_KEY",
  "user_id": "anonymous",
  "domain": "copilot.tencent.com",
  "prefix": "wb",
  "proxy_url": "http://127.0.0.1:7890",
  "priority": 100
}
```

示例文件：[`examples/workbuddy-api-key.json`](examples/workbuddy-api-key.json)。

也支持简写字段 `apiKey`。API Key 模式不会走 token refresh；请求头会带 `Authorization: Bearer <key>` 与 `X-API-Key`。

可选字段：`enterprise_id` / `endpoint`（当前仍默认上游 `copilot.tencent.com`）。

### CPA 标准凭据字段

与 CPA 面板 / synthesizer 一致，写在 auth JSON **根级**：

| 字段 | 作用 |
|------|------|
| `prefix` | 模型前缀（单段，无 `/`）→ `AuthData.Prefix` |
| `proxy_url` | 该凭据出站 HTTP 代理 → `AuthData.ProxyURL`，插件请求会走此代理 |
| `priority` | 调度优先级（int / 数字字符串）→ `Attributes["priority"]` + metadata |
| `disabled` | `true` 时 CPA **注销该凭据的模型绑定**，插件 execute 也拒绝 |
| `excluded_models` / `excluded-models` | 对该凭据隐藏的上游模型 id 列表（与 `oauth-excluded-models` 同类） |
| `model_aliases` / `model-aliases` | CPA OAuth 模型别名：`[{"name":"上游id","alias":"客户端名","force-mapping":false}]` |

OAuth 扫码结果默认不带这些；可在 CPA 面板 PATCH 凭据，或直接编辑 auth 文件后重新加载。Refresh 时会从 host metadata/attributes **保留**已设置的值。

#### 为何「禁用了还能拉模型」？

旧版 workbuddy 用 **`model.static` 与 `ExecutorModelScopeBoth`**，模型挂在 **插件静态表** 上，不跟单条凭据走。CPA 禁用凭据时只 `UnregisterClient(auth.ID)`，**静态插件模型仍在**。

现已改为：

- `ExecutorModelScope = oauth`（仅凭据绑定模型）
- `model.static` 返回空列表
- `model.for_auth` 在凭据 `disabled` 时返回空；有活跃凭据时返回模型列表

因此：**所有 workbuddy 凭据都禁用 / 无凭据 → `/v1/models` 不应再出现 workbuddy 模型**；至少一条启用凭据 → 正常列出。

#### 模型别名 / 排除（可用 CPA 能力）

1. **全局**（`config.yaml`，CPA 原生）：

```yaml
oauth-model-alias:
  workbuddy:
    - name: hy3-preview-agent   # 上游真实 id
      alias: hy3                # 客户端请求名
      force-mapping: false
oauth-excluded-models:
  workbuddy:
    - minimax-m3-pay
```

2. **单凭据**（auth JSON / 管理页 / 面板字段）：

```json
{
  "type": "workbuddy",
  "auth_type": "api_key",
  "api_key": "...",
  "excluded_models": ["minimax-m3-pay"],
  "model_aliases": [
    {"name": "hy3-preview-agent", "alias": "hy3", "force-mapping": false}
  ]
}
```

插件会把这些写进 `Metadata` + `Attributes`，供 CPA 注册模型与路由时使用；execute 侧对 `excluded_models` 再做一次拒绝。

**注意（别名 / 前缀请求）**：客户端可用 `WorkBuddy/hy3`、`wb/hy3` 或别名 id。CPA 会在 `ExecutorRequest.Model` 上解析前缀/别名，但同为 chat-completions 时**不会**改写请求体里的 `model`。本插件在转发前会把 body 的 `model` 写成上游真实 id（去前缀 + 反查 `model_aliases`），否则 CodeBuddy 会返回 `11102 model […] service info not found`。

## 使用

CPA 默认端口 `8317`，客户端 API key 见 `config.yaml` 的 `api-keys`。

| 协议 | Base URL |
|------|----------|
| OpenAI | `http://<host>:8317/v1` |
| Anthropic | `http://<host>:8317`（不带 `/v1`，走 `x-api-key`） |

```bash
# Claude Code
export ANTHROPIC_BASE_URL=http://localhost:8317
export ANTHROPIC_API_KEY=<api-key>
export ANTHROPIC_MODEL=hy3-preview-agent
claude
```

```bash
curl http://localhost:8317/v1/chat/completions \
  -H "Authorization: Bearer <api-key>" -H "Content-Type: application/json" \
  -d '{"model":"hy3-preview-agent","messages":[{"role":"user","content":"你好"}],"stream":true}'
```

流式 / 非流式都支持；非流式会在内部转成上游流式再聚合（CodeBuddy 上游 `code 11101` 拒绝非流式）。

## Claude Code 兼容性

腾讯 CodeBuddy 的内容审核把 Claude Code 的两句固定 system 模板逐字加进了黑名单，命中即回「敏感内容」拒答：

- `You are Claude Code, Anthropic's official CLI for Claude.`（身份句）
- `Main branch (you will usually use this for PRs)`（git 注入句）

任何一字改动都绕过（精确匹配）。workbuddy 转发前会自动做最小改写（`CLI`→`CLI tool`、`Main branch`→`Default branch`）。若上游再加封禁句，改 `sanitizeBlockedTemplates`。

## 思考模式

`reasoning_effort` 可写在 OpenAI 请求体里，也可写成 CPA 模型名后缀。表中的档位均经 CodeBuddy 转发接口实测。

| 模型 | 可选 `reasoning_effort` |
|------|------------------------|
| `deepseek-v4.1-flash` | `none` / `low` / `high` / `max` |
| `glm-5.3` | `low` / `high` / `max` |
| `glm-5.3-flash` | `low` / `high` / `max` |
| `kimi-k2.8-preview` | `low` / `high` / `max` |
| `glm-5.2` | `high` / `xhigh` |
| `minimax-m3.1-flash` | `low` / `medium` / `high` / `xhigh` / `max` |

只有 `deepseek-v4.1-flash` 声明可关闭思考：小样本下 `none` 无思考内容。`glm-5.3-flash` 的 `none` 样本仍有思考内容，因此不声明关闭。未显式设置档位时，表中模型沿用上游默认。

模型名后缀优先于请求体的 `reasoning_effort`。

```bash
# OpenAI 请求体
curl http://localhost:8317/v1/chat/completions \
  -H "Authorization: Bearer <api-key>" -H "Content-Type: application/json" \
  -d '{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"你好"}],"reasoning_effort":"max"}'

# CPA 模型名后缀
curl http://localhost:8317/v1/chat/completions \
  -H "Authorization: Bearer <api-key>" -H "Content-Type: application/json" \
  -d '{"model":"deepseek-v4.1-flash(max)","messages":[{"role":"user","content":"你好"}]}'
```

hy3 系列沿用插件原有的 `reasoning_effort=high` 行为。流式思考内容通过 `delta.reasoning_content` 返回。

组合能否使用受账号权限影响。短请求成功只说明上游接受了该选项，不能据此判断思考深度，输出 token 数也不适合作为深度依据。

## 流式

真流式（async）：先连上上游再返回；边读上游边通过 `host.stream.emit` 推给 CPA。连上游时的 4xx/429 会作为 execute_stream 错误返回（带 `http_status`），便于 CPA 冷却/轮换凭据。

## 额度 / 429 与多凭据轮换

CPA 宿主本身支持 401/402/429 后冷却并换下一张 workbuddy 凭据，但**依赖插件把 HTTP 状态码带回去**。本插件会：

- 把上游 `429`（含 CodeBuddy `14018` /「额度已用尽」）写成 RPC error envelope 的 `http_status: 429`
- 额度耗尽时附带约 30 分钟 `Retry-After` 语义，避免同一凭据被连打
- 有多条启用中的 workbuddy 凭据时，CPA 会冷却当前凭据并尝试其它凭据

若只有一条凭据且额度用尽，仍会返回 429；充值后冷却到期或重启后可再试。也可在面板里临时 `disabled: true` 那条凭据。

## 发布 / 插件商店

面向维护者。发一次版本走完这四步：

1. 为已验收提交创建未使用的版本标签，再推送标签。
2. GitHub Actions（`.github/workflows/build.yml`）构建多平台 zip + `checksums.txt` 并创建 Release
3. 首次进官方商店时，把根 [`registry.json`](registry.json) 的 `plugins` 数组里那条 workbuddy 条目追加到 [CLIProxyAPI-Plugins-Store](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store) 的 `registry.json` 提 PR
4. 之后只需打新 tag，商店读 latest release，不用每次改 registry

根 `registry.json` 同时是私有 `store-sources` 的入口，其中 `version` 只是显示兜底值，安装资产取自 GitHub Latest Release。

Release 资产由 Actions 产出：

- `workbuddy_<version>_<goos>_<goarch>.zip`（zip **根目录只有** `workbuddy.so` / `.dylib` / `.dll`）
- `checksums.txt`（sha256sum 格式）

规范摘要：

| 项 | 要求 |
|----|------|
| 插件 ID | `workbuddy`（与文件名 / zip 内库名一致） |
| Release tag | `v<version>`，本次为 `v0.3.4` |
| 资产名 | `workbuddy_<version>_<goos>_<goarch>.zip`，如 `workbuddy_0.3.4_windows_amd64.zip` |
| zip 内容 | 根目录仅 `workbuddy.so` / `.dylib` / `.dll` |
| 校验 | `checksums.txt`（sha256sum 格式） |
| 商店 `repository` | `https://github.com/p2109220548-ctrl/workbuddy-cli-proxy` |

## 配套工作流

若需以 `deepseek-v4.1-flash(max)` 为主驱动，把 CPA 反代优先路由与无头 CodeBuddy CLI 自动兜底接入子代理编排与 ISO 周留痕，可搭配 [deepseek-agent-workflow](https://github.com/p2109220548-ctrl/deepseek-agent-workflow)。

## License

MIT。
