CREATE SEQUENCE usage_observation_revision;

ALTER TABLE usage_accounts
    ADD COLUMN observation_revision bigint NOT NULL DEFAULT nextval('usage_observation_revision'),
    ADD COLUMN ordinary_restriction_cleared boolean NOT NULL DEFAULT false;

ALTER TABLE usage_limits ADD COLUMN restriction_cleared boolean NOT NULL DEFAULT false;

-- A fresh refusal can leave every other column unchanged. A new row must also get a fresh
-- revision when an account disappears and returns to the same slot.
CREATE FUNCTION advance_usage_observation_revision() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.observation_revision = nextval('usage_observation_revision');
    RETURN NEW;
END;
$$;

CREATE TRIGGER usage_observation_changed BEFORE UPDATE ON usage_accounts
    FOR EACH ROW EXECUTE FUNCTION advance_usage_observation_revision();
