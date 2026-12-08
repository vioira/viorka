package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func normalizeTagIDList(raw []string, limit int) ([]string, error) {
	if len(raw) > limit {
		return nil, subscription.ErrInvalid
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, id := range raw {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" || len(trimmed) > 128 {
			return nil, subscription.ErrInvalid
		}
		if seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out, nil
}

func validateExistingTagIDsTx(ctx context.Context, tx *sql.Tx, tagIDs []string) error {
	for _, id := range tagIDs {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM member_tags WHERE id=?)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return subscription.ErrInvalid
		}
	}
	return nil
}

func memberTagsForUserTx(ctx context.Context, tx *sql.Tx, userID string) ([]subscription.MemberTag, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.id,t.name,t.tone,t.created_at
		FROM member_tag_bindings b
		JOIN member_tags t ON t.id=b.tag_id
		WHERE b.user_id=?
		ORDER BY t.created_at ASC,t.id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := []subscription.MemberTag{}
	for rows.Next() {
		var item subscription.MemberTag
		if err := rows.Scan(&item.ID, &item.Name, &item.Tone, &item.CreatedAt); err != nil {
			return nil, err
		}
		tags = append(tags, item)
	}
	return tags, rows.Err()
}

func allMemberTagsMapTx(ctx context.Context, tx *sql.Tx) (map[string][]subscription.MemberTag, error) {
	rows, err := tx.QueryContext(ctx, `SELECT b.user_id,t.id,t.name,t.tone,t.created_at
		FROM member_tag_bindings b
		JOIN member_tags t ON t.id=b.tag_id
		ORDER BY t.created_at ASC,t.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byUser := map[string][]subscription.MemberTag{}
	for rows.Next() {
		var userID string
		var item subscription.MemberTag
		if err := rows.Scan(&userID, &item.ID, &item.Name, &item.Tone, &item.CreatedAt); err != nil {
			return nil, err
		}
		byUser[userID] = append(byUser[userID], item)
	}
	return byUser, rows.Err()
}

func setMemberTagsTx(ctx context.Context, tx *sql.Tx, userID string, rawTagIDs []string) error {
	tagIDs, err := normalizeTagIDList(rawTagIDs, subscription.MaxMemberTagsPerUser)
	if err != nil {
		return err
	}
	if err := validateExistingTagIDsTx(ctx, tx, tagIDs); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM member_tag_bindings WHERE user_id=?`, userID); err != nil {
		return err
	}
	ts := now()
	for _, tagID := range tagIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO member_tag_bindings(user_id,tag_id,created_at) VALUES(?,?,?)`, userID, tagID, ts); err != nil {
			return constraint(err)
		}
	}
	return nil
}

func (s *Store) MemberTags(ctx context.Context, actor string) (subscription.MemberTagList, error) {
	out := subscription.MemberTagList{Items: []subscription.MemberTag{}}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT t.id,t.name,t.tone,t.created_at,
		(SELECT count(*) FROM member_tag_bindings b JOIN users u ON u.id=b.user_id WHERE b.tag_id=t.id AND u.role='member')
		FROM member_tags t
		ORDER BY t.created_at ASC,t.id ASC`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item subscription.MemberTag
		if err = rows.Scan(&item.ID, &item.Name, &item.Tone, &item.CreatedAt, &item.MemberCount); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) CreateMemberTag(ctx context.Context, actor string, edit subscription.MemberTagEdit) (subscription.MemberTag, error) {
	var out subscription.MemberTag
	name, tone, err := subscription.ValidateMemberTagEdit(edit)
	if err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM member_tags`).Scan(&count); err != nil {
		return out, err
	}
	if count >= subscription.MaxMemberTags {
		return out, subscription.ErrConflict
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM member_tags WHERE lower(name)=lower(?))`, name).Scan(&exists); err != nil {
		return out, err
	}
	if exists {
		return out, subscription.ErrConflict
	}
	id := auth.Random()
	ts := now()
	if _, err = tx.ExecContext(ctx, `INSERT INTO member_tags(id,name,tone,created_at) VALUES(?,?,?,?)`, id, name, tone, ts); err != nil {
		return out, constraint(err)
	}
	if err = audit(ctx, tx, actor, "member_tag.create", "member_tag", id); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return subscription.MemberTag{
		ID:          id,
		Name:        name,
		Tone:        tone,
		MemberCount: 0,
		CreatedAt:   ts,
	}, nil
}

