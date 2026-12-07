package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// koito-spin: spelling keys of aliases (fork migrations 104 and 105).

// fillSpellingKeys sets the spelling key of every alias in table (one of the
// alias tables, never user input) that has none yet: all of them after a
// migration, then only aliases added or copied since the last lookup.
func (s *Sqlite) fillSpellingKeys(ctx context.Context, table string, key func(string) string) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT rowid, alias FROM `+table+` WHERE spelling_key IS NULL`)
	if err != nil {
		return fmt.Errorf("fillSpellingKeys %s: %w", table, err)
	}
	type unkeyed struct {
		rowid int64
		alias string
	}
	var todo []unkeyed
	for rows.Next() {
		var u unkeyed
		if err := rows.Scan(&u.rowid, &u.alias); err != nil {
			rows.Close()
			return fmt.Errorf("fillSpellingKeys %s: %w", table, err)
		}
		todo = append(todo, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("fillSpellingKeys %s: %w", table, err)
	}
	if len(todo) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("fillSpellingKeys %s: BeginTx: %w", table, err)
	}
	defer tx.Rollback()
	for _, u := range todo {
		if _, err := tx.ExecContext(ctx,
			`UPDATE `+table+` SET spelling_key = ? WHERE rowid = ?`, key(u.alias), u.rowid); err != nil {
			return fmt.Errorf("fillSpellingKeys %s: %w", table, err)
		}
	}
	return tx.Commit()
}

// spellingMatch returns an SQL condition on the alias table aliased as t, and
// its arguments, that is true for an alias equal to one of titles or sharing
// its spelling key. Titles with an empty key only match exactly.
func spellingMatch(t string, titles []string, key func(string) string) (string, []any) {
	var conds []string
	var args []any
	for _, title := range titles {
		if k := key(title); k != "" {
			conds = append(conds, "("+t+".alias = ? OR "+t+".spelling_key = ?)")
			args = append(args, title, k)
		} else {
			conds = append(conds, t+".alias = ?")
			args = append(args, title)
		}
	}
	return strings.Join(conds, " OR "), args
}

// moveMbid gives the item toID in table ("releases" or "tracks") the merged
// item's MusicBrainz ID, if it has none and no other item still holds that
// ID (the merged one is kept when some of its listens couldn't move).
func moveMbid(ctx context.Context, tx *sql.Tx, table string, mbid sql.NullString, toID int32) error {
	if !mbid.Valid {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE `+table+` SET musicbrainz_id = ?
		WHERE id = ? AND musicbrainz_id IS NULL
		  AND NOT EXISTS (SELECT 1 FROM `+table+` WHERE musicbrainz_id = ?)`,
		mbid.String, toID, mbid.String); err != nil {
		return fmt.Errorf("move mbid: %w", err)
	}
	return nil
}
