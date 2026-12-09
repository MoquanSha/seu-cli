#!/bin/bash
# 校园卡低余额提醒：查余额，低于阈值时发一条 macOS 通知，并给出下一步命令。
# 只读：不打开充值页、不创建订单、不扣款；付款仍由本人在手机上的慧新E校 App 里完成。
# 用法：
#   ./seu-recharge-alert.sh            # 阈值默认 20 元
#   ./seu-recharge-alert.sh 50         # 阈值 50 元
# 环境变量：
#   SEU_CLI          seu-cli 可执行文件（默认 /opt/homebrew/bin/seu-cli，其次 PATH）
#   SEU_ALERT_QUIET  设为 1 时不发 macOS 通知，只打印 JSON

set -uo pipefail

THRESHOLD="${1:-20}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLI="${SEU_CLI:-}"
if [ -z "$CLI" ]; then
  if [ -x /opt/homebrew/bin/seu-cli ]; then
    CLI=/opt/homebrew/bin/seu-cli
  else
    CLI="$(command -v seu-cli || true)"
  fi
fi
if [ -z "$CLI" ] || [ ! -x "$CLI" ]; then
  echo "找不到 seu-cli：先 npm install -g @anbc_17/seu-cli，或用 SEU_CLI 指定路径。" >&2
  exit 2
fi

# 会话过期时用钥匙串凭据自动登录再重试；没有 seu-cli 就直接跑原命令。
if [ -x "$SCRIPT_DIR/seu-cli" ]; then
  out="$("$SCRIPT_DIR/seu-cli" recharge alert --threshold "$THRESHOLD" 2>/dev/null)"
else
  out="$("$CLI" recharge alert --threshold "$THRESHOLD" 2>&1)"
fi
code=$?
printf '%s\n' "$out"

state="$(printf '%s' "$out" | sed -n 's/.*"state": *"\([a-z_]*\)".*/\1/p' | head -1)"
balance="$(printf '%s' "$out" | sed -n 's/.*"balance": *"\([0-9.]*\)".*/\1/p' | head -1)"
next="$(printf '%s' "$out" | sed -n 's/.*"recharge_command": *"\([^"]*\)".*/\1/p' | head -1)"

case "$state" in
  below_threshold)
    message="校园卡余额 ${balance:-?} 元，低于 ${THRESHOLD} 元。用微信或支付宝在手机慧新E校 App 里充值。"
    if [ "${SEU_ALERT_QUIET:-0}" != "1" ] && command -v osascript >/dev/null 2>&1; then
      osascript -e "display notification \"$message\" with title \"东南大学校园卡\"" >/dev/null 2>&1 || true
    fi
    echo "低余额：$message" >&2
    [ -n "$next" ] && echo "下一步：${next//<金额>/100}" >&2
    ;;
  ok)
    echo "余额充足：${balance:-?} 元（阈值 ${THRESHOLD} 元）。" >&2
    ;;
  *)
    echo "没读到余额（state=${state:-unknown}）：不要当成「余额充足」，先看上面的 JSON。" >&2
    exit "${code:-1}"
    ;;
esac
