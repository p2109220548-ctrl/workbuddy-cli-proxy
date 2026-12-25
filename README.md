# workbuddy-cli-proxy

把腾讯 **CodeBuddy** 封装为 [CLIProxyAPI][cpa] 插件（简称 CPA）。客户端用标准 OpenAI 或 Anthropic 协议即可调用 CodeBuddy 模型池。

- **当前版本**：`v0.3.8`，插件 ID 为 `workbuddy`。
- **模型规模**：内置 24 个模型 ID，其中 8 款支持可选思考档位。
- **双模式鉴权**：支持面板 OAuth 扫码与 API Key 凭据，支持多账号独立保存与 429 冷却轮换。
- **客户端适配**：自动改写被上游审核拦截的 Claude Code 固定提示词，并支持真流式输出。
- **宿主兼容**：v0.3.8 的 Windows x64 版已在隔离 CPA `v8.0.15` 验证通过（24 模型、多账号共存与刷新保名）。

```text
客户端：Claude Code、Cursor、Cherry Studio、Python
    |
    |  OpenAI /v1 或 Anthropic /v1/messages 协议
    v
CLIProxyAPI 网关：127.0.0.1:8317
    |
    |  Plugin ABI 调用
    v
workbuddy 插件：协议改写、别名还原、思考档位
    |
    |  HTTPS 流式转发
    v
腾讯 CodeBuddy 云端：copilot.tencent.com
```

## v0.3.8 更新

修复多账号凭据互相覆盖的问题，并在隔离 CPA `v8.0.15` 验证多账号共存与刷新保名。

- **登录按账号隔离**：OAuth 扫码改为写 `workbuddy-<uid>.json`；缺失 `uid` 时回退 JWT `sub` 或短哈希。
- **刷新保留原文件名**：`handleRefreshAuth` 两分支改为返回空 `FileName`，由 CPA 宿主沿用原有文件名。
- **回归测试**：新增 `auth_filename_test.go`，覆盖双账号登录、兜底与刷新保名。

## v0.3.7 更新

- **新增模型**：上线 `kimi-k3.2-flash`（1M 上下文），支持 `low` / `medium` / `high` / `xhigh` / `max` 五档思考。
- **边界与数量**：传入 `none` 返回 HTTP `400`；模型总数增至 24，可调档模型增至 8。

## v0.3.6 更新

- 修复 Anthropic `document`（PDF）等非白名单内容块导致上游 `HTTP 400 code 11101: unsupported content type ... file` 的问题。插件在唯一转发边界按白名单归一化 `messages[*].content`：`text` 保留，`image_url` / `image` / `input_image` 归一为 `image_url`，`file` / `input_file` 与 `document` 在文本类媒体（`text/*`、`application/json` 等）时解码为 `text`，PDF 等二进制降级为明确文本占位，`audio` / `video` / 未知类型同样降级为 `[<type> block omitted]`。上游请求体中不再出现 `type: "file"`，已被 PDF 污染的会话重放历史时恢复正常。

## v0.3.5 更新

- 补齐 `POST /v1/messages/count_tokens` 的本地输入 Token 估算，修复旧版计数 500 及其引发的后续 503。
- 新增托管模型 `minimax-m4`，支持 `minimax-m4(high)` 和 `minimax-m4(max)`。

## 快速开始

| 步骤 | 操作 | 详见 |
| :---: | :--- | :--- |
| 1 | 部署 CPA `v8.x` 并写入 `store-sources` | 前置：部署 CLIProxyAPI 总实现 |
| 2 | 在插件商店安装 WorkBuddy 并配置凭据 | 方式 A 与凭据配置 |
| 3 | 客户端指向 `http://127.0.0.1:8317/v1` | 客户端接入示例 |

## 上游源仓库与总实现

本插件运行在 **CLIProxyAPI** 宿主生态中。下表列出总实现、官方配套与源插件谱系，便于核对来源与版本关系。

