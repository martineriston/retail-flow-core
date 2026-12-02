package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/martineriston/retail-flow-core/backend/internal/model"
)

// SaleService menangani transaksi kasir (POS checkout) beserta riwayat
// penjualan. Checkout berjalan dalam satu transaksi BEGIN IMMEDIATE: validasi
// stok, pengurangan saldo, penulisan sales + sale_items, dan pencatatan mutasi
// SALE semuanya commit atau rollback bersama (AGENTS.md §3).
type SaleService struct {
	db *sql.DB
}

// NewSaleService membuat service penjualan baru.
func NewSaleService(db *sql.DB) *SaleService {
	return &SaleService{db: db}
}

// saleLine adalah satu baris keranjang setelah satuan dan harga jualnya
// diselesaikan dari database.
type saleLine struct {
	productID       string
	unitName        string
	qtySold         int64
	unitPrice       int64
	baseQtyDeducted int64
	subtotal        int64
	itemProfit      int64
}

// saleProduct adalah ringkasan per produk: saldo awal, total kebutuhan unit
// dasar dari seluruh baris keranjang, dan saldo akhirnya.
type saleProduct struct {
	id            string
	name          string
	baseUnitName  string
	costPrice     int64
	stockBefore   int64
	baseQtyNeeded int64
	stockAfter    int64
}

