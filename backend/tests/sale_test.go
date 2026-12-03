package tests

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// ---------- helpers ----------

type cartItem struct {
	ProductID string
	UnitName  string
	Qty       int64
}

// cartJSON menyusun payload POST /api/sales.
func cartJSON(paidAmount int64, items ...cartItem) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		lines = append(lines, fmt.Sprintf(
			`{"product_id": %q, "unit_name": %q, "qty": %d}`,
			item.ProductID, item.UnitName, item.Qty))
	}
	return fmt.Sprintf(`{"paid_amount": %d, "items": [%s]}`, paidAmount, strings.Join(lines, ", "))
}

func checkout(t *testing.T, router http.Handler, paidAmount int64, items ...cartItem) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, router, http.MethodPost, "/api/sales", cartJSON(paidAmount, items...))
}

// seedStockedProduct membuat produk uji lalu menambah stoknya lewat
// POST /api/stock/purchase, sehingga checkout punya saldo untuk dijual.
func seedStockedProduct(t *testing.T, router http.Handler, sku string, costPricePerBase int64, purchaseUnit string, purchaseQty int64) string {
	t.Helper()

	productID := seedProduct(t, router, sku, costPricePerBase)

	payload := fmt.Sprintf(`{"product_id": %q, "unit_name": %q, "qty": %d}`,
		productID, purchaseUnit, purchaseQty)
	rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("seed stok %s gagal: status %d (body: %s)", sku, rec.Code, rec.Body.String())
	}

	return productID
}

func tableCount(t *testing.T, db *sql.DB, table string) int64 {
	t.Helper()
	var count int64
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatalf("hitung baris %s: %v", table, err)
	}
	return count
}

func strField(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	raw, ok := m[key]
	if !ok {
		t.Fatalf("field %q tidak ada di response: %v", key, m)
	}
	s, ok := raw.(string)
	if !ok {
		t.Fatalf("field %q bukan string: %v", key, raw)
	}
	return s
}

// itemsOf membaca array "items" pada response penjualan.
func itemsOf(t *testing.T, m map[string]any) []map[string]any {
	t.Helper()
	raw, ok := m["items"]
	if !ok {
		t.Fatalf("field \"items\" tidak ada di response: %v", m)
	}
	list, ok := raw.([]any)
	if !ok {
		t.Fatalf("field \"items\" bukan array: %v", raw)
	}
	items := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		obj, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("item bukan objek: %v", entry)
		}
		items = append(items, obj)
	}
	return items
}

var invoicePattern = regexp.MustCompile(`^INV-\d{8}-\d{4}$`)

// ---------- POST /api/sales ----------

