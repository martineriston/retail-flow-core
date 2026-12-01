package tests

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ---------- helpers ----------

// seedProduct membuat satu produk uji (pcs rate 1, dus rate 40) dan
// mengembalikan id produknya.
func seedProduct(t *testing.T, router http.Handler, sku string, costPricePerBase int64) string {
	t.Helper()

	payload := fmt.Sprintf(`{
      "sku": %q,
      "name": "Produk %s",
      "base_unit_name": "pcs",
      "cost_price_per_base": %d,
      "units": [
        { "unit_name": "pcs", "conversion_rate": 1, "selling_price": 3500 },
        { "unit_name": "dus", "conversion_rate": 40, "selling_price": 128000 }
      ]
    }`, sku, sku, costPricePerBase)

	rec := doJSON(t, router, http.MethodPost, "/api/products", payload)
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed produk %s gagal: status %d (body: %s)", sku, rec.Code, rec.Body.String())
	}

	id, _ := decodeMap(t, rec)["id"].(string)
	if id == "" {
		t.Fatalf("seed produk %s tidak mengembalikan id", sku)
	}
	return id
}

func decodeMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode object: %v (body: %s)", err, rec.Body.String())
	}
	return out
}

func decodeList(t *testing.T, rec *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode array: %v (body: %s)", err, rec.Body.String())
	}
	return out
}

func numField(t *testing.T, m map[string]any, key string) int64 {
	t.Helper()
	raw, ok := m[key]
	if !ok {
		t.Fatalf("field %q tidak ada di response: %v", key, m)
	}
	f, ok := raw.(float64)
	if !ok {
		t.Fatalf("field %q bukan angka: %v", key, raw)
	}
	return int64(f)
}

type mutationRow struct {
	ID           string
	ProductID    string
	MutationType string
	ReferenceID  string
	QtyChange    int64
	StockBefore  int64
	StockAfter   int64
	Note         string
	CreatedAt    string
}

// fetchMutations membaca tabel stock_mutations dalam urutan penyisipan.
func fetchMutations(t *testing.T, db *sql.DB) []mutationRow {
	t.Helper()

	rows, err := db.Query(
		`SELECT id, product_id, mutation_type, reference_id, qty_change,
		        stock_before, stock_after, COALESCE(note, ''), COALESCE(created_at, '')
		   FROM stock_mutations ORDER BY rowid ASC`)
	if err != nil {
		t.Fatalf("baca stock_mutations: %v", err)
	}
	defer rows.Close()

	var out []mutationRow
	for rows.Next() {
		var m mutationRow
		if err := rows.Scan(&m.ID, &m.ProductID, &m.MutationType, &m.ReferenceID,
			&m.QtyChange, &m.StockBefore, &m.StockAfter, &m.Note, &m.CreatedAt); err != nil {
			t.Fatalf("scan stock_mutations: %v", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterasi stock_mutations: %v", err)
	}
	return out
}

func stockOf(t *testing.T, db *sql.DB, productID string) int64 {
	t.Helper()
	var stock int64
	if err := db.QueryRow(`SELECT current_stock FROM products WHERE id = ?`, productID).Scan(&stock); err != nil {
		t.Fatalf("baca current_stock produk %s: %v", productID, err)
	}
	return stock
}

func costOf(t *testing.T, db *sql.DB, productID string) int64 {
	t.Helper()
	var cost int64
	if err := db.QueryRow(`SELECT cost_price_per_base FROM products WHERE id = ?`, productID).Scan(&cost); err != nil {
		t.Fatalf("baca cost_price_per_base produk %s: %v", productID, err)
	}
	return cost
}

// ---------- POST /api/stock/purchase ----------

func TestPurchaseAddsStockAndRecordsLedger(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "PUR-OK-01", 2700)

	payload := fmt.Sprintf(`{
      "product_id": %q,
      "unit_name": "dus",
      "qty": 2,
      "new_cost_price_per_base": 2750,
      "note": "Pembelian Stok Agen Jaya"
    }`, productID)

	rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	body := decodeMap(t, rec)
	if got := body["product_id"]; got != productID {
		t.Errorf("product_id = %v, ingin %s", got, productID)
	}
	if got := numField(t, body, "base_qty_added"); got != 80 {
		t.Errorf("base_qty_added = %d, ingin 80 (2 dus x 40)", got)
	}
	if got := numField(t, body, "stock_before"); got != 0 {
		t.Errorf("stock_before = %d, ingin 0", got)
	}
	if got := numField(t, body, "stock_after"); got != 80 {
		t.Errorf("stock_after = %d, ingin 80", got)
	}

	if got := stockOf(t, db, productID); got != 80 {
		t.Errorf("current_stock di database = %d, ingin 80", got)
	}
	if got := costOf(t, db, productID); got != 2750 {
		t.Errorf("cost_price_per_base = %d, ingin 2750 (diperbarui dari 2700)", got)
	}

	mutations := fetchMutations(t, db)
	if len(mutations) != 1 {
		t.Fatalf("jumlah mutasi = %d, ingin 1", len(mutations))
	}

	m := mutations[0]
	if m.MutationType != "PURCHASE" {
		t.Errorf("mutation_type = %q, ingin PURCHASE", m.MutationType)
	}
	if m.ProductID != productID {
		t.Errorf("product_id mutasi = %q, ingin %s", m.ProductID, productID)
	}
	if m.QtyChange != 80 || m.StockBefore != 0 || m.StockAfter != 80 {
		t.Errorf("mutasi = (qty_change %d, before %d, after %d), ingin (80, 0, 80)",
			m.QtyChange, m.StockBefore, m.StockAfter)
	}
	if m.Note != "Pembelian Stok Agen Jaya" {
		t.Errorf("note = %q, ingin menyimpan catatan request", m.Note)
	}
	if !strings.HasPrefix(m.ID, "mut_") {
		t.Errorf("id mutasi = %q, ingin berawalan mut_", m.ID)
	}
	if m.ReferenceID == "" {
		t.Error("reference_id tidak boleh kosong")
	}
	if m.StockBefore+m.QtyChange != m.StockAfter {
		t.Errorf("invariant ledger dilanggar: %d + %d != %d", m.StockBefore, m.QtyChange, m.StockAfter)
	}
}

func TestPurchaseWithBaseUnitUsesConversionRateOne(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "PUR-BASE-01", 2700)

	payload := fmt.Sprintf(`{"product_id": %q, "unit_name": "pcs", "qty": 5}`, productID)

	rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	body := decodeMap(t, rec)
	if got := numField(t, body, "base_qty_added"); got != 5 {
		t.Errorf("base_qty_added = %d, ingin 5", got)
	}
	if got := stockOf(t, db, productID); got != 5 {
		t.Errorf("current_stock = %d, ingin 5", got)
	}
}

