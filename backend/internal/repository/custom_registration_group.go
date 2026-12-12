package repository

import (
	"context"
	"strconv"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbgroup "github.com/Wei-Shaw/sub2api/ent/group"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"entgo.io/ent/dialect"
)

func createRegistrationResources(ctx context.Context, client *dbent.Client, userID int64, email, keyPrefix string) error {
	secret, err := service.GenerateAPIKey(keyPrefix)
	if err != nil {
		return err
	}
	base := strings.NewReplacer("@", "_", ".", "_").Replace(email)
	suffix := ""
	for attempt := 1; ; attempt++ {
		// Ent validates the 100-byte name limit. Leave room for both the
		// longer prefix and the collision suffix without splitting a rune.
		if limit := 100 - len("group_") - len(suffix); len(base) > limit {
			base = strings.ToValidUTF8(base[:limit], "")
		}
		groupName, keyName := "group_"+base+suffix, "key_"+base+suffix
		created, err := insertRegistrationResources(ctx, client, userID, groupName, keyName, secret)
		if err != nil || created {
			return err
		}
		suffix = "_" + strconv.Itoa(attempt+1)
	}
}

// A taken group name leaves all three tables untouched so the caller can retry.
func insertRegistrationResources(ctx context.Context, client *dbent.Client, userID int64, groupName, keyName, secret string) (bool, error) {
	if client.Driver().Dialect() == dialect.SQLite {
		// SQLite fixtures lack the PostgreSQL partial unique index and writable CTEs.
		exists, err := client.Group.Query().Where(dbgroup.NameEQ(groupName)).Exist(ctx)
		if err != nil || exists {
			return false, err
		}
		group, err := client.Group.Create().SetName(groupName).SetPlatform(domain.PlatformAnthropic).Save(ctx)
		if err != nil {
			return false, err
		}
		_, err = client.ExecContext(ctx, "INSERT INTO custom_user_groups (group_id, user_id) VALUES ($1, $2)", group.ID, userID)
		if err != nil {
			return false, err
		}
		err = client.APIKey.Create().SetUserID(userID).SetGroupID(group.ID).SetName(keyName).SetKey(secret).Exec(ctx)
		return err == nil, err
	}
	result, err := client.ExecContext(ctx, `
		WITH new_group AS (
			INSERT INTO groups (name, platform) VALUES ($1, $2)
			ON CONFLICT (name) WHERE deleted_at IS NULL DO NOTHING
			RETURNING id
		), owned_group AS (
			INSERT INTO custom_user_groups (group_id, user_id)
			SELECT id, $3 FROM new_group
			RETURNING group_id, user_id
		)
		INSERT INTO api_keys (user_id, group_id, name, key)
		SELECT user_id, group_id, $4, $5 FROM owned_group`,
		groupName, domain.PlatformAnthropic, userID, keyName, secret)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}
