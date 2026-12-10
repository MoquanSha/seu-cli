package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/spf13/cobra"
)

const cardOrigin = "https://vcard-app.seu.edu.cn"
const campusTimezone = "Asia/Shanghai"

var diningMerchant = regexp.MustCompile("食堂|餐厅|餐饮|档口|卤面|牛肉汤|麻辣烫|烧腊")
var moneyPattern = regexp.MustCompile(`^[+-]?(?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]{1,2})?$`)
var moneyReplacer = strings.NewReplacer("−", "-", "￥", "", "¥", "", " ", "")
var unverifiedMoney = errors.New("校园卡账单金额格式无法核验。")

type transaction struct {
	Date        string `json:"date"`
	Time        string `json:"time"`
	Description string `json:"description"`
	Amount      string `json:"amount"`
	Payment     string `json:"payment"`
}

type ledgerTotal struct {
	spent, income int64
	count         int
}

func addSpending(root *cobra.Command, commands *registry) {
	cmd := &cobra.Command{Use: "spending", Short: "查询校园卡流水并统计消费", Args: cobra.NoArgs}
	var session sessionFlags
	days := 7
	var from, to string
	cmd.Flags().Var(decimalInt{&days}, "days", "查询最近 N 个自然日，包含今天，默认 7 天")
	cmd.Flags().StringVar(&from, "from", "", "查询开始日期 YYYY-MM-DD，包含当天，须与 --to 同用，与 --days 互斥")
	cmd.Flags().StringVar(&to, "to", "", "查询结束日期 YYYY-MM-DD，包含当天，须与 --from 同用，与 --days 互斥")
	cmd.MarkFlagsRequiredTogether("from", "to")
	cmd.MarkFlagsMutuallyExclusive("days", "from")
	cmd.MarkFlagsMutuallyExclusive("days", "to")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if !cmd.Flags().Changed("from") || !cmd.Flags().Changed("to") {
			return nil
		}
		for _, date := range []struct{ flag, value string }{{"--from", from}, {"--to", to}} {
			parsed, err := time.Parse(time.DateOnly, date.value)
			if err != nil || parsed.Format(time.DateOnly) != date.value {
				return fmt.Errorf("%s 必须是有效的 YYYY-MM-DD 日期。", date.flag)
			}
		}
		if from > to {
			return errors.New("--from 必须早于或等于 --to。")
		}
		return nil
	}
	session.bind(cmd, "校园卡流水查询")
	commands.add(root, cmd, "browser_session", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		loc, err := shanghaiLocation()
		if err != nil {
			return result{}, err
		}
		today := time.Now().In(loc)
		todayDate := today.Format(time.DateOnly)
		start, end := from, to
		if !cmd.Flags().Changed("from") {
			ordinal := (time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC).Unix()-
				time.Date(1, time.January, 1, 0, 0, 0, 0, time.UTC).Unix())/86400 + 1
			if days < 1 || int64(days) > ordinal {
				return result{}, errors.New("--days 必须是有效的正整数天数。")
			}
			start, end = today.AddDate(0, 0, 1-days).Format(time.DateOnly), todayDate
		}
		input := session.input(cmd)
		input["card_origin"] = cardOrigin
		input["start"], input["end"], input["today"] = start, end, todayDate
		input["yesterday"] = today.AddDate(0, 0, -1).Format(time.DateOnly)
		reply, err := callBrowser(cmd.Context(), campusBrowser+readSpending, input, 120*time.Second)
		if err != nil {
			return result{}, err
		}
		var newSpace bool
		_ = json.Unmarshal(reply["new_space"], &newSpace)
		delete(reply, "new_space")
		if reply.state() != "ok" {
			if _, hasHint := reply["hint"]; !hasHint {
				hint := "校园卡账单页（vcard-app.seu.edu.cn）当前暂不可用或未进入流水页；请先确认已登录（seu-cli login），或使用 seu-cli recharge status 查看校园卡余额。"
				if reply.state() == "login_required" || reply.state() == "login_pending" {
					hint = "需要校园统一认证登录，请先运行 seu-cli login。"
				}
				if raw, err := json.Marshal(hint); err == nil {
					reply["hint"] = raw
				}
			}
			return reply.result("ok"), nil
		}
		var rows []transaction
		if err := json.Unmarshal(reply["records"], &rows); err != nil {
			return result{}, errors.New("校园卡账单明细无法核验。")
		}
		report, err := summarizeSpending(rows)
		if err != nil {
			return result{}, err
		}
		if newSpace {
			finishLookup(cmd.Context(), reply)
		}
		report["state"], report["source"], report["unit"] = "ok", "校园卡账单", "元"
		report["period"] = object{"start": start, "end": end, "timezone": campusTimezone}
		// 页面没有按入账时间倒序给出流水时，脚本会多读几页并自行排序；如实标出来。
		if string(reply["reordered"]) == "true" {
			report["reordered"] = true
			report["note"] = "账单页没有按入账时间倒序排列：已读到整页都早于起始日期为止，并按时间重新排序。"
		}
		if raw, present := reply["space"]; present {
			report["space"] = raw
		}
		return result{body: report}, nil
	})
}

