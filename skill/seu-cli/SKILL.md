---
name: seu-cli
description: "用本机 seu-cli 查询东南大学校园服务与安全预演预约：校园卡余额与消费、网费、报修、本科/研究生课表/考试/成绩与 ICS 导出、图书研修间、财务报销、空教室推荐、体育场馆、第二课堂、评教、三校区地图与充电桩、生活指南、今日简报、桌面消息与公开通知。默认只读与离线预演，显式 --confirm 才触达预约提交。"
---

# 东南大学校园服务（seu-cli）

`seu-cli` 是唯一事实来源。本 Skill 只说明何时调用、如何解释结果，不实现抓取或业务逻辑。

## 按需读取

只在需要时读对应文件，不要一次全读：

- 命令与常用参数 → `references/commands.md`
- state、退出码与处理动作 → `references/states.md`
- 登录、任务空间、`--space` / `--resume` → `references/login.md`
- 只读边界与隐私 → `references/privacy-safety.md`
- 自然语言 → 命令 → `references/examples.md`

参数、登录要求和操作影响一律用 `seu-cli schema <命令路径>` 现查。不要凭记忆拼参数，也不要把本 Skill 里的示例当成参数清单。

## 前置检查

1. `seu-cli --version` 确认 CLI 可用。
2. `seu-cli doctor` 看依赖：`ego_browser.state` 为 `not_found` 时，让用户先装好 Ego Lite 并完成首次启动（https://lite.ego.app/download），装好后重跑 `doctor`。`campus_session` 报告当前校园会话。
3. 需要认证的命令先跑 `seu-cli session`（只读，不新建、不接管空间）。
4. 不确定有没有对应命令时，用 `seu-cli list` 查已接入服务，用 `seu-cli catalog [关键词]` 查已盘点服务的验证范围与办理条件。

## 命令路由（摘要）

| 用户意图 | 命令 |
| --- | --- |
| 校园卡、网费余额 | `seu-cli balance` |
| 校园卡消费 | `seu-cli spending --days 7` |
| 校园网用量、账单、充值 | `seu-cli network summary` / `network bills` / `network topups` |
| 报修进度 | `seu-cli repair history` / `repair detail CODE` |
| 研究生课表、考试 | `seu-cli academic timetable` / `academic exams` |
| 研究生成绩 | `seu-cli grades` |
| 图书借阅、研修间 | `seu-cli library loans` / `library rooms` |
| 缴费、票据 | `seu-cli finance bills` / `finance invoices` |
| 报销、经费、酬金 | `seu-cli finance reimbursements` / `finance projects` / `finance remuneration` |
| 教室占用 | `seu-cli classrooms` |
| 体育场馆 | `seu-cli sports` |
| 第二课堂、评教 | `seu-cli activities` / `seu-cli evaluation` |
| 门户应用、待办、申请进度 | `seu-cli portal apps` / `portal tasks` / `portal application` |
| 校历、接驳车 | `seu-cli campus calendar` / `seu-cli campus shuttle` |
| 公开通知与讲座 | `seu-cli notices digest --category 讲座` |

完整路由与常用参数见 `references/commands.md`。

## 输出处理

- 每条业务命令向 stdout 写一个 JSON 对象；参数错误的诊断在 stderr。
- 退出码：`0` 成功，`1` 业务操作失败或尚未完成，`2` 参数用法错误。
- 按 `state` 判断是否需要补登录或处理其他业务状态，不要依赖人类文案。
- 只回显用户需要的字段；学号、金额、票据链接等不要主动展开。
- 结果里如实标注的未实测项（`amount_unit: unverified`、`notes`、`missing_fields`、`skipped_columns`、`pagination_semantics` 等）不要当成已核实的口径转述给用户。
- 解析失败不会被当成「没有数据」：看到 `structure_unverified`、`columns_unverified`、`fields_unverified` 一类 state，如实报告，不要说「没有记录」。

## 登录

- `login_required`：让用户在已打开的 Ego Lite 空间完成校园登录，然后**保留原命令和参数**加 `--space <结果里的 space> --resume` 重跑。
- `login_pending`、`resume_required`：同理，细节见 `references/login.md`。
- 不要替用户填账号、密码或验证码。`seu-cli login --auto` 只用 macOS 钥匙串里的凭据；遇到 `captcha_required` 或 `bad_credentials` 就停下交给用户，不要重试。

## 边界

- 只读。业务写操作只有两处：`notices sync`（只写本机状态文件）和 `repair prepare`（只填草稿，不提交）。`login` / `logout` / `repair open` 只影响浏览器任务空间，不改业务数据。
- 报修：先 `repair draft` 预览，再 `repair prepare` 填表；**核对与提交必须由用户本人在服务页面完成**。
- 不支付、不开票、不退费、不预约、不取消、不签到、不报名、不评教、不选课、不改个人信息、不下载票据。
- 不绕过统一身份认证、验证码或访问控制；不高频轮询，失败最多重试一次。
- Cookie、会话、授权票据地址都是登录凭证：不要索取、回显、记录或转发。

## 校园导航、生活服务与预约

- 查地标用 `campus map [关键词]`。`--near 起点 --to 终点` 返回直线距离和时间估计。附近设施用 `--near 地标 --category 类别`。
- 查空桩用 `campus chargers`。只有 `mode: live` 并报告站点可用数时，才能据 `--alert-min N` 或 `alert_triggered` 通知用户。`directory_only` 时提供点位、导航和官方查询路径。
- 服务电话、AED、快递用 `campus guide --section contacts|aed|express`。公开条目和热点用 `--section wiki|hot`，也可用关键词加 `--live`。宿舍电费和住宿办事用 `campus dorm`，手机充值步骤用 `recharge guide [--amount 元]`。
- 本科课表、考试和成绩支持 `--level undergrad`。用 `academic timetable-ics` 生成日历文件。跑操体测、素质讲座、奖勤助贷分别走 `academic pe`、`academic suzhi-lectures`、`academic aid`。
- 数智东南个人消息走 `campus messages`，日程走 `campus schedule`，只汇报完成任务所需内容。
- 预约先查资源、运行预约或取消预览并展示对象、时段及费用。仅在用户确认匹配的操作后加 `--confirm`。MCP（模型上下文协议）客户端以标准输入输出启动 `seu-cli mcp`。


## 今日简报、偏好与 MCP

- 一站式简报：`seu-cli today --offline`（<300ms）或 `seu-cli today`；输出格式支持 `--format auto|human|json|compact`（非 TTY 默认纯 JSON）。
- 偏好与凭据：`seu-cli config get` / `seu-cli config set` 管理本地非敏感偏好；`seu-cli auth setup --check` 检测本机凭据。
- 校历免浏览器：`seu-cli campus calendar` 默认纯 HTTP 直抓；预约命令默认离线预演（加 `--check-live` 实时核验，加 `--confirm` 才确认提交）。
- MCP 服务：`seu-cli mcp` 默认提供 9 个域分组工具（可用 `seu-cli mcp --flat` 切换全量平铺模式）。
