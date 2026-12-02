-- A supertype/subtype hierarchy: every payment has exactly one subtype row,
-- chosen by payments.kind.
CREATE TABLE payments (
    id         bigint      NOT NULL PRIMARY KEY,
    kind       text        NOT NULL CHECK (kind IN ('card', 'transfer', 'cash')),
    amount     numeric(12, 2) NOT NULL CHECK (amount > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id, kind)
);

CREATE TABLE payments_card (
    id        bigint PRIMARY KEY,
    kind      text   NOT NULL DEFAULT 'card' CHECK (kind = 'card'),
    last4     char(4) NOT NULL,
    FOREIGN KEY (id, kind) REFERENCES payments (id, kind) ON DELETE CASCADE
);

CREATE TABLE payments_transfer (
    id        bigint PRIMARY KEY,
    kind      text   NOT NULL DEFAULT 'transfer' CHECK (kind = 'transfer'),
    iban      text   NOT NULL,
    FOREIGN KEY (id, kind) REFERENCES payments (id, kind) ON DELETE CASCADE
);

CREATE TABLE payments_cash (
    id          bigint PRIMARY KEY,
    kind        text   NOT NULL DEFAULT 'cash' CHECK (kind = 'cash'),
    register_id text   NOT NULL,
    FOREIGN KEY (id, kind) REFERENCES payments (id, kind) ON DELETE CASCADE
);

-- At commit, a payment must have its subtype row.
CREATE FUNCTION payments_require_subtype() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    found boolean;
BEGIN
    EXECUTE format('SELECT EXISTS (SELECT 1 FROM %I WHERE id = $1)', 'payments_' || NEW.kind)
        INTO found USING NEW.id;
    IF NOT found THEN
        RAISE EXCEPTION 'payment % (%) has no subtype row', NEW.id, NEW.kind;
    END IF;
    RETURN NULL;
END $$;

CREATE CONSTRAINT TRIGGER payments_has_subtype
    AFTER INSERT ON payments
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION payments_require_subtype();
