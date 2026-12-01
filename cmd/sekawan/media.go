package main

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// mediaPart is the downloadable part of a media message.
type mediaPart struct {
	file     whatsmeow.DownloadableMessage
	mimetype string
	fileName string
	length   uint64
}

// mediaOf returns the downloadable part of a message, or nil for messages
// without media.
func mediaOf(msg *waE2E.Message) *mediaPart {
	switch {
	case msg == nil:
		return nil
	case msg.GetImageMessage() != nil:
		m := msg.GetImageMessage()
		return &mediaPart{m, m.GetMimetype(), "", m.GetFileLength()}
	case msg.GetVideoMessage() != nil:
		m := msg.GetVideoMessage()
		return &mediaPart{m, m.GetMimetype(), "", m.GetFileLength()}
	case msg.GetAudioMessage() != nil:
		m := msg.GetAudioMessage()
		return &mediaPart{m, m.GetMimetype(), "", m.GetFileLength()}
	case msg.GetDocumentMessage() != nil:
		m := msg.GetDocumentMessage()
		return &mediaPart{m, m.GetMimetype(), m.GetFileName(), m.GetFileLength()}
	case msg.GetStickerMessage() != nil:
		m := msg.GetStickerMessage()
		return &mediaPart{m, m.GetMimetype(), "", m.GetFileLength()}
	}
	return nil
}

var knownExt = map[string]string{
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/webp":      ".webp",
	"image/gif":       ".gif",
	"video/mp4":       ".mp4",
	"audio/ogg":       ".ogg",
	"audio/mpeg":      ".mp3",
	"audio/mp4":       ".m4a",
	"application/pdf": ".pdf",
}

// mediaExt picks a file extension from the document name or the MIME type.
func mediaExt(mimetype, fileName string) string {
	if ext := filepath.Ext(fileName); ext != "" && len(ext) <= 8 {
		return strings.ToLower(ext)
	}
	base := strings.TrimSpace(strings.SplitN(mimetype, ";", 2)[0])
	if ext, ok := knownExt[base]; ok {
		return ext
	}
	if exts, _ := mime.ExtensionsByType(base); len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}

// mediaPolicy decides which incoming message types are downloaded
// automatically. SEKAWAN_MEDIA is a comma list of types ("image,document"),
// "all", or "none"; the default is "image".
type mediaPolicy struct {
	types    map[string]bool
	all      bool
	maxBytes uint64
}

func loadMediaPolicy() mediaPolicy {
	p := mediaPolicy{types: map[string]bool{}, maxBytes: 16 << 20}
	spec := strings.ToLower(strings.TrimSpace(os.Getenv("SEKAWAN_MEDIA")))
	if spec == "" {
		spec = "image"
	}
	for _, t := range strings.Split(spec, ",") {
		switch t = strings.TrimSpace(t); t {
		case "all":
			p.all = true
		case "none", "off", "":
		default:
			p.types[t] = true
		}
	}
	if mb, err := strconv.Atoi(os.Getenv("SEKAWAN_MEDIA_MAX_MB")); err == nil && mb > 0 {
		p.maxBytes = uint64(mb) << 20
	}
	return p
}

func (p mediaPolicy) wants(typ string, length uint64) bool {
	if length > p.maxBytes {
		return false
	}
	return p.all || p.types[typ]
}

// fetchMedia downloads the media of a stored message into the media
// directory (once) and returns the updated message.
func (b *bridge) fetchMedia(ctx context.Context, id int64) (*Message, error) {
	m, err := b.msgs.Get(id)
	if err != nil {
		return nil, fmt.Errorf("message %d: %w", id, err)
	}
	if m.MediaPath != "" {
		if _, err := os.Stat(m.MediaPath); err == nil {
			return m, nil
		}
	}
	if len(m.raw) == 0 {
		return nil, fmt.Errorf("message %d has no stored payload (recorded before media support)", id)
	}
	var msg waE2E.Message
	if err := proto.Unmarshal(m.raw, &msg); err != nil {
		return nil, fmt.Errorf("decode message %d: %w", id, err)
	}
	part := mediaOf(&msg)
	if part == nil {
		return nil, fmt.Errorf("message %d (%s) has no media", id, m.Type)
	}
	cli := b.cli()
	if cli.Store.ID == nil {
		return nil, errors.New("not logged in")
	}
	data, err := cli.Download(ctx, part.file)
	if err != nil {
		return nil, fmt.Errorf("download media: %w (old media may have expired on WhatsApp's servers)", err)
	}
	if err := os.MkdirAll(mediaDir(), 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(mediaDir(), fmt.Sprintf("%d-%s%s", m.ID, safeName(m.MessageID), mediaExt(part.mimetype, part.fileName)))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, err
	}
	if err := b.msgs.SetMedia(m.ID, path); err != nil {
		return nil, err
	}
	m.MediaPath = path
	return m, nil
}

func safeName(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			sb.WriteRune(r)
		}
	}
	if sb.Len() == 0 {
		return "media"
	}
	return sb.String()
}
