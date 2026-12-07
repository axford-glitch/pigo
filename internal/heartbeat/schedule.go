package heartbeat

import (
	"strconv"
	"strings"
	"time"
)

func validSchedule(s string) bool {
	if isCronExpr(s) {
		return true
	}
	if _, ok := parseNamedSchedule(s); ok {
		return true
	}
	d, err := parseInterval(s)
	return err == nil && d >= 30*time.Second
}

func parseInterval(s string) (time.Duration, error) {
	if idx := strings.Index(s, "|"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errInterval
	}
	switch s[len(s)-1] {
	case 's', 'm', 'h':
		return time.ParseDuration(s)
	default:
		return time.ParseDuration(s + "m")
	}
}

func isCronExpr(s string) bool {
	fields := strings.Fields(s)
	if len(fields) != 5 {
		return false
	}
	limits := []int{59, 23, 31, 12, 7}
	mins := []int{0, 0, 1, 1, 0}
	for i, f := range fields {
		for _, c := range f {
			if !strings.ContainsRune("0123456789*/-,", c) {
				return false
			}
		}
		for _, part := range strings.Split(f, ",") {
			part = strings.TrimSpace(part)
			base := part
			if stepBase, stepText, ok := strings.Cut(part, "/"); ok {
				step, err := strconv.Atoi(stepText)
				if err != nil || step < 1 {
					return false
				}
				base = stepBase
			}
			if base == "*" {
				continue
			}
			if loText, hiText, ok := strings.Cut(base, "-"); ok {
				lo, err1 := strconv.Atoi(loText)
				hi, err2 := strconv.Atoi(hiText)
				if err1 != nil || err2 != nil || lo < mins[i] || hi > limits[i] || lo > hi {
					return false
				}
			} else {
				v, err := strconv.Atoi(base)
				if err != nil || v < mins[i] || v > limits[i] {
					return false
				}
			}
		}
	}
	return true
}

func cronMatchField(pattern string, value, minValue, maxValue int) bool {
	for _, part := range strings.Split(pattern, ",") {
		if cronMatchSingle(strings.TrimSpace(part), value, minValue, maxValue) {
			return true
		}
	}
	return false
}

func cronMatchSingle(pattern string, value, minValue, maxValue int) bool {
	if rangePart, stepStr, ok := strings.Cut(pattern, "/"); ok {
		step, err := strconv.Atoi(stepStr)
		if err != nil || step <= 0 {
			return false
		}
		if rangePart == "*" {
			return value >= minValue && value <= maxValue && (value-minValue)%step == 0
		}
		if lowText, highText, ok := strings.Cut(rangePart, "-"); ok {
			low, _ := strconv.Atoi(lowText)
			high, _ := strconv.Atoi(highText)
			if value < low || value > high {
				return false
			}
			return (value-low)%step == 0
		}
		low, err := strconv.Atoi(rangePart)
		if err != nil || value < low || value > maxValue {
			return false
		}
		return (value-low)%step == 0
	}
	if lowText, highText, ok := strings.Cut(pattern, "-"); ok {
		low, err1 := strconv.Atoi(lowText)
		high, err2 := strconv.Atoi(highText)
		if err1 != nil || err2 != nil {
			return false
		}
		return value >= low && value <= high
	}
	if pattern == "*" {
		return true
	}
	v, err := strconv.Atoi(pattern)
	return err == nil && v == value
}

func cronDue(expr string, t time.Time) bool {
	if !isCronExpr(expr) {
		return false
	}
	fields := strings.Fields(expr)
	domRestricted := fields[2] != "*"
	dowRestricted := fields[4] != "*"
	domMatch := cronMatchField(fields[2], t.Day(), 1, 31)
	weekday := int(t.Weekday())
	dowMatch := cronMatchField(fields[4], weekday, 0, 7) || (weekday == 0 && cronMatchField(fields[4], 7, 0, 7))
	dayMatch := true
	switch {
	case domRestricted && dowRestricted:
		dayMatch = domMatch || dowMatch
	case domRestricted:
		dayMatch = domMatch
	case dowRestricted:
		dayMatch = dowMatch
	}
	return cronMatchField(fields[0], t.Minute(), 0, 59) &&
		cronMatchField(fields[1], t.Hour(), 0, 23) &&
		dayMatch &&
		cronMatchField(fields[3], int(t.Month()), 1, 12)
}

// Due reports whether task should run at now.
func Due(t Task, now time.Time) bool {
	if !t.Enabled && !t.ForceRun {
		return false
	}
	if t.ForceRun {
		return true
	}
	if isCronExpr(t.Interval) {
		if !cronDue(t.Interval, now) {
			return false
		}
		if t.LastRunAt == 0 {
			return true
		}
		return time.UnixMilli(t.LastRunAt).Before(now.Truncate(time.Minute))
	}
	if scheduled, ok := previousNamedAt(t, now); ok {
		if t.CreatedAt != 0 && scheduled.Before(time.UnixMilli(t.CreatedAt)) {
			return false
		}
		if t.LastRunAt != 0 && !time.UnixMilli(t.LastRunAt).Before(scheduled) {
			return false
		}
		return !scheduled.After(now)
	}
	d, err := parseInterval(t.Interval)
	if err != nil || d <= 0 {
		return false
	}
	base := t.LastRunAt
	if base == 0 {
		base = t.CreatedAt
	}
	window := t.TimeWindowStart != "" || t.TimeWindowEnd != ""
	if base == 0 {
		if window {
			return withinWindow(t, now)
		}
		return true
	}
	if now.Sub(time.UnixMilli(base)) < d {
		return false
	}
	if window {
		return withinWindow(t, now)
	}
	return true
}

