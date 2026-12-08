CREATE TABLE IF NOT EXISTS qc_orders (
    id BIGSERIAL PRIMARY KEY,
    request_id VARCHAR(64) NOT NULL UNIQUE,
    customer_id VARCHAR(64) NOT NULL,
    store_id VARCHAR(32) NOT NULL,
    sku VARCHAR(64) NOT NULL,
    qty INT NOT NULL CHECK (qty > 0),
    amount_inr NUMERIC(10, 2) NOT NULL,
    reservation_id VARCHAR(64) NOT NULL,
    payment_ref VARCHAR(64) NOT NULL,
    status_code INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_qc_orders_customer ON qc_orders (customer_id);
