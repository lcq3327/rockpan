package xfer

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronSchedule 表示已编译的 5 字段标准 Cron 调度表达式（分 时 日 月 周）。
type CronSchedule struct {
	Raw     string
	minutes uint64
	hours   uint64
	dom     uint64
	months  uint64
	dow     uint64
	domWild bool
	dowWild bool
}

// ParseCron 解析标准 5 字段 Cron 表达式（支持 *、*/N、a-b、a,b 及 @hourly/@daily/@weekly）。
func ParseCron(expr string) (*CronSchedule, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, fmt.Errorf("Cron 表达式不能为空")
	}

	expanded := trimmed
	if strings.HasPrefix(trimmed, "@") {
		switch strings.ToLower(trimmed) {
		case "@hourly":
			expanded = "0 * * * *"
		case "@daily", "@midnight":
			expanded = "0 0 * * *"
		case "@weekly":
			expanded = "0 0 * * 0"
		default:
			return nil, fmt.Errorf("不支持的 Cron 预设 %q（仅支持 @hourly、@daily、@weekly）", trimmed)
		}
	}

	fields := strings.Fields(expanded)
	if len(fields) != 5 {
		return nil, fmt.Errorf("Cron 表达式必须包含 5 个字段（分 时 日 月 周），当前共 %d 个", len(fields))
	}

	mins, err := parseCronField(fields[0], 0, 59, false)
	if err != nil {
		return nil, fmt.Errorf("Cron 分钟字段 %q 非法: %w", fields[0], err)
	}
	hrs, err := parseCronField(fields[1], 0, 23, false)
	if err != nil {
		return nil, fmt.Errorf("Cron 小时字段 %q 非法: %w", fields[1], err)
	}
	dom, err := parseCronField(fields[2], 1, 31, false)
	if err != nil {
		return nil, fmt.Errorf("Cron 日期字段 %q 非法: %w", fields[2], err)
	}
	mons, err := parseCronField(fields[3], 1, 12, false)
	if err != nil {
		return nil, fmt.Errorf("Cron 月份字段 %q 非法: %w", fields[3], err)
	}
	dow, err := parseCronField(fields[4], 0, 6, true)
	if err != nil {
		return nil, fmt.Errorf("Cron 星期字段 %q 非法: %w", fields[4], err)
	}

	return &CronSchedule{
		Raw:     trimmed,
		minutes: mins,
		hours:   hrs,
		dom:     dom,
		months:  mons,
		dow:     dow,
		domWild: fields[2] == "*",
		dowWild: fields[4] == "*",
	}, nil
}

// ValidateCron 校验 5 字段 Cron 表达式是否合法。
func ValidateCron(expr string) error {
	_, err := ParseCron(expr)
	return err
}

func parseCronField(field string, minVal, maxVal int, wrapSeven bool) (uint64, error) {
	if field == "" {
		return 0, fmt.Errorf("字段不能为空")
	}
	parts := strings.Split(field, ",")
	var mask uint64
	for _, part := range parts {
		if part == "" {
			return 0, fmt.Errorf("存在空列表项")
		}
		m, err := parseCronPart(part, minVal, maxVal, wrapSeven)
		if err != nil {
			return 0, err
		}
		mask |= m
	}
	return mask, nil
}

func parseCronPart(part string, minVal, maxVal int, wrapSeven bool) (uint64, error) {
	rangePart := part
	step := 1
	hasStep := false

	if strings.Contains(part, "/") {
		segs := strings.Split(part, "/")
		if len(segs) != 2 || segs[0] == "" || segs[1] == "" {
			return 0, fmt.Errorf("步长语法错误: %s", part)
		}
		rangePart = segs[0]
		s, err := strconv.Atoi(segs[1])
		if err != nil || s <= 0 {
			return 0, fmt.Errorf("步长必须为正整数: %s", segs[1])
		}
		if s > (maxVal - minVal + 1) {
			return 0, fmt.Errorf("步长 %d 超出字段范围 [%d, %d]", s, minVal, maxVal)
		}
		step = s
		hasStep = true
	}

	effMax := maxVal
	if wrapSeven {
		effMax = 7
	}

	var start, end int
	if rangePart == "*" {
		start = minVal
		end = maxVal
	} else if strings.Contains(rangePart, "-") {
		bounds := strings.Split(rangePart, "-")
		if len(bounds) != 2 || bounds[0] == "" || bounds[1] == "" {
			return 0, fmt.Errorf("区间语法错误: %s", rangePart)
		}
		a, errA := strconv.Atoi(bounds[0])
		b, errB := strconv.Atoi(bounds[1])
		if errA != nil || errB != nil {
			return 0, fmt.Errorf("区间端点必须为整数: %s", rangePart)
		}
		if a < minVal || b > effMax || a > b {
			return 0, fmt.Errorf("区间 [%d, %d] 越界或倒置", a, b)
		}
		start = a
		end = b
	} else {
		val, err := strconv.Atoi(rangePart)
		if err != nil {
			return 0, fmt.Errorf("数值非法: %s", rangePart)
		}
		if val < minVal || val > effMax {
			return 0, fmt.Errorf("数值 %d 超出范围 [%d, %d]", val, minVal, effMax)
		}
		start = val
		if hasStep {
			end = maxVal
			if wrapSeven && val == 7 {
				start = 0
			}
		} else {
			end = val
		}
	}

	var mask uint64
	for v := start; v <= end; v += step {
		bit := v
		if wrapSeven && bit == 7 {
			bit = 0
		}
		mask |= 1 << uint(bit)
	}
	return mask, nil
}

// Matches 判断给定时间点（精确到分钟）是否命中该 Cron 计划。
func (c *CronSchedule) Matches(t time.Time) bool {
	if c == nil {
		return false
	}
	if (c.minutes&(1<<uint(t.Minute()))) == 0 ||
		(c.hours&(1<<uint(t.Hour()))) == 0 ||
		(c.months&(1<<uint(t.Month()))) == 0 {
		return false
	}
	return c.dayMatches(t)
}

func (c *CronSchedule) dayMatches(t time.Time) bool {
	domHit := (c.dom & (1 << uint(t.Day()))) != 0
	dowHit := (c.dow & (1 << uint(t.Weekday()))) != 0
	if !c.domWild && !c.dowWild {
		return domHit || dowHit
	}
	return domHit && dowHit
}

// Next 计算严格晚于 after 的下一个匹配时间点（无匹配时返回零值 time.Time{}）。
func (c *CronSchedule) Next(after time.Time) time.Time {
	if c == nil {
		return time.Time{}
	}
	t := after.Truncate(time.Minute).Add(time.Minute)
	maxYear := after.Year() + 5

	for t.Year() <= maxYear {
		if (c.months & (1 << uint(t.Month()))) == 0 {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !c.dayMatches(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if (c.hours & (1 << uint(t.Hour()))) == 0 {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if (c.minutes & (1 << uint(t.Minute()))) == 0 {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}

// IsDue 根据上次执行时间判断在 now 时刻是否已到期应触发。
func (c *CronSchedule) IsDue(lastRunAt, now time.Time) bool {
	if c == nil {
		return false
	}
	if lastRunAt.IsZero() {
		return c.Matches(now)
	}
	if !now.After(lastRunAt) {
		return false
	}
	if now.Truncate(time.Minute).Equal(lastRunAt.Truncate(time.Minute)) {
		return false
	}
	next := c.Next(lastRunAt)
	return !next.IsZero() && !next.After(now)
}