func parseCents(raw string) (int64, error) {
	amount := moneyReplacer.Replace(raw)
	if !moneyPattern.MatchString(amount) {
		return 0, unverifiedMoney
	}
	whole, fractional, _ := strings.Cut(strings.ReplaceAll(amount, ",", ""), ".")
	cents, err := strconv.ParseInt(whole+fractional+strings.Repeat("0", 2-len(fractional)), 10, 64)
	if err != nil || cents == math.MinInt64 {
		return 0, unverifiedMoney
	}
	return cents, nil
}

func formatCents(amount int64) string {
	sign := ""
	if amount < 0 {
		sign, amount = "-", -amount
	}
	return fmt.Sprintf("%s%d.%02d", sign, amount/100, amount%100)
}

func summarizeSpending(rows []transaction) (object, error) {
	records := make([]object, 0, len(rows))
	daily := map[string]*ledgerTotal{}
	merchants := map[string]*ledgerTotal{}
	var spent, income, diningSpent, waterSpent int64
	var diningCount int

	for _, row := range rows {
		if _, err := time.Parse("2006-01-02T15:04:05", row.Date+"T"+row.Time); err != nil {
			return nil, errors.New("校园卡账单日期无法核验。")
		}
		amount, err := parseCents(row.Amount)
		if err != nil {
			return nil, err
		}
		merchant := row.Description
		if row.Payment != "" {
			merchant = strings.TrimSuffix(merchant, "-"+row.Payment)
		}
		category := "unclassified"
		if strings.Contains(merchant, "控水") {
			category = "water"
		} else if diningMerchant.MatchString(merchant) {
			category = "dining"
		}
		signedAmount := formatCents(amount)
		if amount == 0 && strings.HasPrefix(moneyReplacer.Replace(row.Amount), "-") {
			signedAmount = "-0.00"
		}
		records = append(records, object{
			"date": row.Date, "time": row.Time, "description": row.Description, "amount": signedAmount,
			"payment": row.Payment, "merchant": merchant, "category": category,
		})
		day := totalFor(daily, row.Date)
		day.count++
		switch {
		case amount < 0:
			expense := -amount
			if spent > math.MaxInt64-expense {
				return nil, unverifiedMoney
			}
			spent += expense
			day.spent += expense
			shop := totalFor(merchants, merchant)
			shop.spent += expense
			shop.count++
			if category == "dining" {
				diningCount++
				diningSpent += expense
			} else if category == "water" {
				waterSpent += expense
			}
		case amount > 0:
			if income > math.MaxInt64-amount {
				return nil, unverifiedMoney
			}
			income += amount
			day.income += amount
		}
	}
	var average any
	if diningCount != 0 {
		count := int64(diningCount)
		cents := diningSpent / count
		if diningSpent%count >= count/2+count%2 {
			cents++
		}
		average = formatCents(cents)
	}
	return object{
		"summary": object{
			"transactions": len(rows), "spent": formatCents(spent), "income": formatCents(income),
			"recognized_dining": object{
				"transactions": diningCount, "spent": formatCents(diningSpent), "average": average,
			},
			"water_spent": formatCents(waterSpent), "unclassified_spent": formatCents(spent - diningSpent - waterSpent),
		},
		"by_day":      spendingByDay(daily),
		"by_merchant": spendingByMerchant(merchants),
		"records":     records,
	}, nil
}

func totalFor(groups map[string]*ledgerTotal, name string) *ledgerTotal {
	if total := groups[name]; total != nil {
		return total
	}
	total := &ledgerTotal{}
	groups[name] = total
	return total
}

func spendingByDay(daily map[string]*ledgerTotal) []object {
	dates := make([]string, 0, len(daily))
	for date := range daily {
		dates = append(dates, date)
	}
	sort.Strings(dates)
	days := make([]object, 0, len(dates))
	for _, date := range dates {
		total := daily[date]
		days = append(days, object{
			"date": date, "spent": formatCents(total.spent), "income": formatCents(total.income), "transactions": total.count,
		})
	}
	return days
}

func spendingByMerchant(merchants map[string]*ledgerTotal) []object {
	names := make([]string, 0, len(merchants))
	for name := range merchants {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		first, second := merchants[names[i]].spent, merchants[names[j]].spent
		if first == second {
			return names[i] < names[j]
		}
		return first > second
	})
	rows := make([]object, 0, len(names))
	for _, name := range names {
		total := merchants[name]
		rows = append(rows, object{"merchant": name, "spent": formatCents(total.spent), "transactions": total.count})
	}
	return rows
}
