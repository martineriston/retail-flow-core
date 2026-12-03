package service

import (
	"context"
	"database/sql"

	"github.com/martineriston/retail-flow-core/backend/internal/model"
)

// dbTx membungkus satu transaksi tulis beserta koneksinya, supaya
// BEGIN IMMEDIATE, COMMIT, dan ROLLBACK selalu memakai koneksi yang sama.
type dbTx struct {
	conn *sql.Conn
	done bool
}

// beginImmediate membuka transaksi tulis (BEGIN IMMEDIATE) pada koneksi
// khusus milik transaksi ini (AGENTS.md §3).
func beginImmediate(ctx context.Context, db *sql.DB) (*dbTx, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, model.Internal("gagal mengambil koneksi database")
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		_ = conn.Close()
		return nil, model.Internal("gagal memulai transaksi")
	}
	return &dbTx{conn: conn}, nil
}

func (t *dbTx) commit() error {
	if _, err := t.conn.ExecContext(context.Background(), "COMMIT"); err != nil {
		return model.Internal("gagal menyelesaikan transaksi")
	}
	t.done = true
	if err := t.conn.Close(); err != nil {
		return model.Internal("gagal menutup koneksi transaksi")
	}
	return nil
}

func (t *dbTx) rollback() {
	if t.done {
		return
	}
	_, _ = t.conn.ExecContext(context.Background(), "ROLLBACK")
	_ = t.conn.Close()
}

// stockMutation adalah satu perubahan saldo stok beserta baris buku besar
// yang wajib menyertainya.
type stockMutation struct {
	productID       string
	mutationType    string
	referenceID     string // kosong = dibangkitkan dari referencePrefix
	referencePrefix string
	qtyChange       int64
	stockBefore     int64
	stockAfter      int64
	note            string
	newCostPrice    int64 // > 0 = perbarui products.cost_price_per_base
}

// applyStockMutation memperbarui products.current_stock DAN menyisipkan satu
// baris stock_mutations sebagai satu langkah yang tidak bisa dipisah, sehingga
// saldo stok tidak mungkin berubah tanpa jejak di buku besar
// (bussiness-rule.md §2). Keduanya memakai koneksi transaksi yang sama, jadi
// kegagalan di salah satunya digulung balik oleh deferred rollback pemanggil.
func (t *dbTx) applyStockMutation(ctx context.Context, rec stockMutation) error {
	result, err := t.conn.ExecContext(ctx,
		`UPDATE products
		    SET current_stock = ?,
		        cost_price_per_base = CASE WHEN ? > 0 THEN ? ELSE cost_price_per_base END
		  WHERE id = ?`,
		rec.stockAfter, rec.newCostPrice, rec.newCostPrice, rec.productID,
	)
	if err != nil {
		return model.Internal("gagal memperbarui stok produk")
	}

	// foreign_keys=ON sudah mencegah baris ledger menunjuk produk yang tidak
	// ada, tapi jumlah baris tetap diperiksa supaya produk yang hilang
	// ketahuan sebagai 404, bukan diam-diam tidak berubah.
	affected, err := result.RowsAffected()
	if err != nil {
		return model.Internal("gagal memeriksa perubahan stok produk")
	}
	if affected == 0 {
		return model.NotFound("PRODUCT_NOT_FOUND",
			"produk "+rec.productID+" tidak ditemukan")
	}

	mutationID, err := newID("mut_")
	if err != nil {
		return model.Internal("gagal membuat id mutasi")
	}

	referenceID := rec.referenceID
	if referenceID == "" {
		// Skema tidak punya tabel dokumen pembelian/opname, jadi reference_id
		// diisi id unik dokumen mutasi itu sendiri.
		referenceID, err = newID(rec.referencePrefix)
		if err != nil {
			return model.Internal("gagal membuat id referensi mutasi")
		}
	}

	if _, err := t.conn.ExecContext(ctx,
		`INSERT INTO stock_mutations
		   (id, product_id, mutation_type, reference_id, qty_change, stock_before, stock_after, note)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		mutationID, rec.productID, rec.mutationType, referenceID,
		rec.qtyChange, rec.stockBefore, rec.stockAfter, nullableNote(rec.note),
	); err != nil {
		return model.Internal("gagal mencatat mutasi stok")
	}

	return nil
}

func nullableNote(note string) any {
	if note == "" {
		return nil
	}
	return note
}
