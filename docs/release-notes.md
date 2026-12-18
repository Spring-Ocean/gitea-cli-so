## 版本状态 / Release status

**{{RELEASE_TAG}} 是基于 v0.1.0-rc.5 的首个正式稳定版（stable release）。** 在保留 `v0.1.0-rc.5` 全部能力与更新器凭证复用修复的基础上，本版本补齐了 Wiki CRUD 与修订历史、远端代码/目录树/分支对比、PR Diff/Patch 与代码行级审查、Issue/PR 评论编辑删除，以及全量 MCP 工具与写入 `action` 的示例补齐和版本能力门控。

**{{RELEASE_TAG}} is the first formal stable release, built on v0.1.0-rc.5.** While retaining all `v0.1.0-rc.5` capabilities and updater credential-reuse fixes, this release adds Wiki CRUD and revision history, remote code/tree/branch comparison, PR Diff/Patch and inline line-level reviews, Issue/PR comment edit/delete, and full MCP tool/action examples with explicit version capability gating.

## 主要更新 / Highlights

- **Wiki CRUD 与修订历史**：新增 `sotea wiki list/view/revisions/create/edit/delete` 及对应 MCP 只读工具与写入 `action`（`wiki.create`、`wiki.edit`、`wiki.delete`），自动解码正文 UTF-8、支持含空格与中文页名，并在仅编辑元数据时回填原正文避免被覆盖清空。
- **远端代码文件、目录树与分支对比**：新增 `sotea repo content/raw/tree/compare` 及对应 MCP 工具（`repo_content`、`repo_raw`、`repo_tree`、`repo_compare`），无需本地克隆即可在 Remote-only 模式下读取远端目录、文本/二进制文件、递归目录树和提交差异。
- **PR Diff/Patch 与代码行级审查**：新增 `sotea pr diff`（支持 `--format diff/patch`）与 `sotea pr review create --comments-file` / `comments` / `delete`，及对应 MCP 工具与 `pr.review.create` / `pr.review.delete`，支持完整行级代码审查闭环。
- **Issue/PR 评论编辑与删除**：新增 `sotea issue comment edit/delete` 与 `sotea pr comment edit/delete` 及对应 MCP `action`，并在服务端强制校验评论归属仓库与目标 Issue/PR 编号一致性，防止跨资源误改或误删。
- **MCP 全量接入与逐接口调用示例**：MCP 现提供 41 个工具与 29 种写入 `action`，100% 附带经 `jsonschema-go` 校验的合法调用示例与参数指引，兼容 `2025-11-25` 与 `2025-06-18` 双协议，不兼容的 Gitea 服务端版本返回明确 `COMPATIBILITY_ERROR`。
- **延续 `v0.1.0-rc.5` 修复**：保留更新器与安装脚本 GitHub 凭证复用、Windows PowerShell 5.1 无 BOM 凭证子进程输入、HTTPS 写入 ALPN 与安装脚本原始字节 UTF-8 解码等全部修复。

- **Wiki CRUD & revisions**: Added `sotea wiki list/view/revisions/create/edit/delete` and corresponding MCP read tools and write actions (`wiki.create`, `wiki.edit`, `wiki.delete`), with automatic UTF-8 content decoding, support for spaces and non-ASCII page names, and content preservation when editing metadata only.
- **Remote code, tree & branch compare**: Added `sotea repo content/raw/tree/compare` and MCP tools (`repo_content`, `repo_raw`, `repo_tree`, `repo_compare`) to read remote directories, text/raw files, recursive Git trees, and commit comparisons without a local clone.
- **PR Diff/Patch & inline line reviews**: Added `sotea pr diff` (`--format diff/patch`), `sotea pr review create --comments-file` / `comments` / `delete`, and matching MCP tools/actions (`pr.review.create`, `pr.review.delete`) for complete line-level code review workflows.
- **Issue/PR comment edit & delete**: Added `sotea issue comment edit/delete` and `sotea pr comment edit/delete` with matching MCP actions, enforcing repository and parent Issue/PR ownership checks to prevent cross-resource edits or deletions.
- **Full MCP coverage & validated examples**: MCP exposes 41 tools and 29 write actions, 100% equipped with `jsonschema-go`-validated call examples and parameter guidance across both `2025-11-25` and `2025-06-18` protocols, returning explicit `COMPATIBILITY_ERROR` on unsupported server versions.
- **Retains `v0.1.0-rc.5` fixes**: Preserves updater/installer GitHub credential reuse, BOM-free UTF-8 subprocess input for Windows PowerShell 5.1 helpers, HTTPS write ALPN handling, and raw-byte UTF-8 installer decoding.

## 验证范围 / Validation scope

