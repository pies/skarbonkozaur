package logic

import "time"

// Day is a calendar day, as days since 1970-01-01.
type Day int

func DayOf(t time.Time) Day {
	y, m, d := t.Date()
	return Day(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// Today is the local calendar day.
func Today() Day { return DayOf(time.Now()) }

func ParseDay(s string) (Day, bool) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return 0, false
	}
	return DayOf(t), true
}

func (d Day) Time() time.Time { return time.Unix(int64(d)*86400, 0).UTC() }
func (d Day) String() string  { return d.Time().Format("2006-01-02") }

// Month is a year and month as year*12 + month-1.
type Month int

func (d Day) Month() Month {
	t := d.Time()
	return Month(t.Year()*12 + int(t.Month()) - 1)
}

func (m Month) Year() int { return int(m) / 12 }
func (m Month) Num() int  { return int(m)%12 + 1 }
func (m Month) First() Day {
	return DayOf(time.Date(m.Year(), time.Month(m.Num()), 1, 0, 0, 0, 0, time.UTC))
}
func (m Month) Last() Day           { return (m + 1).First() - 1 }
func (m Month) Length() int         { return int(m.Last()-m.First()) + 1 }
func (m Month) String() string      { return m.First().Time().Format("2006-01") }
func (d Day) DayOfMonth() int       { return d.Time().Day() }
func (d Day) Weekday() time.Weekday { return d.Time().Weekday() }

func ParseMonth(s string) (Month, bool) {
	t, err := time.Parse("2006-01", s)
	if err != nil {
		return 0, false
	}
	return DayOf(t).Month(), true
}

// AddMonths is n months later on the same day, or the month's last day when it is shorter (31 January + 1 is 28 February).
func (d Day) AddMonths(n int) Day {
	m := d.Month() + Month(n)
	return m.First() + Day(min(d.DayOfMonth(), m.Length())-1)
}
