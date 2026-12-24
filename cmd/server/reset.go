// reset user (M9): account recovery for when the console's admin
// password is lost. Lists the accounts and deletes the named one
// (or all with -all). With zero accounts left, the next visit to the
// console opens the setup wizard again and the first registration is
// the new admin.
//
// Same-database safety: this shares the SQLite database with a
// running server. The store opens it with WAL and a busy timeout, so
// a short overlap is safe, but the cleanest procedure is stopping the
// server first (docker compose stop server), running the reset, then
// starting it again. On NAS panels with a "container command" box,
// run: opentunnel-server reset user -yes <name>
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/springeye/opentunnel-go/internal/store"
)

// runReset handles `opentunnel-server reset ...`.
func runReset(args []string, stdin io.Reader, stdout io.Writer) int {
	if len(args) == 0 || args[0] != "user" {
		fmt.Fprintln(stdout, "usage: opentunnel-server reset user [-database-file path] [-yes] [<username> | -all]")
		fmt.Fprintln(stdout, "")
		fmt.Fprintln(stdout, "Lists console accounts and deletes the named one (or all).")
		fmt.Fprintln(stdout, "With no accounts left, the console's setup wizard reopens and")
		fmt.Fprintln(stdout, "the next registration becomes the new admin.")
		if len(args) == 0 {
			return 0
		}
		return 2
	}
	fs := flag.NewFlagSet("reset user", flag.ContinueOnError)
	database := fs.String("database-file", envOr("DATABASE_FILE", "./data/opentunnel.db"), "SQLite database path (DATABASE_FILE)")
	all := fs.Bool("all", false, "delete every account (reopens the setup wizard)")
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *all && fs.NArg() > 0 {
		fmt.Fprintln(stdout, "pick either -all or a username, not both")
		return 2
	}
	if dir := filepath.Dir(*database); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintln(stdout, err)
			return 1
		}
	}
	st, err := store.Open(*database)
	if err != nil {
		fmt.Fprintln(stdout, "open database:", err)
		return 1
	}
	defer st.Close()
	ctx := context.Background()
	users, err := st.Users(ctx)
	if err != nil {
		fmt.Fprintln(stdout, "list users:", err)
		return 1
	}
	if len(users) == 0 {
		fmt.Fprintln(stdout, "No accounts exist; the setup wizard is already open.")
		return 0
	}
	fmt.Fprintln(stdout, "Console accounts:")
	for i, u := range users {
		fmt.Fprintf(stdout, "  %d. %s (%s, created %s)\n", i+1, u.Username, u.Role, u.CreatedAt)
	}
	// Pick the target.
	var targets []store.User
	switch {
	case *all:
		targets = users
	case fs.NArg() > 0:
		name := fs.Arg(0)
		for _, u := range users {
			if u.Username == name {
				targets = []store.User{u}
				break
			}
		}
		if len(targets) == 0 {
			fmt.Fprintf(stdout, "no account named %q\n", name)
			return 1
		}
	default:
		fmt.Fprintln(stdout, "give a username (or -all) to delete; nothing done")
		return 0
	}
	// Confirm unless -yes.
	if !*yes {
		names := make([]string, len(targets))
		for i, u := range targets {
			names[i] = u.Username
		}
		fmt.Fprintf(stdout, "Delete %s? Type yes to continue: ", strings.Join(names, ", "))
		reader := bufio.NewReader(stdin)
		answer, _ := reader.ReadString('\n')
		if strings.TrimSpace(strings.ToLower(answer)) != "yes" {
			fmt.Fprintln(stdout, "cancelled")
			return 0
		}
	}
	for _, u := range targets {
		deleted, err := st.DeleteUser(ctx, u.ID)
		if err != nil {
			fmt.Fprintf(stdout, "delete %s: %v\n", u.Username, err)
			return 1
		}
		if !deleted {
			fmt.Fprintf(stdout, "delete %s: not found\n", u.Username)
			continue
		}
		fmt.Fprintf(stdout, "deleted %s (%s)\n", u.Username, u.Role)
	}
	remaining, err := st.CountUsers(ctx)
	if err != nil {
		fmt.Fprintln(stdout, "count users:", err)
		return 1
	}
	if remaining == 0 {
		fmt.Fprintln(stdout, "No accounts left: the setup wizard reopens on the console's next visit,")
		fmt.Fprintln(stdout, "and the first registration becomes the new admin.")
	}
	return 0
}

// envOr is duplicated from internal/config to keep the reset path
// independent of the full config load (which would validate issuer
// settings the reset does not touch).
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
