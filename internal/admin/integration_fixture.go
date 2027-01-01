//go:build integration

package admin

import (
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// GrantTestSubscription exercises the panel's grant and audit transaction.
func GrantTestSubscription(t *testing.T, pool *pgxpool.Pool, owner string) {
	t.Helper()
	conn := stdlib.OpenDBFromPool(pool)
	defer conn.Close()
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	actor := &StaffUser{ID: 1, IsActive: true}
	actor.Account = "fixture@example.test"
	request := httptest.NewRequestWithContext(t.Context(), "POST", "/admin", nil)
	if _, _, err := (resourceHandlers{database: db}).grantStandardSubscriptionToOrganizer(request, actor, owner); err != nil {
		t.Fatal(err)
	}
}
