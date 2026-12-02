package main

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.mau.fi/whatsmeow/types"
)

func cmdServe(args []string) error {
	if _, err := ensureHome(); err != nil {
		return err
	}
	token, err := loadOrCreateToken()
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", listenAddr())
	if err != nil {
		return fmt.Errorf("listen on %s (is the daemon already running?): %w", listenAddr(), err)
	}
	log.SetFlags(log.LstdFlags)
	log.Printf("%s", versionString())

	ctx := context.Background()
	b, err := newBridge(ctx)
	if err != nil {
		ln.Close()
		return err
	}
	if err := b.connectIfPaired(); err != nil {
		log.Printf("connect: %v", err)
	}

	stop := make(chan struct{}, 1)
	srv := &http.Server{Handler: b.routes(token, stop), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("http: %v", err)
		}
	}()
	log.Printf("API listening on http://%s (data dir %s)", listenAddr(), homeDir())

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
	case <-stop:
	}
	log.Printf("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	b.cli().Disconnect()
	return nil
}

type apiError struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, apiError{Error: err.Error()})
}

func (b *bridge) routes(token string, stop chan<- struct{}) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, b.status())
	})

	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Phone  string `json:"phone"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if req.Method == "" {
			req.Method = "qr"
			if req.Phone != "" {
				req.Method = "phone"
			}
		}
		if req.Method != "qr" && req.Method != "phone" {
			writeErr(w, http.StatusBadRequest, errors.New(`method must be "qr" or "phone"`))
			return
		}
		st, err := b.startLogin(req.Method, req.Phone)
		if err != nil {
			writeErr(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	})

	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		if err := b.logout(r.Context()); err != nil {
			writeErr(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			To         string `json:"to"`
			Text       string `json:"text"`
			ReplyTo    int64  `json:"reply_to"`
			FileName   string `json:"file_name"`
			Mimetype   string `json:"mimetype"`
			DataBase64 string `json:"data_base64"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		if req.DataBase64 != "" {
			data, err := base64.StdEncoding.DecodeString(req.DataBase64)
			if err != nil {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("data_base64: %w", err))
				return
			}
			m, err := b.sendMedia(ctx, req.To, data, req.FileName, req.Mimetype, req.Text, req.ReplyTo)
			if err != nil {
				writeErr(w, http.StatusBadGateway, err)
				return
			}
			writeJSON(w, http.StatusOK, m)
			return
		}
		m, err := b.sendText(ctx, req.To, req.Text, req.ReplyTo)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, m)
	})

	mux.HandleFunc("GET /chats", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		cq := chatQuery{GroupsOnly: q.Get("groups") == "1"}
		cq.Limit, _ = strconv.Atoi(q.Get("limit"))
		var err error
		if cq.Since, cq.Until, err = windowFromQuery(q.Get("since"), q.Get("until")); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		chats, err := b.msgs.Chats(cq)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		for i := range chats {
			if chats[i].Name == "" && chats[i].IsGroup {
				chats[i].Name = b.groupName(chats[i].Chat)
			}
		}
		writeJSON(w, http.StatusOK, chats)
	})

	mux.HandleFunc("GET /messages", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mq := messageQuery{Search: q.Get("search"), Incoming: q.Get("incoming") == "1", Types: splitList(q.Get("type"))}
		mq.Limit, _ = strconv.Atoi(q.Get("limit"))
		mq.After, _ = strconv.ParseInt(q.Get("after"), 10, 64)
		var err error
		if mq.Since, mq.Until, err = windowFromQuery(q.Get("since"), q.Get("until")); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if c := q.Get("chat"); c != "" {
			if mq.Chat, err = b.resolveChat(c); err != nil {
				writeErr(w, http.StatusNotFound, err)
				return
			}
		}
		msgs, err := b.msgs.Query(mq)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, msgs)
	})

	mux.HandleFunc("GET /media", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || id <= 0 {
			writeErr(w, http.StatusBadRequest, errors.New("id must be a message id from /messages"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		m, err := b.fetchMedia(ctx, id)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, m)
	})

	mux.HandleFunc("GET /resolve", func(w http.ResponseWriter, r *http.Request) {
		jid, err := b.resolveChat(r.URL.Query().Get("chat"))
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"chat": jid, "name": b.groupName(jid)})
	})

	mux.HandleFunc("GET /contacts", func(w http.ResponseWriter, r *http.Request) {
		cli := b.cli()
		if cli.Store.ID == nil {
			writeErr(w, http.StatusConflict, errors.New("not logged in"))
			return
		}
		contacts, err := cli.Store.Contacts.GetAllContacts(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		type contact struct {
			JID          string `json:"jid"`
			FullName     string `json:"full_name,omitempty"`
			FirstName    string `json:"first_name,omitempty"`
			PushName     string `json:"push_name,omitempty"`
			BusinessName string `json:"business_name,omitempty"`
		}
		out := make([]contact, 0, len(contacts))
		for jid, c := range contacts {
			out = append(out, contact{JID: jid.String(), FullName: c.FullName, FirstName: c.FirstName, PushName: c.PushName, BusinessName: c.BusinessName})
		}
		writeJSON(w, http.StatusOK, out)
	})

	mux.HandleFunc("GET /groups", func(w http.ResponseWriter, r *http.Request) {
		cli := b.cli()
		if !cli.IsConnected() || cli.Store.ID == nil {
			writeErr(w, http.StatusConflict, errors.New("not connected"))
			return
		}
		groups, err := cli.GetJoinedGroups(r.Context())
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		type group struct {
			JID          string `json:"jid"`
			Name         string `json:"name"`
			Participants int    `json:"participants"`
		}
		out := make([]group, 0, len(groups))
		for _, g := range groups {
			out = append(out, group{JID: g.JID.String(), Name: g.Name, Participants: len(g.Participants)})
		}
		writeJSON(w, http.StatusOK, out)
	})

	mux.HandleFunc("GET /groups/participants", func(w http.ResponseWriter, r *http.Request) {
		groupJID, err := b.resolveChat(r.URL.Query().Get("group"))
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		cli := b.cli()
		if !cli.IsConnected() || cli.Store.ID == nil {
			writeErr(w, http.StatusConflict, errors.New("not connected"))
			return
		}
		jid, err := types.ParseJID(groupJID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		info, err := cli.GetGroupInfo(r.Context(), jid)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		type participant struct {
			JID          string `json:"jid"`
			PhoneNumber  string `json:"phone_number,omitempty"`
			IsAdmin      bool   `json:"is_admin"`
			IsSuperAdmin bool   `json:"is_super_admin"`
		}
		out := make([]participant, 0, len(info.Participants))
		for _, p := range info.Participants {
			phone := ""
			if !p.PhoneNumber.IsEmpty() {
				phone = p.PhoneNumber.String()
			}
			out = append(out, participant{JID: p.JID.String(), PhoneNumber: phone, IsAdmin: p.IsAdmin, IsSuperAdmin: p.IsSuperAdmin})
		}
		writeJSON(w, http.StatusOK, out)
	})

	mux.HandleFunc("POST /groups/participants", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Group  string   `json:"group"`
			Action string   `json:"action"`
			Phones []string `json:"phones"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		groupJID, err := b.resolveChat(req.Group)
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		res, err := b.updateGroupParticipants(ctx, groupJID, req.Action, req.Phones)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("GET /groups/photo", func(w http.ResponseWriter, r *http.Request) {
		groupJID, err := b.resolveChat(r.URL.Query().Get("group"))
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		data, err := b.getGroupPhoto(ctx, groupJID)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		if data == nil {
			writeErr(w, http.StatusNotFound, errors.New("group has no photo set"))
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})

	mux.HandleFunc("POST /groups/photo", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Group       string `json:"group"`
			ImageBase64 string `json:"image_base64"`
			Remove      bool   `json:"remove"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		groupJID, err := b.resolveChat(req.Group)
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		var avatar []byte
		if !req.Remove {
			if req.ImageBase64 == "" {
				writeErr(w, http.StatusBadRequest, errors.New("image_base64 is required unless remove is true"))
				return
			}
			avatar, err = base64.StdEncoding.DecodeString(req.ImageBase64)
			if err != nil {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid image_base64: %w", err))
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		pictureID, err := b.setGroupPhoto(ctx, groupJID, avatar)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"picture_id": pictureID})
	})

	mux.HandleFunc("POST /block", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Phone   string `json:"phone"`
			Blocked bool   `json:"blocked"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		res, err := b.setBlocked(ctx, req.Phone, req.Blocked)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("POST /check", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Phones []string `json:"phones"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		cli := b.cli()
		if !cli.IsConnected() || cli.Store.ID == nil {
			writeErr(w, http.StatusConflict, errors.New("not connected"))
			return
		}
		phones := make([]string, 0, len(req.Phones))
		for _, p := range req.Phones {
			phones = append(phones, "+"+digitsOnly(p))
		}
		res, err := cli.IsOnWhatsApp(r.Context(), phones)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("POST /shutdown", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		select {
		case stop <- struct{}{}:
		default:
		}
	})

	return requireToken(token, mux)
}

