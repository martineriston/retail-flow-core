package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/martineriston/retail-flow-core/backend/internal/model"
)

// StockService menangani mutasi stok (barang masuk & opname) beserta
// buku besar mutasi. Semua mutasi berjalan atomik: perubahan
// products.current_stock dan penyisipan baris stock_mutations berada
// dalam satu transaksi BEGIN IMMEDIATE (AGENTS.md §3).
type StockService struct {
	db *sql.DB
}

// NewStockService membuat service stok baru.
func NewStockService(db *sql.DB) *StockService {
	return &StockService{db: db}
}

// Purchase mencatat barang masuk dari supplier berdasarkan satuan pembelian,
// mengonversinya ke satuan dasar, lalu mencatat mutasi PURCHASE.
func (s *StockService) Purchase(ctx context.Context, in model.PurchaseInput) (*model.PurchaseResult, error) {
	in.ProductID = strings.TrimSpace(in.ProductID)
	in.UnitName = strings.TrimSpace(in.UnitName)
	in.Note = strings.TrimSpace(in.Note)

	if err := validatePurchase(&in); err != nil {
		return nil, err
	}

	tx, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.rollback()

	var stockBefore int64
	err = tx.conn.QueryRowContext(ctx,
		`SELECT current_stock FROM products WHERE id = ?`, in.ProductID,
	).Scan(&stockBefore)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.NotFound("PRODUCT_NOT_FOUND",
			fmt.Sprintf("produk %s tidak ditemukan", in.ProductID))
	}
	if err != nil {
		return nil, model.Internal("gagal membaca produk")
	}

	var conversionRate int64
	err = tx.conn.QueryRowContext(ctx,
		`SELECT conversion_rate FROM product_units WHERE product_id = ? AND unit_name = ?`,
		in.ProductID, in.UnitName,
	).Scan(&conversionRate)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.NotFound("UNIT_NOT_FOUND",
			fmt.Sprintf("satuan %s tidak terdaftar pada produk %s", in.UnitName, in.ProductID))
	}
	if err != nil {
		return nil, model.Internal("gagal membaca satuan produk")
	}

	// base_qty_added = qty * conversion_rate (bussiness-rule.md §1).
	baseQtyAdded := in.Qty * conversionRate
	stockAfter := stockBefore + baseQtyAdded

	// cost_price_per_base hanya diperbarui bila nilai baru > 0.
	if _, err := tx.conn.ExecContext(ctx,
		`UPDATE products
		    SET current_stock = ?,
		        cost_price_per_base = CASE WHEN ? > 0 THEN ? ELSE cost_price_per_base END
		  WHERE id = ?`,
		stockAfter, in.NewCostPricePerBase, in.NewCostPricePerBase, in.ProductID,
	); err != nil {
		return nil, model.Internal("gagal memperbarui stok produk")
	}

	if err := tx.recordMutation(ctx, mutationRecord{
		productID:       in.ProductID,
		mutationType:    model.MutationPurchase,
		referencePrefix: "pur_",
		qtyChange:       baseQtyAdded,
		stockBefore:     stockBefore,
		stockAfter:      stockAfter,
		note:            in.Note,
	}); err != nil {
		return nil, err
	}

	if err := tx.commit(); err != nil {
		return nil, err
	}

	return &model.PurchaseResult{
		ProductID:    in.ProductID,
		BaseQtyAdded: baseQtyAdded,
		StockBefore:  stockBefore,
		StockAfter:   stockAfter,
	}, nil
}

// Opname menyesuaikan saldo sistem dengan hasil hitung fisik dan mencatat
// mutasi OPNAME_ADJUSTMENT. Mutasi tetap dicatat walau selisihnya nol,
// supaya jejak audit pelaksanaan opname tidak hilang.
func (s *StockService) Opname(ctx context.Context, in model.OpnameInput) (*model.OpnameResult, error) {
	in.ProductID = strings.TrimSpace(in.ProductID)
	in.Note = strings.TrimSpace(in.Note)

	if err := validateOpname(&in); err != nil {
		return nil, err
	}

	tx, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.rollback()

	var stockBefore, costPricePerBase int64
	err = tx.conn.QueryRowContext(ctx,
		`SELECT current_stock, cost_price_per_base FROM products WHERE id = ?`, in.ProductID,
	).Scan(&stockBefore, &costPricePerBase)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.NotFound("PRODUCT_NOT_FOUND",
			fmt.Sprintf("produk %s tidak ditemukan", in.ProductID))
	}
	if err != nil {
		return nil, model.Internal("gagal membaca produk")
	}

	// discrepancy_qty = physical_base_qty - stock_before (bussiness-rule.md §4).
	discrepancyQty := in.PhysicalBaseQty - stockBefore
	discrepancyValue := discrepancyQty * costPricePerBase

	if _, err := tx.conn.ExecContext(ctx,
		`UPDATE products SET current_stock = ? WHERE id = ?`,
		in.PhysicalBaseQty, in.ProductID,
	); err != nil {
		return nil, model.Internal("gagal memperbarui stok produk")
	}

	if err := tx.recordMutation(ctx, mutationRecord{
		productID:       in.ProductID,
		mutationType:    model.MutationOpnameAdjustment,
		referencePrefix: "opn_",
		qtyChange:       discrepancyQty,
		stockBefore:     stockBefore,
		stockAfter:      in.PhysicalBaseQty,
		note:            in.Note,
	}); err != nil {
		return nil, err
	}

	if err := tx.commit(); err != nil {
		return nil, err
	}

	return &model.OpnameResult{
		ProductID:        in.ProductID,
		StockBefore:      stockBefore,
		StockAfter:       in.PhysicalBaseQty,
		DiscrepancyQty:   discrepancyQty,
		DiscrepancyValue: discrepancyValue,
	}, nil
}