func TestPurchaseUpdatesCostPriceOnlyWhenPositive(t *testing.T) {
	cases := []struct {
		name      string
		costField string
		wantCost  int64
	}{
		{name: "field tidak dikirim", costField: "", wantCost: 2700},
		{name: "nilai nol", costField: `"new_cost_price_per_base": 0,`, wantCost: 2700},
		{name: "nilai positif", costField: `"new_cost_price_per_base": 3100,`, wantCost: 3100},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router, db := newTestServer(t)
			productID := seedProduct(t, router, "PUR-COST-01", 2700)

			payload := fmt.Sprintf(`{"product_id": %q, "unit_name": "pcs", "qty": 1, %s "note": "uji"}`, productID, tc.costField)

			rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", payload)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
			}

			if got := costOf(t, db, productID); got != tc.wantCost {
				t.Errorf("cost_price_per_base = %d, ingin %d", got, tc.wantCost)
			}
		})
	}
}

func TestPurchaseAccumulatesStockAndChainsLedger(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "PUR-CHAIN-01", 2700)

	first := fmt.Sprintf(`{"product_id": %q, "unit_name": "dus", "qty": 1}`, productID)
	if rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", first); rec.Code != http.StatusOK {
		t.Fatalf("purchase pertama status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	second := fmt.Sprintf(`{"product_id": %q, "unit_name": "pcs", "qty": 3}`, productID)
	rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", second)
	if rec.Code != http.StatusOK {
		t.Fatalf("purchase kedua status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	body := decodeMap(t, rec)
	if got := numField(t, body, "stock_before"); got != 40 {
		t.Errorf("stock_before = %d, ingin 40 (hasil purchase pertama)", got)
	}
	if got := numField(t, body, "stock_after"); got != 43 {
		t.Errorf("stock_after = %d, ingin 43", got)
	}
	if got := stockOf(t, db, productID); got != 43 {
		t.Errorf("current_stock = %d, ingin 43", got)
	}

	mutations := fetchMutations(t, db)
	if len(mutations) != 2 {
		t.Fatalf("jumlah mutasi = %d, ingin 2", len(mutations))
	}
	// Mutasi kedua harus menyambung dari saldo akhir mutasi pertama.
	if mutations[1].StockBefore != mutations[0].StockAfter {
		t.Errorf("stock_before mutasi kedua (%d) != stock_after mutasi pertama (%d)",
			mutations[1].StockBefore, mutations[0].StockAfter)
	}
	for i, m := range mutations {
		if m.StockBefore+m.QtyChange != m.StockAfter {
			t.Errorf("mutasi ke-%d melanggar invariant ledger: %d + %d != %d",
				i+1, m.StockBefore, m.QtyChange, m.StockAfter)
		}
	}
}

func TestPurchaseProductNotFound(t *testing.T) {
	router, db := newTestServer(t)

	payload := `{"product_id": "prod_tidak_ada", "unit_name": "dus", "qty": 1}`
	rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", payload)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, ingin 404 (body: %s)", rec.Code, rec.Body.String())
	}
	code, message := decodeError(t, rec)
	if code != "PRODUCT_NOT_FOUND" {
		t.Errorf("error code = %q, ingin PRODUCT_NOT_FOUND", code)
	}
	if message == "" {
		t.Error("message tidak boleh kosong")
	}
	if len(fetchMutations(t, db)) != 0 {
		t.Error("mutasi tidak boleh tercatat saat produk tidak ditemukan")
	}
}

