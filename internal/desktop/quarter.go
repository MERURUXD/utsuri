package desktop

import (
	"fmt"
	"time"
)

// quarter is a broadcast season. The zero value stands for a date that is not
// known.
type quarter struct{ year, part int } // part from 0, winter, to 3, autumn

func quarterAt(t time.Time) quarter { return quarter{t.Year(), int(t.Month()-1) / 3} }

// quarterOf reads an ISO date.
func quarterOf(date string) quarter {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return quarter{}
	}
	return quarterAt(t)
}

func (q quarter) known() bool { return q.year != 0 }

// add moves by n quarters.
func (q quarter) add(n int) quarter {
	n += q.year*4 + q.part
	return quarter{n / 4, n % 4}
}

func (q quarter) before(o quarter) bool { return q.year*4+q.part < o.year*4+o.part }

func (q quarter) start() time.Time {
	return time.Date(q.year, time.Month(q.part*3+1), 1, 0, 0, 0, 0, time.UTC)
}

func (q quarter) season() string { return [...]string{"冬", "春", "夏", "秋"}[q.part] }

func (q quarter) String() string {
	if !q.known() {
		return "其他"
	}
	return fmt.Sprintf("%s %d", q.season(), q.year)
}
