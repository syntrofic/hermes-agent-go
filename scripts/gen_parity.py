#!/usr/bin/env python3
"""Generate PARITY.md checklists from golden/ dumps + upstream source tree."""
import json,os,re,subprocess,glob,sys
ROOT=os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
G=os.path.join(ROOT,"golden"); SRC=os.path.join(ROOT,"src-hermes")
def j(n): return json.load(open(os.path.join(G,n)))
def grep1(pat,sub):
    try:
        out=subprocess.run(["grep","-rlE",pat,sub,"--include=*.py","-m1"],cwd=SRC,capture_output=True,text=True).stdout.split("\n")
        out=[o for o in out if o and "/tests/" not in o]
        return out[0] if out else "?"
    except Exception: return "?"
L=[]
def sec(t): L.append("\n"+t+"\n")
def item(t,note=""): L.append(f"- [ ] {t}"+(f" — {note}" if note else ""))
# CLI pages
sec("## A. CLI 子命令与参数（来源：`hermes_cli/_parser.py`、`hermes_cli/main.py`、各 `hermes_cli/*_cmd.py`；黄金文件 `golden/cli-help/*.txt` 由原版 `--help` 抓取，共 %d 页）"%len(glob.glob(G+"/cli-help/*.txt")))
root=open(G+"/cli-help/ROOT.txt").read()
m=re.search(r"usage:(.*?)\n\n",root,re.S)
item("根命令 `hermes` 的全局选项与 usage（`golden/cli-help/ROOT.txt`）","-z/--oneshot, -m, --provider, --reasoning, -t, --resume, --continue, --worktree, --skills, --yolo, --tui 等")
for f in sorted(glob.glob(G+"/cli-help/*.txt")):
    n=os.path.basename(f)[:-4]
    if n=="ROOT": continue
    cmd="hermes "+n.replace("__"," ")
    t=open(f).read()
    opts=re.findall(r"^  (-\S+(?:, -\S+)*)",t,re.M)
    item(f"`{cmd}`  `--help` 输出逐字一致；选项 {len(opts)} 个", ", ".join(o.split(",")[0] for o in opts[:8])+(" …" if len(opts)>8 else ""))
# slash
sec("## B. 斜杠命令（来源：`hermes_cli/commands.py::COMMAND_REGISTRY`；`golden/slash_commands.json`，共 90 个；CLI/Gateway/TUI 共用）")
for c in j("slash_commands.json"):
    flags=[x for x,v in (("cli_only",c["cli_only"]),("gateway_only",c["gateway_only"])) if v]
    item(f"`/{c['name']}` {c['args_hint']}".rstrip(), f"[{c['category']}] {c['description']}"+(f"；别名 {', '.join(c['aliases'])}" if c['aliases'] else "")+(f"；{','.join(flags)}" if flags else ""))
# tools
sec("## C. 模型工具（来源：`tools/**`，`tools/registry.py` 注册；`golden/tools_registry.json`、`golden/prompt_surface/tools/*.json` 为 schema 黄金）")
tools=j("tools_registry.json")
for n,t in sorted(tools.items()):
    src=grep1(r"""name\s*=\s*["']%s["']|"name"\s*:\s*["']%s["']"""%(n,n),"tools")
    item(f"`{n}`（toolset `{t['toolset']}`）schema 与行为一致",src)
sec("### C2. Toolsets（来源：`toolsets.py`；`golden/toolsets.json`，%d 个）"%len(j("toolsets.json")))
for n,v in j("toolsets.json").items():
    item(f"toolset `{n}`", f"工具: {', '.join((v.get('tools') or [])[:6])}{' …' if len(v.get('tools') or [])>6 else ''}")
# config
sec("## D. config.yaml 配置项（来源：`hermes_cli/config_defaults.py::DEFAULT_CONFIG`；`golden/default_config.json`）")
cfg=j("default_config.json")
for k,v in cfg.items():
    nk=len(v) if isinstance(v,dict) else 0
    item(f"`{k}`"+(f"（{nk} 个子键）" if nk else f" = `{json.dumps(v,ensure_ascii=False)[:50]}`"),"读取/默认值/迁移一致" if nk else "")
