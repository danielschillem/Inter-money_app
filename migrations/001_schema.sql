-- =============================================================================
-- INTER-MONEY - Schema PostgreSQL complet
-- Version : 1.0.0
-- =============================================================================

CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
CREATE EXTENSION IF NOT EXISTS "pgcrypto";

CREATE TYPE operator_name AS ENUM ('orange', 'moov', 'coris');

CREATE TYPE tx_status AS ENUM (
    'pending', 'debited', 'success', 'failed', 'refunding', 'refunded'
);

CREATE TYPE tx_direction AS ENUM ('debit', 'credit', 'refund');

CREATE TYPE kyc_level AS ENUM ('basic', 'standard', 'enhanced');

CREATE TYPE float_event_type AS ENUM ('debit', 'credit', 'refund', 'topup', 'adjustment');

CREATE TYPE alert_level AS ENUM ('normal', 'warning', 'critical');

CREATE TABLE users (
    id              UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    phone           VARCHAR(20) NOT NULL,
    phone_hash      BYTEA NOT NULL,
    operator        operator_name NOT NULL,
    kyc_level       kyc_level NOT NULL DEFAULT 'basic',
    is_active       BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT users_phone_unique UNIQUE (phone),
    CONSTRAINT users_phone_hash_unique UNIQUE (phone_hash),
    CONSTRAINT users_phone_format CHECK (phone ~ '^\+226[0-9]{8}$')
);

CREATE INDEX idx_users_phone_hash ON users (phone_hash);
CREATE INDEX idx_users_operator ON users (operator);

