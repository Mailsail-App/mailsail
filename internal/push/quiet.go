package push

import (
	"net/http"
	"time"

	"github.com/mailsail-app/mailsail/internal/apperr"
)

// Quiet is when a device wants no pushes, on its own clock. Mail that
// arrives then is not told about later either.
type Quiet struct {
	// From and To are minutes after midnight, every day. To may be before
	// From, for a night. Equal means no such hours.
	From int `json:"from"`
	To   int `json:"to"`
	// Weekends makes all of Saturday and Sunday quiet.
	Weekends bool `json:"weekends"`
	// TimeZone is an IANA name.
	TimeZone string `json:"time_zone"`
}

const dayMinutes = 24 * 60

func (q *Quiet) check() error {
	if q == nil {
		return nil
	}
	if q.From < 0 || q.From >= dayMinutes || q.To < 0 || q.To >= dayMinutes {
		return apperr.Invalid("invalid_quiet", "Quiet hours are minutes after midnight, 0 to 1439.")
	}
	if _, err := time.LoadLocation(q.TimeZone); err != nil || q.TimeZone == "" || q.TimeZone == "Local" {
		return apperr.New(http.StatusBadRequest, "invalid_time_zone", "The time zone must be an IANA name such as Europe/Berlin.")
	}
	return nil
}

// at reports whether t is in the quiet time. A time zone the server no
// longer knows makes nothing quiet: better one push too many.
func (q *Quiet) at(t time.Time) bool {
	if q == nil {
		return false
	}
	loc, err := time.LoadLocation(q.TimeZone)
	if err != nil {
		return false
	}
	t = t.In(loc)
	if q.Weekends && (t.Weekday() == time.Saturday || t.Weekday() == time.Sunday) {
		return true
	}
	m := t.Hour()*60 + t.Minute()
	if q.From <= q.To {
		return m >= q.From && m < q.To
	}
	return m >= q.From || m < q.To
}
