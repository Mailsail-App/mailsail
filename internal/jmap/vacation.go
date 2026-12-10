package jmap

import (
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// The VacationResponse of an account is its auto-reply; its id is always
// "singleton".

func sortStable[T any](s []T, less func(a, b T) bool) {
	sort.SliceStable(s, func(i, j int) bool { return less(s[i], s[j]) })
}

type vacation struct {
	IsEnabled bool
	FromDate  *time.Time
	ToDate    *time.Time
	Subject   *string
	TextBody  *string
	HTMLBody  *string
}

func (v vacation) json() map[string]any {
	date := func(t *time.Time) any {
		if t == nil {
			return nil
		}
		return utcDate(*t)
	}
	return map[string]any{"id": "singleton", "isEnabled": v.IsEnabled, "fromDate": date(v.FromDate), "toDate": date(v.ToDate),
		"subject": v.Subject, "textBody": v.TextBody, "htmlBody": v.HTMLBody}
}

func loadVacation(c *call, tx pgx.Tx, a *Account) (vacation, error) {
	var v vacation
	err := tx.QueryRow(c.ctx, `SELECT is_enabled, from_date, to_date, subject, text_body, html_body FROM vacation_responses WHERE mailbox_id = $1`, a.ID).
		Scan(&v.IsEnabled, &v.FromDate, &v.ToDate, &v.Subject, &v.TextBody, &v.HTMLBody)
	if errors.Is(err, pgx.ErrNoRows) {
		return vacation{}, nil
	}
	return v, err
}

var vacationProps = []string{"id", "isEnabled", "fromDate", "toDate", "subject", "textBody", "htmlBody"}

func (s *Server) vacationGet(c *call) (any, error) {
	var args getArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	want, err := wanted(args.Properties, vacationProps, set(vacationProps))
	if err != nil {
		return nil, err
	}
	resp := getResponse{AccountID: a.ID.String(), List: []any{}, NotFound: []string{}}
	err = c.tx(a, func(tx pgx.Tx) error {
		v, err := loadVacation(c, tx, a)
		if err != nil {
			return err
		}
		if resp.State, err = currentState(c.ctx, tx, a.ID, "VacationResponse"); err != nil {
			return err
		}
		if args.IDs == nil {
			resp.List = append(resp.List, pick(v.json(), want))
			return nil
		}
		for _, id := range *args.IDs {
			if id == "singleton" {
				resp.List = append(resp.List, pick(v.json(), want))
			} else {
				resp.NotFound = append(resp.NotFound, id)
			}
		}
		return nil
	})
	return resp, err
}

const maxVacationBody = 64 << 10

func (s *Server) vacationSet(c *call) (any, error) {
	var args setArgs
	a, resp, err := c.beginSet(&args, "VacationResponse")
	if err != nil {
		return nil, err
	}
	for cid := range args.Create {
		resp.NotCreated[cid] = setErr("singleton", "the auto-reply always exists; update it")
	}
	if args.Destroy != nil {
		for _, id := range *args.Destroy {
			resp.NotDestroyed[id] = setErr("singleton", "the auto-reply cannot be destroyed")
		}
	}
	err = c.tx(a, func(tx pgx.Tx) error {
		for id, raw := range args.Update {
			if id != "singleton" {
				resp.NotUpdated[id] = setErr("notFound", "the auto-reply is called singleton")
				continue
			}
			v, err := loadVacation(c, tx, a)
			if err != nil {
				return err
			}
			var in map[string]json.RawMessage
			if err := json.Unmarshal(raw, &in); err != nil {
				resp.NotUpdated[id] = invalidProps("the patch is not an object")
				continue
			}
			if se := applyVacation(&v, in); se != nil {
				resp.NotUpdated[id] = se
				continue
			}
			if _, err := tx.Exec(c.ctx, `INSERT INTO vacation_responses (mailbox_id, tenant_id, is_enabled, from_date, to_date, subject, text_body, html_body, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
				ON CONFLICT (mailbox_id) DO UPDATE SET is_enabled = EXCLUDED.is_enabled, from_date = EXCLUDED.from_date,
					to_date = EXCLUDED.to_date, subject = EXCLUDED.subject, text_body = EXCLUDED.text_body,
					html_body = EXCLUDED.html_body, updated_at = now()`,
				a.ID, a.TenantID, v.IsEnabled, v.FromDate, v.ToDate, v.Subject, v.TextBody, v.HTMLBody); err != nil {
				return err
			}
			// A new auto-reply may answer everyone again.
			if _, err := tx.Exec(c.ctx, `DELETE FROM vacation_replies WHERE mailbox_id = $1`, a.ID); err != nil {
				return err
			}
			resp.Updated[id] = nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.finishSet(a, resp, "VacationResponse")
}

func applyVacation(v *vacation, in map[string]json.RawMessage) *SetError {
	for k, raw := range in {
		switch k {
		case "id":
			var id string
			if json.Unmarshal(raw, &id) != nil || id != "singleton" {
				return invalidProps("the id cannot change", "id")
			}
		case "isEnabled":
			if json.Unmarshal(raw, &v.IsEnabled) != nil {
				return invalidProps("isEnabled is a boolean", k)
			}
		case "fromDate", "toDate":
			var s *string
			if json.Unmarshal(raw, &s) != nil {
				return invalidProps("a date or null", k)
			}
			var t *time.Time
			if s != nil {
				parsed, ok := parseUTCDate(*s)
				if !ok {
					return invalidProps("a date or null", k)
				}
				t = &parsed
			}
			if k == "fromDate" {
				v.FromDate = t
			} else {
				v.ToDate = t
			}
		case "subject", "textBody", "htmlBody":
			var s *string
			if json.Unmarshal(raw, &s) != nil {
				return invalidProps("a string or null", k)
			}
			if s != nil && len(*s) > maxVacationBody {
				return invalidProps("too long", k)
			}
			if k == "subject" && s != nil && !headerSafe(*s) {
				return invalidProps("the subject is one line", k)
			}
			switch k {
			case "subject":
				v.Subject = s
			case "textBody":
				v.TextBody = s
			default:
				v.HTMLBody = s
			}
		default:
			return invalidProps("unknown property", k)
		}
	}
	if v.FromDate != nil && v.ToDate != nil && !v.ToDate.After(*v.FromDate) {
		return invalidProps("toDate must be after fromDate", "toDate")
	}
	return nil
}
