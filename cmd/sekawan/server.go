package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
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
			To   string `json:"to"`
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		m, err := b.sendText(ctx, req.To, req.Text)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, m)
	})

	mux.HandleFunc("GET /chats", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		chats, err := b.msgs.Chats(limit)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, chats)
	})

	mux.HandleFunc("GET /messages", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mq := messageQuery{Chat: q.Get("chat"), Search: q.Get("search"), Incoming: q.Get("incoming") == "1"}
		mq.Limit, _ = strconv.Atoi(q.Get("limit"))
		mq.After, _ = strconv.ParseInt(q.Get("after"), 10, 64)
		if mq.Chat != "" {
			if jid, err := parseRecipient(mq.Chat); err == nil {
				mq.Chat = jid.String()
			}
		}
		msgs, err := b.msgs.Query(mq)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, msgs)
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
