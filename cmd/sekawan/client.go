package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// api calls the local daemon and decodes the JSON response into out (if non-nil).
func api(method, path string, body, out any) error {
	token, err := loadOrCreateToken()
	if err != nil {
		return err
	}
	var rd io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequest(method, "http://"+listenAddr()+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-Sekawan-Token", token)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e apiError
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(data))
	}
	if out == nil {
		return nil
	}
	if raw, ok := out.(*json.RawMessage); ok {
		*raw = data
		return nil
	}
	return json.Unmarshal(data, out)
}

func daemonRunning() bool {
	var st statusResponse
	return api(http.MethodGet, "/status", nil, &st) == nil
}

// ensureDaemon starts the daemon in the background when it is not running.
func ensureDaemon() error {
	if daemonRunning() {
		return nil
	}
	return startDaemon()
}

func startDaemon() error {
	if _, err := ensureHome(); err != nil {
		return err
	}
	if _, err := loadOrCreateToken(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logFile, err := os.OpenFile(logPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd := exec.Command(exe, "serve")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = os.Environ()
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start daemon: %w", err)
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if daemonRunning() {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("daemon did not come up within 20s; see %s", logPath())
}

func printJSON(v any) error {
	if raw, ok := v.(*json.RawMessage); ok {
		_, err := os.Stdout.Write(bytes.TrimSpace(*raw))
		fmt.Println()
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func cmdStart(args []string) error {
	if daemonRunning() {
		fmt.Println(`{"ok": true, "already_running": true}`)
		return nil
	}
	if err := startDaemon(); err != nil {
		return err
	}
	return cmdStatus(nil)
}

func cmdStop(args []string) error {
	if !daemonRunning() {
		fmt.Println(`{"ok": true, "running": false}`)
		return nil
	}
	if err := api(http.MethodPost, "/shutdown", nil, nil); err != nil {
		return err
	}
	for i := 0; i < 30 && daemonRunning(); i++ {
		time.Sleep(200 * time.Millisecond)
	}
	fmt.Println(`{"ok": true, "running": false}`)
	return nil
}

func cmdDoctor(args []string) error {
	report := map[string]any{
		"version":          versionString(),
		"data_dir":         homeDir(),
		"listen_addr":      listenAddr(),
		"session_db_found": fileExists(sessionDBPath()),
		"daemon_running":   false,
	}
	var st statusResponse
	if err := api(http.MethodGet, "/status", nil, &st); err == nil {
		report["daemon_running"] = true
		report["status"] = st
	} else {
		report["daemon_error"] = err.Error()
	}
	return printJSON(report)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func cmdStatus(args []string) error {
	if err := ensureDaemon(); err != nil {
		return err
	}
	var raw json.RawMessage
	if err := api(http.MethodGet, "/status", nil, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	phone := fs.String("phone", "", "phone number in international format, e.g. 6281234567890 (pairing code)")
	useQR := fs.Bool("qr", false, "pair with a QR code instead of a pairing code")
	wait := fs.Duration("wait", 0, "wait up to this long for pairing to finish, e.g. 3m")
	_ = fs.Parse(args)
	if err := ensureDaemon(); err != nil {
		return err
	}
	if *phone != "" || *useQR {
		method := "qr"
		if *phone != "" {
			method = "phone"
		}
		var st PairingState
		if err := api(http.MethodPost, "/login", map[string]string{"method": method, "phone": *phone}, &st); err != nil {
			return err
		}
		if err := printJSON(st); err != nil {
			return err
		}
	} else if *wait == 0 {
		return errors.New("use --phone <number>, --qr, or --wait <duration>")
	}
	if *wait == 0 {
		return nil
	}
	deadline := time.Now().Add(*wait)
	for {
		var st statusResponse
		if err := api(http.MethodGet, "/status", nil, &st); err != nil {
			return err
		}
		if st.LoggedIn && st.Connected {
			return printJSON(map[string]any{"state": "connected", "jid": st.JID, "push_name": st.PushName})
		}
		switch st.Pairing.State {
		case "timeout", "error":
			_ = printJSON(st.Pairing)
			return fmt.Errorf("pairing %s: %s", st.Pairing.State, st.Pairing.Error)
		}
		if time.Now().After(deadline) {
			_ = printJSON(st.Pairing)
			return errors.New("still waiting for pairing; run `sekawan login --wait 3m` again")
		}
		time.Sleep(2 * time.Second)
	}
}

func cmdLogout(args []string) error {
	if err := ensureDaemon(); err != nil {
		return err
	}
	if err := api(http.MethodPost, "/logout", nil, nil); err != nil {
		return err
	}
	fmt.Println(`{"ok": true}`)
	return nil
}

func cmdSend(args []string) error {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	to := fs.String("to", "", "phone number (international format) or JID")
	text := fs.String("text", "", "message text, or the caption when --file is set")
	file := fs.String("file", "", "file to send as an attachment (image, video, audio, PDF, ...); --text becomes its caption")
	replyTo := fs.Int64("reply-to", 0, "quote this message id (from messages); --to defaults to its chat")
	_ = fs.Parse(args)
	if (*to == "" && *replyTo == 0) || (*text == "" && *file == "") {
		return errors.New("usage: sekawan send --to <phone|jid> --text \"...\" [--file <path>]  or  sekawan send --reply-to <id> --text \"...\" [--file <path>]")
	}
	if err := ensureDaemon(); err != nil {
		return err
	}
	body := map[string]any{"to": *to, "text": *text, "reply_to": *replyTo}
	if *file != "" {
		data, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		mimetype := mime.TypeByExtension(filepath.Ext(*file))
		if mimetype == "" {
			mimetype = "application/octet-stream"
		}
		body["file_name"] = filepath.Base(*file)
		body["mimetype"] = mimetype
		body["data_base64"] = base64.StdEncoding.EncodeToString(data)
	}
	var raw json.RawMessage
	if err := api(http.MethodPost, "/send", body, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}

func cmdChats(args []string) error {
	fs := flag.NewFlagSet("chats", flag.ExitOnError)
	limit := fs.Int("limit", 30, "max chats")
	since := fs.String("since", "", "only activity since: today, yesterday, week, month, 24h, 7d, 2026-12-01")
	until := fs.String("until", "", "only activity before this time (same formats as --since)")
	groups := fs.Bool("groups", false, "only group chats")
	_ = fs.Parse(args)
	if err := ensureDaemon(); err != nil {
		return err
	}
	q := url.Values{}
	q.Set("limit", strconv.Itoa(*limit))
	if *since != "" {
		q.Set("since", *since)
	}
	if *until != "" {
		q.Set("until", *until)
	}
	if *groups {
		q.Set("groups", "1")
	}
	var raw json.RawMessage
	if err := api(http.MethodGet, "/chats?"+q.Encode(), nil, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}

func cmdMessages(args []string) error {
	fs := flag.NewFlagSet("messages", flag.ExitOnError)
	chat := fs.String("chat", "", "chat JID, phone number, or part of a chat/group name")
	since := fs.String("since", "", "only messages since: today, yesterday, week, month, 24h, 7d, 2026-12-01")
	until := fs.String("until", "", "only messages before this time (same formats as --since)")
	limit := fs.Int("limit", 50, "max messages")
	search := fs.String("search", "", "only messages containing this text")
	after := fs.Int64("after", 0, "only messages with id greater than this")
	typ := fs.String("type", "", "only these types, comma-separated (text,image,video,voice,document,...)")
	incoming := fs.Bool("incoming", false, "only messages from others")
	_ = fs.Parse(args)
	if err := ensureDaemon(); err != nil {
		return err
	}
	q := url.Values{}
	q.Set("limit", strconv.Itoa(*limit))
	if *chat != "" {
		q.Set("chat", *chat)
	}
	if *search != "" {
		q.Set("search", *search)
	}
	if *after > 0 {
		q.Set("after", strconv.FormatInt(*after, 10))
	}
	if *since != "" {
		q.Set("since", *since)
	}
	if *until != "" {
		q.Set("until", *until)
	}
	if *typ != "" {
		q.Set("type", *typ)
	}
	if *incoming {
		q.Set("incoming", "1")
	}
	var raw json.RawMessage
	if err := api(http.MethodGet, "/messages?"+q.Encode(), nil, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}

func cmdListen(args []string) error {
	fs := flag.NewFlagSet("listen", flag.ExitOnError)
	dur := fs.Duration("for", 0, "stop after this long (0 = run until interrupted)")
	all := fs.Bool("all", false, "include messages sent by this account")
	after := fs.Int64("after", -1, "start after this message id (default: only new messages)")
	typ := fs.String("type", "", "only these types, comma-separated (e.g. image)")
	chat := fs.String("chat", "", "only this chat: JID, phone number, or part of a name")
	_ = fs.Parse(args)
	if err := ensureDaemon(); err != nil {
		return err
	}
	chatJID := ""
	if *chat != "" {
		var res struct {
			Chat string `json:"chat"`
		}
		if err := api(http.MethodGet, "/resolve?chat="+url.QueryEscape(*chat), nil, &res); err != nil {
			return err
		}
		chatJID = res.Chat
	}
	last := *after
	if last < 0 {
		var latest []Message
		if err := api(http.MethodGet, "/messages?limit=1", nil, &latest); err != nil {
			return err
		}
		last = 0
		if len(latest) > 0 {
			last = latest[0].ID
		}
	}
	var deadline time.Time
	if *dur > 0 {
		deadline = time.Now().Add(*dur)
	}
	enc := json.NewEncoder(os.Stdout)
	for {
		q := url.Values{}
		q.Set("after", strconv.FormatInt(last, 10))
		q.Set("limit", "200")
		if !*all {
			q.Set("incoming", "1")
		}
		if *typ != "" {
			q.Set("type", *typ)
		}
		if chatJID != "" {
			q.Set("chat", chatJID)
		}
		var msgs []Message
		if err := api(http.MethodGet, "/messages?"+q.Encode(), nil, &msgs); err != nil {
			return err
		}
		for _, m := range msgs {
			_ = enc.Encode(m)
			last = m.ID
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			fmt.Fprintf(os.Stderr, "listen finished; resume with --after %d\n", last)
			return nil
		}
		time.Sleep(2 * time.Second)
	}
}

func cmdSimpleGet(path string) error {
	if err := ensureDaemon(); err != nil {
		return err
	}
	var raw json.RawMessage
	if err := api(http.MethodGet, path, nil, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}

func cmdCheck(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: sekawan check <phone> [phone...]")
	}
	if err := ensureDaemon(); err != nil {
		return err
	}
	var raw json.RawMessage
	if err := api(http.MethodPost, "/check", map[string][]string{"phones": args}, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}

func cmdGroupMembers(args []string) error {
	fs := flag.NewFlagSet("group-members", flag.ExitOnError)
	group := fs.String("group", "", "group JID or part of its name (see `sekawan groups`)")
	_ = fs.Parse(args)
	if *group == "" {
		return errors.New("usage: sekawan group-members --group <jid|name>")
	}
	if err := ensureDaemon(); err != nil {
		return err
	}
	var raw json.RawMessage
	if err := api(http.MethodGet, "/groups/participants?group="+url.QueryEscape(*group), nil, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}

func cmdGroupParticipants(args []string) error {
	fs := flag.NewFlagSet("group-participants", flag.ExitOnError)
	group := fs.String("group", "", "group JID or part of its name (see `sekawan groups`)")
	action := fs.String("action", "", "add, remove, promote or demote")
	phones := fs.String("phone", "", "comma-separated phone numbers (international format) or JIDs")
	_ = fs.Parse(args)
	if *group == "" || *action == "" || *phones == "" {
		return errors.New("usage: sekawan group-participants --group <jid|name> --action add|remove|promote|demote --phone <num>[,<num>...]")
	}
	if err := ensureDaemon(); err != nil {
		return err
	}
	var raw json.RawMessage
	body := map[string]any{"group": *group, "action": *action, "phones": splitList(*phones)}
	if err := api(http.MethodPost, "/groups/participants", body, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}

func cmdGroupPhotoGet(args []string) error {
	fs := flag.NewFlagSet("group-photo-get", flag.ExitOnError)
	group := fs.String("group", "", "group JID or part of its name (see `sekawan groups`)")
	out := fs.String("out", "", "file to write the JPEG photo to")
	_ = fs.Parse(args)
	if *group == "" || *out == "" {
		return errors.New("usage: sekawan group-photo-get --group <jid|name> --out <file.jpg>")
	}
	if err := ensureDaemon(); err != nil {
		return err
	}
	token, err := loadOrCreateToken()
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodGet, "http://"+listenAddr()+"/groups/photo?group="+url.QueryEscape(*group), nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Sekawan-Token", token)
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e apiError
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(data))
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("saved %d bytes to %s\n", len(data), *out)
	return nil
}

func cmdGroupPhotoSet(args []string) error {
	fs := flag.NewFlagSet("group-photo-set", flag.ExitOnError)
	group := fs.String("group", "", "group JID or part of its name (see `sekawan groups`)")
	file := fs.String("file", "", "JPEG image file to upload as the new group photo")
	remove := fs.Bool("remove", false, "remove the current group photo instead of setting one")
	_ = fs.Parse(args)
	if *group == "" || (*file == "" && !*remove) {
		return errors.New("usage: sekawan group-photo-set --group <jid|name> --file <photo.jpg> | --remove")
	}
	if err := ensureDaemon(); err != nil {
		return err
	}
	body := map[string]any{"group": *group, "remove": *remove}
	if !*remove {
		data, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		body["image_base64"] = base64.StdEncoding.EncodeToString(data)
	}
	var raw json.RawMessage
	if err := api(http.MethodPost, "/groups/photo", body, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}

func cmdBlock(blocked bool, args []string) error {
	name := "block"
	if !blocked {
		name = "unblock"
	}
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	phone := fs.String("phone", "", "phone number (international format) or JID")
	_ = fs.Parse(args)
	if *phone == "" {
		return fmt.Errorf("usage: sekawan %s --phone <num>", name)
	}
	if err := ensureDaemon(); err != nil {
		return err
	}
	var raw json.RawMessage
	if err := api(http.MethodPost, "/block", map[string]any{"phone": *phone, "blocked": blocked}, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}

func cmdMedia(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: sekawan media <message id>   (downloads the media and prints media_path)")
	}
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("invalid message id %q", args[0])
	}
	if err := ensureDaemon(); err != nil {
		return err
	}
	var raw json.RawMessage
	if err := api(http.MethodGet, "/media?id="+strconv.FormatInt(id, 10), nil, &raw); err != nil {
		return err
	}
	return printJSON(&raw)
}
