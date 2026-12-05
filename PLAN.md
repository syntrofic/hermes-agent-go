# PLAN.md — Go 重写方案

## 1. 现实评估（决定了分期方式）
上游 v0.23.6：生产 Python ≈119.7 万行 / 3,712 文件，TS/TSX ≈125.6 万行，测试 ≈193 万行；60 个模型工具、49 个 toolset、90 个斜杠命令、446 个 argparse 解析器（444 页 `--help`）、20 个消息平台适配器、37 个模型 provider、约 110 个 `config.yaml` 顶层键、331 个密钥环境变量、约 40 张 SQLite 表。上游每天仍有大量提交。

结论：不可能一次性“完全一致”。方案是**以黑盒黄金数据驱动、按用户价值分期**，每期都有可自动验证的验收标准，期与期之间保持 `go test ./...` 全绿，PARITY.md 的勾选只在有自动化证据时才打。

## 2. 技术选型
| 项 | 选择 |
|---|---|
| Go | 1.24+（box 为 1.27.3） |
| 模块 | `github.com/syntrofic/hermes-agent-go`，二进制 `hermes` |
| CLI | 自写 `internal/argparse`（复刻 Python argparse 的 usage/help/错误文案/退出码 2），命令树由 `testdata/golden/cli_spec.json` 驱动 |
| 终端 UI | `charmbracelet/bubbletea` + `lipgloss`（P6 引入；替代 prompt_toolkit/rich） |
| YAML | `gopkg.in/yaml.v3` Node API（保留注释的往返写） |
| SQLite | `modernc.org/sqlite`（纯 Go），沿用上游 DDL；FTS5 |
| HTTP | 标准库 `net/http`；SSE 自写解析 |
| LLM | 自写 provider 层：`chat_completions`（P4）、`anthropic_messages`、`codex_responses`、`bedrock`（P9） |
| cron 表达式 | `robfig/cron/v3` 解析器（对照 croniter 行为用例） |
| MCP | `modelcontextprotocol/go-sdk`（或自写 JSON-RPC，视兼容性） |
| 终端后端 | local（pty：`creack/pty`）、docker/ssh 以 CLI/`x/crypto/ssh` |
| 网关平台 | 各平台官方 REST/WebSocket；Telegram/Discord/Slack 优先 |
| 测试 | 标准 `testing` + 黄金文件 + 对照 oracle 的黑盒脚本 |

## 3. 目录布局
```
cmd/hermes/             # main，仅装配
internal/argparse/      # Python argparse 兼容层
internal/cli/           # 命令树装配、各子命令实现（按 hermes_cli 分文件）
internal/home/          # HERMES_HOME / profile 解析（hermes_constants）
internal/config/        # config.yaml 加载/合并/往返写、.env、迁移
internal/store/         # state.db（sessions/messages/fts…）与迁移
internal/agent/         # 回合循环、系统提示词、压缩、预算
internal/provider/      # 各 API mode + provider 目录
internal/tools/         # 工具注册表与各工具实现
internal/toolsets/
internal/skills/  internal/memory/  internal/cron/  internal/mcp/
internal/terminal/      # 终端后端
internal/gateway/       # 网关核心 + platforms/<name>
internal/server/        # serve/dashboard/ACP/JSON-RPC 兼容层
testdata/golden/        # 从原版导出的黄金数据
scripts/                # 黄金数据生成与对照脚本（Python，仅开发期）
ci/                     # CI 定义
```

## 4. 行为一致性验证方法
1. **Oracle**：按上游 `uv.lock` 安装原版到 `oracle/venv`，每个测试用独立 `HERMES_HOME`。
2. **静态黄金**（已有，`testdata/golden/`）：`cli-help/*.txt`（444 页）、`cli_spec.json`（argparse 树）、`slash_commands.json`、`default_config.json`、`env_vars.json`、`tools_registry.json`、`toolsets.json`、`prompt_surface/`（上游自带的系统提示词与 `tools[]` 快照）、`state_db_schema.sql`、`chat_request_oneshot.json`（一次真实回合发给模型的完整请求）。
3. **Mock 模型服务**（`scripts/mock_openai.py`，后续有 Go 版）：记录两边发给 `/v1/chat/completions` 的请求并 diff（过滤时间戳/随机 id）；按脚本返回文本/工具调用/流式，覆盖多轮工具循环。
4. **对照脚本**：同一套场景分别跑原版与 Go 版，比较 stdout/退出码、`$HERMES_HOME` 文件树、`state.db` 行（忽略 id/时间戳）。
5. **互读互写**：Go 写的 `state.db`/`config.yaml`/`skills/` 由 Python 版读取，反之亦然。
6. **复用上游测试**：`tests/` 中行为契约类测试（CLI、config、tools）抽取为场景描述（不含内部 import），对 Go 版二进制回放；需要 import 内部符号的单测不复用。
7. **回归节奏**：每次升级基线先重新生成黄金数据，diff 即为待办。