// Checkout memproses pembayaran kasir secara atomik.
//
// Urutan kerjanya: validasi bentuk payload → baca produk & satuan → akumulasi
// kebutuhan unit dasar per produk (bussiness-rule.md §3) → validasi stok
// (409 INSUFFICIENT_STOCK) → validasi pembayaran (400 INSUFFICIENT_PAYMENT) →
// tulis sales, sale_items, potong saldo, catat mutasi SALE. Semua pembacaan
// dan penulisan terjadi sebelum satu COMMIT, jadi kegagalan di tahap mana pun
// meninggalkan database persis seperti sebelumnya.
func (s *SaleService) Checkout(ctx context.Context, in model.CheckoutInput) (*model.CheckoutResult, error) {
	for i := range in.Items {
		in.Items[i].ProductID = strings.TrimSpace(in.Items[i].ProductID)
		in.Items[i].UnitName = strings.TrimSpace(in.Items[i].UnitName)
	}

	if err := validateCheckout(&in); err != nil {
		return nil, err
	}

	tx, err := beginImmediate(ctx, s.db)
	if err != nil {
		return nil, err
	}
	defer tx.rollback()

	products, err := loadSaleProducts(ctx, tx, in.Items)
	if err != nil {
		return nil, err
	}

	// --- akumulasi kebutuhan unit dasar dan hitung nilai transaksi ---
	lines := make([]saleLine, 0, len(in.Items))
	var totalAmount, totalProfit int64

	for _, item := range in.Items {
		var conversionRate, sellingPrice int64
		err := tx.conn.QueryRowContext(ctx,
			`SELECT conversion_rate, selling_price
			   FROM product_units
			  WHERE product_id = ? AND unit_name = ?`,
			item.ProductID, item.UnitName,
		).Scan(&conversionRate, &sellingPrice)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.NotFound("UNIT_NOT_FOUND",
				fmt.Sprintf("satuan %s tidak terdaftar pada produk %s", item.UnitName, item.ProductID))
		}
		if err != nil {
			return nil, model.Internal("gagal membaca satuan produk")
		}

		product := products[item.ProductID]

		line := saleLine{
			productID:       item.ProductID,
			unitName:        item.UnitName,
			qtySold:         item.Qty,
			unitPrice:       sellingPrice,
			baseQtyDeducted: item.Qty * conversionRate,
			subtotal:        item.Qty * sellingPrice,
		}
		// item_profit = subtotal - (base_qty_deducted * cost_price_per_base)
		// (bussiness-rule.md §3).
		line.itemProfit = line.subtotal - line.baseQtyDeducted*product.costPrice

		// Produk yang sama boleh muncul di beberapa baris (mis. 1 dus + 2 pcs);
		// kebutuhan unit dasarnya diakumulasi per product_id.
		product.baseQtyNeeded += line.baseQtyDeducted

		totalAmount += line.subtotal
		totalProfit += line.itemProfit
		lines = append(lines, line)
	}

	// --- validasi stok, sebelum satu pun baris ditulis ---
	for _, product := range sortedSaleProducts(products) {
		if product.stockBefore < product.baseQtyNeeded {
			return nil, model.Conflict("INSUFFICIENT_STOCK",
				fmt.Sprintf("Stok %s tidak mencukupi (tersedia: %d %s, diminta: %d %s)",
					product.name, product.stockBefore, product.baseUnitName,
					product.baseQtyNeeded, product.baseUnitName))
		}
	}

	// --- validasi pembayaran ---
	if in.PaidAmount < totalAmount {
		return nil, model.BadRequest("INSUFFICIENT_PAYMENT",
			fmt.Sprintf("pembayaran kurang (total: %d, dibayar: %d)", totalAmount, in.PaidAmount))
	}
	changeAmount := in.PaidAmount - totalAmount

	// --- penulisan ---
	saleID, err := newID("sale_")
	if err != nil {
		return nil, model.Internal("gagal membuat id penjualan")
	}

	invoiceNumber, err := nextInvoiceNumber(ctx, tx, time.Now())
	if err != nil {
		return nil, err
	}

	if _, err := tx.conn.ExecContext(ctx,
		`INSERT INTO sales
		   (id, invoice_number, total_amount, total_profit, paid_amount, change_amount)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		saleID, invoiceNumber, totalAmount, totalProfit, in.PaidAmount, changeAmount,
	); err != nil {
		return nil, model.Internal("gagal menyimpan transaksi penjualan")
	}

	for _, line := range lines {
		itemID, err := newID("sit_")
		if err != nil {
			return nil, model.Internal("gagal membuat id item penjualan")
		}
		if _, err := tx.conn.ExecContext(ctx,
			`INSERT INTO sale_items
			   (id, sale_id, product_id, unit_name, qty_sold, base_qty_deducted, unit_price, subtotal)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			itemID, saleID, line.productID, line.unitName, line.qtySold,
			line.baseQtyDeducted, line.unitPrice, line.subtotal,
		); err != nil {
			return nil, model.Internal("gagal menyimpan item penjualan")
		}
	}

	// Satu baris mutasi SALE per produk (bukan per baris keranjang), karena
	// yang berubah di buku besar adalah saldo produk tersebut.
	for _, product := range sortedSaleProducts(products) {
		product.stockAfter = product.stockBefore - product.baseQtyNeeded
		if err := tx.applyStockMutation(ctx, stockMutation{
			productID:    product.id,
			mutationType: model.MutationSale,
			referenceID:  saleID,
			qtyChange:    -product.baseQtyNeeded,
			stockBefore:  product.stockBefore,
			stockAfter:   product.stockAfter,
			note:         invoiceNumber,
		}); err != nil {
			return nil, err
		}
	}

	if err := tx.commit(); err != nil {
		return nil, err
	}

	return &model.CheckoutResult{
		SaleID:        saleID,
		InvoiceNumber: invoiceNumber,
		TotalAmount:   totalAmount,
		TotalProfit:   totalProfit,
		PaidAmount:    in.PaidAmount,
		ChangeAmount:  changeAmount,
	}, nil
}