func TestPurchaseUnitNotFound(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "PUR-NOUNIT-01", 2700)

	payload := fmt.Sprintf(`{"product_id": %q, "unit_name": "karton", "qty": 1}`, productID)
	rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", payload)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, ingin 404 (body: %s)", rec.Code, rec.Body.String())
	}
	code, _ := decodeError(t, rec)
	if code != "UNIT_NOT_FOUND" {
		t.Errorf("error code = %q, ingin UNIT_NOT_FOUND", code)
	}
	if got := stockOf(t, db, productID); got != 0 {
		t.Errorf("current_stock = %d, ingin tetap 0 (rollback)", got)
	}
	if len(fetchMutations(t, db)) != 0 {
		t.Error("mutasi tidak boleh tercatat saat satuan tidak ditemukan")
	}
}

func TestPurchaseValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{name: "qty nol", payload: `{"product_id": "P", "unit_name": "dus", "qty": 0}`},
		{name: "qty negatif", payload: `{"product_id": "P", "unit_name": "dus", "qty": -3}`},
		{name: "product_id kosong", payload: `{"product_id": "  ", "unit_name": "dus", "qty": 1}`},
		{name: "unit_name kosong", payload: `{"product_id": "P", "unit_name": "", "qty": 1}`},
		{name: "harga modal baru negatif", payload: `{"product_id": "P", "unit_name": "dus", "qty": 1, "new_cost_price_per_base": -1}`},
		{name: "body bukan json valid", payload: `{"product_id": `},
		{name: "dua objek json dalam satu body", payload: `{"product_id":"A","qty":1} {"product_id":"B","qty":2}`},
		{name: "tipe qty salah", payload: `{"product_id": "P", "unit_name": "dus", "qty": "2"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router, db := newTestServer(t)
			productID := seedProduct(t, router, "PUR-VALID-01", 2700)

			// product_id placeholder diganti id produk asli bila payload memakai "P".
			payload := strings.ReplaceAll(tc.payload, `"P"`, fmt.Sprintf("%q", productID))

			rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", payload)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, ingin 400 (body: %s)", rec.Code, rec.Body.String())
			}
			code, message := decodeError(t, rec)
			if code != "INVALID_REQUEST" {
				t.Errorf("error code = %q, ingin INVALID_REQUEST", code)
			}
			if message == "" {
				t.Error("message tidak boleh kosong")
			}
			if got := stockOf(t, db, productID); got != 0 {
				t.Errorf("current_stock = %d, ingin tetap 0", got)
			}
			if len(fetchMutations(t, db)) != 0 {
				t.Error("mutasi tidak boleh tercatat pada request tidak valid")
			}
		})
	}
}

// ---------- POST /api/stock/opname ----------

func TestOpnameAdjustsStockDown(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "OPN-DOWN-01", 2700)

	// Siapkan stok 48 = 1 dus (40) + 8 pcs.
	seed := fmt.Sprintf(`{"product_id": %q, "unit_name": "dus", "qty": 1}`, productID)
	if rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", seed); rec.Code != http.StatusOK {
		t.Fatalf("seed purchase dus gagal: %d %s", rec.Code, rec.Body.String())
	}
	seed = fmt.Sprintf(`{"product_id": %q, "unit_name": "pcs", "qty": 8}`, productID)
	if rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", seed); rec.Code != http.StatusOK {
		t.Fatalf("seed purchase pcs gagal: %d %s", rec.Code, rec.Body.String())
	}
	if got := stockOf(t, db, productID); got != 48 {
		t.Fatalf("stok awal = %d, ingin 48", got)
	}

	payload := fmt.Sprintf(`{"product_id": %q, "physical_base_qty": 45, "note": "Opname tutup toko - 3 pcs kemasan sobek"}`, productID)
	rec := doJSON(t, router, http.MethodPost, "/api/stock/opname", payload)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	body := decodeMap(t, rec)
	if got := numField(t, body, "stock_before"); got != 48 {
		t.Errorf("stock_before = %d, ingin 48", got)
	}
	if got := numField(t, body, "stock_after"); got != 45 {
		t.Errorf("stock_after = %d, ingin 45", got)
	}
	if got := numField(t, body, "discrepancy_qty"); got != -3 {
		t.Errorf("discrepancy_qty = %d, ingin -3", got)
	}
	if got := numField(t, body, "discrepancy_value"); got != -8100 {
		t.Errorf("discrepancy_value = %d, ingin -8100 (-3 x 2700)", got)
	}

	if got := stockOf(t, db, productID); got != 45 {
		t.Errorf("current_stock = %d, ingin 45", got)
	}

	mutations := fetchMutations(t, db)
	last := mutations[len(mutations)-1]
	if last.MutationType != "OPNAME_ADJUSTMENT" {
		t.Errorf("mutation_type = %q, ingin OPNAME_ADJUSTMENT", last.MutationType)
	}
	if last.QtyChange != -3 || last.StockBefore != 48 || last.StockAfter != 45 {
		t.Errorf("mutasi opname = (qty_change %d, before %d, after %d), ingin (-3, 48, 45)",
			last.QtyChange, last.StockBefore, last.StockAfter)
	}
}

func TestOpnameAdjustsStockUp(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "OPN-UP-01", 2700)

	seed := fmt.Sprintf(`{"product_id": %q, "unit_name": "dus", "qty": 1}`, productID)
	if rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", seed); rec.Code != http.StatusOK {
		t.Fatalf("seed purchase gagal: %d %s", rec.Code, rec.Body.String())
	}

	payload := fmt.Sprintf(`{"product_id": %q, "physical_base_qty": 50}`, productID)
	rec := doJSON(t, router, http.MethodPost, "/api/stock/opname", payload)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	body := decodeMap(t, rec)
	if got := numField(t, body, "discrepancy_qty"); got != 10 {
		t.Errorf("discrepancy_qty = %d, ingin 10", got)
	}
	if got := numField(t, body, "discrepancy_value"); got != 27000 {
		t.Errorf("discrepancy_value = %d, ingin 27000 (10 x 2700)", got)
	}
	if got := stockOf(t, db, productID); got != 50 {
		t.Errorf("current_stock = %d, ingin 50", got)
	}
}

func TestOpnameUsesLatestCostPrice(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "OPN-COST-01", 2700)

	// Barang masuk menaikkan harga modal ke 2750, lalu opname harus memakai 2750.
	seed := fmt.Sprintf(`{"product_id": %q, "unit_name": "dus", "qty": 1, "new_cost_price_per_base": 2750}`, productID)
	if rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", seed); rec.Code != http.StatusOK {
		t.Fatalf("seed purchase gagal: %d %s", rec.Code, rec.Body.String())
	}

	payload := fmt.Sprintf(`{"product_id": %q, "physical_base_qty": 37}`, productID)
	rec := doJSON(t, router, http.MethodPost, "/api/stock/opname", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	body := decodeMap(t, rec)
	if got := numField(t, body, "discrepancy_qty"); got != -3 {
		t.Errorf("discrepancy_qty = %d, ingin -3", got)
	}
	if got := numField(t, body, "discrepancy_value"); got != -8250 {
		t.Errorf("discrepancy_value = %d, ingin -8250 (-3 x 2750)", got)
	}
	if got := stockOf(t, db, productID); got != 37 {
		t.Errorf("current_stock = %d, ingin 37", got)
	}
}

func TestOpnameZeroDiscrepancyStillRecordsLedger(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "OPN-ZERO-01", 2700)

	seed := fmt.Sprintf(`{"product_id": %q, "unit_name": "dus", "qty": 1}`, productID)
	if rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", seed); rec.Code != http.StatusOK {
		t.Fatalf("seed purchase gagal: %d %s", rec.Code, rec.Body.String())
	}

	payload := fmt.Sprintf(`{"product_id": %q, "physical_base_qty": 40, "note": "Opname rutin, stok cocok"}`, productID)
	rec := doJSON(t, router, http.MethodPost, "/api/stock/opname", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	body := decodeMap(t, rec)
	if got := numField(t, body, "discrepancy_qty"); got != 0 {
		t.Errorf("discrepancy_qty = %d, ingin 0", got)
	}
	if got := numField(t, body, "discrepancy_value"); got != 0 {
		t.Errorf("discrepancy_value = %d, ingin 0", got)
	}
	if got := stockOf(t, db, productID); got != 40 {
		t.Errorf("current_stock = %d, ingin tetap 40", got)
	}

	mutations := fetchMutations(t, db)
	last := mutations[len(mutations)-1]
	if last.MutationType != "OPNAME_ADJUSTMENT" || last.QtyChange != 0 {
		t.Errorf("mutasi terakhir = (%s, qty_change %d), ingin (OPNAME_ADJUSTMENT, 0)",
			last.MutationType, last.QtyChange)
	}
}

func TestOpnameAllowsZeroPhysicalStock(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "OPN-ZEROSTOCK-01", 2700)

	seed := fmt.Sprintf(`{"product_id": %q, "unit_name": "pcs", "qty": 7}`, productID)
	if rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", seed); rec.Code != http.StatusOK {
		t.Fatalf("seed purchase gagal: %d %s", rec.Code, rec.Body.String())
	}

	payload := fmt.Sprintf(`{"product_id": %q, "physical_base_qty": 0}`, productID)
	rec := doJSON(t, router, http.MethodPost, "/api/stock/opname", payload)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	body := decodeMap(t, rec)
	if got := numField(t, body, "discrepancy_qty"); got != -7 {
		t.Errorf("discrepancy_qty = %d, ingin -7", got)
	}
	if got := stockOf(t, db, productID); got != 0 {
		t.Errorf("current_stock = %d, ingin 0", got)
	}
}

func TestOpnameProductNotFound(t *testing.T) {
	router, db := newTestServer(t)

	payload := `{"product_id": "prod_hilang", "physical_base_qty": 5}`
	rec := doJSON(t, router, http.MethodPost, "/api/stock/opname", payload)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, ingin 404 (body: %s)", rec.Code, rec.Body.String())
	}
	code, _ := decodeError(t, rec)
	if code != "PRODUCT_NOT_FOUND" {
		t.Errorf("error code = %q, ingin PRODUCT_NOT_FOUND", code)
	}
	if len(fetchMutations(t, db)) != 0 {
		t.Error("mutasi tidak boleh tercatat saat produk tidak ditemukan")
	}
}

func TestOpnameValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{name: "physical_base_qty negatif", payload: `{"product_id": "P", "physical_base_qty": -1}`},
		{name: "product_id kosong", payload: `{"product_id": "", "physical_base_qty": 10}`},
		{name: "body bukan json valid", payload: `{"product_id": `},
		{name: "dua objek json dalam satu body", payload: `{"physical_base_qty":1} {"physical_base_qty":2}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router, db := newTestServer(t)
			productID := seedProduct(t, router, "OPN-VALID-01", 2700)

			payload := strings.ReplaceAll(tc.payload, `"P"`, fmt.Sprintf("%q", productID))

			rec := doJSON(t, router, http.MethodPost, "/api/stock/opname", payload)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, ingin 400 (body: %s)", rec.Code, rec.Body.String())
			}
			code, message := decodeError(t, rec)
			if code != "INVALID_REQUEST" {
				t.Errorf("error code = %q, ingin INVALID_REQUEST", code)
			}
			if message == "" {
				t.Error("message tidak boleh kosong")
			}
			if got := stockOf(t, db, productID); got != 0 {
				t.Errorf("current_stock = %d, ingin tetap 0", got)
			}
			if len(fetchMutations(t, db)) != 0 {
				t.Error("mutasi tidak boleh tercatat pada request tidak valid")
			}
		})
	}
}

