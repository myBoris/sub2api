package accountbilling

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBillingDetailPostgres(t *testing.T) {
	db, store := balancePaymentTestDatabase(t)
	ctx := context.Background()
	// These are disposable fixture tables in the test's private schema.
	_, err := db.Exec(`ALTER TABLE users ADD username TEXT, ADD email TEXT;
		ALTER TABLE accounts ADD extra JSONB, ADD credentials JSONB, ADD parent_account_id BIGINT;
		CREATE TABLE groups(id BIGINT PRIMARY KEY, name TEXT, deleted_at TIMESTAMPTZ);
		CREATE TABLE custom_user_groups(group_id BIGINT PRIMARY KEY, user_id BIGINT);
		CREATE TABLE account_groups(account_id BIGINT, group_id BIGINT);
		INSERT INTO users(id,status,role,username,email) VALUES
			(1,'active','user','Alice','alice@example.com'),(2,'active','user','Bob','bob@example.com');
		INSERT INTO accounts(id,name,platform,extra,credentials,parent_account_id) VALUES
			(11,'Main','openai','{"email_address":" admin-ai@example.com ","email":"other"}',
				'{"email":"parent@example.com","access_token":"private-token"}',NULL),
			(12,'Shadow','openai',NULL,NULL,11),
			(13,'Other','openai',NULL,NULL,NULL),
			(14,'Spare','openai','{"email":"spare@example.com"}',NULL,NULL),
			(15,'Unassigned','openai',NULL,NULL,NULL),
			(16,'Deleted','openai',NULL,NULL,NULL);
		UPDATE accounts SET deleted_at=NOW() WHERE id=16;
		INSERT INTO groups VALUES(3,'Owned',NULL),(4,'Other owner',NULL),(5,'Empty',NULL),(6,'Deleted',NOW());
		INSERT INTO custom_user_groups VALUES(3,1),(4,2),(5,1),(6,1);
		INSERT INTO custom_user_accounts VALUES(11,1),(12,1),(13,2),(16,1);
		INSERT INTO account_groups VALUES(11,3),(11,4),(11,6);
		INSERT INTO custom_account_billing(account_id,renewal_date,price_cents,created_at) VALUES
			(11,'2027-01-31',1000,'2026-11-01'),(14,NULL,0,'2026-11-01');
		INSERT INTO custom_billing_renewal_schedule(account_id,anchor_date) VALUES(11,'2027-01-31');
		INSERT INTO custom_account_billing_access(account_id,valid_through) VALUES(11,'2027-01-31')`)
	require.NoError(t, err)

	detail, err := store.Detail(ctx, 11)
	require.NoError(t, err)
	require.Equal(t, "2026-11-22", detail.Today)
	require.Equal(t, 31, detail.RenewalDay)
	require.Equal(t, "admin-ai@example.com", detail.Account.AccountEmail)
	require.Equal(t, &AccountOwner{ID: 1, Username: "Alice", Email: "alice@example.com"}, detail.Account.Owner)
	require.Equal(t, []string{"Empty", "Owned"}, detail.OwnerGroups)
	require.Len(t, detail.LinkedAccounts, 2)
	require.Equal(t, int64(11), detail.LinkedAccounts[0].ID)
	require.Equal(t, []AccountGroup{{Name: "Other owner", OwnerID: billingTestInt(2)}, {Name: "Owned", OwnerID: billingTestInt(1)}}, detail.LinkedAccounts[0].Groups)
	require.Equal(t, LinkedAccount{ID: 12, Name: "Shadow", Email: "parent@example.com", Groups: []AccountGroup{}}, detail.LinkedAccounts[1])
	raw, err := json.Marshal(detail)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-token")
	require.NotContains(t, string(raw), "bob@example.com")

	spare, err := store.Detail(ctx, 14)
	require.NoError(t, err)
	require.Nil(t, spare.Account.Owner)
	require.Empty(t, spare.OwnerGroups)
	require.Len(t, spare.LinkedAccounts, 1)
	require.Equal(t, "spare@example.com", spare.LinkedAccounts[0].Email)
	_, err = store.Detail(ctx, 13)
	require.ErrorIs(t, err, ErrNotFound)

	_, err = store.UpdateHistory(ctx, 11, History{Month: "2026-11", Status: "paid", Amount: 2500})
	require.NoError(t, err)
	changed := true
	update := AccountUpdate{RenewalDate: paymentDate("2027-02-28"), RenewalDay: 31, DateOnly: true,
		RenewalDateChanged: &changed, PaymentStatus: "unpaid", Price: 1000}
	saved, err := store.UpdateAccount(ctx, 11, update)
	require.NoError(t, err)
	require.Equal(t, update.RenewalDate, saved.ValidThrough)
	require.Equal(t, update.RenewalDate, saved.RenewalDate)
	detail, err = store.Detail(ctx, 11)
	require.NoError(t, err)
	require.Equal(t, 31, detail.RenewalDay)
	require.Equal(t, "paid", detail.Account.PaymentStatus)
	require.Equal(t, Money(2500), detail.Account.Price)
	update.RenewalDate = paymentDate("2027-02-23")
	_, err = store.UpdateAccount(ctx, 11, update)
	require.ErrorIs(t, err, ErrInvalid)
	store.now = func() time.Time { return renewalTestTimeRaw("2027-03-01") }
	detail, err = store.Detail(ctx, 11)
	require.NoError(t, err)
	require.Equal(t, paymentDate("2027-03-31"), detail.Account.RenewalDate)
	require.Equal(t, paymentDate("2027-02-28"), detail.Account.ValidThrough)
}
