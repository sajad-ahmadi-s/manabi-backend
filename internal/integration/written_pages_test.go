//go:build integration

package integration

import (
	"errors"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/descriptive"
	"math/big"
	"testing"

	"github.com/google/uuid"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/attempts"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
)

func TestWrittenPageOrderAndDeadline(t *testing.T) {
	pool := openDatabase(t)
	defer pool.Close()
	applyMigrations(t, pool)
	ctx := t.Context()
	owner, student, _, unrelated, exam, id := seedDescriptiveScenario(t, pool)
	repo := descriptive.NewPostgresRepository(pool)
	meta := auth.RequestMeta{RequestID: "pages", SourceIP: "127.0.0.1"}
	if _, err := repo.ListForOrganizer(ctx, unrelated, exam); !errors.Is(err, descriptive.ErrNotFound) {
		t.Fatalf("foreign exam: %v", err)
	}
	if items, err := repo.ListForOrganizer(ctx, owner, exam); err != nil || len(items) != 0 {
		t.Fatalf("unfinished attempt visible: %+v %v", items, err)
	}
	if _, err := attempts.NewPostgresRepository(pool).Submit(ctx, student, id, meta); !errors.Is(err, attempts.ErrUnsupportedExam) {
		t.Fatalf("objective submit: %v", err)
	}
	if _, err := repo.Finalize(ctx, student, id, meta); !errors.Is(err, descriptive.ErrNoImages) {
		t.Fatalf("empty: %v", err)
	}
	upload := func() (descriptive.Image, error) {
		return repo.AddImage(ctx, student, id, descriptive.ImageInput{ObjectKey: uuid.NewString(), OriginalName: "page.png", MediaType: "image/png", ByteSize: 12}, meta)
	}
	var ids []string
	for range descriptive.MaximumImageCount {
		page, err := upload()
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, page.ID)
	}
	if _, err := upload(); !errors.Is(err, descriptive.ErrInvalidImage) {
		t.Fatalf("excess page: %v", err)
	}
	if _, err := repo.RemoveImage(ctx, student, id, ids[0], meta); err != nil {
		t.Fatal(err)
	}
	replacement, err := upload()
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids[1:], replacement.ID)
	if _, err := pool.Exec(ctx, "UPDATE exam_attempts SET deadline_at=now() WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RemoveImage(ctx, student, id, ids[1], meta); !errors.Is(err, descriptive.ErrDeadlinePassed) {
		t.Fatalf("late removal: %v", err)
	}
	items, err := repo.ListForOrganizer(ctx, owner, exam)
	if err != nil || len(items) != 1 || items[0].Status != "timed_out" || len(items[0].Images) != len(ids) {
		t.Fatalf("expired pages: %+v %v", items, err)
	}
	for index, page := range items[0].Images {
		if page.Position != index || page.ID != ids[index] || page.FrozenAt == nil {
			t.Fatalf("order at %d: %+v", index, page)
		}
	}
	for _, score := range []*big.Rat{nil, big.NewRat(-1, 1), big.NewRat(2001, 100), big.NewRat(1, 1000)} {
		if _, err := repo.Mark(ctx, owner, id, descriptive.MarkInput{Score: score}, meta); !errors.Is(err, descriptive.ErrInvalidMark) {
			t.Fatalf("invalid score %v: %v", score, err)
		}
	}
	for _, score := range []int64{0, 20} {
		if _, err := repo.Mark(ctx, owner, id, descriptive.MarkInput{Score: big.NewRat(score, 1)}, meta); err != nil {
			t.Fatal(err)
		}
	}
}
