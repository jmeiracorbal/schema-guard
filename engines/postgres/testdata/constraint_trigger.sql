CREATE FUNCTION schema_guard_integration.orders_check() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER orders_checked AFTER INSERT ON schema_guard_integration.orders
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    EXECUTE FUNCTION schema_guard_integration.orders_check();