| 角色 | 仓库 | 说明 |
| :--- | :--- | :--- |
| 本插件主仓 | [p2109220548-ctrl/workbuddy-cli-proxy](https://github.com/p2109220548-ctrl/workbuddy-cli-proxy) | 源码、文档与发布资产，当前 `v0.3.8` |
| 总实现宿主 | [router-for-me/CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) | 核心协议网关，约 6 万 Stars，提供协议转换、管理面板与插件宿主 |
| 桌面端宿主 | [router-for-me/EasyCLIProxyAPI](https://github.com/router-for-me/EasyCLIProxyAPI) | 官方图形界面启动器，约 3.8 千 Stars，负责网关配置与启停 |
| 官方插件商店 | [router-for-me/CLIProxyAPI-Plugins-Store](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store) | CPA 官方插件注册索引仓库 |
| 高星源插件 | [lovingfish/workbuddy-cliproxy](https://github.com/lovingfish/workbuddy-cliproxy) | 上游 Go clean-room 实现，200 Stars |
| 并行分支 | [WslzGmzs/workbuddy-cli-proxy](https://github.com/WslzGmzs/workbuddy-cli-proxy) | 在源插件基础上补充商店元数据与 API Key 支持的 `v0.3.2` 分支 |
| 同源 Fork 仓 | [p2109220548-ctrl/workbuddy-cliproxy-fork](https://github.com/p2109220548-ctrl/workbuddy-cliproxy-fork) | Fork 自 lovingfish 源插件，同步全套特性并保留上游社区入口 |

Fork 镜像仓保留上游社区入口，便于从源插件页面进入本实现。安装与提 issue 均以主仓为准。

## 工作原理

插件在 CPA 内注册为 `workbuddy` provider，承担三项职责。

- **登录与鉴权**：支持管理面板 OAuth 扫码与令牌自动刷新，也支持上传或粘贴 API Key。
- **协议与模型转发**：请求发往 `copilot.tencent.com/v2/chat/completions`，插件还原别名并完成流式聚合。
- **凭据绑定模型**：模型挂在启用中的凭据上，`workbuddy` 凭据全部禁用后模型自动从 `/v1/models` 隐藏。

## 支持模型（24 个）

全系模型声明输出上限为 `8192` tokens，实际可用性以 CodeBuddy 账号权限为准。

| 家族 | 模型 ID | 上下文窗口 | 备注 |
| :--- | :--- | :---: | :--- |
| DeepSeek | `deepseek-v4-pro` · `deepseek-v4-flash` · `deepseek-v4.1-flash` | 1,000,000 | `v4.1-flash` 支持 `none` 关闭与三档思考 |
| GLM | `glm-5.2` · `glm-5.3` · `glm-5.3-flash` · `glm-5.3-flashx` | 1,000,000 | `glm-5.2`、`5.3` 与 `5.3-flash` 支持思考档位 |
| GLM 其他 | `glm-5.1` · `glm-5v-turbo` | 131,072 | `glm-5v-turbo` 支持多模态识图 |
| Kimi 旗舰 | `kimi-k2.8-preview` · `kimi-k3` | 1,048,576 | `k2.8-preview` 支持三档思考 |
| Kimi 高速 | `kimi-k3.2-flash` | 1,000,000 | 支持五档思考（禁 `none`） |
| Kimi 常规 | `kimi-k2.6` · `kimi-k2.7` | 262,144 | 面向常规对话与代码辅助 |
| MiniMax 旗舰 | `minimax-m4` | 1,000,000 | 支持 High 和 Max |
| MiniMax | `minimax-m3.1-flash` | 1,000,000 | 支持五档思考 |
| MiniMax 常规 | `minimax-m2.7` · `minimax-m3-pay` | 204,800 | 按账号权限开通 |
| 腾讯混元 | `hy3` · `hy3-preview` · `hy3-preview-agent` · `hy4-preview` | 262,144 | `hy3` 系默认以 `high` 档思考 |
| 其他预览 | `step-5-preview` · `space-bunny` | 262,144 | 权限随账号动态下发 |

## 安装与部署

### 前置：部署 CLIProxyAPI 总实现

本插件以原生插件形式加载，需先准备 **CLIProxyAPI** 网关。建议使用 `v8.x` 及以上版本。

1. 前往 [CLIProxyAPI Releases][cpa-rel] 下载对应系统压缩包并解压。
2. 也可选择图形客户端 [EasyCLIProxyAPI][easy-cpa] 管理网关启停。
3. 在网关目录新建 `auths` 文件夹与 `config.yaml`，写入最小可用配置。

```yaml
config-version: 8
server:
  host: "127.0.0.1"
  port: 8317
management:
  allow-remote: false
  secret-key: "REPLACE_WITH_MANAGEMENT_SECRET"
access:
  api-keys:
    - "REPLACE_WITH_CLIENT_API_KEY"
oauth:
  auth-dir: "./auths"
plugins:
  enabled: true
  dir: "plugins"
  store-sources:
    - "https://raw.githubusercontent.com/p2109220548-ctrl/workbuddy-cli-proxy/main/registry.json"
  configs:
    workbuddy:
      enabled: true
      priority: 100
```

4. 启动网关 `cli-proxy-api.exe --config config.yaml`，再进入管理界面完成授权。

### 方式 A：通过 CPA 商店源安装（推荐）

根路径 [`registry.json`](registry.json) 已按 CPA 商店格式声明插件入口，CPA 会自动拉取最新 Release 资产。

1. 按上文在 `config.yaml` 的 `plugins.store-sources` 中保留本仓库 raw 地址并重启 CPA。
2. 打开管理面板的插件商店刷新列表，找到 **WorkBuddy** 后点击安装。
3. 也可直接调用管理接口触发查询与安装：

```http
GET  /v0/management/plugin-store
POST /v0/management/plugin-store/workbuddy/install
```

日志输出 `plugin loaded ... plugin_id=workbuddy` 且管理接口返回版本 `0.3.8`，即完成部署。

### 方式 B：Windows 手工替换 DLL

商店下载受限或需要在已有安装上覆盖更新时，可手动下载压缩包替换。

1. **停止网关**：退出正在运行的 `cli-proxy-api.exe`，解除 DLL 文件占用。
2. **备份当前文件**：将 `plugins\workbuddy.dll` 备份为 `workbuddy.dll.bak`。
3. **下载资产**：从 [v0.3.8 发布页][rel-v038] 获取 ZIP 包与 `checksums.txt`。
4. **校验哈希**：在下载目录打开 PowerShell，按下面命令核对 SHA-256。

```powershell
Get-FileHash .\workbuddy_0.3.8_windows_amd64.zip -Algorithm SHA256
Select-String -Path .\checksums.txt -Pattern 'workbuddy_0.3.8_windows_amd64.zip'
```

5. **解压替换**：将压缩包根目录内的 `workbuddy.dll` 放入 CPA 的 `plugins\` 目录。
6. **启动核验**：重启 CPA 后访问 `/v0/management/plugins` 确认版本为 `0.3.8`。

出现异常时，停止 CPA 并用备份文件覆盖回 `workbuddy.dll` 即可回滚。

### 方式 C：本地源码编译

构建需要 **Go 1.26+**、对应平台 C 编译器与 `CGO_ENABLED=1`。

```bash
git clone https://github.com/p2109220548-ctrl/workbuddy-cli-proxy.git
cd workbuddy-cli-proxy

# 编译当前平台动态库
make build

# 打包指定平台商店兼容 zip
make package VERSION=0.3.8 GOOS=windows GOARCH=amd64
```

也可直接传参编译指定架构：

```bash
CGO_ENABLED=1 GOOS=windows GOARCH=amd64 \
  go build -trimpath -buildmode=c-shared -ldflags "-s -w -X main.pluginVersion=0.3.8" \
  -o workbuddy.dll .
```

### 版本号核对

| 位置 | 对应对象 | 更新时机 |
| :--- | :--- | :--- |
| `main` 分支 | 源码与文档 | 每次推送代码提交 |
| GitHub Release | 多平台 ZIP 与校验文件 | 推送 `v*` 标签并完成 Actions 构建 |
| 本机 `plugins\workbuddy.dll` | CPA 实际加载模块 | 替换文件并重启 CPA 进程 |

## 凭据配置

### 1. 面板 OAuth 扫码登录

访问 `http://127.0.0.1:8317/management.html`，输入 `secret-key` 登录后选择 `workbuddy` 扫码授权。

自 `v0.3.8` 起，每次扫码按账号标识存为 `workbuddy-<uid>.json`（缺失 `uid` 时回退 JWT `sub` 或短哈希），多账号可同时登录并保留原文件名。

若之前留有旧版 `workbuddy.json`，重登同一账号会新增 `workbuddy-<uid>.json` 而不删旧文件，确认可用后可手动清理旧文件。

### 2. 专属页面或 HTTP 接口添加 API Key

CPA 自带 OAuth 框的回调校验要求携带 `state`，纯 Key 内容会被拦截。因此需改用插件提供的专属页面或接口。

- **管理页入口**：`http://127.0.0.1:8317/v0/resource/plugins/workbuddy/api-key`
- **提交内容**：填入 `secret-key` 与 CodeBuddy 控制台申请的 API Key 即可保存。

```bash
curl -X POST 'http://127.0.0.1:8317/v0/management/workbuddy/api-key' \
  -H 'Authorization: Bearer <management-key>' \
  -H 'Content-Type: application/json' \
  -d '{"api_key":"YOUR_CODEBUDDY_API_KEY","user_id":"anonymous","prefix":"wb","proxy_url":"http://127.0.0.1:7890","priority":100}'
```

### 3. 手工放置 auth JSON 文件

也可在 `auths\` 目录写入凭据文件，字段与下面示例一致。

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

API Key 模式不触发 token 刷新，请求自动附带 `Authorization: Bearer` 与 `X-API-Key`。

多账号手工上传 JSON 时请使用不同文件名（如 `workbuddy-1.json`、`workbuddy-2.json`），避免 CPA 按同名文件直接覆盖。

### 根级字段与别名过滤

| 字段 | 作用 |
| :--- | :--- |
| `prefix` | 为该凭据下的模型名添加路由前缀，单段且不含斜杠 |
| `proxy_url` | 指定该凭据出站 HTTP 代理地址 |
| `priority` | 调度优先级数值，越大越优先 |
| `disabled` | 设为 `true` 时注销该凭据的模型绑定并拒绝执行 |
| `excluded_models` | 隐藏指定上游模型 ID |
| `model_aliases` | 自定义模型别名映射列表 |

客户端传入别名或前缀时，插件在转发前还原真实模型 ID，避免上游返回 `11102`。

## 客户端接入示例

CPA 默认监听 `127.0.0.1:8317`，同一网关同时对外暴露 OpenAI 与 Anthropic 两种端点。

| 协议类型 | Base URL | 鉴权请求头 |
| :--- | :--- | :--- |
| OpenAI 兼容 | `http://127.0.0.1:8317/v1` | `Authorization: Bearer <api-key>` |
| Anthropic 兼容 | `http://127.0.0.1:8317` | `x-api-key: <api-key>` |

### 接入 Claude Code

```bash
export ANTHROPIC_BASE_URL=http://127.0.0.1:8317
export ANTHROPIC_API_KEY=<api-key>
export ANTHROPIC_MODEL=deepseek-v4.1-flash(max)
claude
```

CodeBuddy 会拦截 Claude Code 的两条固定系统句。插件在转发前做最小词组改写，确保对话正常通过。

### OpenAI 协议流式调用

```bash
curl http://127.0.0.1:8317/v1/chat/completions \
  -H "Authorization: Bearer <api-key>" \
  -H "Content-Type: application/json" \
  -d '{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"你好"}],"stream":true}'
```

CodeBuddy 上游只接受流式请求，非流式请求会被拒绝并返回 `11101`。客户端发非流式请求时，插件会在内部转流式再聚合返回。

## 思考模式控制

以下 8 款模型支持在请求体中传 `reasoning_effort`，或直接在模型名末尾拼接括号后缀。

| 模型 ID | 支持档位 | 特殊说明 |
| :--- | :--- | :--- |
| `deepseek-v4.1-flash` | `none` · `low` · `high` · `max` | 唯一支持用 `none` 显式关闭思考的模型 |
| `glm-5.3` | `low` · `high` · `max` | 未指定时沿用上游默认档位 |
| `glm-5.3-flash` | `low` · `high` · `max` | 未指定 `none` 时按默认处理 |
| `kimi-k2.8-preview` | `low` · `high` · `max` | 未指定时沿用上游默认档位 |
| `kimi-k3.2-flash` | `low` · `medium` · `high` · `xhigh` · `max` | 五档精细调节（禁 `none`） |
| `glm-5.2` | `high` · `xhigh` | 仅开放高思考档位 |
| `minimax-m3.1-flash` | `low` · `medium` · `high` · `xhigh` · `max` | 五档精细调节 |
| `minimax-m4` | `high` · `max` | 未指定时沿用上游默认档位 |

模型名后缀优先级高于请求体参数。传入表中未列出的档位会返回 HTTP `400` 与 `unsupported_reasoning_effort`。

```bash
# 写法一：在模型名直接附带档位后缀
curl http://127.0.0.1:8317/v1/chat/completions \
  -H "Authorization: Bearer <api-key>" \
  -H "Content-Type: application/json" \
  -d '{"model":"deepseek-v4.1-flash(max)","messages":[{"role":"user","content":"你好"}]}'

# 写法二：通过请求体参数传入
curl http://127.0.0.1:8317/v1/chat/completions \
  -H "Authorization: Bearer <api-key>" \
  -H "Content-Type: application/json" \
  -d '{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"你好"}],"reasoning_effort":"none"}'
```

## 流式与 429 轮换

- **异步真流式**：先连上上游再进入输出泵，边读边通过 `host.stream.emit` 逐字推回客户端。
- **状态码透传**：遇到上游 `429` 或 CodeBuddy `14018` 额度耗尽时，透传 `http_status: 429`。
- **冷却自动切号**：多条可用凭据并行时，插件附加约 30 分钟冷却语义，触发 CPA 自动切换下一张凭据。

## 常见问题速查

下表只做索引，具体处理见对应小节。

| 现象 | 处理位置 |
| :--- | :--- |
| 商店列表没有 WorkBuddy | 方式 A 的 `store-sources` 配置 |
| `/v1/models` 缺少模型 | 凭据配置的启用状态 |
| 上游返回 `11101` | OpenAI 协议流式调用（非流式请求）；PDF `document` 块见下一行 |
| 上游 `11101` 提到 `unsupported content type ... file` | 内容块白名单归一化（v0.3.6 更新） |
| 上游返回 `11102` | 根级字段与别名过滤 |
| 档位返回 HTTP `400` | 思考模式控制的档位表 |
| 添加第二账号覆盖原账号 | 升级至 `v0.3.8` 并重启 CPA；手工上传 JSON 需使用不同文件名 |
| 触发 `429` 或 `14018` | 流式与 429 轮换 |

## 发布与商店收录

| 入口 | 说明 |
| :--- | :--- |
| [最新发布页][rel-latest] | 最新正式版 ZIP 与 `checksums.txt` |
| [v0.3.8 发布页][rel-v038] | 修复多账号 OAuth 登录与刷新覆盖 `workbuddy.json` |
| [v0.3.7 发布页][rel-v037] | 新增 `kimi-k3.2-flash`（1M 上下文与五档思考） |
| [v0.3.6 发布页][rel-v036] | 修复 PDF `document` 块触发上游 `11101` 的问题 |
| [v0.3.5 发布页][rel-v035] | 本地 Token 计数与 MiniMax-M4 补丁 |
| [v0.3.4 发布页][rel-v034] | 22 模型与 6 款思考档位的正式版 |

发版流程如下：

1. 推送 `v<version>` 标签，引发 CI 生成六平台资产与 `checksums.txt`。
2. 首次收录时，把 `registry.json` 条目提 PR 至 [官方商店仓库][cpa-store]。
3. 后续更新只需推送新标签，商店自动读取 Latest Release。

## 配套工作流

若需以 `deepseek-v4.1-flash(max)` 驱动子代理编排并保留无头 CLI 兜底，可搭配 [deepseek-agent-workflow][ds-wf]。

## 致谢

感谢 Sliverkiss 提出原始插件设计，感谢 lovingfish 完成 Go clean-room 实现并维护上游源插件。

## License

以 MIT 许可证发布，允许商用与二次分发，保留版权声明即可。

[cpa]: https://github.com/router-for-me/CLIProxyAPI
[cpa-rel]: https://github.com/router-for-me/CLIProxyAPI/releases
[easy-cpa]: https://github.com/router-for-me/EasyCLIProxyAPI
[cpa-store]: https://github.com/router-for-me/CLIProxyAPI-Plugins-Store
[rel-latest]: https://github.com/p2109220548-ctrl/workbuddy-cli-proxy/releases/latest
[rel-v038]: https://github.com/p2109220548-ctrl/workbuddy-cli-proxy/releases/tag/v0.3.8
[rel-v037]: https://github.com/p2109220548-ctrl/workbuddy-cli-proxy/releases/tag/v0.3.7
[rel-v036]: https://github.com/p2109220548-ctrl/workbuddy-cli-proxy/releases/tag/v0.3.6
[rel-v035]: https://github.com/p2109220548-ctrl/workbuddy-cli-proxy/releases/tag/v0.3.5
[rel-v034]: https://github.com/p2109220548-ctrl/workbuddy-cli-proxy/releases/tag/v0.3.4
[ds-wf]: https://github.com/p2109220548-ctrl/deepseek-agent-workflow
