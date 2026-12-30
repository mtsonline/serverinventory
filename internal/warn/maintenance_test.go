package warn

import (
	"testing"
	"time"
)

func TestWindow(t *testing.T) {
	vienna, err := time.LoadLocation("Europe/Vienna")
	if err != nil {
		t.Fatal(err)
	}
	const f = "2006-01-02 15:04"
	for _, c := range []struct {
		name, starts, every, until string
		minutes                    int
		now, running, next         string
	}{
		{"before", "2026-03-10T22:00", "", "", 120, "2026-03-10 21:59", "", "2026-03-10 22:00"},
		{"on", "2026-03-10T22:00", "", "", 120, "2026-03-10 22:00", "2026-03-11 00:00", ""},
		{"last minute", "2026-03-10T22:00", "", "", 120, "2026-03-10 23:59", "2026-03-11 00:00", ""},
		{"over", "2026-03-10T22:00", "", "", 120, "2026-03-11 00:00", "", ""},
		{"daily over midnight", "2026-03-10T23:00", "day", "", 120, "2026-05-02 00:30", "2026-05-02 01:00", "2026-05-02 23:00"},
		{"daily in between", "2026-03-10T23:00", "day", "", 120, "2026-05-02 01:00", "", "2026-05-02 23:00"},
		{"daily before the first", "2026-03-10T23:00", "day", "", 120, "2026-03-01 23:30", "", "2026-03-10 23:00"},
		{"last day", "2026-03-10T23:00", "day", "2026-03-12", 120, "2026-03-13 00:30", "2026-03-13 01:00", ""},
		{"after the last day", "2026-03-10T23:00", "day", "2026-03-12", 120, "2026-03-13 23:30", "", ""},
		{"weekly", "2026-03-10T06:00", "week", "", 8640, "2026-03-23 07:00", "", "2026-03-24 06:00"},
		{"weekly, long", "2026-03-10T06:00", "week", "", 8640, "2026-03-22 05:00", "2026-03-23 06:00", "2026-03-24 06:00"},
		{"second Tuesday", "2026-03-10T03:00", "month", "", 60, "2026-04-14 03:30", "2026-04-14 04:00", "2026-05-12 03:00"},
		{"second Tuesday, next year", "2026-03-10T03:00", "month", "", 60, "2026-12-31 12:00", "", "2027-01-12 03:00"},
		{"last Friday", "2026-01-30T03:00", "month", "", 60, "2026-02-27 03:30", "2026-02-27 04:00", "2026-03-27 03:00"},
		{"last Friday of a long month", "2026-01-30T03:00", "month", "", 60, "2026-05-02 03:30", "", "2026-05-29 03:00"},
		{"long, over the end of the month", "2026-01-30T03:00", "month", "", 20160, "2026-03-12 03:30", "2026-03-13 03:00", "2026-03-27 03:00"},
		// the clock goes forward on 29 March and back on 25 October: it starts at the same hour, and lasts as long as it says
		{"summer time", "2026-03-22T01:00", "week", "", 180, "2026-03-29 04:30", "2026-03-29 05:00", "2026-04-05 01:00"},
		{"winter time", "2026-10-18T01:00", "week", "", 180, "2026-10-25 02:59", "2026-10-25 03:00", "2026-11-01 01:00"},
	} {
		w := Window{Starts: c.starts, Zone: "Europe/Vienna", Every: c.every, Until: c.until, Minutes: c.minutes}
		now, err := time.ParseInLocation(f, c.now, vienna)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.set(now.UTC()); err != nil {
			t.Fatal(err)
		}
		show := func(x *time.Time) string {
			if x == nil {
				return ""
			}
			return x.In(vienna).Format(f)
		}
		if show(w.Running) != c.running || show(w.Next) != c.next {
			t.Errorf("%s: until %q, next %q", c.name, show(w.Running), show(w.Next))
		}
	}
}
