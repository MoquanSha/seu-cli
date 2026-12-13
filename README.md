<div align="center">

<img src="docs/assets/og-main.png" alt="seu-cli — 让 AI Agent 安全接管东大校园日常" width="100%" />

# seu-cli

**东南大学校园服务命令行工具（macOS、Linux、Windows）· 为师生与 AI Agent 打造的只读优先 JSON 接口**

<p>
  <a href="https://www.npmjs.com/package/@anbc_17/seu-cli"><img src="https://img.shields.io/npm/v/@anbc_17/seu-cli?color=136847&label=npm" alt="npm version" /></a>
  <a href="https://github.com/xiaoan17/seu-cli/releases/latest"><img src="https://img.shields.io/github/v/release/xiaoan17/seu-cli?color=0E4A33&label=release" alt="GitHub Release" /></a>
  <a href="https://github.com/xiaoan17/seu-cli/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/xiaoan17/seu-cli/ci.yml?branch=main&label=CI" alt="CI" /></a>
  <img src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-11211B" alt="macOS, Linux, and Windows" />
  <img src="https://img.shields.io/badge/node-%3E%3D18-1D8A5E" alt="Node.js 18+" />
  <img src="https://img.shields.io/badge/safety-Read--Only%20First-D4A143" alt="Read-Only First" />
</p>

<p>
  <a href="#安装与快速开始">快速安装</a> ·
  <a href="#核心能力板块">核心板块</a> ·
  <a href="#给-ai-agent-的一键-prompt">Agent 接入</a> ·
  <a href="#安全与隐私边界">安全边界</a> ·
  <a href="docs/reference.md">完整命令手册</a> ·
  <a href="https://www.nmscholar.fun/">宁梦未来</a>
</p>

</div>

---

## 基于 xiaoan17/seu-cli 的增强 Fork 说明

