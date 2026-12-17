package workflow

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronSchedule represents a parsed standard 5-field cron expression:
// minute (0-59), hour (0-23), day-of-month (1-31), month (1-12), day-of-week (0-7, 0 and 7=Sun).
type CronSchedule struct {
	expr    string
	minutes uint64
	hours   uint32
	dom     uint32
	months  uint16
	dow     uint8
	domStar bool
	dowStar bool
}

func ParseCron(expr string) (CronSchedule, error) {
	trimmed := strings.TrimSpace(expr)
	fields := strings.Fields(trimmed)
	if len(fields) != 5 {
		return CronSchedule{}, fmt.Errorf("cron expression %q must have 5 fields (minute hour day month weekday)", expr)
	}
	minMask, _, err := parseCronField(fields[0], 0, 59)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("cron minute: %w", err)
	}
	hourMask, _, err := parseCronField(fields[1], 0, 23)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("cron hour: %w", err)
	}
	domMask, domStar, err := parseCronField(fields[2], 1, 31)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("cron day-of-month: %w", err)
	}
	monthMask, _, err := parseCronField(fields[3], 1, 12)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("cron month: %w", err)
	}
	dowMask, dowStar, err := parseCronField(fields[4], 0, 7)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("cron weekday: %w", err)
	}
	// Fold Sunday only after expanding ranges and steps in numeric order.
	if dowMask&(1<<7) != 0 {
		dowMask = (dowMask &^ (1 << 7)) | 1
	}
	return CronSchedule{
		expr:    trimmed,
		minutes: minMask,
		hours:   uint32(hourMask),
		dom:     uint32(domMask),
		months:  uint16(monthMask),
		dow:     uint8(dowMask),
		domStar: domStar,
		dowStar: dowStar,
	}, nil
}

func parseCronField(field string, minVal, maxVal int) (uint64, bool, error) {
	if field == "*" {
		return fullMask(minVal, maxVal), true, nil
	}
	var mask uint64
	for part := range strings.SplitSeq(field, ",") {
		if part == "" {
			return 0, false, fmt.Errorf("empty item in %q", field)
		}
		rangePart, stepPart, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepPart)
			if err != nil || n <= 0 {
				return 0, false, fmt.Errorf("invalid step %q", stepPart)
			}
			step = n
		}
		var start, end int
		switch {
		case rangePart == "*":
			start, end = minVal, maxVal
		case strings.Contains(rangePart, "-"):
			a, b, ok := strings.Cut(rangePart, "-")
			if !ok || a == "" || b == "" {
				return 0, false, fmt.Errorf("invalid range %q", rangePart)
			}
			var err error
			start, err = parseCronNum(a, minVal, maxVal)
			if err != nil {
				return 0, false, err
			}
			end, err = parseCronNum(b, minVal, maxVal)
			if err != nil {
				return 0, false, err
			}
			if start > end {
				return 0, false, fmt.Errorf("range start %d > end %d", start, end)
			}
		default:
			v, err := parseCronNum(rangePart, minVal, maxVal)
			if err != nil {
				return 0, false, err
			}
			start = v
			if hasStep {
				end = maxVal
			} else {
				end = v
			}
		}
		for v := start; v <= end; v += step {
			mask |= 1 << uint(v)
			if step > end-v {
				break
			}
		}
	}
	if mask == 0 {
		return 0, false, fmt.Errorf("empty schedule for %q", field)
	}
	return mask, false, nil
}

func parseCronNum(s string, minVal, maxVal int) (int, error) {
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid value %q", s)
	}
	if v < minVal || v > maxVal {
		return 0, fmt.Errorf("value %d out of range [%d..%d]", v, minVal, maxVal)
	}
	return v, nil
}

func fullMask(minVal, maxVal int) uint64 {
	var m uint64
	for v := minVal; v <= maxVal; v++ {
		m |= 1 << uint(v)
	}
	return m
}

func (c CronSchedule) Matches(t time.Time) bool {
	if c.minutes&(1<<uint(t.Minute())) == 0 {
		return false
	}
	if c.hours&(1<<uint(t.Hour())) == 0 {
		return false
	}
	if c.months&(1<<uint(t.Month())) == 0 {
		return false
	}
	domMatch := c.dom&(1<<uint(t.Day())) != 0
	dowMatch := c.dow&(1<<uint(t.Weekday())) != 0
	if !c.domStar && !c.dowStar {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// Next returns the next matching timestamp strictly after after, up to 4 years ahead.
func (c CronSchedule) Next(after time.Time) time.Time {
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(4, 0, 0)
	for t.Before(limit) {
		if c.months&(1<<uint(t.Month())) == 0 {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		domMatch := c.dom&(1<<uint(t.Day())) != 0
		dowMatch := c.dow&(1<<uint(t.Weekday())) != 0
		dayOK := domMatch && dowMatch
		if !c.domStar && !c.dowStar {
			dayOK = domMatch || dowMatch
		}
		if !dayOK {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if c.hours&(1<<uint(t.Hour())) == 0 {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if c.minutes&(1<<uint(t.Minute())) == 0 {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}
