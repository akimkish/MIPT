-- +goose Up
CREATE TABLE accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username TEXT UNIQUE NOT NULL,
    password_hash BYTEA NOT NULL
);
-- Старые записи сохраняются без владельца и недоступны через API.
ALTER TABLE expenses ADD COLUMN owner_id UUID REFERENCES accounts(id);
ALTER TABLE budgets ADD COLUMN owner_id UUID REFERENCES accounts(id),
    DROP CONSTRAINT budgets_category_key, ADD UNIQUE NULLS NOT DISTINCT (owner_id, category);
CREATE INDEX expenses_owner_category ON expenses(owner_id,category);
CREATE INDEX expenses_owner_date ON expenses(owner_id,date);

-- +goose Down
-- Откат с личными данными объединил бы журналы.
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS (SELECT FROM accounts) THEN RAISE EXCEPTION 'Export accounts and personal data before downgrade'; END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE budgets DROP COLUMN owner_id, ADD UNIQUE(category);
ALTER TABLE expenses DROP COLUMN owner_id;
DROP TABLE accounts;
