// reset user CLI tests (M9).
package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/admin"
	"github.com/springeye/opentunnel-go/internal/store"
)

func writeTestUser(t *testing.T, st *store.Store, name, role string) {
	t.Helper()
	hash, err := admin.HashPassword("reset-test-123")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	err = st.CreateUser(t.Context(), store.User{
		ID:           "u-" + name,
		Username:     name,
		PasswordHash: hash,
		Role:         role,
		CreatedAt:    time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
	})
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
}

func TestResetListsAndDeletesByName(t *testing.T) {
	db := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	writeTestUser(t, st, "root", "admin")
	writeTestUser(t, st, "ops", "operator")
	st.Close()

	var out bytes.Buffer
	// Listing without a name deletes nothing.
	if code := runReset([]string{"user", "-database-file", db}, strings.NewReader(""), &out); code != 0 {
		t.Fatalf("list exit = %d, out %q", code, out.String())
	}
	if !strings.Contains(out.String(), "root") || !strings.Contains(out.String(), "ops") {
		t.Fatalf("list missing accounts: %q", out.String())
	}
	out.Reset()
	// Delete by name with -yes.
	if code := runReset([]string{"user", "-database-file", db, "-yes", "ops"}, strings.NewReader(""), &out); code != 0 {
		t.Fatalf("delete exit = %d, out %q", code, out.String())
	}
	if !strings.Contains(out.String(), "deleted ops") {
		t.Fatalf("delete output: %q", out.String())
	}
	st2, err := store.Open(db)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()
	users, err := st2.Users(t.Context())
	if err != nil || len(users) != 1 || users[0].Username != "root" {
		t.Fatalf("users after reset = %+v (%v)", users, err)
	}
}

func TestResetInteractiveConfirm(t *testing.T) {
	db := filepath.Join(t.TempDir(), "t.db")
	st, _ := store.Open(db)
	writeTestUser(t, st, "root", "admin")
	st.Close()

	// Saying something else cancels.
	var out bytes.Buffer
	if code := runReset([]string{"user", "-database-file", db, "root"}, strings.NewReader("no\n"), &out); code != 0 {
		t.Fatalf("cancel exit = %d, out %q", code, out.String())
	}
	if !strings.Contains(out.String(), "cancelled") {
		t.Fatalf("cancel output: %q", out.String())
	}
	// Typing yes deletes.
	out.Reset()
	if code := runReset([]string{"user", "-database-file", db, "root"}, strings.NewReader("YES\n"), &out); code != 0 {
		t.Fatalf("confirm exit = %d, out %q", code, out.String())
	}
	if !strings.Contains(out.String(), "deleted root") {
		t.Fatalf("confirm output: %q", out.String())
	}
}

func TestResetAllReopensSetup(t *testing.T) {
	db := filepath.Join(t.TempDir(), "t.db")
	st, _ := store.Open(db)
	writeTestUser(t, st, "root", "admin")
	writeTestUser(t, st, "ops", "viewer")
	st.Close()

	var out bytes.Buffer
	if code := runReset([]string{"user", "-database-file", db, "-all", "-yes"}, strings.NewReader(""), &out); code != 0 {
		t.Fatalf("all exit = %d, out %q", code, out.String())
	}
	if !strings.Contains(out.String(), "the setup wizard reopens") {
		t.Fatalf("all output: %q", out.String())
	}
	st2, _ := store.Open(db)
	defer st2.Close()
	n, err := st2.CountUsers(t.Context())
	if err != nil || n != 0 {
		t.Fatalf("count after reset = %d (%v), want 0", n, err)
	}
}

func TestResetUnknownNameAndAllConflict(t *testing.T) {
	db := filepath.Join(t.TempDir(), "t.db")
	st, _ := store.Open(db)
	writeTestUser(t, st, "root", "admin")
	st.Close()

	var out bytes.Buffer
	if code := runReset([]string{"user", "-database-file", db, "-yes", "ghost"}, strings.NewReader(""), &out); code != 1 {
		t.Fatalf("unknown name exit = %d", code)
	}
	if code := runReset([]string{"user", "-database-file", db, "-all", "-yes", "root"}, strings.NewReader(""), &out); code != 2 {
		t.Fatalf("all+name exit = %d", code)
	}
	if code := runReset([]string{"bogus"}, strings.NewReader(""), &out); code != 2 {
		t.Fatalf("bad subcommand exit = %d", code)
	}
}
