// Package maintenance contains retryable operational reconciliation tasks.
package maintenance

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/files"
)

// ReconcileFiles removes expired reservations and explicitly deleted objects.
// Database metadata is selected first and remains retryable if object deletion
// fails; no attached object is eligible for this task.
func ReconcileFiles(ctx context.Context, pool *pgxpool.Pool, store files.Store, limit int) (int, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := pool.Query(ctx, `
		SELECT id, object_key
		FROM files
		WHERE storage_cleaned_at IS NULL
		  AND (state = 'deleted'
		   OR (state = 'reserved' AND reservation_expires_at IS NOT NULL AND reservation_expires_at <= now()))
		ORDER BY created_at
		LIMIT $1
	`, limit)
	if err != nil {
		return 0, fmt.Errorf("select files for reconciliation: %w", err)
	}
	defer rows.Close()
	type candidate struct{ id, key string }
	candidates := make([]candidate, 0, limit)
	for rows.Next() {
		var item candidate
		if err := rows.Scan(&item.id, &item.key); err != nil {
			return 0, fmt.Errorf("scan file reconciliation candidate: %w", err)
		}
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate file reconciliation candidates: %w", err)
	}
	removed := 0
	for _, item := range candidates {
		if err := store.Delete(ctx, item.key); err != nil {
			continue
		}
		if _, err := pool.Exec(ctx, `
			UPDATE files SET state='deleted', deleted_at=COALESCE(deleted_at, $2), reservation_expires_at=NULL, storage_cleaned_at=$2
			WHERE id=$1 AND state IN ('deleted', 'reserved')
		`, item.id, time.Now().UTC()); err != nil {
			return removed, fmt.Errorf("mark reconciled file %s: %w", item.id, err)
		}
		removed++
	}
	return removed, nil
}
