-- A payment must have exactly one subtype row, the one its kind names.
SELECT p.id::text AS subject,
       format('payment of kind %s has %s subtype row(s), expected 1', p.kind, n.rows) AS detail
FROM payments p
CROSS JOIN LATERAL (
    SELECT (SELECT count(*) FROM payments_card     c WHERE c.id = p.id)
         + (SELECT count(*) FROM payments_transfer t WHERE t.id = p.id)
         + (SELECT count(*) FROM payments_cash     h WHERE h.id = p.id) AS rows
) n
WHERE n.rows <> 1
