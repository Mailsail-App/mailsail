package ics

import (
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// windowsZones maps the zone names Outlook and Exchange write as TZID to
// IANA zones (from CLDR's windowsZones.xml, the territory "001" entries).
var windowsZones = map[string]string{
	"Dateline Standard Time":          "Etc/GMT+12",
	"Hawaiian Standard Time":          "Pacific/Honolulu",
	"Alaskan Standard Time":           "America/Anchorage",
	"Pacific Standard Time":           "America/Los_Angeles",
	"US Mountain Standard Time":       "America/Phoenix",
	"Mountain Standard Time":          "America/Denver",
	"Central Standard Time":           "America/Chicago",
	"Central America Standard Time":   "America/Guatemala",
	"Canada Central Standard Time":    "America/Regina",
	"Central Standard Time (Mexico)":  "America/Mexico_City",
	"Eastern Standard Time":           "America/New_York",
	"US Eastern Standard Time":        "America/Indianapolis",
	"SA Pacific Standard Time":        "America/Bogota",
	"Atlantic Standard Time":          "America/Halifax",
	"Newfoundland Standard Time":      "America/St_Johns",
	"E. South America Standard Time":  "America/Sao_Paulo",
	"Argentina Standard Time":         "America/Buenos_Aires",
	"Pacific SA Standard Time":        "America/Santiago",
	"UTC":                             "Etc/UTC",
	"Coordinated Universal Time":      "Etc/UTC",
	"GMT Standard Time":               "Europe/London",
	"Greenwich Standard Time":         "Atlantic/Reykjavik",
	"W. Europe Standard Time":         "Europe/Berlin",
	"Central Europe Standard Time":    "Europe/Budapest",
	"Romance Standard Time":           "Europe/Paris",
	"Central European Standard Time":  "Europe/Warsaw",
	"W. Central Africa Standard Time": "Africa/Lagos",
	"GTB Standard Time":               "Europe/Bucharest",
	"E. Europe Standard Time":         "Europe/Chisinau",
	"FLE Standard Time":               "Europe/Kiev",
	"Israel Standard Time":            "Asia/Jerusalem",
	"Egypt Standard Time":             "Africa/Cairo",
	"South Africa Standard Time":      "Africa/Johannesburg",
	"Turkey Standard Time":            "Europe/Istanbul",
	"Russian Standard Time":           "Europe/Moscow",
	"Arab Standard Time":              "Asia/Riyadh",
	"Arabian Standard Time":           "Asia/Dubai",
	"Iran Standard Time":              "Asia/Tehran",
	"Pakistan Standard Time":          "Asia/Karachi",
	"India Standard Time":             "Asia/Calcutta",
	"Nepal Standard Time":             "Asia/Katmandu",
	"Bangladesh Standard Time":        "Asia/Dhaka",
	"SE Asia Standard Time":           "Asia/Bangkok",
	"China Standard Time":             "Asia/Shanghai",
	"Singapore Standard Time":         "Asia/Singapore",
	"Taipei Standard Time":            "Asia/Taipei",
	"W. Australia Standard Time":      "Australia/Perth",
	"Tokyo Standard Time":             "Asia/Tokyo",
	"Korea Standard Time":             "Asia/Seoul",
	"Cen. Australia Standard Time":    "Australia/Adelaide",
	"AUS Central Standard Time":       "Australia/Darwin",
	"E. Australia Standard Time":      "Australia/Brisbane",
	"AUS Eastern Standard Time":       "Australia/Sydney",
	"Tasmania Standard Time":          "Australia/Hobart",
	"New Zealand Standard Time":       "Pacific/Auckland",
}

// zones resolves the TZIDs of one calendar.
type zones struct {
	defs  map[string]*ical.Component // VTIMEZONEs by TZID
	cache map[string]*time.Location
}

func newZones(cal *ical.Calendar) *zones {
	z := &zones{defs: map[string]*ical.Component{}, cache: map[string]*time.Location{}}
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone {
			if id, err := c.Props.Text(ical.PropTimezoneID); err == nil {
				z.defs[id] = c
			}
		}
	}
	return z
}

// Location resolves an IANA name on its own, for calendar settings.
func Location(name string) *time.Location {
	if name == "" {
		return nil
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return nil
}

// location resolves a TZID: an IANA name (also inside a vendor prefix such
// as "/mozilla.org/20050126_1/Europe/Berlin"), a Windows name, an
// X-LIC-LOCATION in the calendar's VTIMEZONE, or failing all of those the
// VTIMEZONE's standard offset. Unknown zones resolve to fallback.
func (z *zones) location(tzid string, fallback *time.Location) *time.Location {
	if loc, ok := z.cache[tzid]; ok {
		return loc
	}
	loc := z.resolve(tzid)
	if loc == nil {
		loc = fallback
	}
	z.cache[tzid] = loc
	return loc
}

func (z *zones) resolve(tzid string) *time.Location {
	name := strings.Trim(tzid, `"`)
	if loc := ianaLocation(name); loc != nil {
		return loc
	}
	if iana, ok := windowsZones[name]; ok {
		return Location(iana)
	}
	def := z.defs[tzid]
	if def == nil {
		return nil
	}
	if p := def.Props.Get("X-LIC-LOCATION"); p != nil {
		if loc := ianaLocation(p.Value); loc != nil {
			return loc
		}
	}
	// Last resort: the standard-time offset as a fixed zone.
	for _, c := range def.Children {
		if c.Name == ical.CompTimezoneStandard || c.Name == ical.CompTimezoneDaylight {
			if p := c.Props.Get(ical.PropTimezoneOffsetTo); p != nil {
				if off, ok := parseOffset(p.Value); ok {
					return time.FixedZone(name, off)
				}
			}
		}
	}
	return nil
}

func ianaLocation(name string) *time.Location {
	if name == "" || strings.EqualFold(name, "local") {
		return nil
	}
	if loc := Location(name); loc != nil {
		return loc
	}
	// Vendor prefixes: try every suffix that starts after a slash.
	for i := 0; i < len(name); i++ {
		if name[i] == '/' && i+1 < len(name) {
			if loc := Location(name[i+1:]); loc != nil {
				return loc
			}
		}
	}
	return nil
}

// parseOffset reads a UTC offset such as "+0130" or "-0500" or "+013000".
func parseOffset(v string) (int, bool) {
	if len(v) != 5 && len(v) != 7 {
		return 0, false
	}
	sign := 1
	switch v[0] {
	case '-':
		sign = -1
	case '+':
	default:
		return 0, false
	}
	n := 0
	for _, c := range v[1:] {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	var secs int
	if len(v) == 5 {
		secs = (n/100)*3600 + (n%100)*60
	} else {
		secs = (n/10000)*3600 + (n/100%100)*60 + n%100
	}
	return sign * secs, true
}
