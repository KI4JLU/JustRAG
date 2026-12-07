package userfiles

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// ErrSelfReplace means a file was to replace itself.
var ErrSelfReplace = errors.New("a library file cannot replace itself")

// maxVersionScan bounds the files of one owner and extension that a
// candidate search compares names against.
const maxVersionScan = 2000

// maxVersionCandidates bounds the candidates an upload response lists.
const maxVersionCandidates = 5

// VersionCandidate is an existing library file whose name looks like an
// earlier version of a new upload (same extension, same normalised name).
type VersionCandidate struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

var (
	// Version marks a name carries besides its "real" name: v2, v1.3,
	// (1), _final, -neu, Kopie, and dates (2026-11-28, 20261128, 28.11.2026,
	// a bare year 2026).
	versionMarks = regexp.MustCompile(`(?i)(\bv\d+(\.\d+)*\b|\(\d+\)|\b(final|endg(ü|ue)ltig|neu|new|copy|kopie|entwurf|draft)\b|\b\d{4}[-. ]\d{2}[-. ]\d{2}\b|\b(19|20)\d{2}(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])\b|\b\d{1,2}\.\d{1,2}\.\d{2,4}\b|\b(19|20)\d{2}\b)`)
)

// NormalizedVersionName is a file name reduced to what stays the same across
// its versions: lower case, without extension, version marks and dates, and
// without separators. "" when nothing is left (a name that is only a date).
func NormalizedVersionName(name string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	// "_" is a word character, so separators become spaces first: \b then
	// finds "v2" in "Bericht_v2". Dates keep their dots and dashes until the
	// marks are gone.
	base = strings.NewReplacer("_", " ").Replace(strings.ToLower(base))
	base = versionMarks.ReplaceAllString(base, " ")
	var b strings.Builder
	for _, r := range base {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SetReplaces records that the owner's file id replaces replacesID. Both
// must be the owner's library files (ErrNotFound otherwise).
func (s *PGStore) SetReplaces(ctx context.Context, ownerID, id, replacesID string) error {
	id, ok := canonID(id)
	older, ok2 := canonID(replacesID)
	if !ok || !ok2 {
		return ErrNotFound
	}
	if id == older {
		return ErrSelfReplace
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE user_files SET replaces_id = $3::uuid
		 WHERE id = $1::uuid AND owner_user_id = $2::uuid AND scope = 'library'
		   AND EXISTS (SELECT 1 FROM user_files o
		                WHERE o.id = $3::uuid AND o.owner_user_id = $2::uuid AND o.scope = 'library')`,
		id, ownerID, older)
	if err != nil {
		return fmt.Errorf("SetReplaces: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// VersionCandidates lists the owner's other library files that look like
// earlier versions of file id: same extension (case-insensitive), same
// NormalizedVersionName, newest first. Identical bytes never get here — the
// hash dedup already returned the existing file. Pages the library does not
// list (listedFileSQL) are no candidates.
func (s *PGStore) VersionCandidates(ctx context.Context, ownerID, id string) ([]VersionCandidate, error) {
	f, err := s.Get(ctx, ownerID, id)
	if err != nil {
		return nil, err
	}
	want := NormalizedVersionName(f.Name)
	ext := strings.ToLower(filepath.Ext(f.Name))
	if want == "" || ext == "" {
		return []VersionCandidate{}, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT uf.id::text, uf.name, uf.created_at FROM user_files uf
		 WHERE uf.owner_user_id = $1::uuid AND uf.scope = 'library' AND uf.id <> $2::uuid
		   AND lower(uf.name) LIKE '%' || $3 AND `+listedFileSQL+`
		 ORDER BY uf.created_at DESC LIMIT $4`,
		ownerID, f.ID, escapeLike(ext), maxVersionScan)
	if err != nil {
		return nil, fmt.Errorf("VersionCandidates: %w", err)
	}
	defer rows.Close()
	out := []VersionCandidate{}
	for rows.Next() {
		var c VersionCandidate
		if err := rows.Scan(&c.ID, &c.Name, &c.CreatedAt); err != nil {
			return nil, fmt.Errorf("VersionCandidates scan: %w", err)
		}
		if len(out) < maxVersionCandidates && NormalizedVersionName(c.Name) == want {
			out = append(out, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("VersionCandidates rows: %w", err)
	}
	return out, nil
}

// escapeLike escapes LIKE's wildcards (and its escape character).
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
