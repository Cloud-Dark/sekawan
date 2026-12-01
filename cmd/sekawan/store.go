package main

import (
	"database/sql"
	"errors"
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
	// MediaPath is set once the media of an image/video/audio/document
	// message has been downloaded to the data directory.
	MediaPath string `json:"media_path,omitempty"`
	Mimetype  string `json:"mimetype,omitempty"`

	// raw is the serialized waE2E.Message, kept for media download and quoting.
	raw []byte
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
	if err == nil {
		err = migrateMessages(db)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &msgStore{db: db}, nil
}

// migrateMessages adds columns introduced after the first release.
func migrateMessages(db *sql.DB) error {
	rows, err := db.Query("PRAGMA table_info(messages)")
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   string
			notnull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	rows.Close()
	for _, col := range []struct{ name, def string }{
		{"media_path", "TEXT NOT NULL DEFAULT ''"},
		{"mimetype", "TEXT NOT NULL DEFAULT ''"},
		{"raw", "BLOB"},
	} {
		if !have[col.name] {
			if _, err := db.Exec("ALTER TABLE messages ADD COLUMN " + col.name + " " + col.def); err != nil {
				return err
			}
		}
	}
	_, err = db.Exec("CREATE INDEX IF NOT EXISTS messages_type ON messages(type)")
	return err
}

const messageColumns = "id, message_id, chat, chat_name, sender, sender_alt, push_name, from_me, is_group, type, text, ts, source, media_path, mimetype"

type rowScanner interface{ Scan(dest ...any) error }

func scanMessage(r rowScanner, extra ...any) (Message, error) {
	var m Message
	var ts int64
	dest := append([]any{&m.ID, &m.MessageID, &m.Chat, &m.ChatName, &m.Sender, &m.SenderAlt, &m.PushName, &m.FromMe, &m.IsGroup, &m.Type, &m.Text, &ts, &m.Source, &m.MediaPath, &m.Mimetype}, extra...)
	if err := r.Scan(dest...); err != nil {
		return m, err
	}
	m.Timestamp = time.Unix(ts, 0)
	return m, nil
}

// Get returns one message by local id, including its raw payload.
func (s *msgStore) Get(id int64) (*Message, error) {
	var raw []byte
	m, err := scanMessage(s.db.QueryRow("SELECT "+messageColumns+", raw FROM messages WHERE id = ?", id), &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("no message with this id in the local log")
	}
	if err != nil {
		return nil, err
	}
	m.raw = raw
	return &m, nil
}

// SetMedia records where the downloaded media of a message was saved.
func (s *msgStore) SetMedia(id int64, path string) error {
	_, err := s.db.Exec("UPDATE messages SET media_path = ? WHERE id = ?", path, id)
	return err
}

// Insert stores a message and returns it with its row id. Duplicates (same
// chat and message id, e.g. from history sync) are ignored and return ok=false.
func (s *msgStore) Insert(m *Message) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO messages
		(message_id, chat, chat_name, sender, sender_alt, push_name, from_me, is_group, type, text, ts, source, media_path, mimetype, raw)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.MessageID, m.Chat, m.ChatName, m.Sender, m.SenderAlt, m.PushName, m.FromMe, m.IsGroup, m.Type, m.Text, m.Timestamp.Unix(), m.Source, m.MediaPath, m.Mimetype, m.raw)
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
	Since    time.Time
	Until    time.Time
	Types    []string
}

// timeWindow appends ts filters for a [since, until) window to a WHERE list.
func timeWindow(col string, since, until time.Time, where []string, args []any) ([]string, []any) {
	if !since.IsZero() {
		where = append(where, col+" >= ?")
		args = append(args, since.Unix())
	}
	if !until.IsZero() {
		where = append(where, col+" < ?")
		args = append(args, until.Unix())
	}
	return where, args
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
	if len(q.Types) > 0 {
		where = append(where, "type IN (?"+strings.Repeat(",?", len(q.Types)-1)+")")
		for _, t := range q.Types {
			args = append(args, t)
		}
	}
	where, args = timeWindow("ts", q.Since, q.Until, where, args)
	if q.Limit <= 0 || q.Limit > 1000 {
		q.Limit = 50
	}
	query := "SELECT " + messageColumns + " FROM messages"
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
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

type chatQuery struct {
	Limit      int
	Since      time.Time
	Until      time.Time
	GroupsOnly bool
}

// Chats lists conversations with activity in the window, most recent first.
// Count and last_text are computed over the window only.
func (s *msgStore) Chats(q chatQuery) ([]Chat, error) {
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 30
	}
	where, args := timeWindow("ts", q.Since, q.Until, nil, nil)
	if q.GroupsOnly {
		where = append(where, "is_group = 1")
	}
	filter := "1=1"
	if len(where) > 0 {
		filter = strings.Join(where, " AND ")
	}
	query := `
WITH w AS (SELECT * FROM messages WHERE ` + filter + `)
SELECT w.chat,
       COALESCE((SELECT chat_name FROM messages n WHERE n.chat = w.chat AND n.chat_name != '' ORDER BY ts DESC LIMIT 1), ''),
       MAX(w.is_group), COUNT(*), MAX(w.ts),
       (SELECT text FROM w t WHERE t.chat = w.chat ORDER BY ts DESC, id DESC LIMIT 1)
FROM w GROUP BY w.chat ORDER BY MAX(w.ts) DESC LIMIT ?`
	args = append(args, q.Limit)
	rows, err := s.db.Query(query, args...)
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

// ChatsNamed returns chats whose recorded name contains name (case-insensitive).
func (s *msgStore) ChatsNamed(name string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT chat, chat_name FROM messages
		WHERE chat_name != '' AND chat_name LIKE ? GROUP BY chat`, "%"+name+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var jid, n string
		if err := rows.Scan(&jid, &n); err != nil {
			return nil, err
		}
		out[jid] = n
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
