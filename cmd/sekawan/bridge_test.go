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
	chats, _ := s.Chats(chatQuery{Limit: 10})
	if len(chats) != 1 || chats[0].Count != 2 || chats[0].Name != "Budi" || chats[0].LastText != "balasan" {
		t.Fatalf("chats: %+v", chats)
	}
}

func TestTimeWindowAndNames(t *testing.T) {
	s, err := openMsgStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	for _, m := range []*Message{
		{MessageID: "1", Chat: "1@g.us", ChatName: "Keluarga Besar", IsGroup: true, Sender: "a", Type: "text", Text: "lama", Timestamp: old, Source: "live"},
		{MessageID: "2", Chat: "1@g.us", ChatName: "Keluarga Besar", IsGroup: true, Sender: "a", Type: "text", Text: "baru", Timestamp: now, Source: "live"},
		{MessageID: "3", Chat: "62811@s.whatsapp.net", ChatName: "Budi", Sender: "b", Type: "text", Text: "dm lama", Timestamp: old, Source: "live"},
	} {
		if _, err := s.Insert(m); err != nil {
			t.Fatal(err)
		}
	}
	since, _, _ := parsePeriod("today", now)
	msgs, _ := s.Query(messageQuery{Chat: "1@g.us", Since: since})
	if len(msgs) != 1 || msgs[0].Text != "baru" {
		t.Fatalf("today filter: %+v", msgs)
	}
	chats, _ := s.Chats(chatQuery{Since: since})
	if len(chats) != 1 || chats[0].Count != 1 || chats[0].LastText != "baru" {
		t.Fatalf("chats today: %+v", chats)
	}
	groups, _ := s.Chats(chatQuery{GroupsOnly: true})
	if len(groups) != 1 || groups[0].Count != 2 {
		t.Fatalf("groups only: %+v", groups)
	}
	named, _ := s.ChatsNamed("keluarga")
	if named["1@g.us"] != "Keluarga Besar" || len(named) != 1 {
		t.Fatalf("ChatsNamed: %+v", named)
	}
}

func TestParsePeriod(t *testing.T) {
	now := time.Date(2026, 12, 1, 15, 30, 0, 0, time.Local)
	mid := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	cases := []struct {
		spec         string
		since, until time.Time
	}{
		{"today", mid, time.Time{}},
		{"hari-ini", mid, time.Time{}},
		{"kemarin", mid.AddDate(0, 0, -1), mid},
		{"week", mid.AddDate(0, 0, -6), time.Time{}},
		{"bulan-ini", mid, time.Time{}},
		{"24h", now.Add(-24 * time.Hour), time.Time{}},
		{"7d", now.Add(-7 * 24 * time.Hour), time.Time{}},
		{"2026-11-30", mid.AddDate(0, 0, -1), mid},
	}
	for _, c := range cases {
		since, until, err := parsePeriod(c.spec, now)
		if err != nil || !since.Equal(c.since) || !until.Equal(c.until) {
			t.Fatalf("%s: got (%v, %v, %v)", c.spec, since, until, err)
		}
	}
	if _, _, err := parsePeriod("besok lusa", now); err == nil {
		t.Fatal("expected error for unknown spec")
	}
}
