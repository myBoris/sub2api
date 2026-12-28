package repository

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbgroup "github.com/Wei-Shaw/sub2api/ent/group"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"entgo.io/ent/dialect"
)

func createRegistrationResources(ctx context.Context, client *dbent.Client, userID int64, email, keyPrefix string) error {
	base := strings.NewReplacer("@", "_", ".", "_").Replace(email)
	// All three group/key pairs share the caller's signup transaction.
	for _, platform := range []string{domain.PlatformAnthropic, domain.PlatformOpenAI, domain.PlatformAntigravity} {
		if err := createRegistrationGroupAndKey(ctx, client, userID, base, platform, keyPrefix); err != nil {
			return fmt.Errorf("%s: %w", platform, err)
		}
	}
	return nil
}

func createRegistrationGroupAndKey(ctx context.Context, client *dbent.Client, userID int64, base, platform, keyPrefix string) error {
	secret, err := service.GenerateAPIKey(keyPrefix)
	if err != nil {
		return err
	}
	// Keep the existing Anthropic group and key naming convention.
	platformSuffix := ""
	if platform != domain.PlatformAnthropic {
		platformSuffix = "_" + platform
	}
	for attempt := 1; ; attempt++ {
		suffix := platformSuffix
		if attempt > 1 {
			suffix += "_" + strconv.Itoa(attempt)
		}
		// Keep both suffixes intact within Ent's 100-byte limit.
		if limit := 100 - len("group_") - len(suffix); len(base) > limit {
			base = strings.ToValidUTF8(base[:limit], "")
		}
		stem := base + suffix
		created, err := insertRegistrationResources(ctx, client, userID, platform, "group_"+stem, "key_"+stem, secret)
		if err != nil || created {
			return err
		}
	}
}

// A taken group name leaves all three tables untouched so the caller can retry.
func insertRegistrationResources(ctx context.Context, client *dbent.Client, userID int64, platform, groupName, keyName, secret string) (bool, error) {
	if client.Driver().Dialect() == dialect.SQLite {
		// SQLite fixtures lack the PostgreSQL partial unique index and writable CTEs.
		exists, err := client.Group.Query().Where(dbgroup.NameEQ(groupName)).Exist(ctx)
		if err != nil || exists {
			return false, err
		}
		group, err := client.Group.Create().SetName(groupName).SetPlatform(platform).Save(ctx)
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
		groupName, platform, userID, keyName, secret)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}
