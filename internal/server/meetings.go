package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/abjelosevic88/pocket-homelab-chat/internal/store"
	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
)

func (s *Server) meetingBaseURL(ctx context.Context, u *store.User) (string, string) {
	if u != nil && s.core.Configured() {
		if base, err := s.core.MeetingURLFor(ctx, u.Email); err == nil {
			if norm := core.NormalizeMeetingBase(base); norm != "" {
				return norm, ""
			}
		} else {
			var le *core.LinkError
			if errors.As(err, &le) {
				if le.Reason == "target_missing" {
					return "", "Add a Video meetings service in Pocket Core (Services → Video meetings)"
				}
				return "", firstNonEmpty(linkReason("Video meetings", le.Reason), le.Reason)
			}
		}
	}
	if base := core.NormalizeMeetingBase(os.Getenv("MEETING_BASE_URL")); base != "" {
		return base, ""
	}
	return "", "no video meeting server configured"
}

func (s *Server) handleMeetingStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	base, why := s.meetingBaseURL(ctx, u)
	st, _ := s.store.GetSettings(ctx, u.ID)
	_, calVia, calDetail := s.connStatus(ctx, u, st, appCalendar)
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":         base != "",
		"detail":          why,
		"calendar":        calVia != "",
		"calendar_detail": calDetail,
	})
}

// handleStartMeeting generates a fresh hard-to-guess meeting link on the
// configured meeting server and posts a joinable meeting card to the chat.
func (s *Server) handleStartMeeting(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := userFrom(ctx)
	cid := idParam(r, "id")
	conv, ok := s.conversation(w, r)
	if !ok {
		return
	}
	var in struct {
		Title    string `json:"title"`
		ClientID string `json:"client_id"`
	}
	_ = decode(r, &in)
	base, why := s.meetingBaseURL(ctx, me)
	if base == "" {
		writeErr(w, http.StatusConflict, why)
		return
	}
	convName := s.store.ConversationTitle(ctx, me.ID, conv.ID)
	title := clip(firstNonEmpty(strings.TrimSpace(in.Title), convName, "Video meeting"), 120)
	meetURL := core.NewMeetingURL(base, title)
	if meetURL == "" {
		writeErr(w, http.StatusInternalServerError, "could not create meeting link")
		return
	}
	card := map[string]any{
		"kind":     "meeting",
		"app":      "meetings",
		"icon":     "📹",
		"title":    title,
		"subtitle": firstNonEmpty(me.Name, me.Email) + " started a video meeting",
		"url":      meetURL,
		"fields":   map[string]any{"conference": meetURL},
	}
	m, status, err := s.send(ctx, me, cid, sendInput{Card: card, ClientID: in.ClientID})
	if err != nil {
		if status == 0 {
			s.fail(w, err, "start meeting")
		} else {
			writeErr(w, status, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"message": m, "url": meetURL})
}

// handleScheduleMeeting creates an event in Pocket Calendar with the
// conversation's members invited and a video meeting link, and posts the
// scheduled meeting card into the conversation.
func (s *Server) handleScheduleMeeting(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := userFrom(ctx)
	cid := idParam(r, "id")
	conv, ok := s.conversation(w, r)
	if !ok {
		return
	}
	convName := s.store.ConversationTitle(ctx, me.ID, conv.ID)
	var in struct {
		Title     string   `json:"title"`
		Date      string   `json:"date"`    // YYYY-MM-DD
		Time      string   `json:"time"`    // HH:MM
		Minutes   int      `json:"minutes"` // default 60
		Notes     string   `json:"notes"`
		Video     bool     `json:"video"`
		Attendees []string `json:"attendees"` // optional extra/override emails; empty = chat members
		ClientID  string   `json:"client_id"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !validDate(in.Date) || strings.TrimSpace(in.Time) == "" {
		writeErr(w, http.StatusBadRequest, "date (YYYY-MM-DD) and time (HH:MM) are required")
		return
	}
	start, err := time.ParseInLocation("2006-01-02 15:04", in.Date+" "+strings.TrimSpace(in.Time), time.Local)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "time must be HH:MM")
		return
	}
	mins := in.Minutes
	if mins <= 0 {
		mins = 60
	}
	end := start.Add(time.Duration(mins) * time.Minute)
	title := clip(firstNonEmpty(strings.TrimSpace(in.Title), convName, "Meeting"), 160)

	sib, err := s.clients(ctx, me.ID).conn(ctx, appCalendar, "calendar:write")
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}

	var attendees []map[string]string
	seen := map[string]bool{strings.ToLower(me.Email): true}
	if len(in.Attendees) > 0 {
		for _, em := range in.Attendees {
			k := strings.ToLower(strings.TrimSpace(em))
			if k == "" || !strings.Contains(k, "@") || seen[k] {
				continue
			}
			seen[k] = true
			attendees = append(attendees, map[string]string{"email": k})
		}
	} else {
		for _, mb := range conv.Members {
			k := strings.ToLower(strings.TrimSpace(mb.Email))
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			row := map[string]string{"email": k}
			if mb.Name != "" {
				row["name"] = mb.Name
			}
			attendees = append(attendees, row)
		}
	}

	meetURL := ""
	if in.Video {
		if base, _ := s.meetingBaseURL(ctx, me); base != "" {
			meetURL = core.NewMeetingURL(base, title)
		}
	}

	chatLink := strings.TrimRight(s.cfg.BaseURL, "/") + "/c/" + idOf(map[string]any{"id": conv.ID})
	evBody := map[string]any{
		"title":       title,
		"description": joinNonEmpty("\n\n", strings.TrimSpace(in.Notes), "Scheduled from Pocket Chat ("+convName+")", chatLink),
		"start":       start.Format("2006-01-02T15:04"),
		"end":         end.Format("2006-01-02T15:04"),
		"tz":          time.Local.String(),
		"attendees":   attendees,
	}
	if meetURL != "" {
		evBody["conference"] = meetURL
	} else if in.Video {
		evBody["create_meeting"] = true
	}

	res, err := postJSONTo(ctx, sib, "/api/v1/events", evBody)
	if err != nil {
		writeErr(w, http.StatusBadGateway, appCalendar.name+": "+err.Error())
		return
	}
	evID := idOf(res)
	if conf := str(res, "conference"); conf != "" {
		meetURL = conf
	}
	calURL := ""
	if sib.public != "" && evID != "" {
		calURL = strings.TrimRight(sib.public, "/") + "/event/" + evID
	}
	sub := when(start.Format("2006-01-02T15:04"), end.Format("2006-01-02T15:04"), false)
	if len(attendees) > 0 {
		sub += " · " + strconvItoa(len(attendees)) + " invited"
	}
	fields := map[string]any{
		"title": title, "start": start.Format("2006-01-02T15:04"), "end": end.Format("2006-01-02T15:04"),
		"all_day": false, "location": meetURL,
	}
	if meetURL != "" {
		fields["conference"] = meetURL
	}
	card := map[string]any{
		"kind":     "event",
		"app":      "calendar",
		"icon":     "📅",
		"title":    title,
		"subtitle": sub,
		"url":      firstNonEmpty(meetURL, calURL),
		"ref":      evID,
		"fields":   fields,
	}
	m, status, err := s.send(ctx, me, cid, sendInput{Card: card, ClientID: in.ClientID})
	if err != nil {
		if status == 0 {
			s.fail(w, err, "post meeting card")
		} else {
			writeErr(w, status, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"message":    m,
		"event_id":   evID,
		"event_url":  calURL,
		"conference": meetURL,
	})
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
