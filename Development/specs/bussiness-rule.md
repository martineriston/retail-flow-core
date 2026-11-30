# Business Rules — retail-flow-core

## 1. Konversi Satuan Grosir ke Eceran
- Setiap produk wajib memiliki satu satuan terkecil (`base_unit_name`) dan minimal satu entri di `product_units` dengan `conversion_rate = 1`.
- Kolom `products.current_stock` selalu menyimpan jumlah stok dalam **satuan terkecil**.
- Saat mencatat pembelian stok dari supplier (`POST /api/stock/purchase`) dengan satuan tertentu:
  - `base_qty_added = qty * conversion_rate`
  - `stock_after = stock_before + base_qty_added`
  - Jika `new_cost_price_per_base` dikirim dan bernilai `> 0`, perbarui `products.cost_price_per_base` dengan nilai terbaru tersebut.

## 2. Buku Besar Mutasi Stok (Immutable Ledger)
- Saldo `products.current_stock` tidak boleh diubah tanpa mencatat riwayat di `stock_mutations`.
- Setiap baris di `stock_mutations` harus mencatat `stock_before`, `qty_change` (positif untuk penambahan, negatif untuk pengurangan), dan `stock_after` di mana `stock_before + qty_change == stock_after`.

## 3. Transaksi Kasir Atomik & Anti-Minus
- Saat checkout (`POST /api/sales`), sistem harus mengakumulasi kebutuhan unit dasar per `product_id` (termasuk jika satu produk dibeli dalam dua satuan berbeda dalam satu keranjang, misal 1 dus + 2 pcs).
- Jika untuk salah satu produk `current_stock < total_base_qty_needed`, seluruh transaksi wajib dibatalkan (`ROLLBACK`) dan mengembalikan HTTP `409 Conflict` dengan kode `INSUFFICIENT_STOCK`.
- Perhitungan per item transaksi:
  - `base_qty_deducted = qty_sold * conversion_rate`
  - `subtotal = qty_sold * selling_price`
  - `item_profit = subtotal - (base_qty_deducted * cost_price_per_base)`
- `total_amount` adalah jumlah seluruh `subtotal`, dan `total_profit` adalah jumlah seluruh `item_profit`.
- Jika `paid_amount < total_amount`, transaksi wajib ditolak dengan HTTP `400 Bad Request` (`INSUFFICIENT_PAYMENT`).
- `change_amount = paid_amount - total_amount`.
- Format `invoice_number`: `INV-YYYYMMDD-XXXX` (4 digit urutan harian atau suffix unik).

## 4. Rekonsiliasi Stock Opname
- Input `POST /api/stock/opname` menerima `physical_base_qty` (jumlah fisik hasil hitung di rak dalam satuan dasar, minimal `0`).
- Selisih dihitung dengan rumus:
  - `discrepancy_qty = physical_base_qty - stock_before`
  - `discrepancy_value = discrepancy_qty * cost_price_per_base`
- Sistem memperbarui `products.current_stock = physical_base_qty` dan mencatat mutasi bertipe `OPNAME_ADJUSTMENT` dengan `qty_change = discrepancy_qty`.