## 5. 分期
每期验收 = 对应 PARITY 小节的条目全部有自动化证据。

| 期 | 范围 | 验收标准 |
|---|---|---|
| **P0** 盘点与骨架（已完成） | 定位上游、盘点、黄金数据、PARITY/PLAN、仓库 | 文档与黄金数据入库 |
| **P1** CLI 外壳 | `internal/argparse` + 由 `cli_spec.json` 生成的命令树；`--help`/`--version`/未知命令/参数错误；`completion` | 444 页 `--help` 与黄金逐字一致；错误文案与退出码一致 |
| **P2** Home/配置 | `HERMES_HOME`、profile、`config.yaml` 加载/默认合并/往返写、`.env`、`hermes config path/show/get/set/unset`、`hermes status`（离线部分） | 与原版对同一 home 输出一致；Go 写后 Python 读一致，注释保留 |
| **P3** 存储 | `state.db` 全部 DDL 与迁移、sessions/messages CRUD、FTS、`hermes sessions *`、`insights`、`logs` | Go 创建的库 Python 版可读写；`sessions list/export` 输出一致 |
| **P4** Agent 核心 | 系统提示词构建、chat_completions 流式、回合循环与工具调用、`-z` 与 `hermes chat -q`、会话落盘 | 对 mock 的请求与 `chat_request_oneshot.json`、`prompt_surface/prompts/*` 逐字一致；多轮工具场景一致 |
| **P5** 核心工具 | terminal(local)/process_manage、read_file/write_file/patch/search_files、memory、skills_list/skill_view/skill_manage、todo_list、clarify、session_search、web_search/web_extract、execute_code、delegate_task、cronjob_manage、vision | 每个工具 schema 与 `prompt_surface/tools/*.json`/`tools_registry.json` 一致；行为场景对照一致 |
| **P6** 交互 REPL | bubbletea REPL、90 个斜杠命令、skins、审批提示、banner | 斜杠命令清单/帮助与黄金一致；脚本化 PTY 会话对照 |
| **P7** 技能/记忆/MCP/curator | skills hub、guard/lint、memory provider、`hermes mcp`、MCP 客户端、curator | 对照场景 + 互读互写 |
| **P8** Cron + 网关 | scheduler、投递、`hermes gateway`、控制 socket、pairing、Telegram→Discord→Slack→其余平台 | 平台 mock server 对照；cron 对照 |
| **P9** 其余模型 API/OAuth | anthropic_messages、codex_responses、bedrock、凭据池、fallback、OAuth 流程、辅助模型、压缩 | 各 provider mock 对照 |
| **P10** serve/ACP/dashboard 兼容层 | JSON-RPC (`tui_gateway`)、`web_routers` REST、ACP；挂接原 TS 前端 | 原版前端不改动能连 Go 后端 |
| **P11** 插件兼容与长尾 | 插件桥、kanban、浏览器/computer-use、TTS/STT、backup/update/uninstall 等 | PARITY.md I 节清零 |
| **P12** 长尾续篇 | P11 字母用尽后以 P12 继续长尾（validate/TTS/STT/backup 变更面等） | 同 PARITY.md I 节剩余项 |

## 6. 工作量预估（诚实版）
- 上游生产 Python ≈120 万行；Go 重写预计 50–70 万行（不含前端、含测试更多）。
- 单个 AI 代理持续推进：P1–P3 约 1–2 周，P4–P5 约 3–5 周，P6–P9 约数月；P10–P11 视范围。
- 团队（5–8 人）：约 12–24 个月达到“核心可平替”，长尾（小众平台、桌面端、插件生态）持续跟进上游。
- 上游移动速度（日均数十至上百提交）意味着“完全一致”是一个持续追赶的目标，不是一次性终点。

## 7. 风险
1. 上游体量与迭代速度（见上）。→ 固定基线 + 黄金数据 diff 驱动。
2. 行为细节（提示词逐字、截断/压缩阈值、错误文案）靠读代码极易漏。→ 以 oracle 黑盒为准。
3. Python 插件生态无法直接复用。→ D10。
4. TS 前端与后端 RPC 契约未文档化。→ P10 从 `tui_gateway/` 与 `web_routers/` 录制回放。
5. 许可证：MIT，保留版权声明；黄金数据中的上游文本同属 MIT。
6. 凭据：测试只用 mock key；不入库任何真实密钥。

## 8. 需要负责人确认的问题（已按默认值先行，详见 DECISIONS.md）
1. 仓库名/归属：默认 `syntrofic/hermes-agent-go`（公开）。
2. 是否接受“前端不重写、复用原 TS 前端”（D9）。
3. 是否接受 Python 插件不直接兼容（D10）。
4. 基线是否跟随 release 而非 main（D3）。
5. 优先平台/提供商顺序（默认 Telegram、Discord、Slack；OpenAI 兼容、Anthropic、OpenRouter）。
