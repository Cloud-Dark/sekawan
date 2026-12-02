// Command sekawan is a small WhatsApp bridge for AI agents, built on whatsmeow.
//
// A background daemon ("sekawan serve") owns the single WhatsApp connection and
// exposes a token-protected HTTP API on 127.0.0.1. Every other subcommand is a
// thin client of that API, so an agent can pair, send, read and listen with
// short-lived shell commands.
package main

import (
	"fmt"
	"os"
)

const usage = `sekawan - WhatsApp bridge for AI agents (whatsmeow)

Usage:
  sekawan <command> [flags]

Daemon:
  start                 Start the background daemon (no-op if already running)
  stop                  Stop the background daemon
  serve                 Run the daemon in the foreground
  doctor                Print environment, versions and session state as JSON

Session:
  status                Connection and pairing state
  login --phone 628xx   Pair with a pairing code (enter it in WhatsApp > Linked devices)
  login --qr            Pair with a QR code (PNG written to the data dir)
  login --wait 3m       Block until pairing finishes (use after login)
  logout                Unlink this device from WhatsApp

Messaging:
  send --to <phone|jid> --text "..."   Send a text message
  send --to <phone|jid> --file <path> [--text "caption"]
                                      Send an attachment (image, video, audio,
                                      PDF/document); --text becomes its caption
  send --reply-to <id> --text "..."   Reply to a stored message (quoted, same chat)
  chats [--since today] [--groups]    Recent chats from the local message log
  messages [--chat name|phone|jid] [--since today] [--until ...] [--search text]
           [--type image,text] [--incoming] [--after id] [--limit 50]
  listen [--for 60s] [--all] [--type image] [--chat name]
                                      Stream new messages as NDJSON
  media <id>                          Download a message's image/video/audio/document;
                                      prints media_path
  contacts                            Contacts known to the session
  groups                              Groups this account has joined
  check <phone> [phone...]            Check whether numbers are on WhatsApp

Group & contact management:
  group-members --group <jid|name>    List a group's participants (jid, phone, admin)
  group-participants --group <jid|name> --action add|remove|promote|demote
                      --phone <num>[,<num>...]
                                      Add, remove, promote or demote group members
  group-photo-get --group <jid|name> --out <file.jpg>
                                      Download a group's current photo
  group-photo-set --group <jid|name> --file <photo.jpg> | --remove
                                      Set or remove a group's photo
  block --phone <num>                 Block a contact (account-wide)
  unblock --phone <num>               Unblock a contact

Time formats for --since/--until: today, yesterday, week, month, 24h, 7d,
2026-12-01 (whole day), RFC 3339, or Unix seconds.

Environment:
  SEKAWAN_HOME     Data directory (default: ~/.sekawan)
  SEKAWAN_ADDR     Daemon listen address (default: 127.0.0.1:7781)
  SEKAWAN_WEBHOOK  Optional URL that receives each incoming message as JSON
  SEKAWAN_MEDIA    Incoming media types downloaded automatically: comma list,
                   "all" or "none" (default: image)
  SEKAWAN_MEDIA_MAX_MB  Size limit for automatic downloads (default: 16)
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "serve":
		err = cmdServe(args)
	case "start":
		err = cmdStart(args)
	case "stop":
		err = cmdStop(args)
	case "doctor":
		err = cmdDoctor(args)
	case "status":
		err = cmdStatus(args)
	case "login":
		err = cmdLogin(args)
	case "logout":
		err = cmdLogout(args)
	case "send":
		err = cmdSend(args)
	case "chats":
		err = cmdChats(args)
	case "messages":
		err = cmdMessages(args)
	case "listen":
		err = cmdListen(args)
	case "media":
		err = cmdMedia(args)
	case "contacts":
		err = cmdSimpleGet("/contacts")
	case "groups":
		err = cmdSimpleGet("/groups")
	case "check":
		err = cmdCheck(args)
	case "group-members":
		err = cmdGroupMembers(args)
	case "group-participants":
		err = cmdGroupParticipants(args)
	case "group-photo-get":
		err = cmdGroupPhotoGet(args)
	case "group-photo-set":
		err = cmdGroupPhotoSet(args)
	case "block":
		err = cmdBlock(true, args)
	case "unblock":
		err = cmdBlock(false, args)
	case "version", "--version", "-v":
		fmt.Println(versionString())
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
