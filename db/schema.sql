CREATE TABLE IF NOT EXISTS menu_items (
    id SERIAL PRIMARY KEY,
    restaurant_name VARCHAR(100) NOT NULL,
    item_name VARCHAR(100) NOT NULL,
    price_paise INTEGER NOT NULL CHECK (price_paise > 0),
    is_available BOOLEAN NOT NULL DEFAULT TRUE
);

CREATE TABLE IF NOT EXISTS orders (
    id SERIAL PRIMARY KEY,
    customer_name VARCHAR(100) NOT NULL,
    menu_item_id INTEGER NOT NULL REFERENCES menu_items(id),
    quantity INTEGER NOT NULL CHECK (quantity > 0),
    total_paise INTEGER NOT NULL CHECK (total_paise > 0),
    status VARCHAR(32) NOT NULL DEFAULT 'CONFIRMED',
    rider_name VARCHAR(100),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Seed sample menu items idempotently
INSERT INTO menu_items (id, restaurant_name, item_name, price_paise, is_available)
VALUES
    (1, 'Spice Route Kitchen', 'Paneer Tikka Masala', 28000, TRUE),
    (2, 'Spice Route Kitchen', 'Garlic Butter Naan', 6500, TRUE),
    (3, 'Biryani House', 'Hyderabadi Dum Biryani', 34000, TRUE)
ON CONFLICT (id) DO NOTHING;

-- Sync sequence after manual ID inserts
SELECT setval('menu_items_id_seq', COALESCE((SELECT MAX(id) FROM menu_items), 1));
