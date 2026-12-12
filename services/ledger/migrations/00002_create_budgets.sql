-- +goose Up
CREATE TABLE public.budgets (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL,
    category_id uuid NOT NULL,
    month date NOT NULL CONSTRAINT budgets_month_valid CHECK (extract(day FROM month) = 1),
    limit_minor bigint NOT NULL CONSTRAINT budgets_positive_limit CHECK (limit_minor > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT budgets_owner_category FOREIGN KEY (user_id, category_id) REFERENCES public.categories(user_id, id),
    CONSTRAINT budgets_owner_category_month UNIQUE (user_id, category_id, month)
);
CREATE INDEX budgets_owner_month ON public.budgets (user_id, month, category_id);

-- +goose Down
DROP TABLE public.budgets;