func TestCheckoutSingleUnitRecordsSaleLedgerAndStock(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedStockedProduct(t, router, "SALE-A", 2700, "dus", 2) // stok 80

	rec := checkout(t, router, 150000, cartItem{productID, "dus", 1})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, ingin 201 (body: %s)", rec.Code, rec.Body.String())
	}

	body := decodeMap(t, rec)
	saleID := strField(t, body, "sale_id")
	invoice := strField(t, body, "invoice_number")

	if saleID == "" {
		t.Fatal("sale_id kosong")
	}
	if !invoicePattern.MatchString(invoice) {
		t.Fatalf("invoice_number %q tidak sesuai format INV-YYYYMMDD-XXXX", invoice)
	}
	if got := numField(t, body, "total_amount"); got != 128000 {
		t.Fatalf("total_amount = %d, ingin 128000", got)
	}
	if got := numField(t, body, "total_profit"); got != 20000 {
		t.Fatalf("total_profit = %d, ingin 20000", got)
	}
	if got := numField(t, body, "paid_amount"); got != 150000 {
		t.Fatalf("paid_amount = %d, ingin 150000", got)
	}
	if got := numField(t, body, "change_amount"); got != 22000 {
		t.Fatalf("change_amount = %d, ingin 22000", got)
	}

	if got := stockOf(t, db, productID); got != 40 {
		t.Fatalf("current_stock = %d, ingin 40 (80 - 40)", got)
	}
	if got := tableCount(t, db, "sales"); got != 1 {
		t.Fatalf("jumlah baris sales = %d, ingin 1", got)
	}
	if got := tableCount(t, db, "sale_items"); got != 1 {
		t.Fatalf("jumlah baris sale_items = %d, ingin 1", got)
	}

	mutations := fetchMutations(t, db)
	if len(mutations) != 2 {
		t.Fatalf("jumlah mutasi = %d, ingin 2 (PURCHASE + SALE)", len(mutations))
	}

	sale := mutations[1]
	if sale.MutationType != "SALE" {
		t.Fatalf("mutation_type = %q, ingin SALE", sale.MutationType)
	}
	if sale.QtyChange != -40 || sale.StockBefore != 80 || sale.StockAfter != 40 {
		t.Fatalf("mutasi SALE = %+v, ingin qty_change -40, before 80, after 40", sale)
	}
	if sale.ReferenceID != saleID {
		t.Fatalf("reference_id = %q, ingin sale_id %q", sale.ReferenceID, saleID)
	}
	if sale.Note != invoice {
		t.Fatalf("note = %q, ingin invoice_number %q", sale.Note, invoice)
	}
}

// TestCheckoutAccumulatesBaseQtyAcrossUnits memakai angka pada contoh
// specs/api-contract.md §3: 1 dus + 2 pcs dalam satu keranjang.
func TestCheckoutAccumulatesBaseQtyAcrossUnits(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedStockedProduct(t, router, "SALE-B", 2700, "dus", 2) // stok 80

	rec := checkout(t, router, 150000,
		cartItem{productID, "dus", 1},
		cartItem{productID, "pcs", 2},
	)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, ingin 201 (body: %s)", rec.Code, rec.Body.String())
	}

	body := decodeMap(t, rec)
	if got := numField(t, body, "total_amount"); got != 135000 {
		t.Fatalf("total_amount = %d, ingin 135000", got)
	}
	if got := numField(t, body, "total_profit"); got != 21600 {
		t.Fatalf("total_profit = %d, ingin 21600", got)
	}
	if got := numField(t, body, "change_amount"); got != 15000 {
		t.Fatalf("change_amount = %d, ingin 15000", got)
	}

	// 1 dus (40) + 2 pcs (2) = 42 unit dasar dipotong sekaligus.
	if got := stockOf(t, db, productID); got != 38 {
		t.Fatalf("current_stock = %d, ingin 38 (80 - 42)", got)
	}
	if got := tableCount(t, db, "sale_items"); got != 2 {
		t.Fatalf("jumlah baris sale_items = %d, ingin 2 (keranjang multi-satuan)", got)
	}

	// Kebutuhan dua baris keranjang digabung jadi satu baris mutasi SALE.
	saleRows := 0
	for _, m := range fetchMutations(t, db) {
		if m.MutationType != "SALE" {
			continue
		}
		saleRows++
		if m.QtyChange != -42 {
			t.Fatalf("qty_change mutasi SALE = %d, ingin -42", m.QtyChange)
		}
	}
	if saleRows != 1 {
		t.Fatalf("jumlah mutasi SALE = %d, ingin 1", saleRows)
	}
}