CREATE TABLE kyc_documents (
    id              UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    user_id         UUID NOT NULL REFERENCES users(id),
    doc_type        VARCHAR(50) NOT NULL,
    doc_reference   VARCHAR(100) NOT NULL,
    verified_at     TIMESTAMPTZ,
    verified_by     VARCHAR(100),
    storage_key     VARCHAR(255),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_kyc_user ON kyc_documents (user_id);

CREATE TABLE transactions (
    id                  UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    reference           VARCHAR(64) NOT NULL,
    source_phone        VARCHAR(20) NOT NULL,
    source_operator     operator_name NOT NULL,
    target_phone        VARCHAR(20) NOT NULL,
    target_operator     operator_name NOT NULL,
    amount              BIGINT NOT NULL CHECK (amount > 0),
    fee_amount          BIGINT NOT NULL DEFAULT 0 CHECK (fee_amount >= 0),
    total_debited       BIGINT NOT NULL CHECK (total_debited = amount + fee_amount),
    status              tx_status NOT NULL DEFAULT 'pending',
    failure_reason      TEXT,
    orange_tx_id        VARCHAR(128),
    moov_tx_id          VARCHAR(128),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    debited_at          TIMESTAMPTZ,
    credited_at         TIMESTAMPTZ,
    completed_at        TIMESTAMPTZ,
    refunded_at         TIMESTAMPTZ,
    initiated_by        UUID REFERENCES users(id),
    ip_address          INET,
    user_agent          VARCHAR(255),
    CONSTRAINT tx_reference_unique UNIQUE (reference),
    CONSTRAINT tx_operators_different CHECK (
        source_operator != target_operator OR source_phone != target_phone
    ),
    CONSTRAINT tx_amount_bceao_limit CHECK (amount <= 5000000)
);

CREATE INDEX idx_tx_status ON transactions (status);
CREATE INDEX idx_tx_source_phone ON transactions (source_phone);
CREATE INDEX idx_tx_target_phone ON transactions (target_phone);
CREATE INDEX idx_tx_created_at ON transactions (created_at DESC);
CREATE INDEX idx_tx_reference ON transactions (reference);
CREATE INDEX idx_tx_orange_id ON transactions (orange_tx_id) WHERE orange_tx_id IS NOT NULL;
CREATE INDEX idx_tx_moov_id ON transactions (moov_tx_id) WHERE moov_tx_id IS NOT NULL;
CREATE INDEX idx_tx_status_pending ON transactions (created_at) WHERE status = 'pending';

CREATE TABLE transaction_events (
    id              BIGSERIAL PRIMARY KEY,
    tx_id           UUID NOT NULL REFERENCES transactions(id),
    event_type      VARCHAR(64) NOT NULL,
    operator        operator_name,
    operator_ref    VARCHAR(128),
    payload         JSONB,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_tx_events_tx_id ON transaction_events (tx_id, created_at);

CREATE TABLE float_accounts (
    id              UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    operator        operator_name NOT NULL,
    balance         BIGINT NOT NULL DEFAULT 0 CHECK (balance >= 0),
    alert_level     alert_level NOT NULL DEFAULT 'normal',
    last_topup_at   TIMESTAMPTZ,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT float_operator_unique UNIQUE (operator)
);

INSERT INTO float_accounts (operator, balance) VALUES
    ('orange', 1200000),
    ('moov',    800000);

CREATE TABLE float_events (
    id              BIGSERIAL PRIMARY KEY,
    operator        operator_name NOT NULL,
    event_type      float_event_type NOT NULL,
    amount          BIGINT NOT NULL CHECK (amount > 0),
    balance_before  BIGINT NOT NULL,
    balance_after   BIGINT NOT NULL,
    tx_id           UUID REFERENCES transactions(id),
    note            TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_float_events_operator ON float_events (operator, created_at DESC);
CREATE INDEX idx_float_events_tx ON float_events (tx_id) WHERE tx_id IS NOT NULL;

CREATE TABLE otp_codes (
    id              UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    phone           VARCHAR(20) NOT NULL,
    code_hash       BYTEA NOT NULL,
    tx_reference    VARCHAR(64),
    attempts        SMALLINT NOT NULL DEFAULT 0,
    is_used         BOOLEAN NOT NULL DEFAULT false,
    expires_at      TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '5 minutes',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_otp_phone ON otp_codes (phone, expires_at) WHERE is_used = false;

CREATE TABLE webhooks_incoming (
    id              BIGSERIAL PRIMARY KEY,
    operator        operator_name NOT NULL,
    operator_tx_id  VARCHAR(128),
    payload         JSONB NOT NULL,
    signature       VARCHAR(512),
    signature_valid BOOLEAN,
    processed       BOOLEAN NOT NULL DEFAULT false,
    processed_at    TIMESTAMPTZ,
    tx_id           UUID REFERENCES transactions(id),
    error           TEXT,
    received_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_webhooks_unprocessed ON webhooks_incoming (received_at)
    WHERE processed = false;
CREATE INDEX idx_webhooks_operator_tx ON webhooks_incoming (operator, operator_tx_id);

CREATE TABLE reconciliation_reports (
    id              UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    operator        operator_name NOT NULL,
    period_date     DATE NOT NULL,
    tx_count_inter  INTEGER NOT NULL,
    tx_count_op     INTEGER NOT NULL,
    amount_inter    BIGINT NOT NULL,
    amount_op       BIGINT NOT NULL,
    discrepancies   JSONB,
    status          VARCHAR(20) NOT NULL DEFAULT 'pending',
    resolved_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT recon_unique_period UNIQUE (operator, period_date)
);

CREATE TABLE admin_users (
    id              UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    email           VARCHAR(255) NOT NULL UNIQUE,
    password_hash   VARCHAR(255) NOT NULL,
    role            VARCHAR(50) NOT NULL DEFAULT 'operator',
    is_active       BOOLEAN NOT NULL DEFAULT true,
    last_login_at   TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE audit_log (
    id              BIGSERIAL PRIMARY KEY,
    admin_id        UUID REFERENCES admin_users(id),
    action          VARCHAR(100) NOT NULL,
    entity_type     VARCHAR(50),
    entity_id       VARCHAR(100),
    before_state    JSONB,
    after_state     JSONB,
    ip_address      INET,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_audit_entity ON audit_log (entity_type, entity_id);
CREATE INDEX idx_audit_admin ON audit_log (admin_id, created_at DESC);

CREATE VIEW v_float_status AS
SELECT
    fa.operator,
    fa.balance,
    fa.alert_level,
    ROUND(fa.balance::NUMERIC / NULLIF(SUM(fa2.balance) OVER (), 0) * 100, 1) AS pct_of_total,
    fa.last_topup_at,
    fa.updated_at
FROM float_accounts fa, float_accounts fa2
GROUP BY fa.operator, fa.balance, fa.alert_level, fa.last_topup_at, fa.updated_at;

CREATE VIEW v_tx_today AS
SELECT
    t.reference,
    t.source_operator,
    t.target_operator,
    t.amount,
    t.fee_amount,
    t.status,
    t.created_at,
    t.completed_at,
    EXTRACT(EPOCH FROM (t.completed_at - t.created_at))::INTEGER AS duration_seconds
FROM transactions t
WHERE t.created_at >= CURRENT_DATE
ORDER BY t.created_at DESC;

CREATE VIEW v_daily_summary AS
SELECT
    DATE(created_at) AS day,
    source_operator,
    target_operator,
    COUNT(*) AS tx_count,
    SUM(amount) AS total_amount,
    SUM(fee_amount) AS total_fees,
    COUNT(*) FILTER (WHERE status = 'success') AS success_count,
    COUNT(*) FILTER (WHERE status = 'failed') AS failed_count,
    COUNT(*) FILTER (WHERE status IN ('refunding', 'refunded')) AS refund_count
FROM transactions
GROUP BY DATE(created_at), source_operator, target_operator
ORDER BY day DESC, source_operator, target_operator;

CREATE OR REPLACE FUNCTION set_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_users_updated_at
    BEFORE UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TRIGGER trg_float_updated_at
    BEFORE UPDATE ON float_accounts
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE OR REPLACE FUNCTION protect_tx_amounts()
RETURNS TRIGGER AS $$
BEGIN
    IF OLD.amount != NEW.amount
        OR OLD.total_debited != NEW.total_debited
        OR OLD.source_phone != NEW.source_phone
        OR OLD.target_phone != NEW.target_phone
        OR OLD.source_operator != NEW.source_operator
        OR OLD.target_operator != NEW.target_operator
    THEN
        RAISE EXCEPTION 'Les champs financiers d une transaction sont immuables apres creation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_protect_tx_amounts
    BEFORE UPDATE ON transactions
    FOR EACH ROW EXECUTE FUNCTION protect_tx_amounts();

CREATE OR REPLACE FUNCTION debit_float(
    p_operator      operator_name,
    p_amount        BIGINT,
    p_tx_id         UUID,
    OUT success     BOOLEAN,
    OUT new_balance BIGINT,
    OUT new_level   alert_level
) AS $$
DECLARE
    v_balance_before    BIGINT;
    v_balance_after     BIGINT;
    v_total_float       BIGINT;
    v_pct               NUMERIC;
BEGIN
    SELECT balance INTO v_balance_before
    FROM float_accounts
    WHERE operator = p_operator
    FOR UPDATE;

    IF v_balance_before < p_amount THEN
        success := false;
        new_balance := v_balance_before;
        new_level := (SELECT alert_level FROM float_accounts WHERE operator = p_operator);
        RETURN;
    END IF;

    v_balance_after := v_balance_before - p_amount;

    SELECT SUM(balance) INTO v_total_float FROM float_accounts;
    v_pct := v_balance_after::NUMERIC / NULLIF(v_total_float, 0) * 100;

    new_level := CASE
        WHEN v_pct < 15 THEN 'critical'::alert_level
        WHEN v_pct < 30 THEN 'warning'::alert_level
        ELSE 'normal'::alert_level
    END;

    UPDATE float_accounts
    SET balance = v_balance_after,
        alert_level = new_level,
        updated_at = NOW()
    WHERE operator = p_operator;

    INSERT INTO float_events (operator, event_type, amount, balance_before, balance_after, tx_id)
    VALUES (p_operator, 'debit', p_amount, v_balance_before, v_balance_after, p_tx_id);

    success := true;
    new_balance := v_balance_after;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION generate_tx_reference()
RETURNS VARCHAR AS $$
DECLARE
    v_date  VARCHAR(8);
    v_rand  VARCHAR(8);
BEGIN
    v_date := TO_CHAR(NOW(), 'YYYYMMDD');
    v_rand := UPPER(SUBSTRING(MD5(RANDOM()::TEXT), 1, 8));
    RETURN 'IM-' || v_date || '-' || v_rand;
END;
$$ LANGUAGE plpgsql;

COMMENT ON TABLE transactions IS
    'Ledger principal Inter-Money. Immuable sur les champs financiers.';
COMMENT ON TABLE float_accounts IS
    'Soldes float par operateur. Mis a jour via debit_float() pour atomicite.';
COMMENT ON TABLE transaction_events IS
    'Journal chronologique immuable. INSERT only.';
COMMENT ON TABLE webhooks_incoming IS
    'Callbacks bruts des operateurs. Conservés 90 jours pour audit BCEAO.';