func withinWindow(t Task, now time.Time) bool {
	startH, startM, startOK := parseClock(t.TimeWindowStart)
	endH, endM, endOK := parseClock(t.TimeWindowEnd)
	if !startOK && !endOK {
		return true
	}
	minutes := now.Hour()*60 + now.Minute()
	if startOK && !endOK {
		return minutes >= startH*60+startM
	}
	if !startOK && endOK {
		return minutes < endH*60+endM
	}
	startMin := startH*60 + startM
	endMin := endH*60 + endM
	if startMin < endMin {
		return minutes >= startMin && minutes < endMin
	}
	return minutes >= startMin || minutes < endMin
}

type namedSchedule struct {
	kind   string
	days   []time.Weekday
	month  int
	day    int
	hour   int
	minute int
}

func parseNamedSchedule(interval string) (namedSchedule, bool) {
	_, after, ok := strings.Cut(interval, "|")
	if !ok {
		return namedSchedule{}, false
	}
	raw := strings.TrimSpace(after)
	if raw == "" {
		return namedSchedule{}, false
	}
	at := "09:00"
	if parts := strings.SplitN(raw, "@", 2); len(parts) == 2 {
		raw = parts[0]
		at = parts[1]
	}
	hour, minute, ok := parseClock(at)
	if !ok {
		return namedSchedule{}, false
	}
	kind := raw
	rule := ""
	if parts := strings.SplitN(raw, ":", 2); len(parts) == 2 {
		kind = parts[0]
		rule = parts[1]
	}
	s := namedSchedule{kind: kind, hour: hour, minute: minute, day: 1, month: 1}
	switch kind {
	case "daily":
		return s, true
	case "weekly":
		for _, part := range strings.Split(rule, ",") {
			if wd, ok := parseWeekday(part); ok {
				s.days = append(s.days, wd)
			}
		}
		return s, len(s.days) > 0
	case "monthly":
		s.day = atoiDefault(rule, 1)
		return s, true
	default:
		return namedSchedule{}, false
	}
}

func previousNamedAt(t Task, now time.Time) (time.Time, bool) {
	s, ok := parseNamedSchedule(t.Interval)
	if !ok {
		return time.Time{}, false
	}
	switch s.kind {
	case "daily":
		candidate := time.Date(now.Year(), now.Month(), now.Day(), s.hour, s.minute, 0, 0, now.Location())
		if candidate.After(now) {
			candidate = candidate.AddDate(0, 0, -1)
		}
		return candidate, true
	case "weekly":
		var best time.Time
		for offset := 0; offset < 7; offset++ {
			day := now.AddDate(0, 0, -offset)
			for _, wd := range s.days {
				if day.Weekday() != wd {
					continue
				}
				candidate := time.Date(day.Year(), day.Month(), day.Day(), s.hour, s.minute, 0, 0, now.Location())
				if candidate.After(now) {
					continue
				}
				if best.IsZero() || candidate.After(best) {
					best = candidate
				}
			}
		}
		return best, !best.IsZero()
	case "monthly":
		candidate := monthAt(now.Year(), now.Month(), s.day, s.hour, s.minute, now.Location())
		if candidate.After(now) {
			prev := now.AddDate(0, -1, 0)
			candidate = monthAt(prev.Year(), prev.Month(), s.day, s.hour, s.minute, now.Location())
		}
		return candidate, true
	default:
		return time.Time{}, false
	}
}

func parseClock(s string) (int, int, bool) {
	parts := strings.SplitN(strings.TrimSpace(s), ":", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	hour := atoiDefault(parts[0], -1)
	minute := atoiDefault(parts[1], -1)
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, false
	}
	return hour, minute, true
}

func parseWeekday(s string) (time.Weekday, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "sun":
		return time.Sunday, true
	case "mon":
		return time.Monday, true
	case "tue":
		return time.Tuesday, true
	case "wed":
		return time.Wednesday, true
	case "thu":
		return time.Thursday, true
	case "fri":
		return time.Friday, true
	case "sat":
		return time.Saturday, true
	default:
		return time.Sunday, false
	}
}

func atoiDefault(s string, fallback int) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return fallback
	}
	return n
}

func monthAt(year int, month time.Month, day, hour, minute int, loc *time.Location) time.Time {
	if day < 1 {
		day = 1
	}
	max := time.Date(year, month+1, 0, 0, 0, 0, 0, loc).Day()
	if day > max {
		day = max
	}
	return time.Date(year, month, day, hour, minute, 0, 0, loc)
}
