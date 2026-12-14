package postgres

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

const categoryFields = "id,user_id,name,normalized_name,created_at,updated_at"

func (r *Categories) Create(ctx context.Context, user uuid.UUID, name string) (domain.Category, error) {
	return r.insert(ctx, user, name, false)
}
func (r *Categories) GetOrCreate(ctx context.Context, user uuid.UUID, name string) (domain.Category, error) {
	category, err := r.GetByName(ctx, user, name)
	if !errors.Is(err, domain.ErrCategoryNotFound) {
		return category, err
	}
	category, err = r.insert(ctx, user, name, true)
	if errors.Is(err, domain.ErrCategoryNotFound) {
		// A concurrent insert won. READ COMMITTED gives this SELECT a fresh snapshot.
		return r.GetByName(ctx, user, name)
	}
	return category, err
}
func (r *Categories) insert(ctx context.Context, user uuid.UUID, name string, existing bool) (domain.Category, error) {
	display, key, err := domain.CategoryName(name)
	if err != nil {
		return domain.Category{}, err
	}
	query := "INSERT INTO public.categories(user_id,name,normalized_name) VALUES($1,$2,$3)"
	if existing {
		query += " ON CONFLICT ON CONSTRAINT categories_owner_name DO NOTHING"
	}
	return one[domain.Category](ctx, r.db, domain.ErrCategoryNotFound, query+" RETURNING "+categoryFields, user, display, key)
}
func (r *Categories) GetByID(ctx context.Context, user, id uuid.UUID) (domain.Category, error) {
	return one[domain.Category](ctx, r.db, domain.ErrCategoryNotFound, "SELECT "+categoryFields+" FROM public.categories WHERE user_id=$1 AND id=$2", user, id)
}
func (r *Categories) GetByName(ctx context.Context, user uuid.UUID, name string) (domain.Category, error) {
	_, key, err := domain.CategoryName(name)
	if err != nil {
		return domain.Category{}, err
	}
	return one[domain.Category](ctx, r.db, domain.ErrCategoryNotFound, "SELECT "+categoryFields+" FROM public.categories WHERE user_id=$1 AND normalized_name=$2", user, key)
}
func (r *Categories) ListByUser(ctx context.Context, user uuid.UUID) ([]domain.Category, error) {
	return many[domain.Category](ctx, r.db, "SELECT "+categoryFields+" FROM public.categories WHERE user_id=$1 ORDER BY normalized_name,id", user)
}
func (r *Categories) ByIDs(ctx context.Context, user uuid.UUID, ids []uuid.UUID) ([]domain.Category, error) {
	return many[domain.Category](ctx, r.db, "SELECT "+categoryFields+" FROM public.categories WHERE user_id=$1 AND id=ANY($2::uuid[])", user, ids)
}