// ---------- GET /api/stock/mutations ----------

func TestListMutationsEmptyReturnsJSONArray(t *testing.T) {
	router, _ := newTestServer(t)

	rec := doJSON(t, router, http.MethodGet, "/api/stock/mutations", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "[]" {
		t.Fatalf("body = %q, ingin array kosong []", body)
	}
}

func TestListMutationsNewestFirst(t *testing.T) {
	router, _ := newTestServer(t)
	productID := seedProduct(t, router, "MUT-ORDER-01", 2700)

	steps := []string{
		fmt.Sprintf(`{"product_id": %q, "unit_name": "dus", "qty": 1}`, productID),
		fmt.Sprintf(`{"product_id": %q, "unit_name": "pcs", "qty": 3}`, productID),
	}
	for _, step := range steps {
		if rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", step); rec.Code != http.StatusOK {
			t.Fatalf("purchase gagal: %d %s", rec.Code, rec.Body.String())
		}
	}

	opname := fmt.Sprintf(`{"product_id": %q, "physical_base_qty": 40}`, productID)
	if rec := doJSON(t, router, http.MethodPost, "/api/stock/opname", opname); rec.Code != http.StatusOK {
		t.Fatalf("opname gagal: %d %s", rec.Code, rec.Body.String())
	}

	rec := doJSON(t, router, http.MethodGet, "/api/stock/mutations", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	mutations := decodeList(t, rec)
	if len(mutations) != 3 {
		t.Fatalf("jumlah mutasi = %d, ingin 3", len(mutations))
	}

	// Terbaru dulu: opname, lalu purchase pcs, lalu purchase dus.
	wantTypes := []string{"OPNAME_ADJUSTMENT", "PURCHASE", "PURCHASE"}
	wantQty := []int64{-3, 3, 40}
	for i := range mutations {
		if got := mutations[i]["mutation_type"]; got != wantTypes[i] {
			t.Errorf("mutasi ke-%d mutation_type = %v, ingin %s", i, got, wantTypes[i])
		}
		if got := numField(t, mutations[i], "qty_change"); got != wantQty[i] {
			t.Errorf("mutasi ke-%d qty_change = %d, ingin %d", i, got, wantQty[i])
		}
	}
}

func TestListMutationsFiltersByProductID(t *testing.T) {
	router, _ := newTestServer(t)
	first := seedProduct(t, router, "MUT-FILTER-A", 2700)
	second := seedProduct(t, router, "MUT-FILTER-B", 1000)

	for _, id := range []string{first, second} {
		payload := fmt.Sprintf(`{"product_id": %q, "unit_name": "dus", "qty": 1}`, id)
		if rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", payload); rec.Code != http.StatusOK {
			t.Fatalf("purchase %s gagal: %d %s", id, rec.Code, rec.Body.String())
		}
	}

	all := decodeList(t, doJSON(t, router, http.MethodGet, "/api/stock/mutations", ""))
	if len(all) != 2 {
		t.Fatalf("mutasi tanpa filter = %d, ingin 2", len(all))
	}

	filtered := decodeList(t, doJSON(t, router, http.MethodGet, "/api/stock/mutations?product_id="+first, ""))
	if len(filtered) != 1 {
		t.Fatalf("mutasi dengan filter = %d, ingin 1", len(filtered))
	}
	if got := filtered[0]["product_id"]; got != first {
		t.Errorf("product_id = %v, ingin %s", got, first)
	}

	unknown := decodeList(t, doJSON(t, router, http.MethodGet, "/api/stock/mutations?product_id=prod_hilang", ""))
	if len(unknown) != 0 {
		t.Errorf("mutasi untuk produk tak dikenal = %d, ingin 0", len(unknown))
	}
}

