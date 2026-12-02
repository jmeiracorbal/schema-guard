-- A routine change: this is what `check` reports until the snapshot is approved again.
ALTER TABLE payments ADD COLUMN currency char(3) NOT NULL DEFAULT 'EUR';
