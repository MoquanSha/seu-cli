package cli

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/recharge.js
var openRecharge string

const rechargeTimeout = 120 * time.Second

// 实测单笔充值限额 2000 元；页面若显示别的限额，脚本会按页面值再核一次。
const rechargeMaxAmount = 2000

const rechargeEntry = "https://vcard-app.seu.edu.cn/plat/shouyeUser"

const rechargePaymentNote = "微信、支付宝在页面上是跳 App 的小程序支付：桌面浏览器会弹系统「要打开微信」弹窗，" +
	"自动化点不了，要本人确认；手机上在慧新E校 App 里可直接完成。本命令只打开并预填充值页，不创建订单、不扣款。"

var rechargeMethods = []string{"wechat", "alipay", "bank", "wallet", "ecny"}

const rechargeRecommendedMethod = "wechat"

// 跳转链上带着登录票据与会话参数（synjones-auth、ccbParam、SKEY…）：回执里只要出现这些标记，
// 整体判不可信，绝不原样输出。
var rechargeForbiddenMarkers = []string{
	"synjones-auth", "ccbParam", "ENCRYPTEDSTR", "SKEY", "USERID", "ticket", "weixin://", "alipays://",
}

func rechargeGuard(reply browserReply) browserReply {
	raw, err := json.Marshal(reply)
	if err != nil {
		return browserReply{"state": json.RawMessage(`"recharge_unverified"`)}
	}
	for _, marker := range rechargeForbiddenMarkers {
		if strings.Contains(string(raw), marker) {
			return browserReply{
				"state":  json.RawMessage(`"recharge_unverified"`),
				"reason": json.RawMessage(`"credential_in_reply"`),
			}
		}
	}
	return reply
}

// 金额与阈值都只收正数、最多两位小数：页面的输入框本身也只接受两位小数。
func rechargeAmount(raw, flag string, maximum float64) (string, float64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", 0, fmt.Errorf("%s 需要填写金额。", flag)
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return "", 0, fmt.Errorf("%s 必须是数字。", flag)
	}
	if parsed <= 0 {
		return "", 0, fmt.Errorf("%s 必须大于 0。", flag)
	}
	if maximum > 0 && parsed > maximum {
		return "", 0, fmt.Errorf("%s 超过单笔充值限额 %d 元。", flag, int(maximum))
	}
	if math.Round(parsed*100)/100 != parsed {
		return "", 0, fmt.Errorf("%s 最多两位小数。", flag)
	}
	return strconv.FormatFloat(parsed, 'f', 2, 64), parsed, nil
}

