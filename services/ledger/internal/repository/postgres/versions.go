package postgres

import (
	"context"

	"github.com/google/uuid"
)

func (r *Versions) Get(ctx context.Context, user uuid.UUID) (int64, error) {
	var version int64
	err := r.db.QueryRow(ctx, "SELECT COALESCE((SELECT version FROM public.report_versions WHERE user_id=$1),0)", user).Scan(&version)
	return version, classify(ctx, err)
}
func (r *Versions) Increment(ctx context.Context, user uuid.UUID) (int64, error) {
	var version int64
	err := r.db.QueryRow(ctx, `INSERT INTO public.report_versions(user_id,version) VALUES($1,1)
 ON CONFLICT(user_id) DO UPDATE SET version=report_versions.version+1,updated_at=clock_timestamp() RETURNING version`, user).Scan(&version)
	return version, classify(ctx, err)
}
