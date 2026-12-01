---
name: sekawan-connect
description: Install Sekawan and link the owner's WhatsApp account (pairing code or QR) so the agent can read, listen to and send WhatsApp messages. Use when the person asks to connect, reconnect, re-pair or fix the WhatsApp link, or when another sekawan-* skill finds Sekawan missing or logged out.
---

# sekawan-connect

Sekawan is a CLI on top of whatsmeow: https://github.com/Cloud-Dark/sekawan.
Its `AGENTS.md` is the full playbook; this skill is the short path.

## 1. Find or install

The clone lives in `$SEKAWAN_DIR` if set, else `~/sekawan`. The binary is
`bin/sekawan` (`bin\sekawan.exe` on Windows) inside it.

- Clone missing: `git clone https://github.com/Cloud-Dark/sekawan ~/sekawan`
- Clone present: `git -C ~/sekawan pull --ff-only`
- Go missing (`go version` fails): Windows `winget install --id GoLang.Go -e`,
  macOS `brew install go`, Linux https://go.dev/dl/
- Build: `powershell -ExecutionPolicy Bypass -File scripts\install.ps1`
  (Windows) or `sh scripts/install.sh`

## 2. Check state

`sekawan status`. If `logged_in` and `connected` are both true, say so and stop.

## 3. Pair

Ask the person for one thing: their WhatsApp number in international format
(`62812...`). Then:

```sh
sekawan login --phone <number>
```

Send them the `code` from the output with these steps: WhatsApp > Settings >
Linked devices > Link a device > **Link with phone number instead** > enter
the code. Then run `sekawan login --wait 3m` (shell timeout above 3 minutes).

If they prefer QR and you can show images: `sekawan login --qr`, show the PNG
at `qr_png`, re-send `pairing.qr_png` from `sekawan status` when it rotates,
then `sekawan login --wait 3m`.

## 4. If it fails

- `timeout` / expired code: run `login` again.
- 405, "client outdated", or two failures in a row: run
  `scripts/update-whatsmeow` (`.ps1` or `.sh`), then pair again.
- Update exits with code 2: follow AGENTS.md, "When whatsmeow changes its API".
- Daemon will not start: read `~/.sekawan/serve.log`.

## 5. Done

Confirm with `sekawan status` (`logged_in: true`, `connected: true`) and tell
the person which account (`push_name`, number) is linked. Mention that recent
history arrives over the next few minutes.

Never forward the pairing code anywhere except to the person. Never share or
commit `~/.sekawan/session.db` or `~/.sekawan/token`.