func addRecharge(root *cobra.Command, commands *registry) {
	group := &cobra.Command{
		Use: "recharge", Short: "校园卡充值：探测充值页、打开并预填充值页、低余额提醒",
		Args: cobra.NoArgs, RunE: requireCommand,
	}
	root.AddCommand(group)

	status := &cobra.Command{Use: "status", Short: "只读探测充值页：余额、可用支付方式与单笔限额", Args: cobra.NoArgs}
	var statusSession sessionFlags
	statusSession.bind(status, "校园卡充值")
	commands.add(group, status, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		input := statusSession.input(cmd)
		input["command"] = "status"
		reply, err := callBrowser(cmd.Context(), campusBrowser+openRecharge, input, rechargeTimeout)
		if err != nil {
			return result{}, err
		}
		reply = rechargeGuard(reply)
		var newSpace bool
		_ = json.Unmarshal(reply["new_space"], &newSpace)
		delete(reply, "new_space")
		if newSpace && reply.state() == "ok" {
			finishLookup(cmd.Context(), reply)
		}
		return reply.result("ok"), nil
	})

	open := &cobra.Command{
		Use: "open", Short: "打开充值页并预填金额与支付方式（不创建订单、不扣款）", Args: cobra.NoArgs,
	}
	var openSession sessionFlags
	var method, amount string
	open.Flags().StringVar(&method, "method", rechargeRecommendedMethod,
		"预选支付方式："+strings.Join(rechargeMethods, "、"))
	open.Flags().StringVar(&amount, "amount", "", "预填充值金额（元），最多两位小数")
	open.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if !slices.Contains(rechargeMethods, method) {
			return fmt.Errorf("--method 必须为 %s", strings.Join(rechargeMethods, "、"))
		}
		if !cmd.Flags().Changed("amount") {
			return nil
		}
		_, _, err := rechargeAmount(amount, "--amount", rechargeMaxAmount)
		return err
	}
	openSession.bind(open, "校园卡充值")
	commands.add(group, open, "browser_session", "open_form", func(cmd *cobra.Command, _ []string) (result, error) {
		input := openSession.input(cmd)
		input["command"], input["method"] = "open", method
		if cmd.Flags().Changed("amount") {
			value, _, err := rechargeAmount(amount, "--amount", rechargeMaxAmount)
			if err != nil {
				return result{}, err
			}
			input["amount"] = value
		}
		reply, err := callBrowser(cmd.Context(), campusBrowser+openRecharge, input, rechargeTimeout)
		if err != nil {
			return result{}, err
		}
		// 页面要留给本人接着用：这里不收空间，也不替本人点提交按钮。
		return rechargeGuard(reply).result("page_ready"), nil
	})

	alert := &cobra.Command{
		Use: "alert", Short: "检查校园卡余额是否低于阈值（给定时提醒用，只读）", Args: cobra.NoArgs,
	}
	var alertSession sessionFlags
	var threshold string
	alert.Flags().StringVar(&threshold, "threshold", "", "余额阈值（元），低于它时返回 below_threshold")
	_ = alert.MarkFlagRequired("threshold")
	alert.PreRunE = func(_ *cobra.Command, _ []string) error {
		_, _, err := rechargeAmount(threshold, "--threshold", 0)
		return err
	}
	alertSession.bind(alert, "余额查询")
	commands.add(group, alert, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		limit, value, err := rechargeAmount(threshold, "--threshold", 0)
		if err != nil {
			return result{}, err
		}
		input := alertSession.input(cmd)
		input["account"], input["command"] = "card", "alert"
		reply, err := callBrowser(cmd.Context(), campusBrowser+readBalances, input, 90*time.Second)
		if err != nil {
			return result{}, err
		}
		var newSpace bool
		_ = json.Unmarshal(reply["new_space"], &newSpace)
		delete(reply, "new_space")
		var payload struct {
			Accounts struct {
				Card struct {
					State  string `json:"state"`
					Amount string `json:"amount"`
					Unit   string `json:"unit"`
					Source string `json:"source"`
				} `json:"card"`
			} `json:"accounts"`
		}
		encoded, err := json.Marshal(reply)
		if err != nil {
			return result{}, err
		}
		if err := json.Unmarshal(encoded, &payload); err != nil {
			return result{}, err
		}
		card := payload.Accounts.Card
		balance, parseErr := strconv.ParseFloat(card.Amount, 64)
		if reply.state() != "ok" || card.State != "ok" || parseErr != nil {
			if shouldFallbackCardBalance(reply.state(), card.State) {
				if fbAmount, fbUnit, fbSource, ok := fetchCardBalanceViaRecharge(cmd, alertSession); ok {
					if fbVal, err := strconv.ParseFloat(fbAmount, 64); err == nil {
						card.State = "ok"
						card.Amount = fbAmount
						card.Unit = fbUnit
						card.Source = fbSource
						balance = fbVal
						parseErr = nil
					}
				}
			}
		}
		if card.State != "ok" || parseErr != nil {
			if newSpace && reply.state() != "login_required" && card.State != "login_required" {
				finishLookup(cmd.Context(), reply)
			}
			if _, hasHint := reply["hint"]; !hasHint {
				if h := balanceFailureHint(reply.state()); h != "" {
					if raw, err := json.Marshal(h); err == nil {
						reply["hint"] = raw
					}
				}
			}
			return reply.result("ok"), nil
		}
		if newSpace {
			finishLookup(cmd.Context(), reply)
		}
		below := balance < value
		state := "ok"
		if below {
			state = "below_threshold"
		}
		return result{body: object{
			"state":              state,
			"balance":            card.Amount,
			"unit":               card.Unit,
			"source":             card.Source,
			"threshold":          limit,
			"below_threshold":    below,
			"recommended_method": rechargeRecommendedMethod,
			"recharge_command":   "seu-cli recharge open --method " + rechargeRecommendedMethod + " --amount <金额>",
			"recharge_entry":     rechargeEntry,
			"payment_note":       rechargePaymentNote,
		}}, nil
	})

	guide := &cobra.Command{Use: "guide", Short: "查看手机端校园卡充值步骤和公开入口", Args: cobra.NoArgs}
	var guideAmount, formattedAmount string
	guide.Flags().StringVar(&guideAmount, "amount", "", "计划充值金额（元）")
	guide.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if cmd.Flags().Changed("amount") {
			var err error
			formattedAmount, _, err = rechargeAmount(guideAmount, "--amount", rechargeMaxAmount)
			return err
		}
		return nil
	}
	commands.add(group, guide, "none", "read", func(_ *cobra.Command, _ []string) (result, error) {
		body := object{
			"state": "ok", "mode": "directory", "recharge_entry": rechargeEntry,
			"steps": []string{
				"在手机上打开慧新E校，或在手机浏览器访问下方校园卡公开首页，按提示登录。",
				"进入校园卡充值，输入金额，核对本人校园卡和金额。",
				"选择微信支付，在手机上按提示确认，并回到校园卡页面核对交易记录。",
			},
			"ascii_card": "+-- SEU CAMPUS CARD --+\n| Mobile recharge     |\n+---------------------+\n" + rechargeEntry,
		}
		if formattedAmount != "" {
			body["amount_yuan"] = formattedAmount
		}
		return result{body: body}, nil
	})
}