Go 全量单元测试、`go vet`、受影响包 `-race` 竞态检查、三平台交叉构建、安装脚本与发布清单门禁测试，以及七个锁定版本 Gitea 隔离 Docker 实例（`1.22.6`、`1.23.8`、`1.24.7`、`1.25.5`、`1.26.4`、`1.27.3`、`28.3.0`，`arm64`）的 `v1.0.0` 全量 CLI 与 MCP 业务回归均已通过。注：上述七个 Gitea 版本在 `DEFAULT_BRANCH=main` 且仓库 Wiki 未初始化时，服务端 `POST /wiki/new` 会写入 `refs/heads/main` 而 `GET /wiki/page/{pageName}` 读取 `refs/heads/master`，因此这七个版本的 Wiki CLI 与 MCP 回归是在对应同版锁定镜像的 `DEFAULT_BRANCH=master` 容器中完成验证的。

Full Go unit tests, `go vet`, package `-race` checks, three-target cross-builds, installer/release gate tests, and full `v1.0.0` CLI + MCP workflow regressions across seven locked-digest isolated Gitea Docker instances (`1.22.6`, `1.23.8`, `1.24.7`, `1.25.5`, `1.26.4`, `1.27.3`, `28.3.0`, `arm64`) have passed. Note: when `DEFAULT_BRANCH=main` and a repository Wiki is uninitialized, these seven Gitea versions write `POST /wiki/new` to `refs/heads/main` while `GET /wiki/page/{pageName}` reads `refs/heads/master`; accordingly, Wiki CLI and MCP regressions were verified against `DEFAULT_BRANCH=master` containers of the exact same locked images.

测试使用合成凭证、隔离 helper 和本地服务，不读取真实开发者凭证。真实系统凭证／GCM 集成、Windows 10/11 与 macOS 15/Intel 实机桌面、GUI 终端与客户端完整批准／取消 UI 仍待验收。

Tests use synthetic credentials, isolated helpers, and local services without reading real developer credentials. Real credential-store/GCM integration, target Windows 10/11 and macOS 15/Intel desktops, GUI terminals, and full client approval/cancellation UI remain pending.

## 安装 / Installation

从本版本的 Assets 下载对应平台的压缩包和 `SHA256SUMS`，或使用同一版本的 `install.sh`／`install.ps1`。支持 macOS arm64、macOS amd64、Windows amd64；运行无需 Go 或 Node.js。

Download the archive for your platform and `SHA256SUMS` from this release's Assets, or use the accompanying `install.sh` / `install.ps1`. Packages are provided for macOS arm64, macOS amd64, and Windows amd64. Go and Node.js are not required at runtime.

