-- +goose Up
CREATE TABLE public.report_versions (
    user_id uuid PRIMARY KEY,
    version bigint NOT NULL CHECK (version > 0),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE public.report_versions;