func shouldFallbackCardBalance(topState, cardState string) bool {
	blocked := []string{"login_required", "login_pending", "resume_required", "space_unavailable", "space_user_owned"}
	if slices.Contains(blocked, topState) || slices.Contains(blocked, cardState) {
		return false
	}
	return topState != "ok" || cardState != "ok"
}

func fetchCardBalanceViaRecharge(cmd *cobra.Command, session sessionFlags) (amount, unit, source string, ok bool) {
	input := session.input(cmd)
	input["command"] = "status"
	reply, err := callBrowser(cmd.Context(), campusBrowser+openRecharge, input, rechargeTimeout)
	if err != nil {
		return "", "", "", false
	}
	reply = rechargeGuard(reply)
	var newSpace bool
	_ = json.Unmarshal(reply["new_space"], &newSpace)
	delete(reply, "new_space")
	if newSpace && reply.state() == "ok" {
		finishLookup(cmd.Context(), reply)
	}
	if reply.state() != "ok" {
		return "", "", "", false
	}
	var cb struct {
		Amount string `json:"amount"`
		Unit   string `json:"unit"`
	}
	if err := json.Unmarshal(reply["card_balance"], &cb); err != nil || strings.TrimSpace(cb.Amount) == "" {
		return "", "", "", false
	}
	if _, err := strconv.ParseFloat(strings.TrimSpace(cb.Amount), 64); err != nil {
		return "", "", "", false
	}
	u := strings.TrimSpace(cb.Unit)
	if u == "" {
		u = "元"
	}
	return strings.TrimSpace(cb.Amount), u, "校园卡充值页 (vcard-app.seu.edu.cn)", true
}

func maybeFallbackCardBalance(cmd *cobra.Command, session sessionFlags, requestedAccount string, reply browserReply) browserReply {
	if requestedAccount != "card" && requestedAccount != "all" {
		return reply
	}
	var body map[string]any
	encoded, err := json.Marshal(map[string]json.RawMessage(reply))
	if err != nil || json.Unmarshal(encoded, &body) != nil {
		return reply
	}
	topState := reply.state()
	accounts, _ := body["accounts"].(map[string]any)
	cardState := ""
	hasCard := false
	if accounts != nil {
		if c, ok := accounts["card"].(map[string]any); ok {
			hasCard = true
			cardState, _ = c["state"].(string)
		}
	}
	if topState == "ok" && !hasCard {
		return reply
	}
	if !shouldFallbackCardBalance(topState, cardState) {
		return reply
	}
	amount, unit, source, ok := fetchCardBalanceViaRecharge(cmd, session)
	if !ok {
		return reply
	}
	if accounts == nil {
		accounts = map[string]any{}
	}
	accounts["card"] = map[string]any{
		"state":    "ok",
		"amount":   amount,
		"unit":     unit,
		"source":   source,
		"fallback": "recharge_status",
	}
	if rawAcc, err := json.Marshal(accounts); err == nil {
		reply["accounts"] = rawAcc
	}
	allOK := true
	if requestedAccount == "all" {
		if netAcc, ok := accounts["network"].(map[string]any); ok {
			if ns, _ := netAcc["state"].(string); ns != "ok" {
				allOK = false
			}
		}
	}
	if allOK {
		reply["state"] = json.RawMessage(`"ok"`)
	}
	return reply
}

func balanceFailureHint(state string) string {
	switch state {
	case "login_required", "login_pending":
		return "请先运行 seu-cli login 完成校园统一认证登录。"
	case "unavailable", "card_entry_unavailable", "entry_unavailable", "incomplete", "browser_timeout":
		return "门户余额卡片暂不可用，可单独运行 seu-cli recharge status 查看校园卡余额，或运行 seu-cli balance network 查看网费。"
	default:
		return ""
	}
}