// List mengambil riwayat penjualan dari yang terbaru, lengkap dengan itemnya.
func (s *SaleService) List(ctx context.Context) ([]model.Sale, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, invoice_number, total_amount, total_profit, paid_amount,
		        change_amount, COALESCE(created_at, '')
		   FROM sales
		  ORDER BY created_at DESC, rowid DESC`)
	if err != nil {
		return nil, model.Internal("gagal membaca riwayat penjualan")
	}

	// Seluruh baris dibaca habis sebelum query berikutnya: pool dibatasi satu
	// koneksi (SetMaxOpenConns(1)), jadi menahan rows tetap terbuka akan
	// memblokir query item di bawah.
	sales := make([]model.Sale, 0)
	index := make(map[string]int)

	for rows.Next() {
		var sale model.Sale
		if err := rows.Scan(&sale.ID, &sale.InvoiceNumber, &sale.TotalAmount,
			&sale.TotalProfit, &sale.PaidAmount, &sale.ChangeAmount, &sale.CreatedAt); err != nil {
			rows.Close()
			return nil, model.Internal("gagal membaca baris penjualan")
		}
		sale.Items = make([]model.SaleItem, 0)
		index[sale.ID] = len(sales)
		sales = append(sales, sale)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, model.Internal("gagal membaca riwayat penjualan")
	}
	rows.Close()

	if len(sales) == 0 {
		return sales, nil
	}

	if err := attachSaleItems(ctx, s.db, index, sales); err != nil {
		return nil, err
	}

	return sales, nil
}

// Get mengambil satu penjualan beserta itemnya berdasarkan id.
func (s *SaleService) Get(ctx context.Context, id string) (*model.Sale, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, model.NotFound("SALE_NOT_FOUND", "penjualan tidak ditemukan")
	}

	var sale model.Sale
	err := s.db.QueryRowContext(ctx,
		`SELECT id, invoice_number, total_amount, total_profit, paid_amount,
		        change_amount, COALESCE(created_at, '')
		   FROM sales WHERE id = ?`, id,
	).Scan(&sale.ID, &sale.InvoiceNumber, &sale.TotalAmount, &sale.TotalProfit,
		&sale.PaidAmount, &sale.ChangeAmount, &sale.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.NotFound("SALE_NOT_FOUND",
			fmt.Sprintf("penjualan %s tidak ditemukan", id))
	}
	if err != nil {
		return nil, model.Internal("gagal membaca penjualan")
	}

	sale.Items = make([]model.SaleItem, 0)
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, sale_id, product_id, unit_name, qty_sold, base_qty_deducted, unit_price, subtotal
		   FROM sale_items WHERE sale_id = ? ORDER BY rowid ASC`, id)
	if err != nil {
		return nil, model.Internal("gagal membaca item penjualan")
	}
	defer rows.Close()

	for rows.Next() {
		var item model.SaleItem
		var saleID string
		if err := rows.Scan(&item.ID, &saleID, &item.ProductID, &item.UnitName,
			&item.QtySold, &item.BaseQtyDeducted, &item.UnitPrice, &item.Subtotal); err != nil {
			return nil, model.Internal("gagal membaca baris item penjualan")
		}
		sale.Items = append(sale.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, model.Internal("gagal membaca item penjualan")
	}

	return &sale, nil
}

// ---------- pembantu ----------

// loadSaleProducts membaca data produk yang dipakai satu keranjang, sekali per
// product_id, dan melaporkan 404 bila ada produk yang tidak dikenal.
func loadSaleProducts(ctx context.Context, tx *dbTx, items []model.SaleItemInput) (map[string]*saleProduct, error) {
	products := make(map[string]*saleProduct)

	for _, item := range items {
		if _, ok := products[item.ProductID]; ok {
			continue
		}

		product := &saleProduct{id: item.ProductID}
		err := tx.conn.QueryRowContext(ctx,
			`SELECT name, base_unit_name, current_stock, cost_price_per_base
			   FROM products WHERE id = ?`, item.ProductID,
		).Scan(&product.name, &product.baseUnitName, &product.stockBefore, &product.costPrice)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.NotFound("PRODUCT_NOT_FOUND",
				fmt.Sprintf("produk %s tidak ditemukan", item.ProductID))
		}
		if err != nil {
			return nil, model.Internal("gagal membaca produk")
		}

		products[item.ProductID] = product
	}

	return products, nil
}

