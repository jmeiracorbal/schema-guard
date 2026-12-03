CREATE SCHEMA audit_ok;

CREATE TABLE audit_ok.items (
    id   uuid PRIMARY KEY,
    kind varchar(10) NOT NULL CHECK (kind IN ('a', 'b')),
    name text NOT NULL,
    name_lower text GENERATED ALWAYS AS (lower(name)) STORED,
    UNIQUE (id, kind)
);

CREATE TABLE audit_ok.items_a (
    id      uuid PRIMARY KEY,
    kind    varchar(10) NOT NULL DEFAULT 'a' CHECK (kind = 'a'),
    extra_a text NOT NULL,
    FOREIGN KEY (id, kind) REFERENCES audit_ok.items (id, kind) ON DELETE CASCADE
);

CREATE TABLE audit_ok.items_b (
    id      uuid PRIMARY KEY,
    kind    varchar(10) NOT NULL DEFAULT 'b' CHECK (kind = 'b'),
    extra_b text NOT NULL,
    FOREIGN KEY (id, kind) REFERENCES audit_ok.items (id, kind) ON DELETE CASCADE
);

INSERT INTO audit_ok.items (id, kind, name) VALUES
    ('00000000-0000-0000-0000-000000000001', 'a', 'first'),
    ('00000000-0000-0000-0000-000000000002', 'b', 'second'),
    ('00000000-0000-0000-0000-000000000003', 'a', 'third, without subtype row');
INSERT INTO audit_ok.items_a (id, extra_a) VALUES ('00000000-0000-0000-0000-000000000001', 'x');
INSERT INTO audit_ok.items_b (id, extra_b) VALUES ('00000000-0000-0000-0000-000000000002', 'y');
