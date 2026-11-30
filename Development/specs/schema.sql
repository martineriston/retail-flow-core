CREATE TABLE products (
    id TEXT PRIMARY KEY,
    sku TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    base_unit_name TEXT NOT NULL,
    cost_price_per_base INTEGER NOT NULL,
    current_stock INTEGER NOT NULL DEFAULT 0 CHECK (current_stock >= 0),
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE product_units (
    id TEXT PRIMARY KEY,
    product_id TEXT NOT NULL REFERENCES products(id),
    unit_name TEXT NOT NULL,
    conversion_rate INTEGER NOT NULL CHECK (conversion_rate >= 1),
    selling_price INTEGER NOT NULL,
    UNIQUE(product_id, unit_name)
);

CREATE TABLE sales (
    id TEXT PRIMARY KEY,
    invoice_number TEXT UNIQUE NOT NULL,
    total_amount INTEGER NOT NULL,
    total_profit INTEGER NOT NULL,
    paid_amount INTEGER NOT NULL,
    change_amount INTEGER NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE sale_items (
    id TEXT PRIMARY KEY,
    sale_id TEXT NOT NULL REFERENCES sales(id),
    product_id TEXT NOT NULL REFERENCES products(id),
    unit_name TEXT NOT NULL,
    qty_sold INTEGER NOT NULL,
    base_qty_deducted INTEGER NOT NULL,
    unit_price INTEGER NOT NULL,
    subtotal INTEGER NOT NULL
);

CREATE TABLE stock_mutations (
    id TEXT PRIMARY KEY,
    product_id TEXT NOT NULL REFERENCES products(id),
    mutation_type TEXT NOT NULL CHECK (mutation_type IN ('PURCHASE', 'SALE', 'OPNAME_ADJUSTMENT')),
    reference_id TEXT NOT NULL,
    qty_change INTEGER NOT NULL,
    stock_before INTEGER NOT NULL,
    stock_after INTEGER NOT NULL,
    note TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);