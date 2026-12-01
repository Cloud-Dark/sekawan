# Local HTTP API

`sekawan serve` (started by `sekawan start` or any other command) listens on
`127.0.0.1:7781` (`SEKAWAN_ADDR` to change). Every request needs the header
`X-Sekawan-Token: <contents of ~/.sekawan/token>`; without it the API returns
`401`. Errors are `{"error": "..."}` with a non-2xx status.

Use this API to build an MCP server or another integration on top of Sekawan;
the CLI is a thin client of the same routes.

| Method | Path | Body / query | Returns |
| --- | --- | --- | --- |
| GET | `/status` | | `version`, `pid`, `data_dir`, `logged_in`, `connected`, `jid`, `push_name`, `messages_stored`, `webhook_enabled`, `pairing` |
| POST | `/login` | `{"method":"phone","phone":"62812..."}` or `{"method":"qr"}` | `pairing` state: `state`, `code` or `qr_png`/`qr_text`, `expires_at` |
| POST | `/logout` | | `{"ok":true}` |
| POST | `/send` | `{"to":"62812... or JID","text":"..."}` | the stored message |
| GET | `/chats` | `limit` (default 30) | `[{chat, name, is_group, count, last_at, last_text}]` |
| GET | `/messages` | `chat`, `search`, `after` (id), `limit` (default 50, max 1000), `incoming=1` | messages, oldest first |
| GET | `/contacts` | | `[{jid, full_name, first_name, push_name, business_name}]` |
| GET | `/groups` | | `[{jid, name, participants}]` |
| POST | `/check` | `{"phones":["62812..."]}` | whatsmeow `IsOnWhatsApp` results |
| POST | `/shutdown` | | `{"ok":true}`, then the daemon exits |

`pairing.state` is one of `idle`, `starting`, `waiting`, `success`, `timeout`,
`error`.

Without `after`, `/messages` returns the newest `limit` messages (oldest
first). With `after`, it returns messages whose `id` is greater, oldest first.
Use the last `id` you saw to page forward without gaps.

## Webhook

If `SEKAWAN_WEBHOOK` is set when the daemon starts, each new incoming live
message (not history, not your own) is POSTed there:

```json
{"event": "message", "message": {"id": 42, "chat": "6281...@s.whatsapp.net", "text": "..."}}
```

Delivery is best-effort (one attempt, 10 s timeout); missed messages are still
available from `/messages`.

## Example

```sh
TOKEN=$(cat ~/.sekawan/token)
curl -s -H "X-Sekawan-Token: $TOKEN" http://127.0.0.1:7781/status
curl -s -H "X-Sekawan-Token: $TOKEN" -H "Content-Type: application/json" \
  -d '{"to":"6281234567890","text":"Halo"}' http://127.0.0.1:7781/send
```
