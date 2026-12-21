package itip

import (
	"context"
	"slices"

	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
)

// bookRooms books or frees the workspace's rooms that an organizer's
// change invites or no longer invites, and records each room's answer in
// the organizer's event. It returns the room addresses it dealt with, so
// nothing is mailed to them.
func (s *Scheduler) bookRooms(ctx context.Context, ch calendar.Change, self []string) map[string]bool {
	var addrs []string
	for _, o := range []*ics.Object{ch.Old, ch.New} {
		for _, c := range components(o) {
			for _, a := range attendeesOf(c) {
				if !slices.Contains(addrs, a.Email) {
					addrs = append(addrs, a.Email)
				}
			}
		}
	}
	if len(addrs) == 0 {
		return nil
	}
	ref := ch.New
	if ref == nil {
		ref = ch.Old
	}
	if org, _, ok := organizerOf(ref); !ok || !slices.Contains(self, org) {
		return nil // only the organizer's own copy books rooms
	}
	rooms, err := s.cals.RoomsByAddress(ctx, ch.Identity.TenantID, addrs)
	if err != nil {
		s.logger.WarnContext(ctx, "rooms: lookup failed", "error", err)
		return nil
	}
	if len(rooms) == 0 {
		return nil
	}
	invited := map[string]bool{}
	if ch.New != nil && !cancelled(ch.New) {
		for _, c := range components(ch.New) {
			for _, a := range attendeesOf(c) {
				invited[a.Email] = true
			}
		}
	}
	handled := map[string]bool{}
	answers := map[string]string{}
	for addr, room := range rooms {
		handled[addr] = true
		if !invited[addr] {
			if err := s.cals.UnbookRoom(ctx, ch.Identity.TenantID, room.ID, ref.UID); err != nil {
				s.logger.WarnContext(ctx, "rooms: freeing failed", "room_id", room.ID, "error", err)
			}
			continue
		}
		booked, err := s.cals.BookRoom(ctx, ch.Identity.TenantID, room, ch.Calendar.OwnerID, ch.New, ch.Calendar.Location(nil))
		if err != nil {
			s.logger.WarnContext(ctx, "rooms: booking failed", "room_id", room.ID, "error", err)
			continue
		}
		if booked {
			answers[addr] = Accepted
		} else {
			answers[addr] = Declined
		}
	}
	if len(answers) > 0 {
		s.recordRoomAnswers(ctx, ch, answers)
	}
	return handled
}

// recordRoomAnswers sets the rooms' PARTSTAT in the organizer's stored
// event, without scheduling (nothing to mail).
func (s *Scheduler) recordRoomAnswers(ctx context.Context, ch calendar.Change, answers map[string]string) {
	obj, err := s.cals.ObjectByUID(ctx, ch.Identity, ch.Calendar.ID, ch.New.UID)
	if err != nil {
		s.logger.WarnContext(ctx, "rooms: event not found for answers", "error", err)
		return
	}
	stored, err := ics.Parse([]byte(obj.ICS))
	if err != nil {
		return
	}
	changed := false
	for _, c := range components(stored) {
		for addr, status := range answers {
			changed = setStatus(c, addr, status, false) || changed
		}
	}
	if !changed {
		return
	}
	data, err := ics.Encode(stored.Cal)
	if err != nil {
		return
	}
	if _, _, err := s.cals.Put(ctx, ch.Identity, ch.Calendar.ID, obj.Name, data,
		calendar.PutOptions{Conditions: calendar.Conditions{IfMatch: obj.ETag}, NoScheduling: true}); err != nil {
		s.logger.WarnContext(ctx, "rooms: recording answers failed", "error", err)
	}
}

// withoutRooms drops room addresses from a message's recipients.
func withoutRooms(to []string, rooms map[string]bool) []string {
	if len(rooms) == 0 {
		return to
	}
	out := to[:0:0]
	for _, a := range to {
		if !rooms[a] {
			out = append(out, a)
		}
	}
	return out
}