func TestCheckoutDeductsStockAndLedgerPerProduct(t *testing.T) {
	router, db := newTestServer(t)

	first := seedStockedProduct(t, router, "SALE-C1", 1000, "pcs", 10)
	second := seedStockedProduct(t, router, "SALE-C2", 1500, "pcs", 10)
	third := seedStockedProduct(t, router, "SALE-C3", 2000, "pcs", 10)

	rec := checkout(t, router, 20000,
		cartItem{first, "pcs", 1},
		cartItem{second, "pcs", 1},
		cartItem{third, "pcs", 1},
	)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, ingin 201 (body: %s)", rec.Code, rec.Body.String())
	}

	for _, id := range []string{first, second, third} {
		if got := stockOf(t, db, id); got != 9 {
			t.Fatalf("current_stock %s = %d, ingin 9", id, got)
		}
	}

	saleRows := 0
	for _, m := range fetchMutations(t, db) {
		if m.MutationType == "SALE" {
			saleRows++
			if m.QtyChange != -1 {
				t.Fatalf("qty_change mutasi SALE = %d, ingin -1", m.QtyChange)
			}
		}
	}
	if saleRows != 3 {
		t.Fatalf("jumlah mutasi SALE = %d, ingin 3 (satu per produk)", saleRows)
	}
	if got := tableCount(t, db, "sale_items"); got != 3 {
		t.Fatalf("jumlah baris sale_items = %d, ingin 3", got)
	}
}

func TestCheckoutRejectsInsufficientStockAndRollsBackEverything(t *testing.T) {
	router, db := newTestServer(t)

	enough := seedStockedProduct(t, router, "SALE-D1", 1000, "pcs", 10)
	scarce := seedStockedProduct(t, router, "SALE-D2", 1000, "pcs", 1)

	mutationsBefore := tableCount(t, db, "stock_mutations")

	rec := checkout(t, router, 100000,
		cartItem{enough, "pcs", 5},
		cartItem{scarce, "pcs", 5},
	)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, ingin 409 (body: %s)", rec.Code, rec.Body.String())
	}

	code, message := decodeError(t, rec)
	if code != "INSUFFICIENT_STOCK" {
		t.Fatalf("error = %q, ingin INSUFFICIENT_STOCK", code)
	}
	if !strings.Contains(message, "SALE-D2") {
		t.Fatalf("message = %q, ingin menyebut produk yang stoknya kurang (SALE-D2)", message)
	}
	if !strings.Contains(message, "tersedia: 1") || !strings.Contains(message, "diminta: 5") {
		t.Fatalf("message = %q, ingin memuat jumlah tersedia dan diminta", message)
	}

	// Seluruh transaksi harus hilang tanpa jejak.
	if got := stockOf(t, db, enough); got != 10 {
		t.Fatalf("stok produk pertama = %d, ingin tetap 10", got)
	}
	if got := stockOf(t, db, scarce); got != 1 {
		t.Fatalf("stok produk kedua = %d, ingin tetap 1", got)
	}
	if got := tableCount(t, db, "sales"); got != 0 {
		t.Fatalf("jumlah baris sales = %d, ingin 0", got)
	}
	if got := tableCount(t, db, "sale_items"); got != 0 {
		t.Fatalf("jumlah baris sale_items = %d, ingin 0", got)
	}
	if got := tableCount(t, db, "stock_mutations"); got != mutationsBefore {
		t.Fatalf("jumlah mutasi = %d, ingin tetap %d", got, mutationsBefore)
	}
}

func TestCheckoutRejectsInsufficientPayment(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedStockedProduct(t, router, "SALE-E", 2700, "dus", 2) // stok 80

	rec := checkout(t, router, 100000, cartItem{productID, "dus", 1}) // butuh 128000
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, ingin 400 (body: %s)", rec.Code, rec.Body.String())
	}

	code, message := decodeError(t, rec)
	if code != "INSUFFICIENT_PAYMENT" {
		t.Fatalf("error = %q, ingin INSUFFICIENT_PAYMENT", code)
	}
	if !strings.Contains(message, "128000") || !strings.Contains(message, "100000") {
		t.Fatalf("message = %q, ingin memuat total dan nilai bayar", message)
	}

	if got := stockOf(t, db, productID); got != 80 {
		t.Fatalf("current_stock = %d, ingin tetap 80", got)
	}
	if got := tableCount(t, db, "sales"); got != 0 {
		t.Fatalf("jumlah baris sales = %d, ingin 0", got)
	}
	if got := tableCount(t, db, "stock_mutations"); got != 1 {
		t.Fatalf("jumlah mutasi = %d, ingin 1 (hanya PURCHASE seed)", got)
	}
}

