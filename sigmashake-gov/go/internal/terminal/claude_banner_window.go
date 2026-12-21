package terminal

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

var claudeBannerResetRe = lazyRe(`(?i)resets(?:(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)(\d{1,2}),?(?:(\d{4}),?)?(?:at)?)?(\d{1,2})(?::(\d{2}))?(am|pm)(?:\(([A-Za-z0-9_+\-/]+)\))?`)

var claudeBannerMonths = map[string]time.Month{
	"jan": time.January, "feb": time.February, "mar": time.March, "apr": time.April, "may": time.May, "jun": time.June,
	"jul": time.July, "aug": time.August, "sep": time.September, "oct": time.October, "nov": time.November, "dec": time.December,
}

type claudeBannerWindow struct {
	zone string
	hm   int
	at   int64
}

func (w claudeBannerWindow) key() string {
	return "w|" + w.zone + "|" + strconv.Itoa(w.hm) + "|" + strconv.FormatInt(w.at, 10)
}

func parseClaudeBannerWindowKey(k string) (claudeBannerWindow, bool) {
	parts := strings.Split(k, "|")
	if len(parts) != 4 || parts[0] != "w" {
		return claudeBannerWindow{}, false
	}
	hm, err1 := strconv.Atoi(parts[2])
	at, err2 := strconv.ParseInt(parts[3], 10, 64)
	if err1 != nil || err2 != nil {
		return claudeBannerWindow{}, false
	}
	return claudeBannerWindow{zone: parts[1], hm: hm, at: at}, true
}

func claudeBannerWindowOf(text string, drawAt time.Time) (claudeBannerWindow, bool) {
	m := claudeBannerResetRe().FindStringSubmatch(text)
	if m == nil {
		return claudeBannerWindow{}, false
	}
	hour, minute, ok := claudeBannerWindowOfClock(m)
	if !ok {
		return claudeBannerWindow{}, false
	}
	w := claudeBannerWindow{zone: m[7], hm: hour*60 + minute}
	if m[1] == "" {
		return w, true
	}
	loc, ok := claudeBannerWindowOfLoc(w.zone)
	if !ok {
		return claudeBannerWindow{}, false
	}
	month := claudeBannerMonths[strings.ToLower(m[1])]
	day, _ := strconv.Atoi(m[2])
	years := claudeBannerWindowOfYears(m[3], drawAt, loc)
	best := claudeBannerWindowOfNearest(years, month, day, hour, minute, loc, drawAt)
	if best.IsZero() {
		return claudeBannerWindow{}, false
	}
	w.at = best.Unix() / 60
	return w, true
}

func claudeBannerWindowOfClock(m []string) (hour, minute int, ok bool) {
	hour, _ = strconv.Atoi(m[4])
	if m[5] != "" {
		minute, _ = strconv.Atoi(m[5])
	}
	if hour < 1 || hour > 12 || minute > 59 {
		return 0, 0, false
	}
	hour %= 12
	if strings.EqualFold(m[6], "pm") {
		hour += 12
	}
	return hour, minute, true
}

func claudeBannerWindowOfLoc(zone string) (*time.Location, bool) {
	if zone == "" {
		return time.Local, true
	}
	return claudeBannerLocation(zone)
}

func claudeBannerWindowOfYears(yearText string, drawAt time.Time, loc *time.Location) []int {
	if yearText != "" {
		y, _ := strconv.Atoi(yearText)
		return []int{y}
	}
	y := drawAt.In(loc).Year()
	return []int{y, y - 1, y + 1}
}

func claudeBannerWindowOfNearest(years []int, month time.Month, day, hour, minute int, loc *time.Location, drawAt time.Time) time.Time {
	var best time.Time
	for _, y := range years {
		t := time.Date(y, month, day, hour, minute, 0, 0, loc)
		if t.Month() != month || t.Day() != day {
			continue
		}
		if best.IsZero() || absDuration(t.Sub(drawAt)) < absDuration(best.Sub(drawAt)) {
			best = t
		}
	}
	return best
}

var (
	claudeBannerLocationsMu sync.Mutex
	claudeBannerLocations   = map[string]*time.Location{}
)

const claudeBannerLocationsMax = 64

func claudeBannerLocation(zone string) (*time.Location, bool) {
	claudeBannerLocationsMu.Lock()
	l, ok := claudeBannerLocations[zone]
	claudeBannerLocationsMu.Unlock()
	if ok {
		return l, true
	}
	l, err := time.LoadLocation(zone)
	if err != nil {
		return nil, false
	}
	claudeBannerLocationsMu.Lock()
	if len(claudeBannerLocations) < claudeBannerLocationsMax {
		claudeBannerLocations[zone] = l
	}
	claudeBannerLocationsMu.Unlock()
	return l, true
}

func claudeBannerLocationsLen() int {
	claudeBannerLocationsMu.Lock()
	defer claudeBannerLocationsMu.Unlock()
	return len(claudeBannerLocations)
}

func claudeBannerKeyNoWorse(next, old string) bool {
	wo, ok := parseClaudeBannerWindowKey(old)
	if !ok {
		return true
	}
	wn, ok := parseClaudeBannerWindowKey(next)
	if !ok {
		return false
	}
	return wn.zone == wo.zone || (wo.zone == "" && wn.zone != "")
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func claudeBannerWindowsDiffer(a, b string) bool {
	wa, oka := parseClaudeBannerWindowKey(a)
	wb, okb := parseClaudeBannerWindowKey(b)
	if !oka || !okb || wa.zone != wb.zone {
		return false
	}
	if wa.at != 0 && wb.at != 0 {
		return wa.at != wb.at
	}
	return wa.hm != wb.hm
}

func claudeBannerWindowsSame(a, b string) bool {
	wa, oka := parseClaudeBannerWindowKey(a)
	wb, okb := parseClaudeBannerWindowKey(b)
	return oka && okb && wa.zone == wb.zone && !claudeBannerWindowsDiffer(a, b)
}

func claudeBannerWindowKey(screen string, now time.Time) string {
	lines := strings.Split(screen, "\n")
	_, wide := wdTail(lines, len(lines), claudeBannerAnchorLines)
	banner := -1
	for k, i := range wide {
		if claudeLimitBannerRow(lines[i]) {
			banner = k
		}
	}
	if banner < 0 {
		return ""
	}
	text := lines[wide[banner]]
	if banner+1 < len(wide) {
		text += lines[wide[banner+1]]
	}
	w, ok := claudeBannerWindowOf(matchForm([]byte(text)), now)
	if !ok {
		return ""
	}
	return w.key()
}
