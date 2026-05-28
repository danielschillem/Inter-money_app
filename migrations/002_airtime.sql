-- =============================================================================
-- INTER-MONEY - Extension schema PostgreSQL pour le module Airtime
-- =============================================================================

CREATE TYPE airtime_network AS ENUM ('orange', 'moov', 'telecel');

CREATE TYPE airtime_status AS ENUM (
    'pending',
    'success',
    'failed',
    'refunding'
);

CREATE TABLE airtime_orders (
    id               UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    reference        VARCHAR(64) NOT NULL,
    source_phone     VARCHAR(20) NOT NULL,
    source_operator  operator_name NOT NULL,
    target_phone     VARCHAR(20) NOT NULL,
    target_network   airtime_network NOT NULL,
    amount           BIGINT NOT NULL CHECK (amount BETWEEN 100 AND 50000),
    commission       BIGINT NOT NULL CHECK (commission >= 0),
    total_debited    BIGINT NOT NULL,
    status           airtime_status NOT NULL DEFAULT 'pending',
    failure_reason   TEXT,
    operator_ref     VARCHAR(128),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at     TIMESTAMPTZ,
    initiated_by     UUID REFERENCES users(id),
    ip_address       INET,
    CONSTRAINT airtime_reference_unique UNIQUE (reference),
    CONSTRAINT airtime_amount_check CHECK (total_debited = amount + commission)
);

CREATE INDEX idx_airtime_source_phone  ON airtime_orders (source_phone);
CREATE INDEX idx_airtime_target_phone  ON airtime_orders (target_phone);
CREATE INDEX idx_airtime_status        ON airtime_orders (status);
CREATE INDEX idx_airtime_created_at    ON airtime_orders (created_at DESC);
CREATE INDEX idx_airtime_reference     ON airtime_orders (reference);

CREATE VIEW v_airtime_daily AS
SELECT
    DATE(created_at)    AS day,
    target_network,
    COUNT(*)            AS order_count,
    SUM(amount)         AS total_recharged,
    SUM(commission)     AS total_commission,
    COUNT(*) FILTER (WHERE status = 'success') AS success_count,
    COUNT(*) FILTER (WHERE status = 'failed')  AS failed_count,
    ROUND(AVG(amount))  AS avg_amount
FROM airtime_orders
GROUP BY DATE(created_at), target_network
ORDER BY day DESC, target_network;

CREATE OR REPLACE FUNCTION generate_airtime_reference()
RETURNS VARCHAR AS $$
DECLARE
    v_date VARCHAR(8);
    v_rand VARCHAR(8);
BEGIN
    v_date := TO_CHAR(NOW(), 'YYYYMMDD');
    v_rand := UPPER(SUBSTRING(MD5(RANDOM()::TEXT), 1, 8));
    RETURN 'AIR-' || v_date || '-' || v_rand;
END;
$$ LANGUAGE plpgsql;
