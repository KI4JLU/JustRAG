package users

import (
	"reflect"
	"testing"
)

// TestBuildUserUpdate pins the SQL the stores run. Oracle: the guarded form
// matches only while password_hash, role and auth_method still equal the
// guard's, bound as the last arguments; a new password raises the session
// generation in the same statement, a profile-only change does not.
func TestBuildUserUpdate(t *testing.T) {
	hash, name := "new-hash", "Alicia"
	data := UserUpdate{FirstName: &name, PasswordHash: &hash}

	plain, args, ok := buildUserUpdate("id-1", data, nil)
	if !ok {
		t.Fatal("expected an update")
	}
	wantPlain := `UPDATE users SET first_name = $2, password_hash = $3, session_version = session_version + 1 WHERE id = $1 RETURNING id, username, password_hash, auth_method, first_name, last_name, email, role, external_id, created_at, disabled_at, session_version`
	if plain != wantPlain {
		t.Errorf("plain SQL =\n%s\nwant\n%s", plain, wantPlain)
	}
	if !reflect.DeepEqual(args, []any{"id-1", "Alicia", "new-hash"}) {
		t.Errorf("plain args = %v", args)
	}

	guard := UserGuard{PasswordHash: "old-hash", Role: "user", AuthMethod: "local"}
	guarded, args, _ := buildUserUpdate("id-1", data, &guard)
	wantGuarded := `UPDATE users SET first_name = $2, password_hash = $3, session_version = session_version + 1 WHERE id = $1 AND password_hash = $4 AND role = $5 AND auth_method = $6 RETURNING id, username, password_hash, auth_method, first_name, last_name, email, role, external_id, created_at, disabled_at, session_version`
	if guarded != wantGuarded {
		t.Errorf("guarded SQL =\n%s\nwant\n%s", guarded, wantGuarded)
	}
	if !reflect.DeepEqual(args, []any{"id-1", "Alicia", "new-hash", "old-hash", "user", "local"}) {
		t.Errorf("guarded args = %v", args)
	}

	profile, _, _ := buildUserUpdate("id-1", UserUpdate{FirstName: &name}, nil)
	wantProfile := `UPDATE users SET first_name = $2 WHERE id = $1 RETURNING id, username, password_hash, auth_method, first_name, last_name, email, role, external_id, created_at, disabled_at, session_version`
	if profile != wantProfile {
		t.Errorf("profile SQL =\n%s\nwant\n%s", profile, wantProfile)
	}

	if _, _, ok := buildUserUpdate("id-1", UserUpdate{}, nil); ok {
		t.Error("empty update reported ok")
	}
}
