BEGIN;
INSERT INTO payments (id, kind, amount) VALUES (1, 'card', 20.00), (2, 'transfer', 150.00), (3, 'cash', 12000.00);
INSERT INTO payments_card (id, last4) VALUES (1, '4242');
INSERT INTO payments_transfer (id, iban) VALUES (2, 'ES9121000418450200051332');
INSERT INTO payments_cash (id, register_id) VALUES (3, 'R-7');
COMMIT;
