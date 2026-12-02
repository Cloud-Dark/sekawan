package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
	"rsc.io/qr"
)

// stdLogger adapts the standard logger to whatsmeow's logger interface.
type stdLogger struct {
	module string
	min    int
}

var logLevels = map[string]int{"DEBUG": 0, "INFO": 1, "WARN": 2, "ERROR": 3}

func (l stdLogger) logf(level, msg string, args ...any) {
	if logLevels[level] < l.min {
		return
	}
	log.Printf("[%s %s] %s", l.module, level, fmt.Sprintf(msg, args...))
}
func (l stdLogger) Debugf(msg string, args ...any) { l.logf("DEBUG", msg, args...) }
func (l stdLogger) Infof(msg string, args ...any)  { l.logf("INFO", msg, args...) }
func (l stdLogger) Warnf(msg string, args ...any)  { l.logf("WARN", msg, args...) }
func (l stdLogger) Errorf(msg string, args ...any) { l.logf("ERROR", msg, args...) }
func (l stdLogger) Sub(module string) waLog.Logger {
	return stdLogger{module: l.module + "/" + module, min: l.min}
}

func newLogger(module string) waLog.Logger {
	lvl, ok := logLevels[strings.ToUpper(os.Getenv("SEKAWAN_LOG_LEVEL"))]
	if !ok {
		lvl = logLevels["INFO"]
	}
	return stdLogger{module: module, min: lvl}
}