// ListMutations mengambil riwayat buku besar mutasi stok dari yang terbaru.
// productID kosong berarti tanpa filter.
func (s *StockService) ListMutations(ctx context.Context, productID string) ([]model.StockMutation, error) {
	productID = strings.TrimSpace(productID)

	query := `SELECT id, product_id, mutation_type, reference_id, qty_change,
	                 stock_before, stock_after, COALESCE(note, ''), COALESCE(created_at, '')
	            FROM stock_mutations`
	args := make([]any, 0, 1)

	if productID != "" {
		query += ` WHERE product_id = ?`
		args = append(args, productID)
	}

	// created_at hanya presisi detik, jadi rowid dipakai sebagai tie-breaker
	// agar urutan "terbaru dulu" tetap deterministik.
	query += ` ORDER BY created_at DESC, rowid DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, model.Internal("gagal membaca riwayat mutasi stok")
	}
	defer rows.Close()

	mutations := make([]model.StockMutation, 0)
	for rows.Next() {
		var m model.StockMutation
		if err := rows.Scan(&m.ID, &m.ProductID, &m.MutationType, &m.ReferenceID,
			&m.QtyChange, &m.StockBefore, &m.StockAfter, &m.Note, &m.CreatedAt); err != nil {
			return nil, model.Internal("gagal membaca baris mutasi stok")
		}
		mutations = append(mutations, m)
	}
	if err := rows.Err(); err != nil {
		return nil, model.Internal("gagal membaca riwayat mutasi stok")
	}

	return mutations, nil
}

// ---------- transaksi ----------

// stockTx membungkus satu transaksi tulis beserta koneksinya, supaya
// BEGIN IMMEDIATE, COMMIT, dan ROLLBACK selalu memakai koneksi yang sama.
type stockTx struct {
	conn *sql.Conn
	done bool
}

func (s *StockService) begin(ctx context.Context) (*stockTx, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, model.Internal("gagal mengambil koneksi database")
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		_ = conn.Close()
		return nil, model.Internal("gagal memulai transaksi")
	}
	return &stockTx{conn: conn}, nil
}

func (t *stockTx) commit() error {
	if _, err := t.conn.ExecContext(context.Background(), "COMMIT"); err != nil {
		return model.Internal("gagal menyelesaikan transaksi")
	}
	t.done = true
	if err := t.conn.Close(); err != nil {
		return model.Internal("gagal menutup koneksi transaksi")
	}
	return nil
}

func (t *stockTx) rollback() {
	if t.done {
		return
	}
	_, _ = t.conn.ExecContext(context.Background(), "ROLLBACK")
	_ = t.conn.Close()
}

type mutationRecord struct {
	productID       string
	mutationType    string
	referencePrefix string
	qtyChange       int64
	stockBefore     int64
	stockAfter      int64
	note            string
}

func (t *stockTx) recordMutation(ctx context.Context, rec mutationRecord) error {
	mutationID, err := newID("mut_")
	if err != nil {
		return model.Internal("gagal membuat id mutasi")
	}

	// Skema tidak punya tabel dokumen pembelian/opname, jadi reference_id
	// diisi id unik dokumen mutasi ini sendiri.
	referenceID, err := newID(rec.referencePrefix)
	if err != nil {
		return model.Internal("gagal membuat id referensi mutasi")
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

// ---------- validasi ----------

func validatePurchase(in *model.PurchaseInput) *model.Error {
	if in.ProductID == "" {
		return model.BadRequest("INVALID_REQUEST", "product_id wajib diisi")
	}
	if in.UnitName == "" {
		return model.BadRequest("INVALID_REQUEST", "unit_name wajib diisi")
	}
	if in.Qty < 1 {
		return model.BadRequest("INVALID_REQUEST", "qty minimal 1")
	}
	if in.NewCostPricePerBase < 0 {
		return model.BadRequest("INVALID_REQUEST", "new_cost_price_per_base tidak boleh negatif")
	}
	return nil
}

func validateOpname(in *model.OpnameInput) *model.Error {
	if in.ProductID == "" {
		return model.BadRequest("INVALID_REQUEST", "product_id wajib diisi")
	}
	if in.PhysicalBaseQty < 0 {
		return model.BadRequest("INVALID_REQUEST", "physical_base_qty minimal 0")
	}
	return nil
}
