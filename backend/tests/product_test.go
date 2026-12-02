package tests

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/martineriston/retail-flow-core/backend/internal/database"
	"github.com/martineriston/retail-flow-core/backend/internal/handler"
	"github.com/martineriston/retail-flow-core/backend/internal/service"
)

// ---------- helpers ----------

func newTestServer(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "retail-test.db")
	db, err := database.Open(dbPath)
	if err != nil {
		t.Fatalf("buka database test: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	schemaPath, err := database.LocateSchema()
	if err != nil {
		t.Fatalf("cari schema.sql: %v", err)
	}

	if err := database.Migrate(context.Background(), db, schemaPath); err != nil {
		t.Fatalf("migrasi test: %v", err)
	}

	router := handler.NewRouter(
		handler.NewProductHandler(service.NewProductService(db)),
		handler.NewStockHandler(service.NewStockService(db)),
		handler.NewSaleHandler(service.NewSaleService(db)),
	)
	return router, db
}

func doJSON(t *testing.T, router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()

	var reader *bytes.Reader
	if body == "" {
		reader = bytes.NewReader(nil)
	} else {
		reader = bytes.NewReader([]byte(body))
	}

	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func decodeProduct(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode product: %v (body: %s)", err, rec.Body.String())
	}
	return out
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var out struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode error: %v (body: %s)", err, rec.Body.String())
	}
	return out.Error, out.Message
}

const validProductPayload = `{
  "sku": "IDM-GRG-01",
  "name": "Indomie Goreng Original",
  "base_unit_name": "pcs",
  "cost_price_per_base": 2700,
  "units": [
    { "unit_name": "pcs", "conversion_rate": 1, "selling_price": 3500 },
    { "unit_name": "dus", "conversion_rate": 40, "selling_price": 128000 }
  ]
}`

// ---------- database contract ----------

func TestDatabasePragmasAndMigration(t *testing.T) {
	_, db := newTestServer(t)
	ctx := context.Background()

	var journalMode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("baca journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Errorf("journal_mode = %q, ingin WAL", journalMode)
	}

	var foreignKeys int
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("baca foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, ingin 1 (ON)", foreignKeys)
	}

	for _, table := range []string{"products", "product_units", "sales", "sale_items", "stock_mutations"} {
		var name string
		err := db.QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
		if err != nil {
			t.Errorf("tabel %s tidak ada setelah migrasi: %v", table, err)
		}
	}
}

func TestForeignKeysAreEnforced(t *testing.T) {
	_, db := newTestServer(t)

	_, err := db.Exec(
		`INSERT INTO product_units (id, product_id, unit_name, conversion_rate, selling_price)
		 VALUES ('unit_x', 'prod_tidak_ada', 'pcs', 1, 1000)`)
	if err == nil {
		t.Fatal("insert product_units dengan product_id tidak valid seharusnya ditolak foreign key")
	}
}

// ---------- POST /api/products ----------

