package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrNoNamespace reports that the bucket has no namespace.
var ErrNoNamespace = errors.New("namespace not found")

// Roles of a bot of a namespace.
const (
	RoleUpload = "upload"
	RoleCopy   = "copy"
)

// Member is a bot or chat of a namespace with its registration at the time it was added.
type Member struct {
	ID           int64
	Registration int64
}

// Namespace is a placement configuration. The role of a chat is its type in the registry.
type Namespace struct {
	// Bucket is empty for the default namespace.
	Bucket     string
	UploadBots []Member
	CopyBots   []Member
	Chats      []Member
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Namespaces returns every namespace with its members: the default one first, then by bucket. Members are in
// id order.
func (r *Repo) Namespaces(ctx context.Context) ([]Namespace, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	rows, err := tx.Query(ctx, `
SELECT id, COALESCE(bucket, ''), created_at, updated_at FROM namespaces ORDER BY bucket NULLS FIRST`)
	if err != nil {
		return nil, fmt.Errorf("select namespaces: %w", err)
	}
	var (
		out   []Namespace
		index = map[int64]int{}
	)
	for rows.Next() {
		var (
			id int64
			n  Namespace
		)
		if err := rows.Scan(&id, &n.Bucket, &n.CreatedAt, &n.UpdatedAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan namespace: %w", err)
		}
		index[id] = len(out)
		out = append(out, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read namespaces: %w", err)
	}

	rows, err = tx.Query(ctx, `
SELECT namespace_id, role, bot_id, registration FROM namespace_bots
UNION ALL
SELECT namespace_id, '', chat_id, registration FROM namespace_chats
ORDER BY 1, 2, 3`)
	if err != nil {
		return nil, fmt.Errorf("select namespace members: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id   int64
			role string
			m    Member
		)
		if err := rows.Scan(&id, &role, &m.ID, &m.Registration); err != nil {
			return nil, fmt.Errorf("scan namespace member: %w", err)
		}
		n := &out[index[id]]
		switch role {
		case RoleUpload:
			n.UploadBots = append(n.UploadBots, m)
		case RoleCopy:
			n.CopyBots = append(n.CopyBots, m)
		default:
			n.Chats = append(n.Chats, m)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read namespace members: %w", err)
	}
	return out, nil
}

// PutNamespace replaces the members of a namespace in one transaction. An empty bucket names the default
// namespace; the namespace of a bucket is created when it does not exist.
func (r *Repo) PutNamespace(ctx context.Context, n Namespace) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	var id int64
	if n.Bucket == "" {
		err = tx.QueryRow(ctx, `UPDATE namespaces SET updated_at = now() WHERE bucket IS NULL RETURNING id`).Scan(&id)
	} else {
		err = tx.QueryRow(ctx, `
INSERT INTO namespaces (bucket) VALUES ($1)
ON CONFLICT (bucket) DO UPDATE SET updated_at = now()
RETURNING id`, n.Bucket).Scan(&id)
	}
	if err != nil {
		return fmt.Errorf("write namespace: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM namespace_bots WHERE namespace_id = $1`, id); err != nil {
		return fmt.Errorf("delete namespace bots: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM namespace_chats WHERE namespace_id = $1`, id); err != nil {
		return fmt.Errorf("delete namespace chats: %w", err)
	}
	for _, role := range []struct {
		name string
		bots []Member
	}{{RoleUpload, n.UploadBots}, {RoleCopy, n.CopyBots}} {
		for _, m := range role.bots {
			if _, err := tx.Exec(ctx,
				`INSERT INTO namespace_bots (namespace_id, role, bot_id, registration) VALUES ($1, $2, $3, $4)`,
				id, role.name, m.ID, m.Registration); err != nil {
				return fmt.Errorf("insert namespace bot: %w", err)
			}
		}
	}
	for _, m := range n.Chats {
		if _, err := tx.Exec(ctx,
			`INSERT INTO namespace_chats (namespace_id, chat_id, registration) VALUES ($1, $2, $3)`,
			id, m.ID, m.Registration); err != nil {
			return fmt.Errorf("insert namespace chat: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// PruneMembers removes from every namespace the bots and chats whose (id, registration) pair is not among the
// registered ones.
func (r *Repo) PruneMembers(ctx context.Context, bots, chats []Member) error {
	for _, p := range []struct {
		query      string
		registered []Member
	}{
		{`DELETE FROM namespace_bots m WHERE NOT EXISTS (
    SELECT 1 FROM unnest($1::bigint[], $2::bigint[]) AS e(id, registration)
    WHERE e.id = m.bot_id AND e.registration = m.registration)`, bots},
		{`DELETE FROM namespace_chats m WHERE NOT EXISTS (
    SELECT 1 FROM unnest($1::bigint[], $2::bigint[]) AS e(id, registration)
    WHERE e.id = m.chat_id AND e.registration = m.registration)`, chats},
	} {
		ids := make([]int64, len(p.registered))
		registrations := make([]int64, len(p.registered))
		for i, m := range p.registered {
			ids[i], registrations[i] = m.ID, m.Registration
		}
		if _, err := r.pool.Exec(ctx, p.query, ids, registrations); err != nil {
			return fmt.Errorf("prune namespace members: %w", err)
		}
	}
	return nil
}

// EraseNamespace deletes the namespace of a bucket and, in the same transaction, every blob of the bucket that is
// not deleted: each becomes deleted and erased, loses its wrapped key and is announced by an event. It returns
// the number of erased blobs, and ErrNoNamespace when the bucket has no namespace. The default namespace cannot
// be named.
func (r *Repo) EraseNamespace(ctx context.Context, bucket string) (int64, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	var id int64
	err = tx.QueryRow(ctx, `SELECT id FROM namespaces WHERE bucket = $1 FOR UPDATE`, bucket).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNoNamespace
	}
	if err != nil {
		return 0, fmt.Errorf("lock namespace: %w", err)
	}
	// The revision is taken before the blobs, as the recomputation of availability does.
	var revision int64
	if err := tx.QueryRow(ctx, `UPDATE availability_revision SET value = value + 1 RETURNING value`).Scan(&revision); err != nil {
		return 0, fmt.Errorf("advance availability revision: %w", err)
	}
	// INV BLB-4: the state change and the loss of the wrapped key are one transaction.
	tag, err := tx.Exec(ctx, `
WITH erased AS (
    UPDATE blobs SET state = $2, deleted_at = now(), wrapped_key = NULL, availability = 'erased',
        availability_revision = $3
    WHERE bucket = $1 AND state <> $2
    RETURNING id
)
INSERT INTO event_outbox (stream, payload)
SELECT $4, jsonb_build_object('blob_id', id, 'state', 'erased', 'revision', $3::bigint) FROM erased`,
		bucket, StateDeleted, revision, BlobEvents)
	if err != nil {
		return 0, fmt.Errorf("erase blobs: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM namespaces WHERE id = $1`, id); err != nil {
		return 0, fmt.Errorf("delete namespace: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	r.purgeable()
	return tag.RowsAffected(), nil
}
