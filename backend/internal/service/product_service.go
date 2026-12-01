package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/martineriston/retail-flow-core/backend/internal/model"
)

// ProductService menangani logika master barang.
type ProductService struct {
	db *sql.DB
}

// NewProductService membuat service produk baru.
func NewProductService(db *sql.DB) *ProductService {
	return &ProductService{db: db}
}

func newID(prefix string) (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}

// Create mendaftarkan produk baru beserta daftar satuannya.
func (s *ProductService) Create(ctx context.Context, in model.CreateProductInput) (*model.Product, error) {
	in.SKU = strings.TrimSpace(in.SKU)
	in.Name = strings.TrimSpace(in.Name)
	in.BaseUnitName = strings.TrimSpace(in.BaseUnitName)

	if err := validateCreateProduct(&in); err != nil {
		return nil, err
	}

	productID, err := newID("prod_")
	if err != nil {
		return nil, model.Internal("gagal membuat id produk")
	}

	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, model.Internal("gagal mengambil koneksi database")
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return nil, model.Internal("gagal memulai transaksi")
	}

	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	_, err = conn.ExecContext(ctx,
		`INSERT INTO products (id, sku, name, base_unit_name, cost_price_per_base, current_stock)
		 VALUES (?, ?, ?, ?, ?, 0)`,
		productID, in.SKU, in.Name, in.BaseUnitName, in.CostPricePerBase,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, model.Conflict("DUPLICATE_SKU", fmt.Sprintf("SKU %s sudah terdaftar", in.SKU))
		}
		return nil, model.Internal("gagal menyimpan produk")
	}

	units := make([]model.Unit, 0, len(in.Units))
	for _, unitIn := range in.Units {
		unitID, idErr := newID("unit_")
		if idErr != nil {
			return nil, model.Internal("gagal membuat id satuan")
		}

		_, err = conn.ExecContext(ctx,
			`INSERT INTO product_units (id, product_id, unit_name, conversion_rate, selling_price)
			 VALUES (?, ?, ?, ?, ?)`,
			unitID, productID, strings.TrimSpace(unitIn.UnitName), unitIn.ConversionRate, unitIn.SellingPrice,
		)
		if err != nil {
			if isUniqueViolation(err) {
				return nil, model.Conflict("DUPLICATE_UNIT", fmt.Sprintf("Satuan %s sudah dipakai pada produk ini", unitIn.UnitName))
			}
			return nil, model.Internal("gagal menyimpan satuan produk")
		}

		units = append(units, model.Unit{
			ID:             unitID,
			ProductID:      productID,
			UnitName:       strings.TrimSpace(unitIn.UnitName),
			ConversionRate: unitIn.ConversionRate,
			SellingPrice:   unitIn.SellingPrice,
		})
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return nil, model.Internal("gagal menyelesaikan transaksi")
	}
	committed = true

	createdAt := ""
	_ = conn.QueryRowContext(ctx, `SELECT COALESCE(created_at, '') FROM products WHERE id = ?`, productID).Scan(&createdAt)

	return &model.Product{
		ID:               productID,
		SKU:              in.SKU,
		Name:             in.Name,
		BaseUnitName:     in.BaseUnitName,
		CostPricePerBase: in.CostPricePerBase,
		CurrentStock:     0,
		Units:            units,
		CreatedAt:        createdAt,
	}, nil
}