本仓库（`MoquanSha/seu-cli`）是基于开源项目 **[`xiaoan17/seu-cli`](https://github.com/xiaoan17/seu-cli)（已同步至上游 `v0.13.0`，原作者：[宁梦未来](https://www.nmscholar.fun/)）** 二次开发的本科生跨平台增强分支，完整保留上游 Git 历史、原项目致谢以及全部原版只读 JS 核心业务脚本。

### 原版 `xiaoan17/seu-cli` 提供的核心基座

- **Go CLI 主框架与安全边界**：统一退出码（`0`/`1`/`2`）、任务空间状态机、只读优先与隐私/票据硬守卫设计。
- **`ego-browser` 统一认证会话复用**：支持登录态持久化、无桌面 Linux 引导、安全拦截与遇到验证码交回人工。
- **20 项原版校园服务**：研究生教务、校园卡余额与消费、校园网认证与账单管理、报修、财务与科研经费、图书馆、体育场馆/空教室/二课只读查询、全校公开通知聚合。
- **macOS `seu-campus` 辅助程序与全平台打包架构**。

### 本 Fork 在上游基座之上新增与增强的内容

1. **本科生教务打通**：本科 eHall 课表/成绩/考试适配（自动识别本/研）、东南大学三学期制（`YYYY-YYYY-[123]`）、本地纯 Go 加权均分与挂科汇总、课表本地缓存与 `--day` 按天筛选，以及 `seu-cli academic pe`、`seu-cli academic suzhi-lectures`、`seu-cli academic aid`。
2. **体育馆真实预约/取消与防误触护栏**：新增独立隔离的 `booking.js` 与 `dndxyyg.seu.edu.cn` GraphQL 真实预约/取消链路（`seu-cli sports book` / `seu-cli sports cancel`），强制先 `--check-live` 预演获取 `confirm_token`、显式 `--confirm` 才提交、遇验证码交回人工，并支持场馆校区/关键词筛选与脏数据过滤。
3. **原生浏览器 CDP 与跨平台凭据**：支持直接复用本机 Chrome/Edge（无需强依赖 Ego Lite）、支持 macOS 钥匙串 / Windows 凭据管理器 / Linux `secret-tool` 凭据库与 `seu-cli auth setup` 向导，并补齐 Windows UIA 版数智东南消息/日程读取。
4. **MCP Server 接入 AI Agent**：新增 `seu-cli mcp` 标准输入输出服务，默认 9 个域分组工具（约 4.9 KB，省约 87% 上下文；`--flat` 保留全量平铺），方便接入 Claude / Cursor / Codex。
5. **终端可读性与校园简报**：全局双模输出 `--format auto|human|json|compact`（终端中英文双宽对齐表格、无 UTF-8 截断乱码，管道默认纯 JSON）、纯 Go 直连校历 `seu-cli campus calendar`（~0.18s）、`seu-cli today` 一站式今日简报（离线 ~5ms）、`seu-cli campus guide` / `seu-cli campus dorm` / `seu-cli recharge guide`、`seu-cli config` 本地偏好，以及 `seu-cli balance card` 回退修复、`seu-cli classrooms` 校外 VPN 421 诊断和 `seu-cli activities` PII 脱敏。
6. **缓存与浏览器并发性能提速**：新增本地多级 TTL 读穿透缓存（`~/.seu-cli/cache`，支持 `--refresh` 强制实时重拉）、多业务串行网络瀑布流并行化、CDP 双重求值修复，以及后台闲置 Chrome 守护进程 15 分钟自动回收（idle reaper）。

---

## 安装与快速开始

### npm 全局安装（macOS / Linux / Windows）

需要 **Node.js 18+**，支持 **macOS / Linux / Windows（arm64 与 x64）**。安装主包时会通过 `optionalDependencies` 自动按平台拉取对应原生二进制（约 11 MB）；macOS 额外附带 `seu-campus` 实时工作台辅助程序。

```bash
npm install -g @anbc_17/seu-cli
```

> 上方 `npm install -g @anbc_17/seu-cli` 安装的是原作者发布的上游正式版；如需体验本 Fork 的增强功能，可从本仓库源码构建（`go build -o ~/.local/bin/seu-cli ./cmd/seu-cli`）。离线安装、无 Node.js 独立单文件与 SHA-256 校验见 [GitHub Releases](https://github.com/xiaoan17/seu-cli/releases)；若曾装过旧包名 `seu-cli`，先执行 `npm uninstall -g seu-cli`。

> **国内镜像用户注意**：平台二进制子包需要镜像站单独同步，尚未同步时 `optionalDependencies` 会被 npm 静默跳过——安装显示成功，运行才报「未找到适用于当前平台的 seu-cli 二进制」。遇到这种情况请指定官方源安装：
>
> ```bash
> npm install -g @anbc_17/seu-cli --registry=https://registry.npmjs.org
> ```

```bash
seu-cli doctor                               # 检查本机依赖与校园登录态
seu-cli list                                 # 查看已接入的 20 项服务
seu-cli spending --days 7                    # 查近 7 天校园卡消费与商户汇总
seu-cli classrooms --campus 九龙湖 --building 教一  # 简称查当日空闲教室
seu-cli notices digest --category 讲座        # 聚合全校公开讲座通知（免登录）
```

网页类业务基于 [Ego Lite](https://lite.ego.app/download) 的 `ego-browser` 复用统一认证会话；需要登录时执行 `seu-cli login`（支持 macOS 钥匙串 `--auto` 自动登录），或按返回的 `space` 编号登录后加 `--space <id> --resume` 继续。

---

### 独立单文件（无 Node.js 环境）

从源码构建 Linux 单文件需要 Go 1.23+、Node.js 18+ 和 `sha256sum`，也可直接运行 `npm run pack:release`（macOS 上）一次性产出全平台独立单文件与 `SHA256SUMS` 到 `dist/release/`：

```bash
sh scripts/build-linux.sh
(cd dist && sha256sum --check SHA256SUMS)
install -Dm755 dist/seu-cli-linux-amd64 "$HOME/.local/bin/seu-cli"
"$HOME/.local/bin/seu-cli" doctor
```

Linux 与 Windows 上的 `schema`、静态 `list`、`catalog`、`doctor`、`notices` 和 `repair draft` 均可在无桌面环境运行，无需 Node.js、Swift 或浏览器。`login --auto` 支持 macOS 钥匙串、Windows 凭据管理器与 Linux `secret-tool`（可用 `seu-cli auth setup` 配置）；网页类查询支持 `ego-browser` 与本地 Chrome/Edge CDP 自动发现（`SEU_CLI_BROWSER_BACKEND=auto|ego|chrome`）；数智东南桌面消息/日程支持 macOS 与 Windows UIA。

Linux 无桌面环境安装 Chromium、`ego-browser` 兼容 host、SSH 登录转发和校园认证步骤见 [Linux 网页业务指南](docs/linux-browser.md)。

## 核心能力板块

已接入 **30 项** 东南大学高频校园服务，所有业务命令统一输出结构化 JSON（退出码 `0` 成功 / `1` 业务未完成 / `2` 参数错误）：

| 板块 | 高亮命令 | 做什么 |
| --- | --- | --- |
| **校园卡 & 充值** | `balance` · `spending` · `recharge status \| open \| alert` | 查余额、按日/商户统计消费、低余额通知；充值页只读探测与预填，**绝不自动扣款** |
| **教务 & 研究生** | `grades` · `academic timetable \| exams \| lectures \| certificate-types` · `evaluation` | 研究生成绩与学分汇总、课表考试、可选证明、讲座公告与本科评教状态 |
| **教室 & 场馆** | `classrooms --campus 九龙湖` · `sports --resources` · `activities` | 校区/楼宇简称查教室占用、场馆预约与时段查询、第二课堂学时 |
| **财务 & 科研经费** | `finance bills \| invoices` · `finance reimbursements \| remuneration \| projects` | 缴费欠费与电子票据、在办/历史报销单、酬金发放与经费负责人余额 |
| **校园网 · 报修 · 图书** | `network summary \| bills` · `repair history \| prepare` · `library loans \| rooms` | 网费流量账单、报修追踪与表单预填（交本人提交）、图书在借与研修间时段 |
| **公开通知 & 门户** | `notices digest \| sync` · `portal apps \| tasks` · `campus calendar \| shuttle` | 免登录聚合全校多部门公告讲座、门户待办申请、校历与接驳车入口 |

---

### 校园生活、今日简报与 AI 接入

| 想做的事 | 命令示例 |
| --- | --- |
| 查服务电话、AED、快递、校园热点 | `seu-cli campus guide --section contacts`、`seu-cli campus guide --section hot` |
| 查住宿办事路径、手机充值 | `seu-cli campus dorm`、`seu-cli recharge guide --amount 20` |
| 读数智东南消息和日程 | `seu-cli campus messages --course-only`、`seu-cli campus schedule` |
| 一站式今日简报 | `seu-cli today --offline` 或 `seu-cli today`（汇总课表缓存、本地通知与桌面端消息）；支持 `--format human|json|compact` |
| 偏好配置与凭据向导 | `seu-cli config init --campus 九龙湖 --dorm 桃园`、`seu-cli auth setup --check` |
| 准备预约、连接 Agent | 查询教室、研修间、场馆或活动后预览预约，核对并确认后再用 `--confirm`。MCP 客户端可通过标准输入输出启动 `seu-cli mcp`（默认 9 域分组工具省 ~87% 上下文，加 `--flat` 启用 67 工具平铺模式） |

宿舍电费与住宿办理路径请使用 `seu-cli campus dorm` 查看，具体余额以官方页面为准。

## 给 AI Agent 的一键 Prompt

仓库内置可直接挂载的 Agent Skill（[`skill/seu-cli/SKILL.md`](skill/seu-cli/SKILL.md)），也可以把下面这段直接发给 Claude Code / Codex 等带终端权限的 Agent（把最后一行换成你的需求）：

```text
请在我的电脑上安装并使用 seu-cli（https://github.com/xiaoan17/seu-cli）。

1. 确认系统是 macOS / Linux / Windows 且 Node.js >= 18，未安装时运行 npm install -g @anbc_17/seu-cli。
2. 先运行 seu-cli doctor 和 seu-cli list，调用具体命令前用 seu-cli schema <命令> 确认参数与影响。
3. 若业务命令返回 login_required，停下让我完成校园登录，随后带 --space <space> --resume 继续。
4. 仅依据命令返回的 JSON 汇报结论或具体阻塞状态；充值与报修仅预填，提交交由我本人完成。

我的任务是查最近 7 天的校园卡消费，告诉我总额和消费金额最高的三个商户。
```

---

## 安全与隐私边界

- **只读优先，绝不越权**：所有查询不点提交、不改筛选；充值（`recharge open`）与报修（`repair prepare`）仅做到预填，最终扣款与提交强制交回本人。
- **隐私与票据硬守卫**：自动剥离借用人、手机号、邮箱、事由等无关字段；认证票据与支付跳转链一旦泄漏进回执，Go 侧直接判 `*_unverified` 拦截。
- **绝不把报错当「无数据」**：仅服务端明确声明为空才返回空；遇到页面变动、分页异常或停在 VPN 网关（`vpn_gateway` / `campus_only`）均输出可定位诊断码。
- **凭据按用途保护**：统一认证自动登录只使用 macOS 钥匙串。校园网后台重连凭据仅在用户明确选择保存后持久化，Linux/macOS 使用仅当前用户可读写的文件，Windows 使用当前用户 DPAPI；口令不会进入 stdout 或日志。

---

## 原项目作者 · [宁梦未来](https://www.nmscholar.fun/)（上游 `xiaoan17/seu-cli`）

`seu-cli` 来自初创团队 **[宁梦未来（nmscholar.fun）](https://www.nmscholar.fun/)** —— *由创造，抵达更远的可能，以 AI 连接知识、模型、算力与组织，让真实工作持续进化*。

如果你喜欢我们在 `seu-cli` 里坚持的「有依据、可控边界、人保留最终判断」的 Agent 工程理念，欢迎了解我们的四项核心产品与企业服务：

| 业务方向 | 核心能力 |
| --- | --- |
| **投标智能体** | 招标文件拆解、企业知识素材匹配、有依据的章节共创与人工审核闭环 |
| **模型中枢** | 海内外顶尖模型统一接口接入、团队统一额度分配、按人发钥与逐笔记账 |
| **本地算力** | 一体机按需选型，模型、应用与管理后台开箱即用，与云端模型统一纳管 |
| **AI 原生改造** | 从单点工具到组织级人机同工与知识复利，落地可持续进化的 AI 工作方式 |

> 访问官网了解更多与合作咨询：**[https://www.nmscholar.fun/](https://www.nmscholar.fun/)**

---

## 更多文档与参考

- [完整命令参数、状态码与本地构建手册](docs/reference.md) — 所有命令详细字段、边界说明、任务空间状态机与构建方式
- [Agent Skill 规范包](skill/seu-cli/SKILL.md) — 面向 AI Agent 的命令速查、状态码处理与隐私守则
- [校园业务系统探索记录](docs/exploration/README.md) — 工作台覆盖清单与已核验系统入口
- [GitHub Releases](https://github.com/xiaoan17/seu-cli/releases) · [npm `@anbc_17/seu-cli`](https://www.npmjs.com/package/@anbc_17/seu-cli)
- **相关参考**：
  - [YunfanGoForIt/seu-cli](https://github.com/YunfanGoForIt/seu-cli) — 面向东南大学 eHall 服务（课表、成绩、考试）的 Agent-Friendly CLI，提供 Cookie `fetch` 与浏览器 `bridge` 双后端思路
  - [SEU Wiki](https://seu.wiki)（[IF-Link-Tech-Team/seu-wiki-v2](https://github.com/IF-Link-Tech-Team/seu-wiki-v2)）— 东南大学校园信息聚合站与东大生存手册，提供通知聚合、开放 API、MCP 与 `llms.txt`
