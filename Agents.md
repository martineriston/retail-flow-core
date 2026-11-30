# AGENTS.md — Operational Rules & Engineering Standards

## 1. Source of Truth (Contract-First)
- Folder `specs/` (`schema.sql`, `business-rules.md`, `api-contract.md`) adalah kontrak mutlak.
- **DILARANG KERAS** memodifikasi ataupun menambah dengan cara apapun file di dalam folder `specs/` tanpa instruksi eksplisit dari pemilik repository.
- Semua struktur tabel, endpoint, payload JSON, status code, dan kode error wajib 100% mengikuti kontrak di `specs/`.

## 2. Tech Stack & Project Structure
- **Backend (`backend/`):** Go (standard library `net/http` atau router ringan seperti `chi`), driver SQLite (`modernc.org/sqlite` atau `github.com/mattn/go-sqlite3`).
  - Pisahkan layer secara bersih: `cmd/server/`, `internal/database/`, `internal/model/`, `internal/service/`, `internal/handler/`, dan `tests/`.
- **Database:** SQLite dengan wajib mengaktifkan `PRAGMA journal_mode=WAL;` dan `PRAGMA foreign_keys=ON;` saat inisialisasi koneksi.
- **Frontend (`frontend/`):** Vue 3 (Composition API) + Vite + Tailwind CSS.

## 3. Coding & Financial Precision Rules
- **No Floating Point for Money:** Semua nominal uang (harga modal, harga jual, subtotal, total, profit, selisih opname) wajib menggunakan tipe `int64` di Go dan `INTEGER` di SQLite.
- **Atomic Transactions:** Setiap mutasi stok (`PURCHASE`, `SALE`, `OPNAME_ADJUSTMENT`) wajib berjalan dalam satu transaksi database (`BEGIN IMMEDIATE` di SQLite) yang memperbarui `products.current_stock` sekaligus menyisipkan baris baru ke `stock_mutations`.
- **Error Handling:** Semua HTTP error harus mengembalikan JSON dengan format `{"error": "ERROR_CODE", "message": "..."}` sesuai `specs/api-contract.md`.

## 4. Token Efficiency Rules
- **JANGAN PERNAH** membaca isi file lock atau direktori build: `go.sum`, `package-lock.json`, `yarn.lock`, `node_modules/`, `dist/`, dan `.git/`.
- Baca hanya file yang relevan dengan GitHub Issue yang sedang dikerjakan.

## 5. Definition of Done (Pull Request Checklist)
Sebelum membuat Pull Request, agen wajib memastikan:
1. Seluruh unit test dan integration test berjalan sukses menggunakan perintah `go test -v -race ./...` di dalam folder `backend/`.
2. Tidak ada perubahan pada folder `specs/`.
3. Branch mengikuti format `feat/issue-<nomor>-<deskripsi-singkat>` dan PR mereferensikan nomor Issue (`Closes #<nomor>`).