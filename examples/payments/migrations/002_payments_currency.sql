-- `check` reports this new column until the snapshot is updated.
ALTER TABLE payments ADD COLUMN currency char(3) NOT NULL DEFAULT 'EUR';
