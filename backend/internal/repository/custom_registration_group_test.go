package repository

import (
	"context"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/stretchr/testify/require"
)

func TestRegistrationGroupPostgresRetriesOnlyTheConflictingPlatform(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })

	// A multibyte local part exercises truncation at each different suffix length.
	expectPair := func(platform, stem string, inserted int64) {
		mock.ExpectExec(`WITH new_group AS .*INSERT INTO groups .*INSERT INTO custom_user_groups .*INSERT INTO api_keys`).
			WithArgs("group_"+stem, platform, int64(42), "key_"+stem, sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(0, inserted))
	}
	expectPair("anthropic", strings.Repeat("名", 31), 1)
	expectPair("openai", strings.Repeat("名", 29)+"_openai", 0)
	expectPair("openai", strings.Repeat("名", 28)+"_openai_2", 1)
	expectPair("antigravity", strings.Repeat("名", 27)+"_antigravity", 1)

	err = createRegistrationResources(context.Background(), client, 42, strings.Repeat("名", 32)+"@example.com", "signup-")
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}
