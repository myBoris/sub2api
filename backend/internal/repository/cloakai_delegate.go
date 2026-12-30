package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/ent/setting"
)

// Registration can race on separate replicas. Never replace another node's binding.
func (r *settingRepository) CreateCloakBinding(ctx context.Context, key, value string) error {
	return r.client.Setting.Create().SetKey(key).SetValue(value).SetUpdatedAt(time.Now()).
		OnConflictColumns(setting.FieldKey).Ignore().Exec(ctx)
}
