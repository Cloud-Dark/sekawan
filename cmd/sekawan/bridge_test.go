package main

import (
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestParseRecipient(t *testing.T) {
	cases := []struct {
		in, want string
		wantErr  bool
	}{
		{"6281234567890", "6281234567890@s.whatsapp.net", false},
		{"+62 812-3456-7890", "6281234567890@s.whatsapp.net", false},
		{"120363000000000000@g.us", "120363000000000000@g.us", false},
		{"081234567890", "", true},
		{"", "", true},
	}
	for _, c := range cases {
		got, err := parseRecipient(c.in)
		if (err != nil) != c.wantErr {
			t.Fatalf("parseRecipient(%q) err=%v, wantErr=%v", c.in, err, c.wantErr)
		}
		if err == nil && got.String() != c.want {
			t.Fatalf("parseRecipient(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestDescribeMessage(t *testing.T) {
	cases := []struct {
		msg           *waE2E.Message
		typ, wantText string
	}{
		{&waE2E.Message{Conversation: proto.String("halo")}, "text", "halo"},
		{&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("link")}}, "text", "link"},
		{&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("foto")}}, "image", "foto"},
		{&waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true)}}, "voice", ""},
		{&waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			EditedMessage: &waE2E.Message{Conversation: proto.String("revisi")},
		}}, "edit", "revisi"},
		{&waE2E.Message{}, "", ""},
		{nil, "", ""},
	}
	for i, c := range cases {
		typ, text := describeMessage(c.msg)
		if typ != c.typ || text != c.wantText {
			t.Fatalf("case %d: got (%q,%q), want (%q,%q)", i, typ, text, c.typ, c.wantText)
		}
	}
}

func TestMsgStore(t *testing.T) {
	s, err := openMsgStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Now()
	m1 := &Message{MessageID: "A", Chat: "62811@s.whatsapp.net", Sender: "62811@s.whatsapp.net", Type: "text", Text: "pesan pertama", Timestamp: now, Source: "live", ChatName: "Budi"}
	m2 := &Message{MessageID: "B", Chat: "62811@s.whatsapp.net", Sender: "me@s.whatsapp.net", FromMe: true, Type: "text", Text: "balasan", Timestamp: now.Add(time.Second), Source: "sent"}
	for _, m := range []*Message{m1, m2} {
		if ok, err := s.Insert(m); err != nil || !ok {
			t.Fatalf("insert %s: ok=%v err=%v", m.MessageID, ok, err)
		}
	}
	if ok, _ := s.Insert(&Message{MessageID: "A", Chat: m1.Chat, Sender: m1.Sender, Type: "text", Timestamp: now, Source: "history"}); ok {
		t.Fatal("duplicate message was inserted")
	}
	all, _ := s.Query(messageQuery{})
	if len(all) != 2 || all[0].MessageID != "A" {
		t.Fatalf("query all: %+v", all)
	}
	in, _ := s.Query(messageQuery{After: 0, Incoming: true})
	if len(in) != 1 || in[0].FromMe {
		t.Fatalf("incoming filter: %+v", in)
	}
	tail, _ := s.Query(messageQuery{After: m1.ID})
	if len(tail) != 1 || tail[0].MessageID != "B" {
		t.Fatalf("after filter: %+v", tail)
	}
	found, _ := s.Query(messageQuery{Search: "pertama"})
	if len(found) != 1 {
		t.Fatalf("search: %+v", found)
	}
	chats, _ := s.Chats(10)
	if len(chats) != 1 || chats[0].Count != 2 || chats[0].Name != "Budi" || chats[0].LastText != "balasan" {
		t.Fatalf("chats: %+v", chats)
	}
}
