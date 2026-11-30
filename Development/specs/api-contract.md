# API Contract — retail-flow-core

Base URL: `/api`
Content-Type: `application/json`

## Error Response Format
Semua error (400, 404, 409, 500) wajib mengembalikan format JSON seragam:
```json
{
  "error": "INSUFFICIENT_STOCK",
  "message": "Stok Indomie Goreng tidak mencukupi (tersedia: 5 pcs, diminta: 40 pcs)"
}
```

---

## 1. Master Barang & Satuan

### `POST /api/products`
Mendaftarkan barang baru beserta daftar satuan jualnya. Minimal wajib punya 1 satuan dengan `conversion_rate: 1`.
* **Request:**
```json
{
  "sku": "IDM-GRG-01",
  "name": "Indomie Goreng Original",
  "base_unit_name": "pcs",
  "cost_price_per_base": 2700,
  "units": [
    { "unit_name": "pcs", "conversion_rate": 1, "selling_price": 3500 },
    { "unit_name": "dus", "conversion_rate": 40, "selling_price": 128000 }
  ]
}
```
* **Response `201 Created`:** Mengembalikan objek produk beserta `id` dan daftar `units`.
* **Error:** `409 Conflict` jika `sku` sudah terdaftar; `400 Bad Request` jika tidak ada satuan dengan `conversion_rate == 1`.

### `GET /api/products`
Mengambil seluruh daftar barang beserta sisa stok satuan dasar dan opsi satuan jualnya.
* **Response `200 OK`:** Array objek produk lengkap dengan `current_stock` dan `units`.

---

## 2. Pembelian Stok / Barang Masuk

### `POST /api/stock/purchase`
Mencatat penambahan stok dari supplier berdasarkan satuan pembelian tertentu, lalu mengonversinya ke satuan dasar dan mencatat mutasi `PURCHASE`.
* **Request:**
```json
{
  "product_id": "prod_123",
  "unit_name": "dus",
  "qty": 2,
  "new_cost_price_per_base": 2750,
  "note": "Pembelian Stok Agen Jaya"
}
```
* **Response `200 OK`:**
```json
{
  "product_id": "prod_123",
  "base_qty_added": 80,
  "stock_before": 10,
  "stock_after": 90
}
```

---

## 3. Transaksi Kasir (Atomic Checkout)

### `POST /api/sales`
Memproses pembayaran kasir dalam satu transaksi database terisolasi (`BEGIN IMMEDIATE`). Wajib mengunci stok, menghitung margin keuntungan, dan mencatat mutasi `SALE`.
* **Request:**
```json
{
  "paid_amount": 150000,
  "items": [
    { "product_id": "prod_123", "unit_name": "dus", "qty": 1 },
    { "product_id": "prod_123", "unit_name": "pcs", "qty": 2 }
  ]
}
```
* **Response `201 Created`:**
```json
{
  "sale_id": "sale_987",
  "invoice_number": "INV-20261130-0001",
  "total_amount": 135000,
  "total_profit": 21600,
  "paid_amount": 150000,
  "change_amount": 15000
}
```
* **Error:**
  * `409 Conflict` (`INSUFFICIENT_STOCK`) jika total kebutuhan unit dasar melebihi `current_stock` (seluruh transaksi wajib di-rollback).
  * `400 Bad Request` (`INSUFFICIENT_PAYMENT`) jika `paid_amount` lebih kecil dari `total_amount`.

---

## 4. Stock Opname & Audit Mutasi

### `POST /api/stock/opname`
Menyesuaikan saldo sistem dengan hasil hitung fisik di rak dan mencatat mutasi `OPNAME_ADJUSTMENT`.
* **Request:**
```json
{
  "product_id": "prod_123",
  "physical_base_qty": 45,
  "note": "Opname tutup toko - 3 pcs kemasan sobek"
}
```
* **Response `200 OK`:**
```json
{
  "product_id": "prod_123",
  "stock_before": 48,
  "stock_after": 45,
  "discrepancy_qty": -3,
  "discrepancy_value": -8250
}
```

### `GET /api/stock/mutations`
Mengambil riwayat buku besar mutasi stok. Mendukung query opsional `?product_id=prod_123`.
* **Response `200 OK`:** Array riwayat dari tabel `stock_mutations` diurutkan dari yang terbaru.