// SPDX-License-Identifier: MIT

package cmd

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/otfabric/go-ads/adscodec"

	"github.com/otfabric/adsctl/internal/errs"
)

// timeType is how the literals of a date or a time are written in a PLC program:
// https://infosys.beckhoff.com/content/1033/tc3_plc_intro/2529294987.html and
// https://infosys.beckhoff.com/content/1033/tc3_plc_intro/2529300363.html
type timeType struct {
	prefixes []string // the first one is printed
	// layouts of a date or a clock; none for a duration. The first one is that of
	// the literal, the others are taken without a prefix only.
	layouts []string
	example string
}

var (
	timeOnly  = []string{"15:4:5", "15:4"}
	dateOnly  = []string{"2006-1-2"}
	dateTimes = []string{"2006-1-2-15:4:5", "2006-1-2 15:4:5", "2006-1-2T15:4:5", "2006-1-2-15:4", "2006-1-2 15:4", "2006-1-2T15:4"}

	timeTypes = map[string]timeType{
		"TIME": {[]string{"T", "TIME"}, nil, "T#1h30m"}, "LTIME": {[]string{"LTIME"}, nil, "LTIME#1h30m"},
		"TOD": {[]string{"TOD", "TIME_OF_DAY"}, timeOnly, "TOD#15:36:55"}, "LTOD": {[]string{"LTOD", "LTIME_OF_DAY"}, timeOnly, "LTOD#15:36:55"},
		"DATE": {[]string{"D", "DATE"}, dateOnly, "D#2026-12-31"}, "LDATE": {[]string{"LDATE", "LD"}, dateOnly, "LDATE#2026-12-31"},
		"DT": {[]string{"DT", "DATE_AND_TIME"}, dateTimes, "DT#2026-12-31-15:36:55"}, "LDT": {[]string{"LDT", "LDATE_AND_TIME"}, dateTimes, "LDT#2026-12-31-15:36:55"},
	}
	longNames = map[string]string{"TIME_OF_DAY": "TOD", "LTIME_OF_DAY": "LTOD", "DATE_AND_TIME": "DT", "LDATE_AND_TIME": "LDT"}
)

// timeTypeOf returns the date or time that a type is, or stands for.
func timeTypeOf(types *adscodec.Types, typ string) (name string, t timeType, ok bool) {
	for range maxJSONDepth {
		if elementary(typ) {
			break
		}
		e, found := types.Lookup(typ)
		if !found || len(e.Dimensions)+len(e.Members) > 0 {
			break
		}
		typ = e.Type
	}
	name = strings.ToUpper(strings.TrimSpace(typ))
	if short, long := longNames[name]; long {
		name = short
	}
	t, ok = timeTypes[name]
	return name, t, ok
}

// timeText returns a date or a time as the literal of its type: T#1h30m. v is a
// time.Time or a time.Duration.
func timeText(types *adscodec.Types, typ string, v any) string {
	name, t, ok := timeTypeOf(types, typ)
	prefix := ""
	if ok {
		prefix = t.prefixes[0] + "#"
	}
	if v, ok := v.(time.Time); ok {
		if strings.HasSuffix(name, "DATE") {
			return prefix + v.Format("2006-01-02")
		}
		return prefix + v.Format("2006-01-02-15:04:05.999999999")
	}
	d, _ := v.(time.Duration)
	if strings.HasSuffix(name, "TOD") {
		return prefix + time.Time{}.Add(d).Format("15:04:05.999999999")
	}
	return prefix + durationText(d)
}

var units = []struct {
	name string
	time.Duration
}{{"d", 24 * time.Hour}, {"h", time.Hour}, {"m", time.Minute}, {"s", time.Second}, {"ms", time.Millisecond}, {"us", time.Microsecond}, {"ns", 1}}

func durationText(v time.Duration) string {
	if v == 0 {
		return "0s"
	}
	var b strings.Builder
	for _, u := range units {
		if n := v / u.Duration; n > 0 {
			_, _ = fmt.Fprintf(&b, "%d%s", n, u.name)
			v -= n * u.Duration
		}
	}
	return b.String()
}

var (
	number   = regexp.MustCompile(`^(0[xX][0-9a-fA-F]+|-?[0-9]+)$`)
	duration = regexp.MustCompile(`^(?:(\d+)d)?(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?(?:(\d+)ms)?(?:(\d+)us)?(?:(\d+)ns)?$`)
	fraction = regexp.MustCompile(`\.\d{10}|,`) // more than time.Parse keeps, or not as in a literal
)

// parseTime converts the literal of a date or a time, with or without its prefix.
// A number is what the device keeps.
func parseTime(name string, t timeType, s string) (any, error) {
	if number.MatchString(s) {
		n, err := integer(s, name)
		if err != nil {
			return nil, err
		}
		if b, err := adscodec.EncodeValue(name, n); err == nil {
			return adscodec.DecodeValue(name, b)
		}
		return n, nil // it does not fit: the encoder says so
	}
	invalid := errs.Invalid("value %q: want %s or a number for %s", s, t.example, name)
	text, layouts := s, t.layouts
	if prefix, rest, ok := strings.Cut(s, "#"); ok {
		known := false
		for _, p := range t.prefixes {
			known = known || strings.EqualFold(p, prefix)
		}
		if !known {
			return nil, invalid
		}
		text, layouts = rest, layouts[:min(1, len(layouts))]
	}
	if t.layouts == nil {
		d, ok := parseDuration(text)
		if !ok {
			return nil, invalid
		}
		return d, nil
	}
	if fraction.MatchString(text) {
		return nil, invalid
	}
	for _, layout := range layouts {
		if v, err := time.Parse(layout, text); err == nil {
			if strings.Contains(layout, "2006") {
				return v, nil
			}
			return v.Sub(time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)), nil
		}
	}
	return nil, invalid
}

func parseDuration(s string) (sum time.Duration, ok bool) {
	parts := duration.FindStringSubmatch(strings.ToLower(s))
	if parts == nil || s == "" {
		return 0, false
	}
	first := true
	for i, u := range units {
		if parts[i+1] == "" {
			continue
		}
		n, err := strconv.ParseInt(parts[i+1], 10, 64)
		if err != nil || n > int64((math.MaxInt64-sum)/u.Duration) {
			return 0, false
		}
		// Only the first unit can be more than fits in the one above it.
		if !first && time.Duration(n) >= units[i-1].Duration/u.Duration {
			return 0, false
		}
		first = false
		sum += time.Duration(n) * u.Duration
	}
	return sum, true
}

// timesIn converts the literals of dates and times in the JSON of a value of the
// type of item.
func timesIn(types *adscodec.Types, item adscodec.DataType, v any) (any, error) {
	switch v := v.(type) {
	case map[string]any:
		e, _ := types.Composed(item)
		for _, m := range e.Members {
			part, ok := v[m.Name]
			if !ok {
				continue
			}
			var err error
			if v[m.Name], err = timesIn(types, m, part); err != nil {
				return nil, err
			}
		}
	case []any:
		e, _ := types.Composed(item)
		return v, timesInList(types, adscodec.DataType{Type: e.Type}, len(e.Dimensions), v)
	case string:
		if name, t, ok := timeTypeOf(types, item.Type); ok {
			return parseTime(name, t, v)
		}
	}
	return v, nil
}

func timesInList(types *adscodec.Types, element adscodec.DataType, dimensions int, list []any) error {
	for i, v := range list {
		var err error
		if inner, ok := v.([]any); ok && dimensions > 1 {
			err = timesInList(types, element, dimensions-1, inner)
		} else {
			list[i], err = timesIn(types, element, v)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