// TestCheckoutValidatesStockBeforePayment memastikan urutan validasi sesuai
// Issue: stok diperiksa lebih dulu, jadi keranjang yang stoknya kurang dan
// uangnya juga kurang dilaporkan sebagai 409, bukan 400.
func TestCheckoutValidatesStockBeforePayment(t *testing.T) {
	router, db := newTestServer(t)

	empty := seedProduct(t, router, "SALE-F", 1000) // stok 0, belum pernah dibeli

	rec := checkout(t, router, 0, cartItem{empty, "pcs", 1})
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, ingin 409 (body: %s)", rec.Code, rec.Body.String())
	}
	if code, _ := decodeError(t, rec); code != "INSUFFICIENT_STOCK" {
		t.Fatalf("error = %q, ingin INSUFFICIENT_STOCK", code)
	}
	if got := tableCount(t, db, "sales"); got != 0 {
		t.Fatalf("jumlah baris sales = %d, ingin 0", got)
	}
}

func TestCheckoutAllowsSellingEntireStockDownToZero(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedStockedProduct(t, router, "SALE-G", 2700, "dus", 1) // stok 40

	rec := checkout(t, router, 128000, cartItem{productID, "dus", 1})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, ingin 201 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := stockOf(t, db, productID); got != 0 {
		t.Fatalf("current_stock = %d, ingin 0 (stok habis persis)", got)
	}

	// Satu unit dasar lagi tidak boleh lolos.
	rec = checkout(t, router, 128000, cartItem{productID, "pcs", 1})
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, ingin 409 saat stok sudah habis", rec.Code)
	}
}

func TestCheckoutProductNotFound(t *testing.T) {
	router, db := newTestServer(t)

	rec := checkout(t, router, 100000, cartItem{"prod_tidak_ada", "pcs", 1})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, ingin 404 (body: %s)", rec.Code, rec.Body.String())
	}
	if code, _ := decodeError(t, rec); code != "PRODUCT_NOT_FOUND" {
		t.Fatalf("error = %q, ingin PRODUCT_NOT_FOUND", code)
	}
	if got := tableCount(t, db, "sales"); got != 0 {
		t.Fatalf("jumlah baris sales = %d, ingin 0", got)
	}
}

func TestCheckoutUnitNotFound(t *testing.T) {
	router, _ := newTestServer(t)
	productID := seedStockedProduct(t, router, "SALE-H", 1000, "pcs", 10)

	rec := checkout(t, router, 100000, cartItem{productID, "karton", 1})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, ingin 404 (body: %s)", rec.Code, rec.Body.String())
	}
	if code, _ := decodeError(t, rec); code != "UNIT_NOT_FOUND" {
		t.Fatalf("error = %q, ingin UNIT_NOT_FOUND", code)
	}
}

