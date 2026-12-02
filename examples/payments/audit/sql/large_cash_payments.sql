-- Not an error, worth a look: cash payments over 10000.
SELECT p.id::text AS subject, format('cash payment of %s', p.amount) AS detail
FROM payments p
JOIN payments_cash c ON c.id = p.id
WHERE p.amount > 10000
