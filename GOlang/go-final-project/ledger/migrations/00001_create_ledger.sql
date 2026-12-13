-- +goose Up
CREATE TABLE budgets (
    id SERIAL PRIMARY KEY,
    category TEXT UNIQUE NOT NULL,
    limit_amount NUMERIC(14,2) NOT NULL CHECK (limit_amount > 0)
);

CREATE TABLE expenses (
    id SERIAL PRIMARY KEY,
    amount NUMERIC(14,2) NOT NULL CHECK (amount <> 0),
    category TEXT NOT NULL,
    description TEXT,
    date DATE NOT NULL
);

CREATE INDEX expenses_category_idx ON expenses (category);
CREATE INDEX expenses_date_id_idx ON expenses (date DESC, id DESC);

-- +goose Down
DROP TABLE expenses;
DROP TABLE budgets;
