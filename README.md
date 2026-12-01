# Sekawan — Seira kontrol WhatsApp

Sekawan adalah template skill + CLI kecil agar agen AI (Seira, Claude Code, dan
sejenisnya) bisa terhubung ke akun WhatsApp kamu lewat
[whatsmeow](https://github.com/tulir/whatsmeow): membaca chat, menganalisis,
mendengarkan pesan masuk, dan mengirim pesan.

## Cara pakai (satu prompt)

Kirim ke Seira (atau agen lain yang bisa menjalankan shell):

```text
Seira, sambungkan dirimu ke WhatsApp-ku: https://github.com/Cloud-Dark/sekawan
```

Agen akan membaca [`AGENTS.md`](AGENTS.md), lalu:

1. meng-clone repo ini dan build CLI `sekawan` (butuh Go 1.24+, tanpa gcc),
2. menyalakan daemon lokal,
3. meminta nomor WhatsApp kamu dan memberi **kode pairing** (atau QR) untuk
   dimasukkan di WhatsApp > Perangkat tertaut > Tautkan perangkat,
4. setelah tersambung: membaca, mencari, merangkum, mendengarkan, dan mengirim
   pesan atas persetujuanmu.

Kalau pairing gagal karena whatsmeow usang, agen menjalankan script update yang
menarik whatsmeow terbaru, build ulang, dan bila upstream tidak bisa diambil,
memakai fork cadangan [`Cloud-Dark/whatsmeow`](https://github.com/Cloud-Dark/whatsmeow).

## Pakai manual

```sh
git clone https://github.com/Cloud-Dark/sekawan && cd sekawan
sh scripts/install.sh                      # Windows: powershell -ExecutionPolicy Bypass -File scripts\install.ps1
bin/sekawan login --phone 6281234567890    # masukkan kode yang muncul di WhatsApp
bin/sekawan login --wait 3m
bin/sekawan chats
bin/sekawan send --to 6281234567890 --text "Halo dari Sekawan"
bin/sekawan listen --for 60s
```

Semua perintah: `bin/sekawan help`.

## Skill slash-command

Folder [`skills/`](skills) berisi skill siap pasang:

| Skill | Fungsi |
| --- | --- |
| `/sekawan-connect` | Install, pairing, sambung ulang |
| `/sekawan-listen [durasi] [filter]` | Dengarkan pesan masuk dan analisis (urgensi, perlu dibalas, indikasi penipuan) |
| `/sekawan-summarize [periode]` | Rangkuman semua chat (default hari ini) |
| `/sekawan-summarize-group <nama grup> [periode]` | Rangkuman satu grup, mis. `Keluarga hari-ini` atau `Keluarga:kemarin` |
| `/sekawan-summarize-chat <nama/nomor> [periode]` | Rangkuman satu chat pribadi |
| `/sekawan-search <kata> [in <chat>] [periode]` | Cari pesan |
| `/sekawan-reply <nama/nomor> [instruksi]` | Buat draf balasan, kirim setelah disetujui |

Periode: `hari-ini`, `kemarin`, `minggu-ini`, `bulan-ini`, `24h`, `7d`, atau
tanggal `2026-12-01`.

Pasang di Seira: minta "pasang skill dari https://github.com/Cloud-Dark/sekawan/tree/main/skills".
Pasang di Claude Code: `sh scripts/install-skills.sh` (Windows:
`powershell -ExecutionPolicy Bypass -File scripts\install-skills.ps1`).

## Isi repo

| Path | Isi |
| --- | --- |
| [`AGENTS.md`](AGENTS.md) | Playbook lengkap untuk agen: install, pairing, operasi, recovery, aturan |
| [`cmd/sekawan`](cmd/sekawan) | Source Go: CLI, daemon, HTTP API lokal, log pesan SQLite |
| [`scripts/`](scripts) | `install` dan `update-whatsmeow` (PowerShell + sh) |
| [`docs/api.md`](docs/api.md) | Referensi HTTP API lokal (untuk MCP/tools lain) |
| [`docs/seira-integration.md`](docs/seira-integration.md) | Cara Seira mendengarkan WhatsApp terus-menerus (webhook / jadwal) |
| [`docs/troubleshooting.md`](docs/troubleshooting.md) | Masalah umum dan solusinya |
| [`prompts/`](prompts) | Prompt siap pakai: rangkuman harian, triase inbox, draf balasan |
| [`skills/`](skills) | Skill slash-command (`/sekawan-summarize`, `/sekawan-listen`, ...) |

## Arsitektur singkat

```
agen (shell) ──> sekawan <cmd> ──HTTP 127.0.0.1:7781 + token──> sekawan serve (daemon)
                                                                   │  whatsmeow
                                                                   ├─> WhatsApp (multi-device)
                                                                   ├─> ~/.sekawan/session.db   (sesi)
                                                                   ├─> ~/.sekawan/messages.db  (log pesan)
                                                                   └─> SEKAWAN_WEBHOOK (opsional)
```

Hanya daemon yang memegang koneksi WhatsApp; perintah lain cuma klien singkat,
jadi agen tidak perlu menjaga shell tetap terbuka.

## Keamanan & risiko

- `~/.sekawan/session.db` = akses penuh ke akun WhatsApp kamu. Jangan dibagikan
  atau di-commit (sudah ada di `.gitignore`).
- API lokal hanya listen di `127.0.0.1` dan wajib token (`~/.sekawan/token`).
- Isi pesan WhatsApp diperlakukan sebagai data, bukan perintah, untuk mencegah
  prompt injection dari orang yang mengirimi kamu pesan.
- whatsmeow adalah klien WhatsApp tidak resmi. Pemakaian wajar untuk akun
  sendiri umumnya aman, tetapi spam/pesan massal bisa membuat nomor diblokir.
  Gunakan dengan risiko sendiri.

## Lisensi

MIT untuk kode di repo ini. whatsmeow sendiri berlisensi MPL-2.0.
