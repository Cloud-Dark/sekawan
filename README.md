<p align="center">
  <img src="docs/img/header.svg" alt="Sekawan: Seira terhubung ke WhatsApp lewat whatsmeow" width="100%">
</p>

# Sekawan — Seira kontrol WhatsApp

Sekawan adalah template skill + CLI kecil agar agen AI (Seira, Claude Code, dan
sejenisnya) bisa terhubung ke akun WhatsApp kamu lewat
[whatsmeow](https://github.com/tulir/whatsmeow): membaca chat, menganalisis,
mendengarkan pesan masuk, menganalisis gambar, dan mengirim atau membalas
otomatis.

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

<p align="center">
  <img src="docs/img/setup-flow.svg" alt="Alur pasang dan pairing, termasuk jalur update whatsmeow saat gagal" width="100%">
</p>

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
| `/sekawan-send <nama/nomor/grup> <pesan>` | Kirim pesan (atau file) langsung, persis seperti yang ditulis |
| `/sekawan-reply <nama/nomor> [instruksi]` | Buat draf balasan, kirim setelah disetujui |
| `/sekawan-analyze-image <chat> [instruksi]` | Analisa gambar yang dikirim (foto tugas, struk, screenshot), balas setelah disetujui |
| `/sekawan-autoreply setup\|once\|run\|list\|pause <aturan>` | Balas otomatis teks/gambar per aturan: allowlist, batas per jam, mode approve |

Periode: `hari-ini`, `kemarin`, `minggu-ini`, `bulan-ini`, `24h`, `7d`, atau
tanggal `2026-12-01`.

Pasang di Seira: minta "pasang skill dari https://github.com/Cloud-Dark/sekawan/tree/main/skills".
Pasang di Claude Code: `sh scripts/install-skills.sh` (Windows:
`powershell -ExecutionPolicy Bypass -File scripts\install-skills.ps1`).

## Auto-reply: contoh guru SD

<p align="center">
  <img src="docs/img/autoreply-flow.svg" alt="Murid mengirim foto tugas, Seira menganalisis dan membalas dengan mengutip fotonya" width="100%">
</p>

Murid mengirim foto PR ke WhatsApp guru; Seira melihat fotonya, memeriksa
jawaban sesuai instruksi guru, lalu membalas di chat yang sama sambil mengutip
foto tersebut. Cara memasang:

```text
/sekawan-connect
/sekawan-autoreply setup koreksi tugas murid dari foto
```

Pilih template **Guru SD - koreksi tugas dari foto**, chat pribadi saja, dan
mode `approve` untuk hari pertama (balasan jadi draf dulu). Setelah hasilnya
pas, ubah ke `auto`. Seira lalu membuat automation tiap 2 menit; komputer harus
tetap menyala. Pesan berisiko (minta uang, OTP, konten berbahaya) tidak
dibalas dan dilaporkan ke guru, dan murid yang menulis "stop" tidak dibalas
lagi.

Yang membuat ini bisa:

- daemon mengunduh gambar masuk otomatis ke `~/.sekawan/media/`
  (`SEKAWAN_MEDIA=image` default; `all`, `none`, atau daftar seperti
  `image,document`; batas `SEKAWAN_MEDIA_MAX_MB=16`),
- `sekawan media <id>` mengunduh media pesan lama yang belum diunduh,
- `sekawan send --reply-to <id> --text "..."` membalas sambil mengutip pesan.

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
| [`docs/img/`](docs/img) | Ilustrasi README (SVG) |

## Arsitektur singkat

<p align="center">
  <img src="docs/img/architecture.svg" alt="Agen menjalankan CLI, CLI memanggil daemon lewat HTTP lokal, daemon memegang whatsmeow, log pesan, media dan sesi" width="100%">
</p>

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
