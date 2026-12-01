package main

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestMediaStoreAndTypes(t *testing.T) {
	s, err := openMsgStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	img := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("tugas 1"), Mimetype: proto.String("image/jpeg")}}
	raw, _ := proto.Marshal(img)
	now := time.Now()
	m := &Message{MessageID: "IMG1", Chat: "62811@s.whatsapp.net", Sender: "62811@s.whatsapp.net", Type: "image", Text: "tugas 1", Mimetype: "image/jpeg", Timestamp: now, Source: "live", raw: raw}
	txt := &Message{MessageID: "T1", Chat: "62811@s.whatsapp.net", Sender: "62811@s.whatsapp.net", Type: "text", Text: "halo bu", Timestamp: now, Source: "live"}
	for _, x := range []*Message{m, txt} {
		if ok, err := s.Insert(x); err != nil || !ok {
			t.Fatalf("insert: %v %v", ok, err)
		}
	}
	got, err := s.Get(m.ID)
	if err != nil || got.Mimetype != "image/jpeg" || len(got.raw) == 0 {
		t.Fatalf("get: %+v %v", got, err)
	}
	if err := s.SetMedia(m.ID, "/tmp/x.jpg"); err != nil {
		t.Fatal(err)
	}
	imgs, _ := s.Query(messageQuery{Types: []string{"image"}})
	if len(imgs) != 1 || imgs[0].MediaPath != "/tmp/x.jpg" {
		t.Fatalf("type filter: %+v", imgs)
	}
	both, _ := s.Query(messageQuery{Types: []string{"image", "text"}})
	if len(both) != 2 {
		t.Fatalf("two types: %d", len(both))
	}
	part := mediaOf(img)
	if part == nil || part.mimetype != "image/jpeg" {
		t.Fatalf("mediaOf: %+v", part)
	}
	if mediaOf(&waE2E.Message{Conversation: proto.String("x")}) != nil {
		t.Fatal("text message reported media")
	}
}

func TestMigrateOldSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE messages (
	id INTEGER PRIMARY KEY AUTOINCREMENT, message_id TEXT NOT NULL, chat TEXT NOT NULL,
	chat_name TEXT NOT NULL DEFAULT '', sender TEXT NOT NULL, sender_alt TEXT NOT NULL DEFAULT '',
	push_name TEXT NOT NULL DEFAULT '', from_me INTEGER NOT NULL, is_group INTEGER NOT NULL,
	type TEXT NOT NULL, text TEXT NOT NULL DEFAULT '', ts INTEGER NOT NULL, source TEXT NOT NULL,
	UNIQUE(chat, message_id));
	INSERT INTO messages (message_id, chat, sender, from_me, is_group, type, text, ts, source)
	VALUES ('OLD', '62811@s.whatsapp.net', '62811@s.whatsapp.net', 0, 0, 'text', 'lama', 1, 'live');`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := openMsgStore(path)
	if err != nil {
		t.Fatalf("open old db: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	msgs, err := s.Query(messageQuery{})
	if err != nil || len(msgs) != 1 || msgs[0].Text != "lama" {
		t.Fatalf("query after migrate: %+v %v", msgs, err)
	}
	if got, err := s.Get(msgs[0].ID); err != nil || len(got.raw) != 0 {
		t.Fatalf("get old row: %+v %v", got, err)
	}
}

func TestMediaExtAndPolicy(t *testing.T) {
	cases := []struct{ mime, name, want string }{
		{"image/jpeg", "", ".jpg"},
		{"image/png", "", ".png"},
		{"audio/ogg; codecs=opus", "", ".ogg"},
		{"application/octet-stream", "Tugas.DOCX", ".docx"},
		{"x-unknown/zzz", "", ".bin"},
	}
	for _, c := range cases {
		if got := mediaExt(c.mime, c.name); got != c.want {
			t.Errorf("mediaExt(%q,%q)=%q want %q", c.mime, c.name, got, c.want)
		}
	}
	t.Setenv("SEKAWAN_MEDIA", "")
	p := loadMediaPolicy()
	if !p.wants("image", 1000) || p.wants("video", 1000) || p.wants("image", 17<<20) {
		t.Fatalf("default policy: %+v", p)
	}
	t.Setenv("SEKAWAN_MEDIA", "none")
	if loadMediaPolicy().wants("image", 10) {
		t.Fatal("none still downloads")
	}
	t.Setenv("SEKAWAN_MEDIA", "all")
	t.Setenv("SEKAWAN_MEDIA_MAX_MB", "64")
	if p := loadMediaPolicy(); !p.wants("video", 50<<20) {
		t.Fatal("all/64MB should allow a 50MB video")
	}
	if safeName("3EB0/../x") != "3EB0x" {
		t.Fatalf("safeName: %q", safeName("3EB0/../x"))
	}
}

func TestQuoteContext(t *testing.T) {
	raw, _ := proto.Marshal(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("soal 3")}})
	q := &Message{MessageID: "ABC", Sender: "62811@s.whatsapp.net", Text: "soal 3", raw: raw}
	ci := quoteContext(q, "62899@s.whatsapp.net")
	if ci.GetStanzaID() != "ABC" || ci.GetParticipant() != "62811@s.whatsapp.net" || ci.GetQuotedMessage().GetImageMessage().GetCaption() != "soal 3" {
		t.Fatalf("quote: %+v", ci)
	}
	own := quoteContext(&Message{MessageID: "Z", Sender: "x", FromMe: true, Text: "hai"}, "62899@s.whatsapp.net")
	if own.GetParticipant() != "62899@s.whatsapp.net" || own.GetQuotedMessage().GetConversation() != "hai" {
		t.Fatalf("own quote: %+v", own)
	}
}