func TestCheckoutValidationErrors(t *testing.T) {
	router, _ := newTestServer(t)

	cases := []struct {
		name string
		body string
	}{
		{"body kosong", `{}`},
		{"items kosong", `{"paid_amount": 10000, "items": []}`},
		{"product_id kosong", `{"paid_amount": 10000, "items": [{"product_id": "", "unit_name": "pcs", "qty": 1}]}`},
		{"unit_name kosong", `{"paid_amount": 10000, "items": [{"product_id": "prod_x", "unit_name": "", "qty": 1}]}`},
		{"qty nol", `{"paid_amount": 10000, "items": [{"product_id": "prod_x", "unit_name": "pcs", "qty": 0}]}`},
		{"qty negatif", `{"paid_amount": 10000, "items": [{"product_id": "prod_x", "unit_name": "pcs", "qty": -3}]}`},
		{"paid_amount negatif", `{"paid_amount": -1, "items": [{"product_id": "prod_x", "unit_name": "pcs", "qty": 1}]}`},
		{"json rusak", `{"paid_amount": 10000, "items": [`},
		{"dua objek json", `{"paid_amount": 10000, "items": []}{"paid_amount": 1}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSON(t, router, http.MethodPost, "/api/sales", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, ingin 400 (body: %s)", rec.Code, rec.Body.String())
			}
			if code, _ := decodeError(t, rec); code != "INVALID_REQUEST" {
				t.Fatalf("error = %q, ingin INVALID_REQUEST", code)
			}
		})
	}
}

func TestCheckoutInvoiceNumberSequencePerDay(t *testing.T) {
	router, _ := newTestServer(t)
	productID := seedStockedProduct(t, router, "SALE-I", 1000, "pcs", 100)

	first := checkout(t, router, 10000, cartItem{productID, "pcs", 1})
	second := checkout(t, router, 10000, cartItem{productID, "pcs", 1})

	if first.Code != http.StatusCreated || second.Code != http.StatusCreated {
		t.Fatalf("checkout gagal: %d dan %d", first.Code, second.Code)
	}

	firstInvoice := strField(t, decodeMap(t, first), "invoice_number")
	secondInvoice := strField(t, decodeMap(t, second), "invoice_number")

	if !invoicePattern.MatchString(firstInvoice) || !invoicePattern.MatchString(secondInvoice) {
		t.Fatalf("format invoice tidak sesuai: %q dan %q", firstInvoice, secondInvoice)
	}
	if firstInvoice == secondInvoice {
		t.Fatalf("dua penjualan mendapat invoice_number sama: %q", firstInvoice)
	}
	if !strings.HasSuffix(firstInvoice, "0001") {
		t.Fatalf("invoice pertama = %q, ingin berakhir 0001", firstInvoice)
	}
	if !strings.HasSuffix(secondInvoice, "0002") {
		t.Fatalf("invoice kedua = %q, ingin berakhir 0002", secondInvoice)
	}
	if firstInvoice[:12] != secondInvoice[:12] {
		t.Fatalf("prefiks tanggal berbeda: %q vs %q", firstInvoice, secondInvoice)
	}
}

// TestCheckoutUsesCostPriceAtTimeOfSale memastikan profit memakai harga modal
// terbaru, termasuk setelah barang masuk menaikkan cost_price_per_base.
func TestCheckoutUsesCostPriceAtTimeOfSale(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "SALE-J", 2700)

	rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", fmt.Sprintf(
		`{"product_id": %q, "unit_name": "pcs", "qty": 5, "new_cost_price_per_base": 3000}`, productID))
	if rec.Code != http.StatusOK {
		t.Fatalf("purchase gagal: status %d (body: %s)", rec.Code, rec.Body.String())
	}
	if got := costOf(t, db, productID); got != 3000 {
		t.Fatalf("cost_price_per_base = %d, ingin 3000", got)
	}

	// Harga jual pcs 3500, modal 3000 -> profit 500 per unit.
	sale := checkout(t, router, 3500, cartItem{productID, "pcs", 1})
	if sale.Code != http.StatusCreated {
		t.Fatalf("status = %d, ingin 201 (body: %s)", sale.Code, sale.Body.String())
	}

	body := decodeMap(t, sale)
	if got := numField(t, body, "total_amount"); got != 3500 {
		t.Fatalf("total_amount = %d, ingin 3500", got)
	}
	if got := numField(t, body, "total_profit"); got != 500 {
		t.Fatalf("total_profit = %d, ingin 500 (3500 - 3000)", got)
	}
	if got := numField(t, body, "change_amount"); got != 0 {
		t.Fatalf("change_amount = %d, ingin 0 (bayar pas)", got)
	}
}

// TestSaleLedgerInvariantAndStockConsistency memverifikasi buku besar setelah
// checkout: setiap baris memenuhi stock_before + qty_change == stock_after dan
// saldo terakhir tiap produk sama dengan products.current_stock.
func TestSaleLedgerInvariantAndStockConsistency(t *testing.T) {
	router, db := newTestServer(t)

	first := seedStockedProduct(t, router, "SALE-K1", 1000, "pcs", 30)
	second := seedStockedProduct(t, router, "SALE-K2", 1000, "dus", 2)

	rec := checkout(t, router, 300000,
		cartItem{first, "pcs", 4},
		cartItem{second, "dus", 1},
		cartItem{second, "pcs", 2},
	)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, ingin 201 (body: %s)", rec.Code, rec.Body.String())
	}
	saleID := strField(t, decodeMap(t, rec), "sale_id")

	lastStock := make(map[string]int64)
	for _, m := range fetchMutations(t, db) {
		if m.StockBefore+m.QtyChange != m.StockAfter {
			t.Fatalf("invariant buku besar rusak: %+v", m)
		}
		if previous, ok := lastStock[m.ProductID]; ok && previous != m.StockBefore {
			t.Fatalf("rantai saldo %s putus: sebelumnya %d, sebelum mutasi %d",
				m.ProductID, previous, m.StockBefore)
		}
		lastStock[m.ProductID] = m.StockAfter

		if m.MutationType == "SALE" && m.ReferenceID != saleID {
			t.Fatalf("reference_id mutasi SALE = %q, ingin sale_id %q", m.ReferenceID, saleID)
		}
	}

	for productID, expected := range map[string]int64{first: 26, second: 38} {
		if got := stockOf(t, db, productID); got != expected {
			t.Fatalf("current_stock %s = %d, ingin %d", productID, got, expected)
		}
		if got := lastStock[productID]; got != expected {
			t.Fatalf("saldo terakhir buku besar %s = %d, ingin %d", productID, got, expected)
		}
	}
}

// ---------- GET /api/sales & GET /api/sales/{id} ----------

func TestListSalesEmptyReturnsJSONArray(t *testing.T) {
	router, _ := newTestServer(t)

	rec := doJSON(t, router, http.MethodGet, "/api/sales", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "[]" {
		t.Fatalf("body = %q, ingin [] (array kosong, bukan null)", body)
	}
}

func TestListSalesNewestFirstWithItems(t *testing.T) {
	router, _ := newTestServer(t)
	productID := seedStockedProduct(t, router, "SALE-L", 1000, "pcs", 100)

	first := checkout(t, router, 10000, cartItem{productID, "pcs", 1})
	second := checkout(t, router, 10000, cartItem{productID, "pcs", 2})
	if first.Code != http.StatusCreated || second.Code != http.StatusCreated {
		t.Fatalf("checkout gagal: %d dan %d", first.Code, second.Code)
	}
	newestInvoice := strField(t, decodeMap(t, second), "invoice_number")

	rec := doJSON(t, router, http.MethodGet, "/api/sales", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	sales := decodeList(t, rec)
	if len(sales) != 2 {
		t.Fatalf("jumlah penjualan = %d, ingin 2", len(sales))
	}
	if got := strField(t, sales[0], "invoice_number"); got != newestInvoice {
		t.Fatalf("penjualan terbaru = %q, ingin %q di urutan pertama", got, newestInvoice)
	}

	for i, sale := range sales {
		if numField(t, sale, "total_amount") <= 0 {
			t.Fatalf("penjualan ke-%d total_amount tidak positif: %v", i, sale)
		}
		items := itemsOf(t, sale)
		if len(items) != 1 {
			t.Fatalf("penjualan ke-%d punya %d item, ingin 1", i, len(items))
		}
		// Urutan terbaru dulu: penjualan qty 2 muncul sebelum penjualan qty 1.
		expectedBaseQty := int64(len(sales) - i)
		if got := numField(t, items[0], "base_qty_deducted"); got != expectedBaseQty {
			t.Fatalf("base_qty_deducted penjualan ke-%d = %d, ingin %d", i, got, expectedBaseQty)
		}
	}
}

func TestGetSaleByIDReturnsTotalsAndItems(t *testing.T) {
	router, _ := newTestServer(t)
	productID := seedStockedProduct(t, router, "SALE-M", 2700, "dus", 2)

	created := checkout(t, router, 150000,
		cartItem{productID, "dus", 1},
		cartItem{productID, "pcs", 2},
	)
	if created.Code != http.StatusCreated {
		t.Fatalf("checkout gagal: status %d (body: %s)", created.Code, created.Body.String())
	}
	createdBody := decodeMap(t, created)
	saleID := strField(t, createdBody, "sale_id")

	rec := doJSON(t, router, http.MethodGet, "/api/sales/"+saleID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	sale := decodeMap(t, rec)
	if got := strField(t, sale, "id"); got != saleID {
		t.Fatalf("id = %q, ingin %q", got, saleID)
	}
	if got := strField(t, sale, "invoice_number"); got != strField(t, createdBody, "invoice_number") {
		t.Fatalf("invoice_number berbeda antara checkout dan detail")
	}
	for _, field := range []string{"total_amount", "total_profit", "paid_amount", "change_amount"} {
		if numField(t, sale, field) != numField(t, createdBody, field) {
			t.Fatalf("field %s berbeda antara checkout dan detail", field)
		}
	}
	if got := strField(t, sale, "created_at"); got == "" {
		t.Fatal("created_at kosong pada detail penjualan")
	}

	items := itemsOf(t, sale)
	if len(items) != 2 {
		t.Fatalf("jumlah item = %d, ingin 2", len(items))
	}
	for _, item := range items {
		for _, field := range []string{"id", "product_id", "unit_name"} {
			if strField(t, item, field) == "" {
				t.Fatalf("field %s kosong pada item: %v", field, item)
			}
		}
		if numField(t, item, "qty_sold") < 1 {
			t.Fatalf("qty_sold tidak positif: %v", item)
		}
		if got := numField(t, item, "unit_price") * numField(t, item, "qty_sold"); got != numField(t, item, "subtotal") {
			t.Fatalf("subtotal tidak sesuai unit_price * qty_sold: %v", item)
		}
	}
}

func TestGetSaleByIDNotFound(t *testing.T) {
	router, _ := newTestServer(t)

	rec := doJSON(t, router, http.MethodGet, "/api/sales/sale_tidak_ada", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, ingin 404 (body: %s)", rec.Code, rec.Body.String())
	}
	if code, _ := decodeError(t, rec); code != "SALE_NOT_FOUND" {
		t.Fatalf("error = %q, ingin SALE_NOT_FOUND", code)
	}
}

func TestUnknownSaleEndpointReturns404(t *testing.T) {
	router, _ := newTestServer(t)

	for _, path := range []string{"/api/sales/", "/api/sales/a/b"} {
		rec := doJSON(t, router, http.MethodGet, path, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, ingin 404", path, rec.Code)
		}
		if code, _ := decodeError(t, rec); code != "NOT_FOUND" {
			t.Fatalf("%s: error = %q, ingin NOT_FOUND", path, code)
		}
	}
}

func TestSalesEndpointsRejectUnsupportedMethod(t *testing.T) {
	router, _ := newTestServer(t)

	rec := doJSON(t, router, http.MethodPut, "/api/sales", `{}`)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT /api/sales: status = %d, ingin 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "GET, POST" {
		t.Fatalf("PUT /api/sales: Allow = %q, ingin \"GET, POST\"", got)
	}
	if code, _ := decodeError(t, rec); code != "METHOD_NOT_ALLOWED" {
		t.Fatalf("PUT /api/sales: error = %q, ingin METHOD_NOT_ALLOWED", code)
	}

	rec = doJSON(t, router, http.MethodPost, "/api/sales/sale_x", `{}`)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/sales/{id}: status = %d, ingin 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "GET" {
		t.Fatalf("POST /api/sales/{id}: Allow = %q, ingin \"GET\"", got)
	}
}
