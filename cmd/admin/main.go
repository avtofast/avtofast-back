// Command admin grants or revokes the admin panel role.
//
//	go run ./cmd/admin -grant  -phone +998901234567
//	go run ./cmd/admin -grant  -telegram 123456789
//	go run ./cmd/admin -revoke -telegram 123456789
//
// The person must have pressed /start in the bot (so it can send them
// sign-in codes). Admins sign in at admin.avtofast.uz with that phone or
// Telegram id; the bot sends the code.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/postgres"
)

func main() {
	grant := flag.Bool("grant", false, "give the admin role")
	revoke := flag.Bool("revoke", false, "take the admin role back (role becomes user)")
	phone := flag.String("phone", "", "phone number, e.g. +998901234567")
	tgID := flag.String("telegram", "", "numeric Telegram id")
	flag.Parse()

	login := strings.TrimSpace(*phone)
	if login == "" {
		login = strings.TrimSpace(*tgID)
	}
	if *grant == *revoke || login == "" {
		fmt.Fprintln(os.Stderr, "usage: admin (-grant | -revoke) (-phone +998… | -telegram 123…)")
		os.Exit(2)
	}

	cfg, _ := config.Load("config/config.yaml")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := postgres.NewPool(ctx, cfg)
	if err != nil {
		fail("database: %v", err)
	}
	defer db.Close()

	// Look the person up the same way the sign-in does, minus the role check.
	var userID int64
	var name, role string
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, login)
	query := `SELECT u.id, u.display_name, u.role FROM users u JOIN bot_users b ON b.user_id = u.id WHERE b.telegram_id::text = $1`
	if *phone != "" {
		query = `SELECT u.id, u.display_name, u.role FROM users u WHERE regexp_replace(COALESCE(u.phone, ''), '\D', '', 'g') = $1`
	}
	if err := db.Pool.QueryRow(ctx, query, digits).Scan(&userID, &name, &role); err != nil {
		fail("no such person — they need to press /start in the bot (and share their phone for -phone): %v", err)
	}

	newRole := domain.RoleAdmin
	if *revoke {
		newRole = domain.RoleUser
	}
	if err := postgres.NewAdminRepository(db).SetRole(ctx, userID, newRole); err != nil {
		fail("update: %v", err)
	}
	fmt.Printf("%s: %s → %s\n", name, role, newRole)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
