package repository

import (
	"context"
	"strconv"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbgroup "github.com/Wei-Shaw/sub2api/ent/group"
	"github.com/Wei-Shaw/sub2api/internal/domain"

	"entgo.io/ent/dialect"
)

func createRegistrationGroup(ctx context.Context, client *dbent.Client, userID int64, email string) error {
	localPart := email
	if at := strings.LastIndexByte(email, '@'); at >= 0 {
		localPart = email[:at]
	}
	base := "group_" + localPart
	if client.Driver().Dialect() == dialect.SQLite {
		return createSQLiteRegistrationGroup(ctx, client, userID, base)
	}
	suffix := ""
	for attempt := 1; ; attempt++ {
		// The active-name index resolves collisions even across concurrent registrations.
		result, err := client.ExecContext(ctx, `WITH new_group AS (
   INSERT INTO groups (name, platform)
   VALUES (left($1, 100 - char_length($2)) || $2, $3)
   ON CONFLICT (name) WHERE deleted_at IS NULL DO NOTHING
   RETURNING id
  )
  INSERT INTO custom_user_groups (group_id, user_id)
  SELECT id, $4 FROM new_group`, base, suffix, domain.PlatformAnthropic, userID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil || count > 0 {
			return err
		}
		suffix = "_" + strconv.Itoa(attempt+1)
	}
}

// SQLite cannot use INSERT inside a CTE. The caller's transaction still makes
// the user, group and ownership link atomic when running the SQLite fixtures.
func createSQLiteRegistrationGroup(ctx context.Context, client *dbent.Client, userID int64, base string) error {
	suffix := ""
	for attempt := 1; ; attempt++ {
		name := []rune(base)
		if limit := 100 - len(suffix); len(name) > limit {
			name = name[:limit]
		}
		groupName := string(name) + suffix
		exists, err := client.Group.Query().Where(dbgroup.NameEQ(groupName)).Exist(ctx)
		if err != nil {
			return err
		}
		if exists {
			suffix = "_" + strconv.Itoa(attempt+1)
			continue
		}
		group, err := client.Group.Create().SetName(groupName).SetPlatform(domain.PlatformAnthropic).Save(ctx)
		if err != nil {
			return err
		}
		_, err = client.ExecContext(ctx, "INSERT INTO custom_user_groups (group_id, user_id) VALUES ($1, $2)", group.ID, userID)
		return err
	}
}