func TestCreateProductSuccess(t *testing.T) {
	router, db := newTestServer(t)

	rec := doJSON(t, router, http.MethodPost, "/api/products", validProductPayload)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, ingin 201 (body: %s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("Content-Type = %q, ingin application/json", ct)
	}

	product := decodeProduct(t, rec)

	if id, _ := product["id"].(string); !strings.HasPrefix(id, "prod_") {
		t.Errorf("id = %v, ingin berawalan prod_", product["id"])
	}
	if product["sku"] != "IDM-GRG-01" {
		t.Errorf("sku = %v, ingin IDM-GRG-01", product["sku"])
	}
	if product["base_unit_name"] != "pcs" {
		t.Errorf("base_unit_name = %v, ingin pcs", product["base_unit_name"])
	}
	if stock, ok := product["current_stock"].(float64); !ok || stock != 0 {
		t.Errorf("current_stock = %v, ingin 0", product["current_stock"])
	}

	units, ok := product["units"].([]any)
	if !ok || len(units) != 2 {
		t.Fatalf("units = %v, ingin 2 satuan", product["units"])
	}

	first, _ := units[0].(map[string]any)
	if first["unit_name"] != "pcs" || first["conversion_rate"].(float64) != 1 {
		t.Errorf("satuan pertama = %v, ingin pcs dengan conversion_rate 1", first)
	}
	if first["selling_price"].(float64) != 3500 {
		t.Errorf("selling_price = %v, ingin 3500", first["selling_price"])
	}

	second, _ := units[1].(map[string]any)
	if second["unit_name"] != "dus" || second["conversion_rate"].(float64) != 40 {
		t.Errorf("satuan kedua = %v, ingin dus dengan conversion_rate 40", second)
	}

	// Persistensi: baris benar-benar tersimpan di kedua tabel.
	var productCount, unitCount int
	if err := db.QueryRow(`SELECT COUNT(1) FROM products`).Scan(&productCount); err != nil {
		t.Fatalf("hitung products: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(1) FROM product_units`).Scan(&unitCount); err != nil {
		t.Fatalf("hitung product_units: %v", err)
	}
	if productCount != 1 || unitCount != 2 {
		t.Errorf("tersimpan products=%d product_units=%d, ingin 1 dan 2", productCount, unitCount)
	}

	// current_stock harus tersimpan dalam satuan dasar.
	var stock int64
	if err := db.QueryRow(`SELECT current_stock FROM products WHERE sku = ?`, "IDM-GRG-01").Scan(&stock); err != nil {
		t.Fatalf("baca current_stock: %v", err)
	}
	if stock != 0 {
		t.Errorf("current_stock di database = %d, ingin 0", stock)
	}
}

func TestCreateProductRejectsMissingBaseUnitConversionRate(t *testing.T) {
	router, db := newTestServer(t)

	payload := `{
      "sku": "NO-BASE-01",
      "name": "Produk Tanpa Satuan Dasar",
      "base_unit_name": "pcs",
      "cost_price_per_base": 1000,
      "units": [
        { "unit_name": "dus", "conversion_rate": 40, "selling_price": 40000 }
      ]
    }`

	rec := doJSON(t, router, http.MethodPost, "/api/products", payload)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, ingin 400 (body: %s)", rec.Code, rec.Body.String())
	}

	code, message := decodeError(t, rec)
	if code != "INVALID_UNIT_CONVERSION" {
		t.Errorf("error code = %q, ingin INVALID_UNIT_CONVERSION", code)
	}
	if message == "" {
		t.Error("message tidak boleh kosong")
	}

	var count int
	if err := db.QueryRow(`SELECT COUNT(1) FROM products`).Scan(&count); err != nil {
		t.Fatalf("hitung products: %v", err)
	}
	if count != 0 {
		t.Errorf("produk tersimpan %d baris, ingin 0 (rollback)", count)
	}
}

func TestCreateProductRejectsDuplicateSKU(t *testing.T) {
	router, db := newTestServer(t)

	first := doJSON(t, router, http.MethodPost, "/api/products", validProductPayload)
	if first.Code != http.StatusCreated {
		t.Fatalf("create pertama status = %d, ingin 201 (body: %s)", first.Code, first.Body.String())
	}

	second := doJSON(t, router, http.MethodPost, "/api/products", validProductPayload)
	if second.Code != http.StatusConflict {
		t.Fatalf("create duplikat status = %d, ingin 409 (body: %s)", second.Code, second.Body.String())
	}

	code, message := decodeError(t, second)
	if code != "DUPLICATE_SKU" {
		t.Errorf("error code = %q, ingin DUPLICATE_SKU", code)
	}
	if !strings.Contains(message, "IDM-GRG-01") {
		t.Errorf("message = %q, ingin menyebut SKU yang duplikat", message)
	}

	var count int
	if err := db.QueryRow(`SELECT COUNT(1) FROM products`).Scan(&count); err != nil {
		t.Fatalf("hitung products: %v", err)
	}
	if count != 1 {
		t.Errorf("produk tersimpan %d baris, ingin tetap 1", count)
	}
}

