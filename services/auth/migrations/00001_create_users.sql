-- +goose Up
CREATE TABLE public.users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email text NOT NULL CONSTRAINT users_email_unique UNIQUE,
    password_hash text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_email_valid CHECK (email <> '' AND email = lower(btrim(email) COLLATE "und-x-icu")),
    CONSTRAINT users_hash_valid CHECK (btrim(password_hash) <> '')
);

-- +goose Down
DROP TABLE public.users;