func (s *Store) UpdateMemberTag(ctx context.Context, actor, id string, edit subscription.MemberTagEdit) (subscription.MemberTag, error) {
	var out subscription.MemberTag
	name, tone, err := subscription.ValidateMemberTagEdit(edit)
	if err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	var createdAt string
	err = tx.QueryRowContext(ctx, `SELECT created_at FROM member_tags WHERE id=?`, id).Scan(&createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, auth.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	var conflict bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM member_tags WHERE lower(name)=lower(?) AND id!=?)`, name, id).Scan(&conflict); err != nil {
		return out, err
	}
	if conflict {
		return out, subscription.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `UPDATE member_tags SET name=?,tone=? WHERE id=?`, name, tone, id); err != nil {
		return out, constraint(err)
	}
	var memberCount int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM member_tag_bindings b JOIN users u ON u.id=b.user_id WHERE b.tag_id=? AND u.role='member'`, id).Scan(&memberCount); err != nil {
		return out, err
	}
	if err = audit(ctx, tx, actor, "member_tag.update", "member_tag", id); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return subscription.MemberTag{
		ID:          id,
		Name:        name,
		Tone:        tone,
		MemberCount: memberCount,
		CreatedAt:   createdAt,
	}, nil
}

func (s *Store) DeleteMemberTag(ctx context.Context, actor, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM member_tags WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return auth.ErrNotFound
	}
	if err = audit(ctx, tx, actor, "member_tag.delete", "member_tag", id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetMemberTags(ctx context.Context, actor, memberID string, tagIDs []string) (subscription.MemberDetail, error) {
	var out subscription.MemberDetail
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND role='member' AND deleted_at='')`, memberID).Scan(&exists); err != nil {
		return out, err
	}
	if !exists {
		return out, auth.ErrNotFound
	}
	if err = setMemberTagsTx(ctx, tx, memberID, tagIDs); err != nil {
		return out, err
	}
	if err = audit(ctx, tx, actor, "member.tags.update", "user", memberID); err != nil {
		return out, err
	}
	out, err = s.memberDetailTx(ctx, tx, actor, memberID)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) BatchUpdateMemberTags(ctx context.Context, actor string, req subscription.MemberBatchTagsRequest) (subscription.MemberBatchTagsResponse, error) {
	var out subscription.MemberBatchTagsResponse
	memberIDs, err := normalizeTagIDList(req.MemberIDs, subscription.MaxBatchTagMembers)
	if err != nil || len(memberIDs) == 0 {
		return out, subscription.ErrInvalid
	}
	addIDs, err := normalizeTagIDList(req.AddTagIDs, subscription.MaxMemberTagsPerUser)
	if err != nil {
		return out, err
	}
	removeIDs, err := normalizeTagIDList(req.RemoveTagIDs, subscription.MaxMemberTagsPerUser)
	if err != nil {
		return out, err
	}
	if len(addIDs) == 0 && len(removeIDs) == 0 {
		return out, subscription.ErrInvalid
	}
	removeSet := make(map[string]bool, len(removeIDs))
	for _, id := range removeIDs {
		removeSet[id] = true
	}
	for _, id := range addIDs {
		if removeSet[id] {
			return out, subscription.ErrInvalid
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	if err = validateExistingTagIDsTx(ctx, tx, addIDs); err != nil {
		return out, err
	}
	if err = validateExistingTagIDsTx(ctx, tx, removeIDs); err != nil {
		return out, err
	}
	for _, memberID := range memberIDs {
		var exists bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND role='member' AND deleted_at='')`, memberID).Scan(&exists); err != nil {
			return out, err
		}
		if !exists {
			return out, auth.ErrNotFound
		}
	}

	ts := now()
	for _, memberID := range memberIDs {
		for _, tagID := range removeIDs {
			if _, err = tx.ExecContext(ctx, `DELETE FROM member_tag_bindings WHERE user_id=? AND tag_id=?`, memberID, tagID); err != nil {
				return out, err
			}
		}
		for _, tagID := range addIDs {
			var bound bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM member_tag_bindings WHERE user_id=? AND tag_id=?)`, memberID, tagID).Scan(&bound); err != nil {
				return out, err
			}
			if bound {
				continue
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO member_tag_bindings(user_id,tag_id,created_at) VALUES(?,?,?)`, memberID, tagID, ts); err != nil {
				return out, constraint(err)
			}
		}
		var total int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM member_tag_bindings WHERE user_id=?`, memberID).Scan(&total); err != nil {
			return out, err
		}
		if total > subscription.MaxMemberTagsPerUser {
			return out, subscription.ErrInvalid
		}
		if err = audit(ctx, tx, actor, "member.tags.batch", "user", memberID); err != nil {
			return out, err
		}
	}
	out.UpdatedCount = len(memberIDs)
	return out, tx.Commit()
}
