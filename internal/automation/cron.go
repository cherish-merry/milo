package automation

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronSchedule 是标准五段 cron（分 时 日 月 周），按本机时区计算。
// 日和周都受限时按 cron 惯例取并集，例如 "0 9 1 * 1" 是每月 1 日和每周一。
type CronSchedule struct {
	minute, hour, dom, month, dow uint64
	domAny, dowAny                bool
}

var cronMacros = map[string]string{
	"@hourly":  "0 * * * *",
	"@daily":   "0 0 * * *",
	"@weekly":  "0 0 * * 0",
	"@monthly": "0 0 1 * *",
	"@yearly":  "0 0 1 1 *",
}

var cronMonths = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
var cronWeekdays = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}

func ParseCron(expr string) (CronSchedule, error) {
	expr = strings.TrimSpace(expr)
	if macro, ok := cronMacros[strings.ToLower(expr)]; ok {
		expr = macro
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return CronSchedule{}, errors.New("cron 表达式需要 5 段：分 时 日 月 周")
	}
	var s CronSchedule
	var err error
	if s.minute, err = parseCronField(fields[0], 0, 59, nil); err != nil {
		return s, fmt.Errorf("分钟：%w", err)
	}
	if s.hour, err = parseCronField(fields[1], 0, 23, nil); err != nil {
		return s, fmt.Errorf("小时：%w", err)
	}
	if s.dom, err = parseCronField(fields[2], 1, 31, nil); err != nil {
		return s, fmt.Errorf("日期：%w", err)
	}
	if s.month, err = parseCronField(fields[3], 1, 12, cronMonths); err != nil {
		return s, fmt.Errorf("月份：%w", err)
	}
	if s.dow, err = parseCronField(fields[4], 0, 7, cronWeekdays); err != nil {
		return s, fmt.Errorf("星期：%w", err)
	}
	// 7 和 0 都表示周日。
	if s.dow&(1<<7) != 0 {
		s.dow |= 1
	}
	s.domAny = fields[2] == "*" || fields[2] == "?"
	s.dowAny = fields[4] == "*" || fields[4] == "?"
	return s, nil
}

func parseCronField(field string, min, max int, names map[string]int) (uint64, error) {
	var bits uint64
	for _, part := range strings.Split(field, ",") {
		if part == "" {
			return 0, errors.New("存在空值")
		}
		step := 1
		if base, value, ok := strings.Cut(part, "/"); ok {
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 {
				return 0, fmt.Errorf("步长 %q 无效", value)
			}
			part, step = base, n
		}
		lo, hi := min, max
		if part != "*" && part != "?" {
			first, last, isRange := strings.Cut(part, "-")
			var err error
			if lo, err = cronValue(first, names); err != nil {
				return 0, err
			}
			hi = lo
			if isRange {
				if hi, err = cronValue(last, names); err != nil {
					return 0, err
				}
			} else if step > 1 {
				// "5/15" 表示从 5 开始每 15 个单位。
				hi = max
			}
		}
		if lo < min || hi > max || lo > hi {
			return 0, fmt.Errorf("%q 超出范围 %d-%d", part, min, max)
		}
		for v := lo; v <= hi; v += step {
			bits |= 1 << v
		}
	}
	return bits, nil
}

func cronValue(value string, names map[string]int) (int, error) {
	if n, ok := names[strings.ToLower(value)]; ok {
		return n, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%q 不是有效数值", value)
	}
	return n, nil
}

func (s CronSchedule) dayMatches(t time.Time) bool {
	dom := s.dom&(1<<t.Day()) != 0
	dow := s.dow&(1<<int(t.Weekday())) != 0
	switch {
	case s.domAny && s.dowAny:
		return true
	case s.domAny:
		return dow
	case s.dowAny:
		return dom
	}
	return dom || dow
}

// Next 返回严格晚于 after 的下一次触发时间；五年内没有匹配（例如 2 月 30 日）时返回零值。
func (s CronSchedule) Next(after time.Time) time.Time {
	loc := after.Location()
	t := time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), after.Minute(), 0, 0, loc).Add(time.Minute)
	limit := t.AddDate(5, 0, 0)
	for t.Before(limit) {
		if s.month&(1<<int(t.Month())) == 0 {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
			continue
		}
		if !s.dayMatches(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
			continue
		}
		if s.hour&(1<<t.Hour()) == 0 {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, loc)
			continue
		}
		if s.minute&(1<<t.Minute()) == 0 {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}
