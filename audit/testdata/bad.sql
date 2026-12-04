CREATE SCHEMA audit_bad;

CREATE TABLE audit_bad.items (
    id   uuid PRIMARY KEY,
    kind varchar(10) NOT NULL CHECK (kind IN ('a', 'b', 'c')),
    name text,
    source_kind text GENERATED ALWAYS AS (CASE WHEN kind = 'a' THEN 'x' ELSE 'y' END) STORED,
    UNIQUE (id, kind),
    CONSTRAINT name_by_kind CHECK ((kind = 'a' AND name IS NOT NULL) OR kind <> 'a')
);

CREATE TABLE audit_bad.items_a (
    id   uuid PRIMARY KEY,
    kind varchar(10) NOT NULL CHECK (kind = 'a'),
    FOREIGN KEY (id, kind) REFERENCES audit_bad.items (id, kind) ON DELETE RESTRICT
);

-- items_b is declared by the rules and does not exist.

CREATE TABLE audit_bad.items_c (
    id   uuid PRIMARY KEY,
    kind varchar(10) NOT NULL CHECK (kind = 'c'),
    FOREIGN KEY (id, kind) REFERENCES audit_bad.items (id, kind) ON DELETE CASCADE
);