sec("## E. 环境变量 / .env（来源：`hermes_cli/config.py::OPTIONAL_ENV_VARS`，331 个；仅存密钥；`golden/env_vars.json`）")
from collections import defaultdict
bycat=defaultdict(list)
for k,v in j("env_vars.json").items(): bycat[v.get("category")].append(k)
for c,ks in sorted(bycat.items(),key=lambda x:str(x[0])):
    item(f"分类 `{c}`：{len(ks)} 个变量读取与优先级一致",", ".join(ks[:6])+(" …" if len(ks)>6 else ""))
L.append("\n其他运行时变量（非 OPTIONAL_ENV_VARS）：`HERMES_HOME`、`HERMES_RUNTIME_DIR`、`TERMINAL_CWD`、`HERMES_*`（见 `hermes_constants.py`、`hermes_cli/config_env*.py`、`gateway/config_env.py`）：")
item("`HERMES_HOME` 决定 home 目录与 profile 作用域","`hermes_constants.py::get_hermes_home`")
item("profile：`-p/--profile`，`profiles/<name>/` 独立 home","`hermes_cli/profiles.py`")
# state db
sec("## F. 存储：`$HERMES_HOME` 目录布局与 SQLite schema")
for p,n in [("config.yaml","设置（ruamel 往返，保留注释）"),(".env","仅密钥"),("SOUL.md","人格"),("state.db (+wal/shm)","会话/消息/FTS，schema 见 golden/state_db_schema.sql"),("projects.db","项目"),("auth.json / auth.lock","凭据池与 OAuth"),("sessions/","会话文件"),("memories/","内置记忆 MEMORY.md/USER.md"),("skills/","用户技能（SKILL.md frontmatter）"),("cron/","定时任务存储与输出"),("logs/ (agent.log, errors.log, gui.log, curator/)","日志"),("hooks/","shell 钩子"),("pairing/","DM 配对码"),("platforms/ plugins/ kanban/ checkpoints/ backups/ state/ runtime/","其他"),("gateway.pid / gateway.lock / gateway.sock / gateway_state.json","网关进程状态与控制 socket"),("channel_directory.json, spawn-ledger.json, log_hash_salt, models_dev_cache.json","缓存与杂项")]:
    item(f"`{p}` 路径、格式、权限与原版互读互写兼容",n)
tabs=re.findall(r"CREATE (?:VIRTUAL )?TABLE (?:IF NOT EXISTS )?\"?(\w+)\"?",open(G+"/state_db_schema.sql").read())
for t in sorted(set(tabs)): item(f"state.db 表 `{t}` 列/索引一致",f"golden/state_db_schema.sql；`persistence/sqlite/_schema_ddl.py`")
# platforms
sec("## G. 消息网关平台（来源：`plugins/platforms/*`、`gateway/`；`hermes gateway`）")
for p in sorted(os.listdir(SRC+"/plugins/platforms")):
    if os.path.isdir(f"{SRC}/plugins/platforms/{p}") and not p.startswith("_"): item(f"平台适配器 `{p}`",f"plugins/platforms/{p}")
for x in ["gateway 进程管理：start/stop/restart/status/setup/install(systemd/launchd)","控制 socket（gateway.sock）协议","DM 配对与授权（pairing）","投递队列/ledger（cron 与 send）","斜杠命令在网关中的分发","流式/分块输出、打字指示、媒体收发","hosted rooms / peer / bot mode","webhook 订阅（hermes webhook）","multiplex profiles"]:
    item(x,"gateway/**, hermes_cli/gateway*.py")
sec("## H. 模型与提供商（来源：`plugins/model-providers/*`、`providers/base.py`、`agent/*_adapter.py`、`hermes_cli/auth*.py`）")
for p in sorted(os.listdir(SRC+"/plugins/model-providers")):
    if os.path.isdir(f"{SRC}/plugins/model-providers/{p}"): item(f"provider `{p}`",f"plugins/model-providers/{p}")
for x in ["API mode: chat_completions（OpenAI 兼容，流式 SSE，stream_options.include_usage）","API mode: anthropic_messages（agent/anthropic_adapter.py）","API mode: codex_responses（agent/codex_responses_adapter.py）","API mode: bedrock（agent/bedrock_adapter.py）","fallback_providers 与错误分类（agent/error_classifier.py）","credential pool 与轮换（agent/credential_pool*.py）","auxiliary 模型（vision/compression/...）","models.dev 目录缓存与模型元数据（models_dev_cache.json）","上下文压缩（agent/context_compressor*.py）","prompt caching 规则（root AGENTS.md 不变量）","OAuth 登录：nous/codex/qwen/xai/minimax/zai/openrouter 等（hermes_cli/auth_*.py）"]:
    item(x)
