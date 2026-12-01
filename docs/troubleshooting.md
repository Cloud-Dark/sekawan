# Troubleshooting

Start with `sekawan doctor` (never starts the daemon; shows versions, data dir
and daemon state) and the log at `~/.sekawan/serve.log`.

| Problem | Cause | Fix |
| --- | --- | --- |
| `daemon did not come up within 20s` | Port in use, or a crash at start | Read `serve.log`. Use another port: `SEKAWAN_ADDR=127.0.0.1:7790` for every command. |
| `missing or wrong X-Sekawan-Token` | CLI and daemon use different `SEKAWAN_HOME` | Use the same `SEKAWAN_HOME` everywhere, or `sekawan stop` and start again. |
| Pairing code rejected | Code expired or typed into the wrong screen | Run `login --phone` again and use "Link with phone number instead". |
| Pairing fails with 405 / client outdated | WhatsApp changed its protocol | Run `scripts/update-whatsmeow` then retry. |
| `stream replaced` in the log | Same session used by two processes | Run one daemon per data dir; stop the extra one. |
| `connected: false` for a while | Network drop; whatsmeow reconnects by itself | Wait a minute; if it stays false, `sekawan stop` then `sekawan start`. |
| `logged_in` became false | Device removed on the phone, or the session expired (about 14 days with the phone offline) | Pair again with `login`. |
| `send`: "looks like a local number" | Number starts with 0 | Use international format: `62812...`, not `0812...`. |
| Messages missing from `chats` | The daemon was not running when they arrived (only history sync backfills) | Keep the daemon running; see `seira-integration.md`. |
| Update script exits with code 2 | New whatsmeow changed its API | See AGENTS.md, "When whatsmeow changes its API". |

## Reset everything

This unlinks the device and deletes the local session and message log:

```sh
sekawan logout
sekawan stop
rm -rf ~/.sekawan
```

PowerShell: `Remove-Item -Recurse -Force $HOME\.sekawan` instead of `rm -rf`.