func TestListMutationsIncludesContractFields(t *testing.T) {
	router, _ := newTestServer(t)
	productID := seedProduct(t, router, "MUT-FIELDS-01", 2700)

	payload := fmt.Sprintf(`{"product_id": %q, "unit_name": "dus", "qty": 1, "note": "catatan uji"}`, productID)
	if rec := doJSON(t, router, http.MethodPost, "/api/stock/purchase", payload); rec.Code != http.StatusOK {
		t.Fatalf("purchase gagal: %d %s", rec.Code, rec.Body.String())
	}

	mutations := decodeList(t, doJSON(t, router, http.MethodGet, "/api/stock/mutations", ""))
	if len(mutations) != 1 {
		t.Fatalf("jumlah mutasi = %d, ingin 1", len(mutations))
	}

	for _, field := range []string{"id", "product_id", "mutation_type", "reference_id",
		"qty_change", "stock_before", "stock_after", "note", "created_at"} {
		if _, ok := mutations[0][field]; !ok {
			t.Errorf("field %q tidak ada pada response mutasi: %v", field, mutations[0])
		}
	}
	if got := mutations[0]["note"]; got != "catatan uji" {
		t.Errorf("note = %v, ingin catatan uji", got)
	}
}

func TestLedgerInvariantHoldsForEveryMutation(t *testing.T) {
	router, db := newTestServer(t)
	productID := seedProduct(t, router, "LEDGER-INV-01", 2700)

	requests := []struct {
		path    string
		payload string
	}{
		{"/api/stock/purchase", fmt.Sprintf(`{"product_id": %q, "unit_name": "dus", "qty": 2}`, productID)},
		{"/api/stock/purchase", fmt.Sprintf(`{"product_id": %q, "unit_name": "pcs", "qty": 5}`, productID)},
		{"/api/stock/opname", fmt.Sprintf(`{"product_id": %q, "physical_base_qty": 61}`, productID)},
		{"/api/stock/opname", fmt.Sprintf(`{"product_id": %q, "physical_base_qty": 40}`, productID)},
		{"/api/stock/purchase", fmt.Sprintf(`{"product_id": %q, "unit_name": "dus", "qty": 1}`, productID)},
	}
	for _, req := range requests {
		if rec := doJSON(t, router, http.MethodPost, req.path, req.payload); rec.Code != http.StatusOK {
			t.Fatalf("%s gagal: %d %s", req.path, rec.Code, rec.Body.String())
		}
	}

	mutations := fetchMutations(t, db)
	if len(mutations) != len(requests) {
		t.Fatalf("jumlah mutasi = %d, ingin %d", len(mutations), len(requests))
	}

	for i, m := range mutations {
		if m.StockBefore+m.QtyChange != m.StockAfter {
			t.Errorf("mutasi ke-%d melanggar invariant: %d + %d != %d", i+1, m.StockBefore, m.QtyChange, m.StockAfter)
		}
		if i > 0 && mutations[i-1].StockAfter != m.StockBefore {
			t.Errorf("rantai ledger putus di mutasi ke-%d: sebelumnya %d, sekarang %d",
				i+1, mutations[i-1].StockAfter, m.StockBefore)
		}
	}
	if got := stockOf(t, db, productID); got != mutations[len(mutations)-1].StockAfter {
		t.Errorf("current_stock (%d) != stock_after mutasi terakhir (%d)", got, mutations[len(mutations)-1].StockAfter)
	}
}