// List mengambil seluruh produk beserta stok satuan dasar dan opsi satuannya.
func (s *ProductService) List(ctx context.Context) ([]model.Product, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, sku, name, base_unit_name, cost_price_per_base, current_stock, COALESCE(created_at, '')
		 FROM products ORDER BY rowid ASC`)
	if err != nil {
		return nil, model.Internal("gagal membaca daftar produk")
	}
	defer rows.Close()

	products := make([]model.Product, 0)
	index := make(map[string]int)

	for rows.Next() {
		var p model.Product
		if err := rows.Scan(&p.ID, &p.SKU, &p.Name, &p.BaseUnitName, &p.CostPricePerBase, &p.CurrentStock, &p.CreatedAt); err != nil {
			return nil, model.Internal("gagal membaca baris produk")
		}
		p.Units = make([]model.Unit, 0)
		index[p.ID] = len(products)
		products = append(products, p)
	}
	if err := rows.Err(); err != nil {
		return nil, model.Internal("gagal membaca daftar produk")
	}

	unitRows, err := s.db.QueryContext(ctx,
		`SELECT id, product_id, unit_name, conversion_rate, selling_price
		 FROM product_units ORDER BY rowid ASC`)
	if err != nil {
		return nil, model.Internal("gagal membaca daftar satuan")
	}
	defer unitRows.Close()

	for unitRows.Next() {
		var u model.Unit
		if err := unitRows.Scan(&u.ID, &u.ProductID, &u.UnitName, &u.ConversionRate, &u.SellingPrice); err != nil {
			return nil, model.Internal("gagal membaca baris satuan")
		}
		if idx, ok := index[u.ProductID]; ok {
			products[idx].Units = append(products[idx].Units, u)
		}
	}
	if err := unitRows.Err(); err != nil {
		return nil, model.Internal("gagal membaca daftar satuan")
	}

	return products, nil
}

func validateCreateProduct(in *model.CreateProductInput) *model.Error {
	if in.SKU == "" {
		return model.BadRequest("INVALID_REQUEST", "sku wajib diisi")
	}
	if in.Name == "" {
		return model.BadRequest("INVALID_REQUEST", "name wajib diisi")
	}
	if in.BaseUnitName == "" {
		return model.BadRequest("INVALID_REQUEST", "base_unit_name wajib diisi")
	}
	if in.CostPricePerBase < 0 {
		return model.BadRequest("INVALID_REQUEST", "cost_price_per_base tidak boleh negatif")
	}
	if len(in.Units) == 0 {
		return model.BadRequest("INVALID_REQUEST", "produk minimal wajib memiliki 1 satuan jual")
	}

	seen := make(map[string]bool, len(in.Units))
	hasConversionOne := false

	for i := range in.Units {
		unit := &in.Units[i]
		unit.UnitName = strings.TrimSpace(unit.UnitName)

		if unit.UnitName == "" {
			return model.BadRequest("INVALID_REQUEST", "unit_name wajib diisi pada setiap satuan")
		}
		if unit.ConversionRate < 1 {
			return model.BadRequest("INVALID_UNIT_CONVERSION",
				fmt.Sprintf("conversion_rate satuan %s minimal 1", unit.UnitName))
		}
		if unit.SellingPrice < 0 {
			return model.BadRequest("INVALID_REQUEST",
				fmt.Sprintf("selling_price satuan %s tidak boleh negatif", unit.UnitName))
		}
		if seen[unit.UnitName] {
			return model.BadRequest("DUPLICATE_UNIT",
				fmt.Sprintf("satuan %s ditulis lebih dari sekali", unit.UnitName))
		}
		seen[unit.UnitName] = true

		if unit.ConversionRate == 1 {
			hasConversionOne = true
		}
	}

	// Aturan wajib: minimal satu satuan jual berperan sebagai satuan terkecil.
	if !hasConversionOne {
		return model.BadRequest("INVALID_UNIT_CONVERSION",
			"produk wajib memiliki minimal 1 satuan dengan conversion_rate 1")
	}

	// Satuan dasar adalah acuan current_stock, jadi harus ada dan ber-rate 1.
	if !seen[in.BaseUnitName] {
		return model.BadRequest("INVALID_BASE_UNIT",
			fmt.Sprintf("satuan dasar %s wajib ada di daftar units", in.BaseUnitName))
	}
	for i := range in.Units {
		if in.Units[i].UnitName == in.BaseUnitName && in.Units[i].ConversionRate != 1 {
			return model.BadRequest("INVALID_BASE_UNIT",
				fmt.Sprintf("satuan dasar %s wajib memiliki conversion_rate 1", in.BaseUnitName))
		}
	}

	return nil
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint failed") || strings.Contains(msg, "constraint failed: unique")
}