func requireToken(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("X-Sekawan-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			writeErr(w, http.StatusUnauthorized, errors.New("missing or wrong X-Sekawan-Token (see token file in the data dir)"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusResponse struct {
	Version       string       `json:"version"`
	PID           int          `json:"pid"`
	DataDir       string       `json:"data_dir"`
	UptimeSeconds int64        `json:"uptime_seconds"`
	LoggedIn      bool         `json:"logged_in"`
	Connected     bool         `json:"connected"`
	JID           string       `json:"jid,omitempty"`
	PushName      string       `json:"push_name,omitempty"`
	Messages      int64        `json:"messages_stored"`
	Webhook       bool         `json:"webhook_enabled"`
	Pairing       PairingState `json:"pairing"`
}

func (b *bridge) status() statusResponse {
	cli := b.cli()
	st := statusResponse{
		Version:       versionString(),
		PID:           os.Getpid(),
		DataDir:       homeDir(),
		UptimeSeconds: int64(time.Since(b.startedAt).Seconds()),
		LoggedIn:      cli.Store.ID != nil,
		Connected:     cli.IsConnected() && cli.IsLoggedIn(),
		Webhook:       b.webhook != "",
		Pairing:       b.pairingState(),
	}
	if cli.Store.ID != nil {
		st.JID = cli.Store.ID.ToNonAD().String()
		st.PushName = cli.Store.PushName
	}
	st.Messages, _ = b.msgs.Count()
	return st
}

func windowFromQuery(sinceSpec, untilSpec string) (time.Time, time.Time, error) {
	now := time.Now()
	since, until, err := parsePeriod(sinceSpec, now)
	if err != nil {
		return since, until, err
	}
	if untilSpec != "" {
		if until, err = parseUntil(untilSpec, now); err != nil {
			return since, until, err
		}
	}
	return since, until, nil
}

// resolveChat accepts a JID, a phone number, or part of a chat or group name.
func (b *bridge) resolveChat(q string) (string, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return "", errors.New("chat is empty")
	}
	if strings.Contains(q, "@") || strings.Trim(q, "+0123456789 -") == "" {
		jid, err := parseRecipient(q)
		if err != nil {
			return "", err
		}
		return jid.String(), nil
	}
	matches, err := b.msgs.ChatsNamed(q)
	if err != nil {
		return "", err
	}
	lq := strings.ToLower(q)
	b.mu.Lock()
	for jid, name := range b.groupNames {
		if strings.Contains(strings.ToLower(name), lq) {
			matches[jid] = name
		}
	}
	b.mu.Unlock()
	for jid, name := range matches {
		if strings.EqualFold(name, q) {
			return jid, nil
		}
	}
	if len(matches) == 1 {
		for jid := range matches {
			return jid, nil
		}
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no chat or group named like %q; see `sekawan chats` or `sekawan groups`", q)
	}
	names := make([]string, 0, len(matches))
	for jid, name := range matches {
		names = append(names, fmt.Sprintf("%s (%s)", name, jid))
	}
	sort.Strings(names)
	return "", fmt.Errorf("%q matches several chats, be more specific: %s", q, strings.Join(names, "; "))
}

// splitList parses a comma-separated query value into trimmed, non-empty items.
func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(strings.ToLower(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}