sec("## I. 其余子系统")
for x in [("Agent 回合循环","`run_agent.py::AIAgent`、`agent/turn_*.py`、`agent/conversation_loop.py`"),("系统提示词构建（stable/volatile/context）与 golden/prompt_surface/prompts/*.txt 逐字一致","`agent/`、`tests/ci/test_prompt_surface.py`"),("技能系统：SKILL.md frontmatter、skills_list/skill_view/skill_manage、skills hub、guard/lint","`tools/skill_*`、`agent/skill_commands.py`、`skills/`(%d 个内置分类)"%len(os.listdir(SRC+"/skills"))),("Curator 后台技能维护","`agent/curator*.py`、`hermes_cli/curator.py`"),("记忆：内置 MEMORY.md/USER.md + 外部 memory provider 插件","`tools/memory_tool*.py`、`plugins/memory`、`agent/memory_manager.py`"),("会话：存储/恢复/重命名/导出/prune/rewind/branch","`hermes_state*.py`、`persistence/`、`hermes_cli/sessions*.py`"),("Cron：cron/interval/once 任务、scheduler tick、投递、missed runs","`cron/**`、`tools/cronjob_tools.py`"),("MCP 客户端（stdio/http/sse、OAuth、sampling、elicitation）与 `hermes mcp`","`tools/mcp/**`、`hermes_cli/mcp_*`"),("子代理 delegate_task、async delegations、resumable subagents","`tools/delegate_*`、`agent/delegation_*`、`plugins/delegation`"),("终端后端：local/docker/ssh/modal/daytona/vercel/managed_modal","`terminal_backends/**`"),("审批系统 approvals / yolo / allowlist / 危险命令检测","`approval/`、`tools/approval*.py`"),("code execution（execute_code RPC kernel）","`tools/code_*`"),("浏览器工具与 browser providers（browser_use/browserbase/firecrawl）","`tools/browser_*`、`plugins/browser`"),("web 搜索 provider 插件（brave/ddgs/exa/firecrawl/parallel/perplexity/searxng/tavily/xai…）","`plugins/web`"),("图像/视频/TTS/STT/语音","`plugins/image_gen`、`plugins/video_gen`、`speech/`"),("kanban 多 profile 协作板","`plugins/kanban`、`hermes_cli/kanban*.py`"),("插件系统（plugin.yaml、plugin_api.json、catalog、默认插件安装）","`plugins/plugin_loader.py`、`hermes_cli/plugins*.py`、`plugin-catalog/`"),("Skins / banner / 终端 UI（prompt_toolkit+rich REPL）","`cli.py`、`hermes_cli/skin_engine.py`、`hermes_cli/cli_*_mixin.py`"),("TUI（Ink/TypeScript）+ tui_gateway JSON-RPC","`ui-tui/`、`tui_gateway/`"),("Web dashboard / serve（FastAPI 路由）","`hermes_cli/web_routers/*`、`web/`"),("Electron 桌面应用","`apps/desktop/`"),("ACP 服务器（hermes-acp）","`acp_adapter/`"),("OpenAI 兼容 API server 平台 / proxy（hermes proxy）","`hermes_cli/proxy_cli.py`"),("备份/导入/更新/卸载/doctor/dump/debug","`hermes_cli/backup*.py`、`update_*`、`doctor*.py`"),("日志：agent.log / errors.log 格式与轮转，hermes logs 过滤","`hermes_logging.py`"),("i18n locales（%d 个文件）"%len(os.listdir(SRC+"/locales")),"`locales/`、`agent/i18n*.py`"),("部署：Dockerfile、docker-compose.yml、nix flake、systemd 单元（gateway）","`Dockerfile`、`docker/`、`nix/`、`hermes_cli/gateway*.py`"),("原版测试套件（tests/ ~190 万行）里的行为契约","`tests/`")]:
    item(x[0],x[1])
open(os.path.join(ROOT,"PARITY.body.md"),"w").write("\n".join(L))
print(len(L),"lines")
