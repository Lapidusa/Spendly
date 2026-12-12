-- +goose Up
CREATE TABLE public.categories (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL,
    name text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 100),
    normalized_name text COLLATE "C" NOT NULL CHECK (char_length(btrim(normalized_name)) BETWEEN 1 AND 300),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT categories_owner_name UNIQUE (user_id, normalized_name),
    CONSTRAINT categories_owner_id UNIQUE (user_id, id)
);

-- +goose Down
DROP TABLE public.categories;
