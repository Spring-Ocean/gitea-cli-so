# 兼容性与验证状态

更新日期：2026-11-09。下面分别记录产品目标和已完成的验证，避免将成功构建当作目标系统已经运行通过。

## 平台

| 平台 | 产品目标 | 当前证据 |
| --- | --- | --- |
| macOS arm64 | macOS 15 起 | macOS 27 arm64 的 CLI、系统凭证、PTY 菜单、MCP、安装升级通过；macOS 15 和 GUI 宿主仍待实测。 |
| macOS amd64 | macOS 15 起，原生 Intel Mac | 已构建并核查归档；原生运行待实测。 |
| Windows amd64 | Windows 10 22H2、Windows 11 | 同一 exe 已构建并核查归档；两个系统各自的真实运行待用户验收。 |
| 其他平台 | 首版未承诺 | Windows ARM64、Linux、32 位系统等尚未纳入正式范围。 |

运行预编译程序无需 Go。源码开发与构建固定 Go 1.27.3。

Git 集成功能基线为 **Git 2.43**。Apple Git 2.50.1 和隔离 Git 2.43.7 core 样本已有验证，后者不包含完整 HTTP／SSH Git 分发能力。Windows Git for Windows／GCM 组合仍待实测。没有 Git 时，可以通过显式实例、仓库和 token 使用远端 API；本地仓库发现、helper 复用及 Git 查询需要 Git。

Windows 目标包含 PowerShell 5.1，Windows 11 另验证 PowerShell 7.6；终端宿主与 shell 分别记录。POSIX PTY 的成功结果不代替 Terminal、iTerm2、Windows Terminal 或传统控制台的实际表现。

## Gitea

以下七个精确版本必须支持首版共同功能，当前候选的认证、仓库、Issue、PR、Release、Wiki CRUD 与修订历史、远端代码/目录树/分支对比、PR Diff/Patch 与代码行级审查、Issue/PR 评论编辑删除、通用 API 代表性流程及 MCP 业务回归均已通过：

| Gitea 版本 | 共同业务 CLI／MCP 回归 |
| --- | --- |
| 28.3.0 | 通过 |
| 1.27.3 | 通过 |
| 1.26.4 | 通过 |
| 1.25.5 | 通过 |
| 1.24.7 | 通过 |
| 1.23.8 | 通过 |
| 1.22.6 | 通过 |

这些结果来自固定的隔离实例和本机候选程序，不代表任意插件、定制构建、所有 API 端点或全部客户端／操作系统组合已验证。另外，在上述七个实测版本中，若 Gitea 服务端配置 `DEFAULT_BRANCH=main` 且仓库 Wiki 尚未初始化，首次调用 `POST /wiki/new` 会写入 `refs/heads/main` 而 `GET /wiki/page/{pageName}` 读取 `refs/heads/master`，因此这七个版本的 Wiki CLI 与 MCP 回归是在对应同版锁定镜像的 `DEFAULT_BRANCH=master` 隔离容器中完成验证的。

sotea 通过实例版本证据选择共同业务的兼容策略，最终仍受账号权限及服务器配置约束。版本声明不能证明所有端点可用；未知版本不会被自动标为已经兼容。`sotea instance info` 可查看版本证据；通用 `api` 保留明确请求的原始语义。

## MCP 客户端

| 客户端样本 | 当前已验证 | 仍待验证 |
| --- | --- | --- |
| Codex CLI 0.167.0 | 实际 app-server 的工具发现／调用、联合 Schema、写计划、重复提交、两个项目跟随。 | 模型参数生成、人工批准及取消 UI。 |
| Claude Code 2.1.318 | 实际连接健康检查、同一用户配置在两个项目中的启动环境。 | 完整业务工具调用、批准及取消 UI。 |
| Cursor 3.27.6 | 配置向导及产品版本核对。 | 真实客户端工具调用和完整 UI。 |
| VS Code 1.143.0 | 配置向导及产品版本核对。 | 真实客户端工具调用和完整 UI。 |

四种配置格式的用户／项目向导已在隔离 PTY／stdio 中验证安装、更新、检查连接和移除。它们不能替代客户端自身的项目信任、批准和取消验收。

服务当前支持 MCP 协议 2025-11-25 和 2025-06-18。采用本地 stdio，不提供远程 HTTP MCP 或共享守护进程。使用及权限边界见 [MCP 接入](mcp.md)。

## 发布状态与问题反馈

当前项目版本为 **v1.0.0**（在 `v0.1.0-rc.5` 基础上补齐 Wiki CRUD、远端代码/目录树/分支对比、PR Diff/行级审查、评论编辑删除及全量 MCP 示例与版本门控），由 [VERSION](../cmd/sotea/VERSION) 统一管理。版本切换后的构建需独立核验，前述历史候选的验证范围不自动扩大到新产物。

当前处于发布前验收，尚未批准正式稳定版交付。GitHub Release 打包发布及首次安装脚本已实现，实际公开文件以 Releases 为准；剩余条件包括目标平台及终端实测、四客户端完整 UI、新版本公开下载／安装与升级验收及签名／公证策略。候选的摘要与构建来源随包提供。rc.1 至 rc.3 的历史托管及 macOS 公开安装结果按各自范围保留。rc.3 的 Windows 文本测试预先提供了正确 UTF-8 字符串，未覆盖用户实机遇到的 HTTP 默认解码；rc.4 改用真实 loopback HTTP 响应回归，并修复 HTTPS 写连接 ALPN 错配。MCP 指引的协议发现与规范参数验证已有本机记录，模型自然语言参数生成仍待客户端验收。新候选的 CI、最终附件、公开安装与从 rc.4 升级必须独立核验，托管检查不替代桌面系统／GUI 验收。

反馈问题时提供 sotea 版本、操作系统／架构、终端或客户端版本、Gitea 精确版本、脱敏命令和错误码。不要附 token、完整凭证配置或系统密钥。Windows 可使用 [验证指南](windows-validation.md)收集基础结果。

[返回文档目录](README.md)