安装脚本首次安装会自动校验摘要、解包并尝试配置用户 PATH（配置失败或使用自定义目录时可能需要手动设置）；macOS 安装后需重新打开终端。也可先下载并检查脚本，再执行；步骤、PATH 及自定义目录见[安装指南](https://github.com/Spring-Ocean/gitea-cli-so/blob/{{RELEASE_TAG}}/docs/installation.md)。

First-install scripts automatically verify checksums, extract the executable, and attempt to configure your user PATH (manual setup may be required if that step fails or a custom directory is used); open a new terminal after installation on macOS. You can also download and review the scripts before running them; see the [installation guide](https://github.com/Spring-Ocean/gitea-cli-so/blob/{{RELEASE_TAG}}/docs/installation.md) for PATH setup and custom directories.

### 一键首次安装（固定本次版本 `/releases/download/{{RELEASE_TAG}}`） / One-command first installation (pinned `{{RELEASE_TAG}}`)

macOS · Terminal / iTerm2:

```sh
curl -fsSL https://github.com/Spring-Ocean/gitea-cli-so/releases/download/{{RELEASE_TAG}}/install.sh | sh -s -- --version {{RELEASE_TAG}}
```

Windows · PowerShell 5.1 / PowerShell:

```powershell
& ([scriptblock]::Create([Text.Encoding]::UTF8.GetString((Invoke-WebRequest -UseBasicParsing -ErrorAction Stop -Uri 'https://github.com/Spring-Ocean/gitea-cli-so/releases/download/{{RELEASE_TAG}}/install.ps1').RawContentStream.ToArray()).TrimStart([char]0xFEFF))) -Version {{RELEASE_TAG}}
```

### 最新稳定版通用安装入口（`releases/latest`） / Latest stable release general entry (`releases/latest`)

若需始终安装最新稳定版，可使用通用入口地址（不带版本参数）：macOS 为 `curl -fsSL https://github.com/Spring-Ocean/gitea-cli-so/releases/latest/download/install.sh | sh`；Windows 为 `& ([scriptblock]::Create([Text.Encoding]::UTF8.GetString((Invoke-WebRequest -UseBasicParsing -ErrorAction Stop -Uri 'https://github.com/Spring-Ocean/gitea-cli-so/releases/latest/download/install.ps1').RawContentStream.ToArray()).TrimStart([char]0xFEFF)))`。

To always install the latest stable release without pinning a version, use `curl -fsSL https://github.com/Spring-Ocean/gitea-cli-so/releases/latest/download/install.sh | sh` on macOS or `& ([scriptblock]::Create([Text.Encoding]::UTF8.GetString((Invoke-WebRequest -UseBasicParsing -ErrorAction Stop -Uri 'https://github.com/Spring-Ocean/gitea-cli-so/releases/latest/download/install.ps1').RawContentStream.ToArray()).TrimStart([char]0xFEFF)))` on Windows.

## 升级 / Upgrade

已有安装执行 `sotea update check` 和 `sotea update install`，或在 Home 选择 Update。首次安装脚本拒绝覆盖已有程序。升级后重启 sotea 及客户端已运行的 MCP 进程，以加载新版本 MCP 工具与示例定义。

For an existing installation, run `sotea update check` and `sotea update install`, or choose Update in Home. First-install scripts refuse to overwrite an existing executable. Restart sotea and any running MCP subprocesses after upgrading so clients load the updated MCP tool and example definitions.

已返回 unknown 的旧计划不会因升级而自动恢复或重试。重启 MCP 后先只读核对远端状态；确认目标状态并获得授权后，使用新的 `request_id` 准备写入。

Upgrading does not restore or retry an old unknown plan. After restarting MCP, inspect the remote state with read-only tools; prepare a new `request_id` only after confirming the state and obtaining authorization.

## 目标平台与待验收项 / Target platforms and pending validation

| 目标 / Target | 当前状态 / Current status |
| --- | --- |
| macOS 15+ arm64 | macOS 27 arm64 的 CLI、系统凭证、PTY 菜单、MCP 及安装升级已有验证；macOS 15 和目标 GUI 终端仍待实测。<br>CLI, system credentials, PTY menus, MCP, installation, and upgrades have been tested on macOS 27 arm64. macOS 15 and target GUI terminals remain to be tested. |
| macOS 15+ amd64 | 已构建并核查归档；原生 Intel Mac 和最低系统版本仍待实测。<br>Archives have been built and inspected; native Intel Macs and the minimum OS version remain to be tested. |
| Windows 10 22H2 / Windows 11 amd64 | 目标程序已构建并核查归档；两个系统的真实运行、安装升级、终端及 Git for Windows／GCM 组合仍待实测。<br>Target binaries and archives have been built and inspected. Native operation, installation and upgrade, terminals, and Git for Windows/GCM combinations remain to be tested on both systems. |

已在七个隔离 Gitea 版本（`28.3.0`、`1.27.3`、`1.26.4`、`1.25.5`、`1.24.7`、`1.23.8`、`1.22.6`）通过了代表性的 CLI 和 MCP 业务回归；这不表示所有端点、定制实例或平台组合均已验证。

Representative CLI and MCP workflow regression checks have passed against seven isolated Gitea versions: `28.3.0`, `1.27.3`, `1.26.4`, `1.25.5`, `1.24.7`, `1.23.8`, and `1.22.6`. This does not establish coverage of every endpoint, customized instance, or platform combination.

Codex 和 Claude Code 只有部分真实客户端流程已验证；Cursor、VS Code 的真实工具调用，以及四种客户端完整的批准／取消 UI 仍待验收。Windows Server 或 macOS 托管 runner 的结果不能代替目标桌面系统与终端实测。详见[兼容性与验证状态](https://github.com/Spring-Ocean/gitea-cli-so/blob/{{RELEASE_TAG}}/docs/compatibility.md)。

Only parts of the real Codex and Claude Code client flows have been validated. Real tool calls in Cursor and VS Code, and the complete approval/cancellation UI in all four clients, remain pending. Results on hosted Windows Server or macOS runners do not replace testing on the target desktop systems and terminals. See [compatibility and validation status](https://github.com/Spring-Ocean/gitea-cli-so/blob/{{RELEASE_TAG}}/docs/compatibility.md).

## 已知限制 / Known limitations

- 当前版本未提供 Developer ID 签名、公证或 Authenticode 签名，系统或组织策略可能阻止运行。`SHA256SUMS` 用于核对文件一致性，不能证明发布者身份。
- MCP 写入计划属于当前服务进程；重启后不能保证跨进程幂等。写入结果未知时应先核查远端，避免重复提交。
- 自动更新不会提权；安装目录不可写时需手动处理。升级后须重启 sotea 及已运行的 MCP 进程。详见[更新说明](https://github.com/Spring-Ocean/gitea-cli-so/blob/{{RELEASE_TAG}}/docs/updates.md)。
- 当前不承诺 Linux、Windows ARM64 或 32 位系统；运行预编译程序无需 Go 或 Node.js。

- This release does not provide Developer ID signing, notarization, or Authenticode signing; system or organization policies may block execution. `SHA256SUMS` checks file integrity and does not authenticate the publisher.
- MCP write plans belong to the current server process; idempotency is not guaranteed across restarts. If a write outcome is unknown, inspect the remote state before submitting again.
- Automatic updates do not elevate privileges; an unwritable installation directory requires manual action. Restart sotea and running MCP processes after upgrading. See the [update guide](https://github.com/Spring-Ocean/gitea-cli-so/blob/{{RELEASE_TAG}}/docs/updates.md).
- Linux, Windows ARM64, and 32-bit systems are not in the current support scope. Go and Node.js are not required to run prebuilt binaries.
