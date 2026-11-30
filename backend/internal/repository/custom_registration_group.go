package repository

import (
	"context"
	"strconv"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/domain"
)

func createRegistrationGroup(ctx context.Context, client *dbent.Client, userID int64, email string) error {
	localPart := email
	if at := strings.LastIndexByte(email, '@'); at >= 0 {
		localPart = email[:at]
	}
	base := "group_" + localPart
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
