package main

import (
	"database/sql"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Message is one WhatsApp message as recorded in the local log.
type Message struct {
	ID        int64     `json:"id"`
	MessageID string    `json:"message_id"`
	Chat      string    `json:"chat"`
	ChatName  string    `json:"chat_name,omitempty"`
	Sender    string    `json:"sender"`
	SenderAlt string    `json:"sender_alt,omitempty"`
	PushName  string    `json:"push_name,omitempty"`
	FromMe    bool      `json:"from_me"`
	IsGroup   bool      `json:"is_group"`
	Type      string    `json:"type"`
	Text      string    `json:"text,omitempty"`
	Timestamp time.Time `json:"timestamp"`
	Source    string    `json:"source"`
}

// Chat summarises one conversation from the local log.
type Chat struct {
	Chat     string    `json:"chat"`
	Name     string    `json:"name,omitempty"`
	IsGroup  bool      `json:"is_group"`
	Count    int       `json:"count"`
	LastAt   time.Time `json:"last_at"`
	LastText string    `json:"last_text,omitempty"`
}

type msgStore struct{ db *sql.DB }

func openMsgStore(path string) (*msgStore, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
CREATE TABLE IF NOT EXISTS messages (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	message_id TEXT NOT NULL,
	chat       TEXT NOT NULL,
	chat_name  TEXT NOT NULL DEFAULT '',
	sender     TEXT NOT NULL,
	sender_alt TEXT NOT NULL DEFAULT '',
	push_name  TEXT NOT NULL DEFAULT '',
	from_me    INTEGER NOT NULL,
	is_group   INTEGER NOT NULL,
	type       TEXT NOT NULL,
	text       TEXT NOT NULL DEFAULT '',
	ts         INTEGER NOT NULL,
	source     TEXT NOT NULL,
	UNIQUE(chat, message_id)
);
CREATE INDEX IF NOT EXISTS messages_chat_ts ON messages(chat, ts);
CREATE INDEX IF NOT EXISTS messages_ts ON messages(ts);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &msgStore{db: db}, nil
}

// Insert stores a message and returns it with its row id. Duplicates (same
// chat and message id, e.g. from history sync) are ignored and return ok=false.
func (s *msgStore) Insert(m *Message) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO messages
		(message_id, chat, chat_name, sender, sender_alt, push_name, from_me, is_group, type, text, ts, source)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.MessageID, m.Chat, m.ChatName, m.Sender, m.SenderAlt, m.PushName, m.FromMe, m.IsGroup, m.Type, m.Text, m.Timestamp.Unix(), m.Source)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	m.ID, _ = res.LastInsertId()
	return true, nil
}

type messageQuery struct {
	Chat     string
	Search   string
	After    int64
	Limit    int
	Incoming bool
}

func (s *msgStore) Query(q messageQuery) ([]Message, error) {
	var where []string
	var args []any
	if q.Chat != "" {
		where = append(where, "chat = ?")
		args = append(args, q.Chat)
	}
	if q.Search != "" {
		where = append(where, "text LIKE ?")
		args = append(args, "%"+q.Search+"%")
	}
	if q.After > 0 {
		where = append(where, "id > ?")
		args = append(args, q.After)
	}
	if q.Incoming {
		where = append(where, "from_me = 0")
	}
	if q.Limit <= 0 || q.Limit > 1000 {
		q.Limit = 50
	}
	query := "SELECT id, message_id, chat, chat_name, sender, sender_alt, push_name, from_me, is_group, type, text, ts, source FROM messages"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	// With "after" the caller is tailing, so oldest-first; otherwise newest N, returned oldest-first.
	if q.After > 0 {
		query += " ORDER BY id ASC LIMIT ?"
	} else {
		query = "SELECT * FROM (" + query + " ORDER BY ts DESC, id DESC LIMIT ?) ORDER BY ts ASC, id ASC"
	}
	args = append(args, q.Limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var ts int64
		if err := rows.Scan(&m.ID, &m.MessageID, &m.Chat, &m.ChatName, &m.Sender, &m.SenderAlt, &m.PushName, &m.FromMe, &m.IsGroup, &m.Type, &m.Text, &ts, &m.Source); err != nil {
			return nil, err
		}
		m.Timestamp = time.Unix(ts, 0)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *msgStore) Chats(limit int) ([]Chat, error) {
	if limit <= 0 || limit > 500 {
		limit = 30
	}
	rows, err := s.db.Query(`
SELECT m.chat,
       COALESCE((SELECT chat_name FROM messages n WHERE n.chat = m.chat AND n.chat_name != '' ORDER BY ts DESC LIMIT 1), ''),
       MAX(m.is_group), COUNT(*), MAX(m.ts),
       (SELECT text FROM messages t WHERE t.chat = m.chat ORDER BY ts DESC, id DESC LIMIT 1)
FROM messages m GROUP BY m.chat ORDER BY MAX(m.ts) DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Chat{}
	for rows.Next() {
		var c Chat
		var ts int64
		if err := rows.Scan(&c.Chat, &c.Name, &c.IsGroup, &c.Count, &ts, &c.LastText); err != nil {
			return nil, err
		}
		c.LastAt = time.Unix(ts, 0)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *msgStore) MaxID() (int64, error) {
	var id sql.NullInt64
	err := s.db.QueryRow("SELECT MAX(id) FROM messages").Scan(&id)
	return id.Int64, err
}

func (s *msgStore) Count() (int64, error) {
	var n int64
	err := s.db.QueryRow("SELECT COUNT(*) FROM messages").Scan(&n)
	return n, err
}

func (s *msgStore) Close() error { return s.db.Close() }