// PairingState describes an in-progress or finished login attempt.
type PairingState struct {
	State     string    `json:"state"` // idle, starting, waiting, success, timeout, error
	Method    string    `json:"method,omitempty"`
	Code      string    `json:"code,omitempty"`    // pairing code (method=phone)
	QRPNG     string    `json:"qr_png,omitempty"`  // path to the current QR image (method=qr)
	QRText    string    `json:"qr_text,omitempty"` // raw QR payload (method=qr)
	Error     string    `json:"error,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type bridge struct {
	container *sqlstore.Container
	msgs      *msgStore
	webhook   string
	media     mediaPolicy

	mu         sync.Mutex
	client     *whatsmeow.Client
	pairing    PairingState
	pairCancel context.CancelFunc
	groupNames map[string]string
	startedAt  time.Time
}

func newBridge(ctx context.Context) (*bridge, error) {
	store.SetOSInfo("Sekawan", [3]uint32{0, 1, 0})
	container, err := sqlstore.New(ctx, "sqlite", "file:"+sessionDBPath()+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", newLogger("DB"))
	if err != nil {
		return nil, fmt.Errorf("open session store: %w", err)
	}
	msgs, err := openMsgStore(messagesDBPath())
	if err != nil {
		return nil, fmt.Errorf("open message log: %w", err)
	}
	b := &bridge{
		container:  container,
		msgs:       msgs,
		webhook:    os.Getenv("SEKAWAN_WEBHOOK"),
		media:      loadMediaPolicy(),
		pairing:    PairingState{State: "idle", UpdatedAt: time.Now()},
		groupNames: map[string]string{},
		startedAt:  time.Now(),
	}
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		return nil, fmt.Errorf("load device: %w", err)
	}
	b.setClient(device)
	return b, nil
}

func (b *bridge) setClient(device *store.Device) {
	cli := whatsmeow.NewClient(device, newLogger("WA"))
	cli.AddEventHandler(b.handleEvent)
	b.mu.Lock()
	b.client = cli
	b.mu.Unlock()
}

func (b *bridge) cli() *whatsmeow.Client {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.client
}

func (b *bridge) loggedIn() bool { return b.cli().Store.ID != nil }

// connectIfPaired connects an already-paired session. Unpaired sessions wait for /login.
func (b *bridge) connectIfPaired() error {
	cli := b.cli()
	if cli.Store.ID == nil {
		log.Printf("no paired session yet; waiting for login")
		return nil
	}
	return cli.Connect()
}

func (b *bridge) setPairing(f func(p *PairingState)) {
	b.mu.Lock()
	f(&b.pairing)
	b.pairing.UpdatedAt = time.Now()
	b.mu.Unlock()
}

func (b *bridge) pairingState() PairingState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pairing
}

// startLogin begins pairing with a QR code (method "qr") or a pairing code
// (method "phone"). It returns once the first code is available.
func (b *bridge) startLogin(method, phone string) (PairingState, error) {
	if b.loggedIn() {
		return b.pairingState(), errors.New("already logged in; run logout first to pair another number")
	}
	if method == "phone" {
		phone = digitsOnly(phone)
		if len(phone) < 8 {
			return PairingState{}, errors.New("phone must be in international format, e.g. 6281234567890")
		}
	}

	b.mu.Lock()
	if b.pairCancel != nil {
		b.pairCancel()
		b.pairCancel = nil
	}
	b.mu.Unlock()
	cli := b.cli()
	cli.Disconnect()
	_ = os.Remove(qrPNGPath())

	ctx, cancel := context.WithCancel(context.Background())
	b.mu.Lock()
	b.pairCancel = cancel
	b.pairing = PairingState{State: "starting", Method: method, UpdatedAt: time.Now()}
	b.mu.Unlock()

	qrChan, err := cli.GetQRChannel(ctx)
	if err != nil {
		cancel()
		return PairingState{}, fmt.Errorf("get QR channel: %w", err)
	}
	if err := cli.Connect(); err != nil {
		cancel()
		return PairingState{}, fmt.Errorf("connect: %w", err)
	}

	go b.runPairing(ctx, cli, qrChan, method, phone)

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		st := b.pairingState()
		if st.State != "starting" {
			if st.State == "error" {
				return st, errors.New(st.Error)
			}
			return st, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return b.pairingState(), errors.New("timed out waiting for WhatsApp to issue a pairing code")
}

func (b *bridge) runPairing(ctx context.Context, cli *whatsmeow.Client, qrChan <-chan whatsmeow.QRChannelItem, method, phone string) {
	phoneRequested := false
	for item := range qrChan {
		switch item.Event {
		case whatsmeow.QRChannelEventCode:
			if method == "phone" {
				if phoneRequested {
					continue
				}
				phoneRequested = true
				code, err := cli.PairPhone(ctx, phone, true, whatsmeow.PairClientChrome, "Chrome (Windows)")
				if err != nil {
					b.setPairing(func(p *PairingState) { p.State, p.Error = "error", "pair phone: "+err.Error() })
					log.Printf("pairing code request failed: %v", err)
					continue
				}
				b.setPairing(func(p *PairingState) {
					p.State, p.Code, p.ExpiresAt = "waiting", code, time.Now().Add(3*time.Minute)
				})
				log.Printf("pairing code issued for +%s", phone)
				continue
			}
			png, err := qr.Encode(item.Code, qr.M)
			if err == nil {
				png.Scale = 8
				err = os.WriteFile(qrPNGPath(), png.PNG(), 0o600)
			}
			b.setPairing(func(p *PairingState) {
				p.State, p.QRText, p.ExpiresAt = "waiting", item.Code, time.Now().Add(item.Timeout)
				if err == nil {
					p.QRPNG = qrPNGPath()
				} else {
					p.Error = "write qr.png: " + err.Error()
				}
			})
		case whatsmeow.QRChannelSuccess.Event:
			b.setPairing(func(p *PairingState) { p.State, p.Code, p.QRText, p.QRPNG, p.Error = "success", "", "", "", "" })
			_ = os.Remove(qrPNGPath())
			log.Printf("pairing succeeded")
		case whatsmeow.QRChannelTimeout.Event:
			b.setPairing(func(p *PairingState) { p.State, p.Error = "timeout", "pairing window expired; run login again" })
		case whatsmeow.QRChannelEventError:
			msg := "pairing failed"
			if item.Error != nil {
				msg = item.Error.Error()
			}
			b.setPairing(func(p *PairingState) { p.State, p.Error = "error", msg })
		default:
			b.setPairing(func(p *PairingState) {
				if p.State != "success" {
					p.State, p.Error = "error", "pairing ended: "+item.Event
				}
			})
		}
	}
}

func (b *bridge) logout(ctx context.Context) error {
	cli := b.cli()
	if cli.Store.ID == nil {
		return errors.New("not logged in")
	}
	if err := cli.Logout(ctx); err != nil {
		return err
	}
	b.resetDevice()
	return nil
}

// resetDevice replaces the client with a fresh, unpaired device so login can run again.
func (b *bridge) resetDevice() {
	b.cli().Disconnect()
	b.setClient(b.container.NewDevice())
	b.setPairing(func(p *PairingState) { *p = PairingState{State: "idle"} })
}

func (b *bridge) handleEvent(evt any) {
	switch v := evt.(type) {
	case *events.Connected:
		log.Printf("connected to WhatsApp")
		go b.refreshGroupNames()
	case *events.LoggedOut:
		log.Printf("logged out by WhatsApp (reason %v); session cleared", v.Reason)
		go b.resetDevice()
	case *events.StreamReplaced:
		log.Printf("stream replaced: another process connected with this session")
	case *events.Message:
		b.recordMessage(v, "live")
	case *events.HistorySync:
		b.recordHistory(v)
	}
}

func (b *bridge) refreshGroupNames() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	groups, err := b.cli().GetJoinedGroups(ctx)
	if err != nil {
		log.Printf("fetch groups: %v", err)
		return
	}
	b.mu.Lock()
	for _, g := range groups {
		b.groupNames[g.JID.String()] = g.Name
	}
	b.mu.Unlock()
}

func (b *bridge) groupName(jid string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.groupNames[jid]
}

func (b *bridge) recordMessage(evt *events.Message, source string) {
	typ, text := describeMessage(evt.Message)
	if typ == "" {
		return
	}
	m := &Message{
		MessageID: evt.Info.ID,
		Chat:      evt.Info.Chat.String(),
		Sender:    evt.Info.Sender.ToNonAD().String(),
		PushName:  evt.Info.PushName,
		FromMe:    evt.Info.IsFromMe,
		IsGroup:   evt.Info.IsGroup,
		Type:      typ,
		Text:      text,
		Timestamp: evt.Info.Timestamp,
		Source:    source,
	}
	if raw, err := proto.Marshal(evt.Message); err == nil {
		m.raw = raw
	}
	part := mediaOf(evt.Message)
	if part != nil {
		m.Mimetype = part.mimetype
	}
	if !evt.Info.SenderAlt.IsEmpty() {
		m.SenderAlt = evt.Info.SenderAlt.ToNonAD().String()
	}
	if m.IsGroup {
		m.ChatName = b.groupName(m.Chat)
	} else if !m.FromMe {
		m.ChatName = evt.Info.PushName
	}
	inserted, err := b.msgs.Insert(m)
	if err != nil {
		log.Printf("store message: %v", err)
		return
	}
	if !inserted || source != "live" || m.FromMe {
		return
	}
	autoDownload := part != nil && b.media.wants(m.Type, part.length)
	if !autoDownload && b.webhook == "" {
		return
	}
	go func() {
		if autoDownload {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			if got, err := b.fetchMedia(ctx, m.ID); err != nil {
				log.Printf("auto-download media for message %d: %v", m.ID, err)
			} else {
				m.MediaPath = got.MediaPath
			}
			cancel()
		}
		if b.webhook != "" {
			b.postWebhook(m)
		}
	}()
}

func (b *bridge) recordHistory(evt *events.HistorySync) {
	cli := b.cli()
	n := 0
	for _, conv := range evt.Data.GetConversations() {
		chat, err := types.ParseJID(conv.GetID())
		if err != nil {
			continue
		}
		for _, hm := range conv.GetMessages() {
			parsed, err := cli.ParseWebMessage(chat, hm.GetMessage())
			if err != nil {
				continue
			}
			b.recordMessage(parsed, "history")
			n++
		}
	}
	if n > 0 {
		log.Printf("history sync: processed %d messages", n)
	}
}

func (b *bridge) postWebhook(m *Message) {
	body, _ := json.Marshal(map[string]any{"event": "message", "message": m})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.webhook, bytes.NewReader(body))
	if err != nil {
		log.Printf("webhook: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("webhook: %v", err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		log.Printf("webhook: HTTP %d", resp.StatusCode)
	}
}

// resolveTarget resolves the recipient and, when replyTo is a local message
// id, the quoted message whose context should be attached. "to" may be
// empty when replyTo is set; the quoted message's chat is used instead.
func (b *bridge) resolveTarget(to string, replyTo int64) (types.JID, *Message, error) {
	var quoted *Message
	if replyTo > 0 {
		var err error
		if quoted, err = b.msgs.Get(replyTo); err != nil {
			return types.JID{}, nil, fmt.Errorf("reply-to message %d: %w", replyTo, err)
		}
		if strings.TrimSpace(to) == "" {
			to = quoted.Chat
		}
	}
	jid, err := parseRecipient(to)
	if err != nil {
		return types.JID{}, nil, err
	}
	if quoted != nil && quoted.Chat != jid.String() {
		return types.JID{}, nil, fmt.Errorf("reply-to message %d belongs to chat %s, not %s", replyTo, quoted.Chat, jid)
	}
	return jid, quoted, nil
}

// sendText sends a text message and records it in the local log. When
// replyTo is a local message id, the text quotes that message and "to" may be
// empty (the quoted message's chat is used).
func (b *bridge) sendText(ctx context.Context, to, text string, replyTo int64) (*Message, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("text is empty")
	}
	jid, quoted, err := b.resolveTarget(to, replyTo)
	if err != nil {
		return nil, err
	}
	cli := b.cli()
	if cli.Store.ID == nil {
		return nil, errors.New("not logged in")
	}
	if !cli.IsConnected() {
		return nil, errors.New("not connected to WhatsApp yet; check status")
	}
	out := &waE2E.Message{Conversation: proto.String(text)}
	if quoted != nil {
		out = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text:        proto.String(text),
			ContextInfo: quoteContext(quoted, cli.Store.ID.ToNonAD().String()),
		}}
	}
	resp, err := cli.SendMessage(ctx, jid, out)
	if err != nil {
		return nil, err
	}
	m := &Message{
		MessageID: resp.ID,
		Chat:      jid.String(),
		Sender:    cli.Store.ID.ToNonAD().String(),
		FromMe:    true,
		IsGroup:   jid.Server == types.GroupServer,
		Type:      "text",
		Text:      text,
		Timestamp: resp.Timestamp,
		Source:    "sent",
	}
	if m.IsGroup {
		m.ChatName = b.groupName(m.Chat)
	}
	if _, err := b.msgs.Insert(m); err != nil {
		log.Printf("store sent message: %v", err)
	}
	return m, nil
}

// mediaKindFor classifies a mimetype into the message type it should be
// sent as and the whatsmeow MediaType used to encrypt and upload it.
// Anything that isn't image/video/audio is sent as a generic document, which
// WhatsApp can render for any file type (PDF included).
func mediaKindFor(mimetype string) (string, whatsmeow.MediaType) {
	base := strings.ToLower(strings.TrimSpace(strings.SplitN(mimetype, ";", 2)[0]))
	switch {
	case strings.HasPrefix(base, "image/"):
		return "image", whatsmeow.MediaImage
	case strings.HasPrefix(base, "video/"):
		return "video", whatsmeow.MediaVideo
	case strings.HasPrefix(base, "audio/"):
		return "audio", whatsmeow.MediaAudio
	default:
		return "document", whatsmeow.MediaDocument
	}
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return proto.String(s)
}

// sendMedia uploads data to WhatsApp's media servers and sends it as an
// image, video, audio or generic document message (chosen from mimetype),
// with an optional caption, and records it in the local log. When replyTo is
// a local message id, the message quotes it and "to" may be empty (the
// quoted message's chat is used).
func (b *bridge) sendMedia(ctx context.Context, to string, data []byte, fileName, mimetype, caption string, replyTo int64) (*Message, error) {
	if len(data) == 0 {
		return nil, errors.New("file is empty")
	}
	jid, quoted, err := b.resolveTarget(to, replyTo)
	if err != nil {
		return nil, err
	}
	cli := b.cli()
	if cli.Store.ID == nil {
		return nil, errors.New("not logged in")
	}
	if !cli.IsConnected() {
		return nil, errors.New("not connected to WhatsApp yet; check status")
	}
	if mimetype == "" {
		mimetype = "application/octet-stream"
	}
	kind, appInfo := mediaKindFor(mimetype)
	resp, err := cli.Upload(ctx, data, appInfo)
	if err != nil {
		return nil, fmt.Errorf("upload media: %w", err)
	}
	var ctxInfo *waE2E.ContextInfo
	if quoted != nil {
		ctxInfo = quoteContext(quoted, cli.Store.ID.ToNonAD().String())
	}
	out := &waE2E.Message{}
	switch kind {
	case "image":
		out.ImageMessage = &waE2E.ImageMessage{
			Caption: optionalString(caption), Mimetype: proto.String(mimetype),
			URL: &resp.URL, DirectPath: &resp.DirectPath, MediaKey: resp.MediaKey,
			FileEncSHA256: resp.FileEncSHA256, FileSHA256: resp.FileSHA256, FileLength: &resp.FileLength,
			ContextInfo: ctxInfo,
		}
	case "video":
		out.VideoMessage = &waE2E.VideoMessage{
			Caption: optionalString(caption), Mimetype: proto.String(mimetype),
			URL: &resp.URL, DirectPath: &resp.DirectPath, MediaKey: resp.MediaKey,
			FileEncSHA256: resp.FileEncSHA256, FileSHA256: resp.FileSHA256, FileLength: &resp.FileLength,
			ContextInfo: ctxInfo,
		}
	case "audio":
		out.AudioMessage = &waE2E.AudioMessage{
			Mimetype: proto.String(mimetype),
			URL:      &resp.URL, DirectPath: &resp.DirectPath, MediaKey: resp.MediaKey,
			FileEncSHA256: resp.FileEncSHA256, FileSHA256: resp.FileSHA256, FileLength: &resp.FileLength,
			ContextInfo: ctxInfo,
		}
	default:
		out.DocumentMessage = &waE2E.DocumentMessage{
			Caption: optionalString(caption), Mimetype: proto.String(mimetype), FileName: proto.String(fileName),
			URL: &resp.URL, DirectPath: &resp.DirectPath, MediaKey: resp.MediaKey,
			FileEncSHA256: resp.FileEncSHA256, FileSHA256: resp.FileSHA256, FileLength: &resp.FileLength,
			ContextInfo: ctxInfo,
		}
	}
	sendResp, err := cli.SendMessage(ctx, jid, out)
	if err != nil {
		return nil, err
	}
	text := caption
	if text == "" {
		text = fileName
	}
	m := &Message{
		MessageID: sendResp.ID,
		Chat:      jid.String(),
		Sender:    cli.Store.ID.ToNonAD().String(),
		FromMe:    true,
		IsGroup:   jid.Server == types.GroupServer,
		Type:      kind,
		Text:      text,
		Mimetype:  mimetype,
		Timestamp: sendResp.Timestamp,
		Source:    "sent",
	}
	if m.IsGroup {
		m.ChatName = b.groupName(m.Chat)
	}
	if _, err := b.msgs.Insert(m); err != nil {
		log.Printf("store sent message: %v", err)
	}
	return m, nil
}

// updateGroupParticipants adds, removes, promotes or demotes members of a
// group. action is one of "add", "remove", "promote", "demote". group must
// already be a resolved JID (see bridge.resolveChat).
func (b *bridge) updateGroupParticipants(ctx context.Context, group, action string, phones []string) ([]types.GroupParticipant, error) {
	cli := b.cli()
	if cli.Store.ID == nil {
		return nil, errors.New("not logged in")
	}
	if !cli.IsConnected() {
		return nil, errors.New("not connected to WhatsApp yet; check status")
	}
	groupJID, err := types.ParseJID(group)
	if err != nil {
		return nil, fmt.Errorf("invalid group jid %q: %w", group, err)
	}
	var change whatsmeow.ParticipantChange
	switch action {
	case "add":
		change = whatsmeow.ParticipantChangeAdd
	case "remove":
		change = whatsmeow.ParticipantChangeRemove
	case "promote":
		change = whatsmeow.ParticipantChangePromote
	case "demote":
		change = whatsmeow.ParticipantChangeDemote
	default:
		return nil, fmt.Errorf("action must be add, remove, promote or demote, got %q", action)
	}
	if len(phones) == 0 {
		return nil, errors.New("no phone numbers given")
	}
	jids := make([]types.JID, 0, len(phones))
	for _, p := range phones {
		jid, err := parseRecipient(p)
		if err != nil {
			return nil, fmt.Errorf("participant %q: %w", p, err)
		}
		jids = append(jids, jid)
	}
	return cli.UpdateGroupParticipants(ctx, groupJID, jids, change)
}

// getGroupPhoto downloads the current group picture. group must already be
// a resolved JID (see bridge.resolveChat). Returns nil bytes if the group
// has no photo set.
func (b *bridge) getGroupPhoto(ctx context.Context, group string) ([]byte, error) {
	cli := b.cli()
	if cli.Store.ID == nil {
		return nil, errors.New("not logged in")
	}
	groupJID, err := types.ParseJID(group)
	if err != nil {
		return nil, fmt.Errorf("invalid group jid %q: %w", group, err)
	}
	info, err := cli.GetProfilePictureInfo(ctx, groupJID, nil)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download group photo: HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// setGroupPhoto updates the group picture. group must already be a
// resolved JID (see bridge.resolveChat). avatar must be a JPEG image; pass
// nil to remove the current photo.
func (b *bridge) setGroupPhoto(ctx context.Context, group string, avatar []byte) (string, error) {
	cli := b.cli()
	if cli.Store.ID == nil {
		return "", errors.New("not logged in")
	}
	if !cli.IsConnected() {
		return "", errors.New("not connected to WhatsApp yet; check status")
	}
	groupJID, err := types.ParseJID(group)
	if err != nil {
		return "", fmt.Errorf("invalid group jid %q: %w", group, err)
	}
	return cli.SetGroupPhoto(ctx, groupJID, avatar)
}

// setBlocked blocks or unblocks a contact account-wide. WhatsApp has no
// per-group ban: removing someone from one group is updateGroupParticipants
// with action "remove"; this blocks the account everywhere.
func (b *bridge) setBlocked(ctx context.Context, phone string, blocked bool) (*types.Blocklist, error) {
	cli := b.cli()
	if cli.Store.ID == nil {
		return nil, errors.New("not logged in")
	}
	jid, err := parseRecipient(phone)
	if err != nil {
		return nil, err
	}
	action := events.BlocklistChangeActionUnblock
	if blocked {
		action = events.BlocklistChangeActionBlock
	}
	return cli.UpdateBlocklist(ctx, jid, action, "")
}

// quoteContext builds the ContextInfo that makes a message a reply to q.
func quoteContext(q *Message, self string) *waE2E.ContextInfo {
	participant := q.Sender
	if q.FromMe {
		participant = self
	}
	qm := &waE2E.Message{}
	if len(q.raw) == 0 || proto.Unmarshal(q.raw, qm) != nil {
		qm = &waE2E.Message{Conversation: proto.String(q.Text)}
	}
	return &waE2E.ContextInfo{
		StanzaID:      proto.String(q.MessageID),
		Participant:   proto.String(participant),
		QuotedMessage: qm,
	}
}

// parseRecipient accepts a full JID or a phone number in international format.
func parseRecipient(to string) (types.JID, error) {
	to = strings.TrimSpace(to)
	if strings.Contains(to, "@") {
		return types.ParseJID(to)
	}
	d := digitsOnly(to)
	if d == "" {
		return types.JID{}, errors.New("recipient is empty")
	}
	if strings.HasPrefix(d, "0") {
		return types.JID{}, fmt.Errorf("%q looks like a local number; use international format without '+', e.g. 62%s", to, strings.TrimPrefix(d, "0"))
	}
	return types.NewJID(d, types.DefaultUserServer), nil
}

func digitsOnly(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// describeMessage returns a short type name and the human-readable text of a
// message. An empty type means the message carries nothing worth recording.
func describeMessage(msg *waE2E.Message) (string, string) {
	if msg == nil {
		return "", ""
	}
	switch {
	case msg.GetConversation() != "":
		return "text", msg.GetConversation()
	case msg.GetExtendedTextMessage() != nil:
		return "text", msg.GetExtendedTextMessage().GetText()
	case msg.GetImageMessage() != nil:
		return "image", msg.GetImageMessage().GetCaption()
	case msg.GetVideoMessage() != nil:
		return "video", msg.GetVideoMessage().GetCaption()
	case msg.GetAudioMessage() != nil:
		if msg.GetAudioMessage().GetPTT() {
			return "voice", ""
		}
		return "audio", ""
	case msg.GetDocumentMessage() != nil:
		d := msg.GetDocumentMessage()
		if d.GetCaption() != "" {
			return "document", d.GetCaption()
		}
		return "document", d.GetFileName()
	case msg.GetStickerMessage() != nil:
		return "sticker", ""
	case msg.GetLocationMessage() != nil:
		l := msg.GetLocationMessage()
		return "location", strings.TrimSpace(fmt.Sprintf("%f,%f %s", l.GetDegreesLatitude(), l.GetDegreesLongitude(), l.GetName()))
	case msg.GetContactMessage() != nil:
		return "contact", msg.GetContactMessage().GetDisplayName()
	case msg.GetReactionMessage() != nil:
		return "reaction", msg.GetReactionMessage().GetText()
	case msg.GetPollCreationMessageV3() != nil:
		return "poll", msg.GetPollCreationMessageV3().GetName()
	case msg.GetPollCreationMessage() != nil:
		return "poll", msg.GetPollCreationMessage().GetName()
	case msg.GetProtocolMessage() != nil:
		pm := msg.GetProtocolMessage()
		switch pm.GetType() {
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			_, text := describeMessage(pm.GetEditedMessage())
			return "edit", text
		case waE2E.ProtocolMessage_REVOKE:
			return "revoke", pm.GetKey().GetID()
		}
		return "", ""
	}
	return "", ""
}
