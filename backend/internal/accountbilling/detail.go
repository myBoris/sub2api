package accountbilling

import (
	"context"
	"database/sql"
	"strings"

	"github.com/lib/pq"
)

type AccountOwner struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

type AccountGroup struct {
	Name    string `json:"name"`
	OwnerID *int64 `json:"owner_id"`
}

type LinkedAccount struct {
	ID     int64          `json:"id"`
	Name   string         `json:"name"`
	Email  string         `json:"email"`
	Groups []AccountGroup `json:"groups"`
}

type AccountDetail struct {
	Account        Account         `json:"account"`
	Today          string          `json:"today"`
	RenewalDay     int             `json:"renewal_day"`
	OwnerGroups    []string        `json:"owner_groups"`
	LinkedAccounts []LinkedAccount `json:"linked_accounts"`
}

// Match the account manager's display priority, including shadow accounts.
// Never select the full credential or extra objects into the billing response.
const accountEmailSQL = `COALESCE(NULLIF(BTRIM(a.extra->>'email_address'),''),
	NULLIF(BTRIM(a.extra->>'email'),''), NULLIF(BTRIM(a.credentials->>'email'),''),
	BTRIM(parent.credentials->>'email'),'')`

func attachIdentities(ctx context.Context, tx *sql.Tx, accounts []Account) error {
	if len(accounts) == 0 {
		return nil
	}
	ids := make([]int64, len(accounts))
	byID := make(map[int64]*Account, len(accounts))
	for i := range accounts {
		ids[i] = accounts[i].AccountID
		byID[ids[i]] = &accounts[i]
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id, `+accountEmailSQL+`, u.id, COALESCE(u.username,''), COALESCE(u.email,'')
		FROM accounts a
		LEFT JOIN accounts parent ON parent.id=a.parent_account_id AND parent.deleted_at IS NULL
		LEFT JOIN custom_user_accounts o ON o.account_id=a.id
		LEFT JOIN users u ON u.id=o.user_id AND u.deleted_at IS NULL
		WHERE a.id=ANY($1) AND a.deleted_at IS NULL`, pq.Array(ids))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var userID sql.NullInt64
		var owner AccountOwner
		var email string
		if err = rows.Scan(&id, &email, &userID, &owner.Username, &owner.Email); err != nil {
			return err
		}
		a := byID[id]
		a.AccountEmail = email
		if userID.Valid {
			owner.ID = userID.Int64
			a.Owner = &owner
		}
	}
	return rows.Err()
}

func (a Account) MatchesSearch(search string) bool {
	fields := []string{a.AccountName, a.AccountEmail, a.Platform, a.PlanName}
	if a.Owner != nil {
		fields = append(fields, a.Owner.Username, a.Owner.Email)
	}
	return strings.Contains(strings.ToLower(strings.Join(fields, " ")), strings.ToLower(strings.TrimSpace(search)))
}

// Detail reads one ledger row and the current owner's resources in a single
// snapshot. Include unsynced accounts, but never group unassigned accounts together.
func (s *Store) Detail(ctx context.Context, id int64) (AccountDetail, error) {
	var detail AccountDetail
	if id <= 0 {
		return detail, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return detail, err
	}
	defer tx.Rollback()
	now := s.Now()
	items, err := readBillingMonth(ctx, tx, id, now.Format("2006-01"), now)
	if err != nil {
		return detail, err
	}
	if len(items) == 0 {
		return detail, ErrNotFound
	}
	detail.Account = items[0]
	detail.Today = now.Format("2006-01-02")
	var ownerID *int64
	if detail.Account.Owner != nil {
		ownerID = &detail.Account.Owner.ID
	}
	err = tx.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT EXTRACT(DAY FROM anchor_date)::int FROM custom_billing_renewal_schedule WHERE account_id=$1),0),
		ARRAY(SELECT g.name FROM custom_user_groups o JOIN groups g ON g.id=o.group_id
			WHERE o.user_id=$2 AND g.deleted_at IS NULL ORDER BY g.name,g.id)`, id, ownerID).
		Scan(&detail.RenewalDay, pq.Array(&detail.OwnerGroups))
	if err != nil {
		return detail, err
	}
	detail.LinkedAccounts, err = linkedAccounts(ctx, tx, id, ownerID)
	if err != nil {
		return detail, err
	}
	return detail, tx.Commit()
}

func linkedAccounts(ctx context.Context, tx *sql.Tx, id int64, ownerID *int64) ([]LinkedAccount, error) {
	rows, err := tx.QueryContext(ctx, `SELECT a.id,a.name,`+accountEmailSQL+`,g.name,ug.user_id
		FROM accounts a
		LEFT JOIN accounts parent ON parent.id=a.parent_account_id AND parent.deleted_at IS NULL
		LEFT JOIN account_groups ag ON ag.account_id=a.id
		LEFT JOIN groups g ON g.id=ag.group_id AND g.deleted_at IS NULL
		LEFT JOIN custom_user_groups ug ON ug.group_id=g.id
		WHERE a.deleted_at IS NULL AND (a.id=$1 OR a.id IN
			(SELECT account_id FROM custom_user_accounts WHERE user_id=$2))
		ORDER BY (a.id=$1) DESC,a.id,g.name,g.id`, id, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	accounts := []LinkedAccount{}
	for rows.Next() {
		var account LinkedAccount
		var name sql.NullString
		var group AccountGroup
		if err = rows.Scan(&account.ID, &account.Name, &account.Email, &name, &group.OwnerID); err != nil {
			return nil, err
		}
		if len(accounts) == 0 || accounts[len(accounts)-1].ID != account.ID {
			account.Groups = []AccountGroup{}
			accounts = append(accounts, account)
		}
		if name.Valid {
			group.Name = name.String
			current := &accounts[len(accounts)-1]
			current.Groups = append(current.Groups, group)
		}
	}
	return accounts, rows.Err()
}