// ---------- routing ----------

func TestStockEndpointsRejectUnsupportedMethod(t *testing.T) {
	cases := []struct {
		method  string
		path    string
		allowed string
	}{
		{method: http.MethodGet, path: "/api/stock/purchase", allowed: "POST"},
		{method: http.MethodGet, path: "/api/stock/opname", allowed: "POST"},
		{method: http.MethodPost, path: "/api/stock/mutations", allowed: "GET"},
		{method: http.MethodDelete, path: "/api/stock/mutations", allowed: "GET"},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			router, _ := newTestServer(t)

			rec := doJSON(t, router, tc.method, tc.path, "")
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, ingin 405 (body: %s)", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Allow"); got != tc.allowed {
				t.Errorf("header Allow = %q, ingin %q", got, tc.allowed)
			}
			code, _ := decodeError(t, rec)
			if code != "METHOD_NOT_ALLOWED" {
				t.Errorf("error code = %q, ingin METHOD_NOT_ALLOWED", code)
			}
		})
	}
}

func TestUnknownStockEndpointReturns404(t *testing.T) {
	router, _ := newTestServer(t)

	rec := doJSON(t, router, http.MethodPost, "/api/stock/tidak-ada", `{}`)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, ingin 404 (body: %s)", rec.Code, rec.Body.String())
	}
	code, _ := decodeError(t, rec)
	if code != "NOT_FOUND" {
		t.Errorf("error code = %q, ingin NOT_FOUND", code)
	}
}