// sortedSaleProducts mengembalikan produk dalam urutan id yang stabil, supaya
// urutan baris mutasi SALE deterministik (peta Go tidak berurutan).
func sortedSaleProducts(products map[string]*saleProduct) []*saleProduct {
	ids := make([]string, 0, len(products))
	for id := range products {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	sorted := make([]*saleProduct, 0, len(ids))
	for _, id := range ids {
		sorted = append(sorted, products[id])
	}
	return sorted
}

// attachSaleItems melengkapi setiap penjualan dengan baris sale_items-nya.
func attachSaleItems(ctx context.Context, db *sql.DB, index map[string]int, sales []model.Sale) error {
	rows, err := db.QueryContext(ctx,
		`SELECT id, sale_id, product_id, unit_name, qty_sold, base_qty_deducted, unit_price, subtotal
		   FROM sale_items ORDER BY rowid ASC`)
	if err != nil {
		return model.Internal("gagal membaca item penjualan")
	}
	defer rows.Close()

	for rows.Next() {
		var item model.SaleItem
		var saleID string
		if err := rows.Scan(&item.ID, &saleID, &item.ProductID, &item.UnitName,
			&item.QtySold, &item.BaseQtyDeducted, &item.UnitPrice, &item.Subtotal); err != nil {
			return model.Internal("gagal membaca baris item penjualan")
		}
		if at, ok := index[saleID]; ok {
			sales[at].Items = append(sales[at].Items, item)
		}
	}
	if err := rows.Err(); err != nil {
		return model.Internal("gagal membaca item penjualan")
	}

	return nil
}

// nextInvoiceNumber menghasilkan INV-YYYYMMDD-XXXX dengan urutan empat digit
// harian (bussiness-rule.md §3). Dipanggil di dalam transaksi tulis, jadi tidak
// ada dua kasir yang bisa mendapat nomor yang sama.
func nextInvoiceNumber(ctx context.Context, tx *dbTx, now time.Time) (string, error) {
	prefix := "INV-" + now.Format("20060102") + "-"

	var count int64
	if err := tx.conn.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sales WHERE invoice_number LIKE ?`, prefix+"%",
	).Scan(&count); err != nil {
		return "", model.Internal("gagal menghitung nomor invoice")
	}

	sequence := count + 1
	if sequence > 9999 {
		// Kuota urutan harian habis: pakai suffix unik 4 karakter, alternatif
		// yang diizinkan kontrak.
		suffix, err := randomInvoiceSuffix()
		if err != nil {
			return "", model.Internal("gagal membuat suffix invoice")
		}
		return prefix + suffix, nil
	}

	return fmt.Sprintf("%s%04d", prefix, sequence), nil
}

// randomInvoiceSuffix membuat 4 karakter acak dari alfabet tanpa huruf/angka
// yang mudah tertukar.
func randomInvoiceSuffix() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}

	suffix := make([]byte, 4)
	for i, b := range buf {
		suffix[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(suffix), nil
}

// ---------- validasi ----------

func validateCheckout(in *model.CheckoutInput) *model.Error {
	if len(in.Items) == 0 {
		return model.BadRequest("INVALID_REQUEST", "items minimal berisi satu barang")
	}
	if in.PaidAmount < 0 {
		return model.BadRequest("INVALID_REQUEST", "paid_amount tidak boleh negatif")
	}

	for i, item := range in.Items {
		if item.ProductID == "" {
			return model.BadRequest("INVALID_REQUEST",
				fmt.Sprintf("items[%d].product_id wajib diisi", i))
		}
		if item.UnitName == "" {
			return model.BadRequest("INVALID_REQUEST",
				fmt.Sprintf("items[%d].unit_name wajib diisi", i))
		}
		if item.Qty < 1 {
			return model.BadRequest("INVALID_REQUEST",
				fmt.Sprintf("items[%d].qty minimal 1", i))
		}
	}

	return nil
}