func TestCreateProductValidationErrors(t *testing.T) {
	cases := []struct {
		name       string
		payload    string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "body bukan json valid",
			payload:    `{"sku": `,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name:       "dua objek json dalam satu body",
			payload:    `{"sku":"A"} {"sku":"B"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name: "tipe angka untuk field uang salah",
			payload: `{
              "sku": "BAD-TYPE", "name": "Salah Tipe", "base_unit_name": "pcs",
              "cost_price_per_base": "2700",
              "units": [{"unit_name":"pcs","conversion_rate":1,"selling_price":3500}]
            }`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name: "sku kosong",
			payload: `{
              "sku": "  ", "name": "Tanpa SKU", "base_unit_name": "pcs",
              "cost_price_per_base": 1000,
              "units": [{"unit_name":"pcs","conversion_rate":1,"selling_price":1500}]
            }`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name: "nama kosong",
			payload: `{
              "sku": "NO-NAME", "name": "", "base_unit_name": "pcs",
              "cost_price_per_base": 1000,
              "units": [{"unit_name":"pcs","conversion_rate":1,"selling_price":1500}]
            }`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name: "harga modal negatif",
			payload: `{
              "sku": "NEG-COST", "name": "Modal Negatif", "base_unit_name": "pcs",
              "cost_price_per_base": -1,
              "units": [{"unit_name":"pcs","conversion_rate":1,"selling_price":1500}]
            }`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name: "tanpa satuan jual",
			payload: `{
              "sku": "NO-UNIT", "name": "Tanpa Satuan", "base_unit_name": "pcs",
              "cost_price_per_base": 1000, "units": []
            }`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name: "conversion_rate nol",
			payload: `{
              "sku": "ZERO-RATE", "name": "Rate Nol", "base_unit_name": "pcs",
              "cost_price_per_base": 1000,
              "units": [{"unit_name":"pcs","conversion_rate":0,"selling_price":1500}]
            }`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_UNIT_CONVERSION",
		},
		{
			name: "satuan dasar tertulis dengan rate selain 1",
			payload: `{
              "sku": "BAD-BASE", "name": "Base Salah", "base_unit_name": "dus",
              "cost_price_per_base": 2700,
              "units": [
                {"unit_name":"pcs","conversion_rate":1,"selling_price":3500},
                {"unit_name":"dus","conversion_rate":40,"selling_price":128000}
              ]
            }`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_BASE_UNIT",
		},
		{
			name: "satuan dasar tidak ada di daftar units",
			payload: `{
              "sku": "MISS-BASE", "name": "Base Hilang", "base_unit_name": "pcs",
              "cost_price_per_base": 1000,
              "units": [{"unit_name":"dus","conversion_rate":1,"selling_price":40000}]
            }`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_BASE_UNIT",
		},
		{
			name: "nama satuan duplikat",
			payload: `{
              "sku": "DUP-UNIT", "name": "Satuan Ganda", "base_unit_name": "pcs",
              "cost_price_per_base": 1000,
              "units": [
                {"unit_name":"pcs","conversion_rate":1,"selling_price":1500},
                {"unit_name":"pcs","conversion_rate":1,"selling_price":1600}
              ]
            }`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "DUPLICATE_UNIT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router, db := newTestServer(t)

			rec := doJSON(t, router, http.MethodPost, "/api/products", tc.payload)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, ingin %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			code, message := decodeError(t, rec)
			if code != tc.wantCode {
				t.Errorf("error code = %q, ingin %q", code, tc.wantCode)
			}
			if message == "" {
				t.Error("message tidak boleh kosong")
			}

			var count int
			if err := db.QueryRow(`SELECT COUNT(1) FROM products`).Scan(&count); err != nil {
				t.Fatalf("hitung products: %v", err)
			}
			if count != 0 {
				t.Errorf("produk tersimpan %d baris, ingin 0", count)
			}
		})
	}
}

// ---------- GET /api/products ----------

func TestListProductsEmptyReturnsJSONArray(t *testing.T) {
	router, _ := newTestServer(t)

	rec := doJSON(t, router, http.MethodGet, "/api/products", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	body := strings.TrimSpace(rec.Body.String())
	if body != "[]" {
		t.Fatalf("body = %q, ingin array kosong []", body)
	}
}

func TestListProductsReturnsStockAndUnits(t *testing.T) {
	router, _ := newTestServer(t)

	if rec := doJSON(t, router, http.MethodPost, "/api/products", validProductPayload); rec.Code != http.StatusCreated {
		t.Fatalf("seed produk gagal: %d %s", rec.Code, rec.Body.String())
	}

	rec := doJSON(t, router, http.MethodGet, "/api/products", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ingin 200 (body: %s)", rec.Code, rec.Body.String())
	}

	var products []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &products); err != nil {
		t.Fatalf("decode daftar produk: %v", err)
	}
	if len(products) != 1 {
		t.Fatalf("jumlah produk = %d, ingin 1", len(products))
	}

	product := products[0]
	if product["sku"] != "IDM-GRG-01" {
		t.Errorf("sku = %v, ingin IDM-GRG-01", product["sku"])
	}
	if _, ok := product["current_stock"]; !ok {
		t.Error("response GET /api/products harus memuat current_stock")
	}
	if _, ok := product["cost_price_per_base"]; !ok {
		t.Error("response GET /api/products harus memuat cost_price_per_base")
	}

	units, ok := product["units"].([]any)
	if !ok || len(units) != 2 {
		t.Fatalf("units = %v, ingin 2 satuan", product["units"])
	}
}

// ---------- routing ----------

func TestUnknownEndpointReturnsJSON404(t *testing.T) {
	router, _ := newTestServer(t)

	rec := doJSON(t, router, http.MethodGet, "/api/tidak-ada", "")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, ingin 404", rec.Code)
	}
	code, _ := decodeError(t, rec)
	if code != "NOT_FOUND" {
		t.Errorf("error code = %q, ingin NOT_FOUND", code)
	}
}

func TestUnsupportedMethodReturns405(t *testing.T) {
	router, _ := newTestServer(t)

	rec := doJSON(t, router, http.MethodDelete, "/api/products", "")

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, ingin 405", rec.Code)
	}
	code, _ := decodeError(t, rec)
	if code != "METHOD_NOT_ALLOWED" {
		t.Errorf("error code = %q, ingin METHOD_NOT_ALLOWED", code)
	}
}
