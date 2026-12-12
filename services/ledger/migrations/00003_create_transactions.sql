-- +goose Up
CREATE TABLE public.transactions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL,
    category_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('expense','income')),
    amount_minor bigint NOT NULL CONSTRAINT transactions_positive_amount CHECK (amount_minor > 0),
    transaction_date date NOT NULL,
    description text CHECK (char_length(description) <= 1000),
    idempotency_key uuid,
    payload_hash bytea,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT transactions_owner_category FOREIGN KEY (user_id, category_id) REFERENCES public.categories(user_id, id),
    CONSTRAINT transactions_key_hash CHECK (
        (idempotency_key IS NULL AND payload_hash IS NULL) OR
        (idempotency_key IS NOT NULL AND payload_hash IS NOT NULL AND octet_length(payload_hash) = 32)
    )
);
CREATE UNIQUE INDEX transactions_owner_key ON public.transactions (user_id, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX transactions_owner_date ON public.transactions (user_id, transaction_date DESC, id DESC);
CREATE INDEX transactions_owner_category_date ON public.transactions (user_id, category_id, transaction_date DESC, id DESC);

-- +goose Down
DROP TABLE public.transactions;
